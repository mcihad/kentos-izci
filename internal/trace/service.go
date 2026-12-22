package trace

import (
	"context"
	"encoding/json"
	"hash/fnv"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/hashicorp/golang-lru/v2/expirable"
	"github.com/jackc/pgx/v5"

	apiv1 "github.com/mcihad/kentos-izci/gen/izci/api/v1"
	"github.com/mcihad/kentos-izci/internal/db"
	"github.com/mcihad/kentos-izci/internal/ingest"
	"github.com/mcihad/kentos-izci/internal/metrics"
	"github.com/mcihad/kentos-izci/internal/store"
	ingestv1 "github.com/mcihad/kentos-izci/sdk/go/proto/izci/ingest/v1"
)

// Options configures the service; see config.TraceConfig.
type Options struct {
	// Days is how long every trace is kept; the keep job looks no further
	// back.
	Days          int
	SamplePercent float64
	// SpansPerMinute and LogsPerMinute are the default limits per project.
	SpansPerMinute, LogsPerMinute int
	// QueueBytes bounds the memory of data waiting to be written.
	QueueBytes int64
	// KeepDelay is how long after a trace was marked its rows are copied;
	// steps that arrive later are copied an hour after. Default 5 minutes.
	KeepDelay time.Duration
}

const (
	// defaultSlow is the slow threshold of projects that set none.
	defaultSlow = time.Second
	// maxKeptPerMinute bounds how many traces of a project are marked as
	// failed, slow or sampled, so that a project where everything is slow
	// does not fill the long-lived store. Errors are not bounded.
	maxKeptPerMinute = 300
	// pieceSpans bounds the spans stored in one row.
	pieceSpans = 500
	// queuedOverhead estimates the memory of one queued row beyond its JSON.
	queuedOverhead = 512
)

// Service cleans, limits and queues traces and log lines.
type Service struct {
	db    *db.DB
	log   *slog.Logger
	opt   Options
	spans *ingest.RateLimiter
	logs  *ingest.RateLimiter
	keeps *ingest.RateLimiter
	quota struct{ spans, logs *ingest.QuotaTracker }
	// seen remembers segments, because exporters send again what was not
	// acknowledged in time.
	seen      *expirable.LRU[segmentKey, struct{}]
	endpoints *endpointCache

	queue  chan *job
	queued atomic.Int64
	mu     sync.RWMutex
	closed bool
	wg     sync.WaitGroup

	dropMu sync.Mutex
	// drops counts refused spans and log lines per organization until
	// FlushUsage writes them.
	drops map[uuid.UUID][2]int64
}

type segmentKey struct {
	project uuid.UUID
	trace   ID
	span    SpanID
}

// NewService creates the service; call Start to run its writers.
func NewService(database *db.DB, log *slog.Logger, opt Options) *Service {
	if opt.Days <= 0 {
		opt.Days = 2
	}
	if opt.QueueBytes <= 0 {
		opt.QueueBytes = 64 << 20
	}
	if opt.KeepDelay <= 0 {
		opt.KeepDelay = 5 * time.Minute
	}
	s := &Service{db: database, log: log, opt: opt,
		spans: ingest.NewRateLimiter(opt.SpansPerMinute), logs: ingest.NewRateLimiter(opt.LogsPerMinute),
		keeps:     ingest.NewRateLimiter(maxKeptPerMinute),
		seen:      expirable.NewLRU[segmentKey, struct{}](200_000, nil, 10*time.Minute),
		endpoints: newEndpointCache(),
		queue:     make(chan *job, 10_000), drops: map[uuid.UUID][2]int64{}}
	s.quota.spans = ingest.NewQuotaTrackerFor(database, ingest.QuotaSpans)
	s.quota.logs = ingest.NewQuotaTrackerFor(database, ingest.QuotaLogs)
	return s
}

// Refusal is why spans or log lines were not taken.
type Refusal int

// Refusals.
const (
	// Taken: nothing was refused.
	Taken Refusal = iota
	// RateLimited: the project's limit per minute is reached.
	RateLimited
	// QuotaExhausted: the organization's monthly quota is used up.
	QuotaExhausted
	// Overloaded: izci cannot write as fast as data arrives.
	Overloaded
)

// Outcome says what happened to one kind of data.
type Outcome struct {
	Refusal Refusal
	// Refused counts the items that were not taken; it is all or nothing.
	Refused int
	// Retry is when the sender may try again.
	Retry time.Duration
}

// Result is the outcome of Accept.
type Result struct{ Spans, Logs Outcome }

