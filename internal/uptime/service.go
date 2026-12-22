// Package uptime requests the addresses of uptime checks at their interval
// and records whether they answer as expected. An address that keeps failing
// is an outage: it becomes an issue of the check's project, so alert rules
// notify about it like about any error, and the issue is resolved when the
// address answers again.
//
// Any number of instances may run the service: due checks are claimed with
// SKIP LOCKED and a lease. The request itself runs outside any transaction.
package uptime

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mcihad/kentos-izci/internal/db"
	"github.com/mcihad/kentos-izci/internal/metrics"
	"github.com/mcihad/kentos-izci/internal/store"
)

// Outcomes of a request (uptime_results.outcome).
const (
	OutcomeUp   = "up"
	OutcomeDown = "down"
	// OutcomeUnknown is a request that failed because izci itself had no
	// connection.
	OutcomeUnknown = "unknown"
	// OutcomeMaintenance is a request that failed during planned
	// maintenance.
	OutcomeMaintenance = "maintenance"
)

const (
	pollEvery   = 2 * time.Second
	concurrency = 64
	// lease is how long, beyond the time limit of its request, a claimed
	// check is left to the instance that claimed it.
	lease = 30 * time.Second
	// recheckEvery confirms a failure quickly, and closeEvery follows an
	// outage, whatever the interval of the check.
	recheckEvery = 20 * time.Second
	closeEvery   = time.Minute
	// An address that went down flapOutages times within flapWindow has to
	// answer for flapQuiet before the outage counts as over.
	flapOutages = 3
	flapWindow  = time.Hour
	flapQuiet   = 5 * time.Minute
	// A lasting outage adds an event to its issue every eventEvery, a new
	// reason at most every reasonEvery; storing the first is retried after
	// retryEvent.
	eventEvery  = time.Hour
	reasonEvery = 5 * time.Minute
	retryEvent  = time.Minute
	// certificateWarning is how long before its end a certificate becomes
	// an issue, reminded of once per certificateEvery.
	certificateWarning = 14 * 24 * time.Hour
	certificateEvery   = 24 * time.Hour
	// slack is the delay between two requests that still counts as measured
	// time; longer gaps mean izci was not running.
	slack = time.Minute
)

// Incident is an outage or an expiring certificate that becomes an event of
// the check's issue.
type Incident struct {
	Check store.UptimeCheck
	// Source is store.SourceUptime or store.SourceCertificate.
	Source string
	// Reason of an outage, and the status code when there was an answer.
	Reason     string
	StatusCode int
	// Since is when the outage began.
	Since time.Time
	// Expires is when the certificate ends.
	Expires time.Time
	At      time.Time

	outage uuid.UUID
}

// Emitter stores the event of an incident and returns the issue it was
// grouped into.
type Emitter interface {
	EmitUptime(ctx context.Context, inc Incident) (uuid.UUID, error)
}

// Service runs the checks.
type Service struct {
	db        *db.DB
	log       *slog.Logger
	emit      Emitter
	prober    *Prober
	reference *Reference
	// Now is the clock; tests set it.
	Now func() time.Time
}

// NewService creates the service.
func NewService(database *db.DB, log *slog.Logger, emit Emitter, prober *Prober, reference *Reference) *Service {
	return &Service{db: database, log: log, emit: emit, prober: prober, reference: reference, Now: time.Now}
}

