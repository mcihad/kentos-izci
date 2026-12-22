package uptime_test

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mcihad/kentos-izci/internal/db"
	"github.com/mcihad/kentos-izci/internal/ingest"
	"github.com/mcihad/kentos-izci/internal/store"
	"github.com/mcihad/kentos-izci/internal/testutil"
	"github.com/mcihad/kentos-izci/internal/uptime"
)

type env struct {
	db      *db.DB
	org     uuid.UUID
	project uuid.UUID
	channel uuid.UUID
	emitter *ingest.IncidentEmitter
	svc     *uptime.Service
	now     time.Time
	// site is the address under test, code what it answers.
	site *httptest.Server
	code atomic.Int64
	hits atomic.Int64
}

func setup(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	e := &env{db: testutil.NewDB(t), now: time.Now().Truncate(time.Second)}
	e.code.Store(200)
	e.site = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		e.hits.Add(1)
		w.WriteHeader(int(e.code.Load()))
	}))
	t.Cleanup(e.site.Close)
	pipeline := ingest.NewPipeline(e.db, log, ingest.PipelineConfig{Shards: 1, QueueSize: 100, BatchSize: 50}, ingest.Hooks{})
	pipeline.Start()
	t.Cleanup(func() { _ = pipeline.Close(context.Background()) })
	e.emitter = ingest.NewIncidentEmitter(e.db, pipeline, 30*24*time.Hour)
	e.svc = e.service(nil)
	e.system(t, func(tx pgx.Tx) error {
		org, err := store.CreateOrganization(ctx, tx, "kentos", "KentOS")
		if err != nil {
			return err
		}
		p, err := store.CreateProject(ctx, tx, org.ID, "portal", "Portal", "go")
		if err != nil {
			return err
		}
		ch, _, err := store.UpsertTelegramChannel(ctx, tx, org.ID, nil, nil, "genel", store.TelegramTarget{ChatID: -1})
		if err != nil {
			return err
		}
		e.org, e.project, e.channel = org.ID, p.ID, ch.ID
		return nil
	})
	return e
}

func (e *env) service(reference *uptime.Reference) *uptime.Service {
	s := uptime.NewService(e.db, slog.New(slog.DiscardHandler), e.emitter, uptime.NewProber(loopback), reference)
	s.Now = func() time.Time { return e.now }
	return s
}

func (e *env) system(t *testing.T, fn func(pgx.Tx) error) {
	t.Helper()
	if err := e.db.InSystem(context.Background(), fn); err != nil {
		t.Fatal(err)
	}
}

func (e *env) add(t *testing.T, change func(*store.UptimeCheck)) uuid.UUID {
	t.Helper()
	c := &store.UptimeCheck{OrgID: e.org, ProjectID: e.project, Name: "Vatandaş portalı", URL: e.site.URL + "/durum?anahtar=gizli", Method: "GET",
		ExpectedStatus: "200-299", Environment: "production", IntervalSeconds: 60, TimeoutSeconds: 5, FailureThreshold: 3, NextCheckAt: e.now}
	if change != nil {
		change(c)
	}
	e.system(t, func(tx pgx.Tx) error { return store.InsertUptimeCheck(context.Background(), tx, c) })
	return c.ID
}

func (e *env) get(t *testing.T, id uuid.UUID) *store.UptimeCheck {
	t.Helper()
	var c *store.UptimeCheck
	e.system(t, func(tx pgx.Tx) error {
		var err error
		c, err = store.GetUptimeCheck(context.Background(), tx, e.org, id)
		return err
	})
	return c
}

// run moves the clock to the next request of a check and makes it, n times.
func (e *env) run(t *testing.T, id uuid.UUID, n int) *store.UptimeCheck {
	t.Helper()
	for range n {
		if next := e.get(t, id).NextCheckAt; next.After(e.now) {
			e.now = next
		}
		if done, err := e.svc.RunDue(context.Background()); err != nil || done != 1 {
			t.Fatalf("requests made: %d, %v", done, err)
		}
	}
	return e.get(t, id)
}

func (e *env) outages(t *testing.T) []store.UptimeOutage {
	t.Helper()
	var out []store.UptimeOutage
	e.system(t, func(tx pgx.Tx) error {
		var err error
		out, err = store.ListUptimeOutages(context.Background(), tx, store.UptimeOutageFilter{OrgID: e.org, Limit: 100})
		return err
	})
	return out
}