// Accept cleans spans and log lines of one request and queues them. It
// never waits for the database, and data is lost if izci is killed before it
// is written.
func (s *Service) Accept(ctx context.Context, c *ingest.Caller, spans []*Span, logs []*Log) Result {
	var res Result
	settings := c.Key.ProjectSettings.GetTraces()
	if settings.GetDisabled() {
		metrics.TraceDropped("disabled", len(spans)+len(logs))
		return res
	}
	spans, logs = s.filter(c, spans, logs, settings)
	if len(spans) == 0 && len(logs) == 0 {
		return res
	}
	org, project := c.Key.Key.OrgID, c.Key.Key.ProjectID
	limits := c.Key.OrgLimits
	res.Spans = take(ctx, s.spans, s.quota.spans, org, project, int(settings.GetSpansPerMinute()), limits.GetMonthlySpans(), len(spans))
	res.Logs = take(ctx, s.logs, s.quota.logs, org, project, int(settings.GetLogsPerMinute()), limits.GetMonthlyLogs(), len(logs))
	j := &job{org: org, project: project, receivedAt: time.Now().UTC().Truncate(time.Millisecond)}
	if res.Spans.Refusal != Taken {
		spans = nil
	}
	if res.Logs.Refusal != Taken {
		logs = nil
	}
	s.build(j, c, spans, logs, settings)
	if !s.submit(j) {
		over := func(o *Outcome, n int) {
			if n > 0 {
				*o = Outcome{Refusal: Overloaded, Refused: n, Retry: 10 * time.Second}
			}
		}
		over(&res.Spans, len(spans))
		over(&res.Logs, len(logs))
	}
	count := func(kind string, o Outcome, n int) {
		switch o.Refusal {
		case Taken:
			metrics.TraceAccepted(kind, n)
		case Overloaded:
			metrics.TraceDropped("overloaded", o.Refused)
		default:
			metrics.TraceDropped("limited", o.Refused)
		}
	}
	count("span", res.Spans, len(spans))
	count("log", res.Logs, len(logs))
	s.countDrops(org, res.Spans.Refused, res.Logs.Refused)
	return res
}

func take(ctx context.Context, lim *ingest.RateLimiter, quota *ingest.QuotaTracker, org, project uuid.UUID, perMinute int, monthly uint64, n int) Outcome {
	if n == 0 {
		return Outcome{}
	}
	if ok, d := lim.Take(project, perMinute, n); !ok {
		return Outcome{Refusal: RateLimited, Refused: n, Retry: max(d, time.Second)}
	}
	if !quota.Allow(ctx, org, monthly, n) {
		return Outcome{Refusal: QuotaExhausted, Refused: n, Retry: ingest.QuotaRetry()}
	}
	return Outcome{}
}

// filter removes what the project does not want: ignored environments,
// releases and hosts, and log lines below its level.
func (s *Service) filter(c *ingest.Caller, spans []*Span, logs []*Log, settings *apiv1.TraceSettings) ([]*Span, []*Log) {
	filters := ingest.FiltersOf(c.Key.ProjectSettings)
	verdict := map[*Resource]bool{}
	drop := func(r *Resource) bool {
		v, ok := verdict[r]
		if !ok {
			v = filters.Match(&ingestv1.Event{Environment: r.Environment, Release: r.Release}, c.TransportAddr(), "") != ingest.FilterNone
			verdict[r] = v
		}
		return v
	}
	before := len(spans) + len(logs)
	spans = slices.DeleteFunc(spans, func(x *Span) bool { return x.TraceID.IsZero() || x.ID.IsZero() || drop(x.Resource) })
	lowest := MinSeverity(settings)
	logs = slices.DeleteFunc(logs, func(l *Log) bool {
		sev := l.Severity
		if sev == 0 {
			sev = SeverityInfo
		}
		return settings.GetDiscardLogs() || sev < lowest || l.Body == "" || drop(l.Resource)
	})
	metrics.TraceDropped("filtered", before-len(spans)-len(logs))
	return spans, logs
}

// MinSeverity is the lowest severity of the log lines a project stores.
func MinSeverity(settings *apiv1.TraceSettings) int {
	switch settings.GetMinLogLevel() {
	case ingestv1.Level_LEVEL_DEBUG:
		return SeverityTrace
	case ingestv1.Level_LEVEL_INFO:
		return SeverityInfo
	case ingestv1.Level_LEVEL_ERROR:
		return SeverityError
	case ingestv1.Level_LEVEL_FATAL:
		return SeverityFatal
	}
	return SeverityWarning
}

// SlowThreshold is from which duration on a request of the project is slow.
func SlowThreshold(settings *apiv1.TraceSettings) time.Duration {
	if ms := settings.GetSlowThresholdMs(); ms > 0 {
		return time.Duration(ms) * time.Millisecond
	}
	return defaultSlow
}