// Run checks due addresses until ctx ends and waits for the requests under
// way.
func (s *Service) Run(ctx context.Context) {
	var wg sync.WaitGroup
	defer wg.Wait()
	slots := make(chan struct{}, concurrency)
	tick := time.NewTicker(pollEvery)
	defer tick.Stop()
	for {
		if free := cap(slots) - len(slots); free > 0 {
			checks, err := s.claim(ctx, free)
			if err != nil && ctx.Err() == nil {
				s.log.Warn("claim uptime checks", slog.Any("err", err))
			}
			if len(checks) > 0 {
				wg.Go(func() { s.reference.Prime(ctx) })
			}
			for i := range checks {
				slots <- struct{}{}
				wg.Go(func() {
					defer func() { <-slots }()
					defer func() {
						if rec := recover(); rec != nil {
							s.log.Error("uptime check panicked", slog.String("check", checks[i].ID.String()), slog.Any("panic", rec))
						}
					}()
					s.check(ctx, &checks[i])
				})
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// RunDue checks the addresses that are due now, once, and waits for them.
func (s *Service) RunDue(ctx context.Context) (int, error) {
	checks, err := s.claim(ctx, concurrency)
	if err != nil {
		return 0, err
	}
	if len(checks) > 0 {
		s.reference.Prime(ctx)
	}
	var wg sync.WaitGroup
	for i := range checks {
		wg.Go(func() { s.check(ctx, &checks[i]) })
	}
	wg.Wait()
	return len(checks), nil
}

func (s *Service) claim(ctx context.Context, limit int) ([]store.UptimeCheck, error) {
	var out []store.UptimeCheck
	err := s.db.InSystem(ctx, func(tx pgx.Tx) error {
		var err error
		out, err = store.ClaimUptimeChecks(ctx, tx, s.Now(), limit, lease)
		return err
	})
	return out, err
}

// check requests the address of a claimed check and records the result.
func (s *Service) check(ctx context.Context, c *store.UptimeCheck) {
	log := s.log.With(slog.String("check", c.ID.String()))
	status, err := ParseStatusSet(c.ExpectedStatus)
	if err != nil {
		log.Error("uptime check has an invalid status set", slog.Any("err", err))
		return
	}
	at, began := s.Now(), time.Now()
	r := s.prober.Probe(ctx, Target{URL: c.URL, Method: c.Method, Status: status, Text: c.ExpectedText,
		Timeout: time.Duration(c.TimeoutSeconds) * time.Second})
	offline := false
	switch {
	case ctx.Err() != nil:
		// Shutting down: another instance, or the next start, repeats it.
		return
	case r.StatusCode != 0 && !r.Private:
		s.reference.Reached(began)
	case !r.OK && !r.Private && network(r.Reason):
		offline = s.reference.Offline(ctx)
	}
	incidents, err := s.record(ctx, c, r, offline, at)
	if err != nil {
		if ctx.Err() == nil {
			log.Warn("record uptime result", slog.Any("err", err))
		}
		return
	}
	for _, inc := range incidents {
		if err := s.raise(ctx, inc); err != nil && ctx.Err() == nil {
			log.Warn("raise uptime issue", slog.String("source", inc.Source), slog.Any("err", err))
		}
	}
}

// record applies a result to the state of its check and returns the events
// to raise. A result is dropped when the check was changed, paused or
// checked again meanwhile.
func (s *Service) record(ctx context.Context, claimed *store.UptimeCheck, r Result, offline bool, at time.Time) ([]Incident, error) {
	var (
		incidents []Incident
		outcome   string
	)
	err := s.db.InOrg(ctx, claimed.OrgID, func(tx pgx.Tx) error {
		incidents, outcome = nil, ""
		c, err := store.LockUptimeCheck(ctx, tx, claimed.OrgID, claimed.ID)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if c.Revision != claimed.Revision || c.Paused || (c.LastCheckedAt != nil && !at.After(*c.LastCheckedAt)) {
			return nil
		}
		outcome = outcomeOf(c, r, offline, at)
		st := &step{ctx: ctx, tx: tx, check: c, result: r, outcome: outcome, at: at}
		if err := st.apply(); err != nil {
			return err
		}
		if err := st.certificate(); err != nil {
			return err
		}
		incidents = st.incidents
		return nil
	})
	if err == nil && outcome != "" {
		metrics.UptimeChecks(outcome).Inc()
	}
	return incidents, err
}

func outcomeOf(c *store.UptimeCheck, r Result, offline bool, at time.Time) string {
	switch {
	case r.OK:
		return OutcomeUp
	case offline:
		return OutcomeUnknown
	case c.Muted(at):
		return OutcomeMaintenance
	}
	return OutcomeDown
}

// step is one result on its way into the state of a check.
type step struct {
	ctx       context.Context
	tx        pgx.Tx
	check     *store.UptimeCheck
	result    Result
	outcome   string
	at        time.Time
	incidents []Incident
}

// apply moves the check to its next state and stores the result.
func (s *step) apply() error {
	c, at := s.check, s.at
	counted := s.outcome == OutcomeUp || s.outcome == OutcomeDown
	var t store.UptimeTime
	if counted && c.LastCheckedAt != nil && (c.LastOutcome == OutcomeUp || c.LastOutcome == OutcomeDown) {
		t.MeasuredSeconds = seconds(min(at.Sub(*c.LastCheckedAt), max(c.Interval(), closeEvery)+slack))
	}
	var err error
	switch s.outcome {
	case OutcomeUp:
		t.DownSeconds, err = s.up(t.MeasuredSeconds)
	case OutcomeDown:
		t.DownSeconds, err = s.down(t.MeasuredSeconds)
	case OutcomeMaintenance:
		c.Failures, c.FailingSince, c.RecoveringSince = 0, nil, nil
	}
	if err != nil {
		return err
	}
	var latency *int
	if s.result.StatusCode != 0 {
		ms := int(s.result.Latency.Milliseconds())
		latency = &ms
	}
	c.LastCheckedAt, c.LastOutcome, c.LastReason = &at, s.outcome, s.result.Reason
	c.LastStatusCode, c.LastLatencyMS = s.result.StatusCode, latency
	c.NextCheckAt = at.Add(next(c, s.outcome))
	if err := store.AddUptimeResult(s.ctx, s.tx, store.UptimeResult{CheckID: c.ID, OrgID: c.OrgID, CheckedAt: at,
		Outcome: s.outcome, Reason: s.result.Reason, StatusCode: s.result.StatusCode, LatencyMS: latency},
		counted, s.outcome == OutcomeDown, t); err != nil {
		return err
	}
	return store.SaveUptimeState(s.ctx, s.tx, c)
}

// next is the time until the next request.
func next(c *store.UptimeCheck, outcome string) time.Duration {
	switch {
	case outcome == OutcomeUnknown, c.Status == store.UptimeDown:
		return min(c.Interval(), closeEvery)
	case c.Failures > 0:
		return min(c.Interval(), recheckEvery)
	}
	// Checks created together drift apart instead of running all at once.
	return c.Interval() - rand.N(c.Interval()/20)
}

// up applies a good answer and returns the seconds since the last request
// that belong to the outage.
func (s *step) up(elapsed int) (int, error) {
	c, at := s.check, s.at
	c.Failures, c.FailingSince = 0, nil
	if c.Status != store.UptimeDown {
		if c.Status == store.UptimePending {
			c.Status, c.StatusSince = store.UptimeUp, &at
		}
		return 0, nil
	}
	down := 0
	if c.RecoveringSince == nil {
		// The outage ends here, if the address stays up.
		c.RecoveringSince, down = &at, elapsed
	}
	n, err := store.CountUptimeOutages(s.ctx, s.tx, c.ID, at.Add(-flapWindow))
	if err != nil {
		return 0, err
	}
	if n >= flapOutages && at.Sub(*c.RecoveringSince) < flapQuiet {
		return down, nil
	}
	ended := *c.RecoveringSince
	o, err := endOutage(s.ctx, s.tx, c, ended, "uptime_recovered")
	if err != nil {
		return 0, err
	}
	if o != nil && o.IssueID != nil {
		if _, err := store.EnqueueRecovery(s.ctx, s.tx, c.OrgID, *o.IssueID, store.SourceUptime, ended.Sub(o.StartedAt)); err != nil {
			return 0, err
		}
	}
	metrics.UptimeRecoveries.Inc()
	c.Status, c.StatusSince, c.RecoveringSince = store.UptimeUp, &ended, nil
	return down, nil
}

// down applies a failed request and returns the seconds that belong to the
// outage, those before it was confirmed included.
func (s *step) down(elapsed int) (int, error) {
	c, r, at := s.check, s.result, s.at
	c.Failures++
	if c.FailingSince == nil {
		c.FailingSince = &at
	}
	if c.Status != store.UptimeDown {
		if c.Failures < c.FailureThreshold {
			return 0, nil
		}
		since := *c.FailingSince
		o := &store.UptimeOutage{OrgID: c.OrgID, CheckID: c.ID, StartedAt: since, Reason: r.Reason, StatusCode: r.StatusCode, EventAt: &at}
		if err := store.InsertUptimeOutage(s.ctx, s.tx, o); err != nil {
			return 0, err
		}
		metrics.UptimeOutages.Inc()
		c.Status, c.StatusSince, c.RecoveringSince = store.UptimeDown, &since, nil
		s.outage(o)
		return seconds(at.Sub(since)), nil
	}
	down := elapsed
	if c.RecoveringSince != nil {
		// It was not over after all: the minutes in between count too.
		down, c.RecoveringSince = seconds(at.Sub(*c.RecoveringSince)), nil
	}
	o, err := store.OpenUptimeOutage(s.ctx, s.tx, c.ID)
	if err != nil {
		return 0, err
	}
	wait := eventEvery
	switch {
	case o.IssueID == nil:
		wait = retryEvent
	case o.Reason != r.Reason || o.StatusCode != r.StatusCode:
		wait = reasonEvery
	}
	o.Reason, o.StatusCode = r.Reason, r.StatusCode
	if o.EventAt == nil || at.Sub(*o.EventAt) >= wait {
		o.EventAt = &at
		s.outage(o)
	}
	return down, store.SaveUptimeOutage(s.ctx, s.tx, o)
}

func (s *step) outage(o *store.UptimeOutage) {
	s.incidents = append(s.incidents, Incident{Check: *s.check, Source: store.SourceUptime, Reason: o.Reason,
		StatusCode: o.StatusCode, Since: o.StartedAt, At: s.at, outage: o.ID})
}

// certificate looks at the certificate the address answered with: near its
// end it becomes an issue, which is resolved when a new one is in place.
func (s *step) certificate() error {
	c, cert, at := s.check, s.result.Certificate, s.at
	if cert == nil {
		return nil
	}
	c.CertificateExpiresAt = &cert.Until
	switch expiring := cert.Until.Sub(at) <= cert.warnBefore(); {
	case expiring && !c.Muted(at):
		wait := certificateEvery
		if c.CertificateIssueID == nil {
			wait = retryEvent
		}
		if c.CertificateWarnedAt == nil || at.Sub(*c.CertificateWarnedAt) >= wait {
			c.CertificateWarnedAt = &at
			s.incidents = append(s.incidents, Incident{Check: *c, Source: store.SourceCertificate, Expires: cert.Until, At: at})
		}
	case !expiring && c.CertificateIssueID != nil:
		issue := *c.CertificateIssueID
		if _, err := store.ResolveIssueBySystem(s.ctx, s.tx, c.OrgID, issue, "certificate_renewed"); err != nil {
			return err
		}
		if _, err := store.EnqueueRecovery(s.ctx, s.tx, c.OrgID, issue, store.SourceCertificate, 0); err != nil {
			return err
		}
		c.CertificateIssueID, c.CertificateWarnedAt = nil, nil
	}
	return store.SaveUptimeState(s.ctx, s.tx, c)
}

// raise stores the event of an incident and remembers its issue.
func (s *Service) raise(ctx context.Context, inc Incident) error {
	if s.emit == nil {
		return nil
	}
	issue, err := s.emit.EmitUptime(ctx, inc)
	if err != nil || issue == uuid.Nil {
		return err
	}
	return s.db.InOrg(ctx, inc.Check.OrgID, func(tx pgx.Tx) error {
		if inc.Source == store.SourceCertificate {
			return store.SetUptimeCertificateIssue(ctx, tx, inc.Check.ID, issue)
		}
		o, err := store.SetUptimeOutageIssue(ctx, tx, inc.outage, issue)
		if errors.Is(err, store.ErrNotFound) {
			return nil // the check was deleted meanwhile
		}
		if err != nil || o.EndedAt == nil {
			return err
		}
		// The outage ended while its event was being stored.
		if _, err := store.ResolveIssueBySystem(ctx, tx, o.OrgID, issue, "uptime_recovered"); err != nil {
			return err
		}
		_, err = store.EnqueueRecovery(ctx, tx, o.OrgID, issue, store.SourceUptime, o.EndedAt.Sub(o.StartedAt))
		return err
	})
}

// endOutage closes the open outage of a check, if any, and resolves its
// issue.
func endOutage(ctx context.Context, tx pgx.Tx, c *store.UptimeCheck, at time.Time, reason string) (*store.UptimeOutage, error) {
	o, err := store.OpenUptimeOutage(ctx, tx, c.ID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	o.EndedAt = &at
	if err := store.SaveUptimeOutage(ctx, tx, o); err != nil {
		return nil, err
	}
	if o.IssueID != nil {
		if _, err := store.ResolveIssueBySystem(ctx, tx, c.OrgID, *o.IssueID, reason); err != nil {
			return nil, err
		}
	}
	return o, nil
}

// Reset ends what a check reported when somebody pauses it, starts a
// maintenance or points it to another address: an open outage is closed and
// its issue resolved with reason, without a recovery notice, since nobody
// knows that the address answers again. The next request, due at once,
// starts afresh. The caller holds the lock of c.
func Reset(ctx context.Context, tx pgx.Tx, c *store.UptimeCheck, now time.Time, reason string) error {
	ended := now
	if c.RecoveringSince != nil {
		ended = *c.RecoveringSince
	}
	if _, err := endOutage(ctx, tx, c, ended, reason); err != nil {
		return err
	}
	c.Status, c.StatusSince, c.Failures, c.FailingSince, c.RecoveringSince = store.UptimePending, nil, 0, nil, nil
	c.NextCheckAt = now
	// The time until the next request is not measured.
	c.LastOutcome, c.LastReason, c.LastStatusCode, c.LastLatencyMS = "", "", 0, nil
	return store.SaveUptimeState(ctx, tx, c)
}

// ForgetCertificate drops what is known about the certificate of a check
// that points to another address now.
func ForgetCertificate(ctx context.Context, tx pgx.Tx, c *store.UptimeCheck, reason string) error {
	if c.CertificateIssueID != nil {
		if _, err := store.ResolveIssueBySystem(ctx, tx, c.OrgID, *c.CertificateIssueID, reason); err != nil {
			return err
		}
	}
	c.CertificateExpiresAt, c.CertificateIssueID, c.CertificateWarnedAt = nil, nil, nil
	return store.SaveUptimeState(ctx, tx, c)
}

func seconds(d time.Duration) int { return int(max(d, 0).Round(time.Second) / time.Second) }