func scalar[T any](t *testing.T, e *env, sql string, args ...any) T {
	t.Helper()
	var v T
	e.system(t, func(tx pgx.Tx) error { return tx.QueryRow(context.Background(), sql, args...).Scan(&v) })
	return v
}

// told queues the notice an alert rule would send about an issue.
func (e *env) told(t *testing.T, issue uuid.UUID) {
	t.Helper()
	e.system(t, func(tx pgx.Tx) error {
		_, err := tx.Exec(context.Background(), `INSERT INTO notification_outbox (org_id, channel_id, issue_id, kind, payload, sent_at)
			VALUES ($1, $2, $3, $4, '{}', now())`, e.org, e.channel, issue, store.NotifyNewIssue)
		return err
	})
}

func (e *env) recoveries(t *testing.T) int {
	return scalar[int](t, e, `SELECT count(*) FROM notification_outbox WHERE kind = $1`, store.NotifyRecovered)
}

func TestOutage(t *testing.T) {
	e := setup(t)
	id := e.add(t, nil)
	c := e.run(t, id, 2)
	if c.Status != store.UptimeUp || c.LastStatusCode != 200 || c.LastLatencyMS == nil || len(e.outages(t)) != 0 {
		t.Fatalf("up: %+v", c)
	}
	if wait := c.NextCheckAt.Sub(e.now); wait > time.Minute || wait < 57*time.Second {
		t.Fatalf("next request in %s", wait)
	}

	// Two failures are confirmed quickly but are not an outage yet.
	e.code.Store(503)
	c = e.run(t, id, 2)
	began := *c.FailingSince
	if c.Status != store.UptimeUp || c.Failures != 2 || c.NextCheckAt.Sub(e.now) != 20*time.Second || len(e.outages(t)) != 0 {
		t.Fatalf("failing: %+v", c)
	}
	// The third is; it began with the first.
	c = e.run(t, id, 1)
	out := e.outages(t)
	if c.Status != store.UptimeDown || len(out) != 1 || !out[0].StartedAt.Equal(began) || out[0].EndedAt != nil ||
		out[0].Reason != uptime.ReasonStatus || out[0].StatusCode != 503 || out[0].IssueID == nil || !c.StatusSince.Equal(began) {
		t.Fatalf("down: %+v %+v", c, out)
	}
	issue := *out[0].IssueID
	title := scalar[string](t, e, `SELECT title FROM issues WHERE id = $1`, issue)
	secrets := scalar[int](t, e, `SELECT count(*) FROM events e WHERE e::text LIKE '%gizli%'`)
	if title != "Siteye erişilemiyor: Vatandaş portalı" || secrets != 0 {
		t.Fatalf("issue %q, events with the query of the address: %d", title, secrets)
	}
	e.told(t, issue)

	// While it lasts the issue gets one event an hour.
	events := func() int64 { return scalar[int64](t, e, `SELECT times_seen FROM issues WHERE id = $1`, issue) }
	e.run(t, id, 30)
	if n := events(); n != 1 {
		t.Fatalf("events in the first half hour: %d", n)
	}
	e.run(t, id, 35)
	if n := events(); n != 2 {
		t.Fatalf("events after an hour: %d", n)
	}

	// The first good answer ends it, resolves the issue and tells who knew.
	e.code.Store(200)
	c = e.run(t, id, 1)
	out = e.outages(t)
	if c.Status != store.UptimeUp || c.Failures != 0 || out[0].EndedAt == nil || !out[0].EndedAt.Equal(e.now) || e.recoveries(t) != 1 {
		t.Fatalf("recovered: %+v %+v, %d notices", c, out, e.recoveries(t))
	}
	if status := scalar[int16](t, e, `SELECT status FROM issues WHERE id = $1`, issue); status != int16(store.IssueResolved) {
		t.Fatalf("issue status %d", status)
	}
	lasted := int(out[0].EndedAt.Sub(began).Seconds())
	if down := scalar[int](t, e, `SELECT sum(down_seconds)::int FROM uptime_hourly`); down != lasted {
		t.Fatalf("down for %d s, counted %d s", lasted, down)
	}
	measured := scalar[int](t, e, `SELECT sum(measured_seconds)::int FROM uptime_hourly`)
	if measured <= lasted || measured > lasted+200 {
		t.Fatalf("measured %d s around an outage of %d s", measured, lasted)
	}

	// Hours without izci say nothing about the address.
	e.now = e.now.Add(10 * time.Hour)
	e.run(t, id, 1)
	if more := scalar[int](t, e, `SELECT sum(measured_seconds)::int FROM uptime_hourly`); more > measured+120 {
		t.Fatalf("a gap counts as %d s", more-measured)
	}
}