// build turns cleaned spans and log lines into rows.
func (s *Service) build(j *job, c *ingest.Caller, spans []*Span, logs []*Log, settings *apiv1.TraceSettings) {
	privacy := c.Key.ProjectSettings.GetPrivacy()
	clean := cleaner{scrub: ingest.NewScrubber(privacy.GetScrubFields(), privacy.GetSafeFields())}
	resources := map[*Resource]*Resource{}
	resource := func(r *Resource) *Resource {
		out, ok := resources[r]
		if !ok {
			out = clean.resource(r)
			resources[r] = out
		}
		return out
	}
	slow := SlowThreshold(settings)

	type pieceKey struct {
		resource *Resource
		trace    ID
	}
	groups := map[pieceKey][]*Span{}
	var order []pieceKey
	for _, sp := range spans {
		sp.Resource = resource(sp.Resource)
		clean.span(sp)
		j.spans++
		k := pieceKey{sp.Resource, sp.TraceID}
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], sp)
		if sp.Segment {
			s.addRequest(j, sp, slow)
		}
	}
	for _, k := range order {
		for part := range slices.Chunk(groups[k], pieceSpans) {
			body, err := json.Marshal(newPiece(k.resource, part))
			if err != nil {
				s.log.Warn("encode trace", slog.Any("err", err))
				continue
			}
			j.pieces = append(j.pieces, pieceRow{trace: k.trace, customer: k.resource.Customer, spans: len(part), body: string(body)})
			j.bytes += len(body) + queuedOverhead
		}
	}
	for _, l := range logs {
		l.Resource = resource(l.Resource)
		clean.log(l)
		if l.Body == "" {
			continue
		}
		attrs := []byte("{}")
		if len(l.Attributes) > 0 {
			var err error
			if attrs, err = json.Marshal(l.Attributes); err != nil {
				attrs = []byte("{}")
			}
		}
		if l.Time.IsZero() || l.Time.After(j.receivedAt.Add(time.Hour)) || l.Time.Before(j.receivedAt.AddDate(0, 0, -30)) {
			l.Time = j.receivedAt
		}
		j.logs = append(j.logs, logRow{Log: l, attributes: string(attrs)})
		j.bytes += len(l.Body) + len(attrs) + queuedOverhead
	}
}

func (s *Service) addRequest(j *job, sp *Span, slow time.Duration) {
	k := segmentKey{j.project, sp.TraceID, sp.ID}
	if _, again := s.seen.Get(k); again {
		return
	}
	s.seen.Add(k, struct{}{})
	r := requestRow{span: sp, start: sp.Start, endpoint: endpointKey{project: j.project, op: sp.Op, name: clip(sp.Name, maxEndpointName)}}
	if r.start.After(j.receivedAt.Add(time.Hour)) || r.start.Before(j.receivedAt.AddDate(0, 0, -30)) {
		r.start = j.receivedAt.Add(-sp.Duration)
	}
	j.requests = append(j.requests, r)
	j.bytes += queuedOverhead
	reason := int16(0)
	switch {
	case sp.Failed:
		reason = store.TraceKeptFailed
	case sp.Duration >= slow:
		reason = store.TraceKeptSlow
	case Sampled(sp.TraceID, s.opt.SamplePercent):
		reason = store.TraceKeptSample
	}
	if reason != 0 {
		if ok, _ := s.keeps.Take(j.project, maxKeptPerMinute, 1); ok {
			j.marks = append(j.marks, markRow{sp.TraceID, reason})
		}
	}
}

// Sampled decides from the id alone whether a trace belongs to the kept
// sample, so that every service of a trace decides the same.
func Sampled(id ID, percent float64) bool {
	h := fnv.New32a()
	h.Write(id[:])
	return float64(h.Sum32()%100_000) < percent*1000
}

// QueueBytes is the size of the data waiting to be written.
func (s *Service) QueueBytes() int64 { return s.queued.Load() }

func (s *Service) submit(j *job) bool {
	if j.empty() {
		return true
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return false
	}
	if s.queued.Add(int64(j.bytes)) > s.opt.QueueBytes {
		s.queued.Add(-int64(j.bytes))
		return false
	}
	select {
	case s.queue <- j:
		return true
	default:
		s.queued.Add(-int64(j.bytes))
		return false
	}
}

func (s *Service) countDrops(org uuid.UUID, spans, logs int) {
	if spans == 0 && logs == 0 {
		return
	}
	s.dropMu.Lock()
	d := s.drops[org]
	d[0], d[1] = d[0]+int64(spans), d[1]+int64(logs)
	s.drops[org] = d
	s.dropMu.Unlock()
}

// FlushUsage writes the counts of refused spans and log lines.
func (s *Service) FlushUsage(ctx context.Context) error {
	s.dropMu.Lock()
	drops := s.drops
	s.drops = map[uuid.UUID][2]int64{}
	s.dropMu.Unlock()
	if len(drops) == 0 {
		return nil
	}
	return s.db.InSystem(ctx, func(tx pgx.Tx) error {
		for org, d := range drops {
			if err := store.AddTraceUsage(ctx, tx, store.TraceUsage{OrgID: org, Day: time.Now(), SpansDropped: d[0], LogsDropped: d[1]}); err != nil {
				return err
			}
		}
		return nil
	})
}