func TestFlappingAddress(t *testing.T) {
	e := setup(t)
	id := e.add(t, func(c *store.UptimeCheck) { c.FailureThreshold = 1 })
	e.run(t, id, 1)
	fail := func() {
		t.Helper()
		e.code.Store(500)
		if c := e.run(t, id, 1); c.Status != store.UptimeDown {
			t.Fatalf("down: %+v", c)
		}
		e.code.Store(200)
	}
	for range 2 {
		fail()
		if c := e.run(t, id, 1); c.Status != store.UptimeUp {
			t.Fatalf("up again: %+v", c)
		}
	}
	// The third outage within the hour has to stay away for five minutes.
	fail()
	c := e.run(t, id, 3)
	if c.Status != store.UptimeDown || c.RecoveringSince == nil {
		t.Fatalf("still observed: %+v", c)
	}
	e.code.Store(500)
	if c = e.run(t, id, 1); c.RecoveringSince != nil || len(e.outages(t)) != 3 {
		t.Fatalf("the same outage goes on: %+v", c)
	}
	e.code.Store(200)
	e.run(t, id, 1)
	since := e.now
	c = e.run(t, id, 5)
	if out := e.outages(t); c.Status != store.UptimeUp || !out[0].EndedAt.Equal(since) {
		t.Fatalf("over since the first good answer: %+v %+v", c, out[0])
	}
	var total int
	for _, o := range e.outages(t) {
		total += int(o.EndedAt.Sub(o.StartedAt).Seconds())
	}
	if down := scalar[int](t, e, `SELECT sum(down_seconds)::int FROM uptime_hourly`); down != total {
		t.Fatalf("down for %d s, counted %d s", total, down)
	}
}

func TestMaintenanceAndPause(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	id := e.add(t, func(c *store.UptimeCheck) { c.FailureThreshold = 1 })
	e.run(t, id, 2)
	mute := func(until *time.Time) {
		e.system(t, func(tx pgx.Tx) error {
			c, err := store.LockUptimeCheck(ctx, tx, e.org, id)
			if err != nil {
				return err
			}
			c.MutedUntil = until
			return store.UpdateUptimeCheck(ctx, tx, c)
		})
	}
	until := e.now.Add(10 * time.Minute)
	mute(&until)
	e.code.Store(503)
	c := e.run(t, id, 5)
	if c.Status != store.UptimeUp || c.LastOutcome != uptime.OutcomeMaintenance || len(e.outages(t)) != 0 {
		t.Fatalf("failures during maintenance: %+v", c)
	}
	if failed := scalar[int](t, e, `SELECT sum(failed)::int FROM uptime_hourly`); failed != 0 {
		t.Fatalf("%d failures count", failed)
	}
	// Afterwards they count again.
	e.now = until
	if c = e.run(t, id, 1); c.Status != store.UptimeDown {
		t.Fatalf("after maintenance: %+v", c)
	}
	issue := *e.outages(t)[0].IssueID
	e.told(t, issue)

	// Pausing ends the outage quietly.
	e.system(t, func(tx pgx.Tx) error {
		c, err := store.LockUptimeCheck(ctx, tx, e.org, id)
		if err != nil {
			return err
		}
		if err := uptime.Reset(ctx, tx, c, e.now, "uptime_paused"); err != nil {
			return err
		}
		c.Paused = true
		return store.UpdateUptimeCheck(ctx, tx, c)
	})
	if out := e.outages(t); out[0].EndedAt == nil || e.recoveries(t) != 0 ||
		scalar[int16](t, e, `SELECT status FROM issues WHERE id = $1`, issue) != int16(store.IssueResolved) {
		t.Fatalf("paused: %+v", out)
	}
	e.now = e.now.Add(time.Hour)
	if n, err := e.svc.RunDue(ctx); n != 0 || err != nil {
		t.Fatalf("a paused check made %d requests, %v", n, err)
	}
}

// TestOwnConnection covers failures while izci itself is offline: they are
// not outages.
func TestOwnConnection(t *testing.T) {
	e := setup(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	reference := uptime.NewReference([]string{ln.Addr().String()}, slog.New(slog.DiscardHandler))
	reference.Fresh()
	e.svc = e.service(reference)
	id := e.add(t, func(c *store.UptimeCheck) { c.URL, c.FailureThreshold = "http://yok.invalid/", 2 })
	if c := e.run(t, id, 1); c.Failures != 1 || c.LastOutcome != uptime.OutcomeDown {
		t.Fatalf("izci is online, the address fails: %+v", c)
	}
	_ = ln.Close()
	c := e.run(t, id, 5)
	if c.Status == store.UptimeDown || c.Failures != 1 || c.LastOutcome != uptime.OutcomeUnknown || len(e.outages(t)) != 0 {
		t.Fatalf("izci is offline: %+v", c)
	}
}

func TestInstancesShareTheWork(t *testing.T) {
	e := setup(t)
	for range 40 {
		e.add(t, nil)
	}
	var wg sync.WaitGroup
	var total atomic.Int64
	for range 4 {
		svc := e.service(nil)
		wg.Go(func() {
			n, err := svc.RunDue(context.Background())
			if err != nil {
				t.Error(err)
			}
			total.Add(int64(n))
		})
	}
	wg.Wait()
	if total.Load() != 40 || e.hits.Load() != 40 {
		t.Fatalf("%d checks were claimed and %d requests made for 40 checks", total.Load(), e.hits.Load())
	}
}

// TestChangedMeanwhile covers a check that is edited while its request is
// under way.
func TestChangedMeanwhile(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	id := e.add(t, func(c *store.UptimeCheck) { c.FailureThreshold = 1 })
	e.code.Store(500)
	e.site.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		e.system(t, func(tx pgx.Tx) error {
			c, err := store.LockUptimeCheck(ctx, tx, e.org, id)
			if err != nil {
				return err
			}
			c.ExpectedStatus = "500"
			return store.UpdateUptimeCheck(ctx, tx, c)
		})
		w.WriteHeader(http.StatusInternalServerError)
	})
	if c := e.run(t, id, 1); c.LastCheckedAt != nil || c.Status != store.UptimePending || len(e.outages(t)) != 0 {
		t.Fatalf("the result belongs to the old settings: %+v", c)
	}
}

// TestCertificateWarning feeds results in: real certificates would have to
// age.
func TestCertificateWarning(t *testing.T) {
	e := setup(t)
	id := e.add(t, nil)
	day := 24 * time.Hour
	from := e.now.Add(-80 * day)
	record := func(until time.Time) *store.UptimeCheck {
		t.Helper()
		e.now = e.now.Add(time.Minute)
		if err := e.svc.Record(context.Background(), e.get(t, id), uptime.Result{OK: true, StatusCode: 200, Latency: 40 * time.Millisecond,
			Certificate: &uptime.Certificate{From: from, Until: until}}, e.now); err != nil {
			t.Fatal(err)
		}
		return e.get(t, id)
	}
	if c := record(e.now.Add(20 * day)); c.CertificateIssueID != nil || c.CertificateExpiresAt == nil {
		t.Fatalf("20 days left: %+v", c)
	}
	until := e.now.Add(13 * day)
	c := record(until)
	if c.CertificateIssueID == nil || c.Status != store.UptimeUp {
		t.Fatalf("13 days left: %+v", c)
	}
	issue := *c.CertificateIssueID
	if title := scalar[string](t, e, `SELECT title FROM issues WHERE id = $1`, issue); title != "Sertifikanın süresi doluyor: Vatandaş portalı" {
		t.Fatalf("issue %q", title)
	}
	e.told(t, issue)
	record(until)
	if n := scalar[int64](t, e, `SELECT times_seen FROM issues WHERE id = $1`, issue); n != 1 {
		t.Fatalf("reminded %d times on one day", n)
	}
	e.now = e.now.Add(day)
	record(until)
	if n := scalar[int64](t, e, `SELECT times_seen FROM issues WHERE id = $1`, issue); n != 2 {
		t.Fatalf("%d events after a day", n)
	}
	// Renewed.
	from = e.now
	if c = record(e.now.Add(90 * day)); c.CertificateIssueID != nil || e.recoveries(t) != 1 ||
		scalar[int16](t, e, `SELECT status FROM issues WHERE id = $1`, issue) != int16(store.IssueResolved) {
		t.Fatalf("renewed: %+v, %d notices", c, e.recoveries(t))
	}
	// Certificates that live for days are not reported all their life.
	if c = record(e.now.Add(6 * day)); c.CertificateIssueID != nil {
		t.Fatalf("a six-day certificate: %+v", c)
	}
}
