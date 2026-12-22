package trace_test

import (
	"context"
	"crypto/rand"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	apiv1 "github.com/mcihad/kentos-izci/gen/izci/api/v1"
	"github.com/mcihad/kentos-izci/internal/db"
	"github.com/mcihad/kentos-izci/internal/ingest"
	"github.com/mcihad/kentos-izci/internal/ingest/ingesttest"
	"github.com/mcihad/kentos-izci/internal/store"
	"github.com/mcihad/kentos-izci/internal/trace"
	ingestv1 "github.com/mcihad/kentos-izci/sdk/go/proto/izci/ingest/v1"
)

func newID() (id trace.ID)       { _, _ = rand.Read(id[:]); return id }
func newSpan() (id trace.SpanID) { _, _ = rand.Read(id[:]); return id }

type env struct {
	*ingesttest.Env
	svc *trace.Service
}

func newEnv(t *testing.T, opt trace.Options) *env {
	t.Helper()
	e := ingesttest.New(t, ingesttest.Options{})
	if _, err := e.DB.EnsureAllPartitions(t.Context(), time.Now().AddDate(0, 0, -3), time.Now().AddDate(0, 0, 2)); err != nil {
		t.Fatal(err)
	}
	if opt.SpansPerMinute == 0 {
		opt.SpansPerMinute, opt.LogsPerMinute = 1_000_000, 1_000_000
	}
	svc := trace.NewService(e.DB, slog.New(slog.DiscardHandler), opt)
	svc.Start()
	t.Cleanup(func() { _ = svc.Close(context.Background()) })
	return &env{e, svc}
}

// caller is an authenticated sender whose project has the settings.
func (e *env) caller(settings *apiv1.TraceSettings, limits *apiv1.OrganizationLimits) *ingest.Caller {
	return &ingest.Caller{Key: &store.ResolvedKey{Key: &store.APIKey{OrgID: e.Org.ID, ProjectID: e.Project.ID},
		ProjectSettings: &apiv1.ProjectSettings{Traces: settings}, OrgLimits: limits}}
}

// drain writes everything queued; the service takes nothing afterwards.
func (e *env) drain(t *testing.T) {
	t.Helper()
	if err := e.svc.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func (e *env) count(t *testing.T, want int, sql string, args ...any) {
	t.Helper()
	var n int
	e.Scalar(t, &n, sql, args...)
	if n != want {
		t.Errorf("%s: %d, want %d", sql, n, want)
	}
}

var kalem = &trace.Resource{Service: "kalem", Environment: "production", Release: "kalem@1.0", Platform: "csharp", Customer: "sivas"}

// request is a trace of a request with one query.
func request(name string, d time.Duration, failed bool) []*trace.Span {
	id, root, start := newID(), newSpan(), time.Now().Add(-d)
	return []*trace.Span{
		{Resource: kalem, TraceID: id, ID: root, Name: name, Op: "http.server", Kind: trace.KindServer, Start: start, Duration: d, Segment: true, Failed: failed},
		{Resource: kalem, TraceID: id, ID: newSpan(), ParentID: root, Name: "SELECT * FROM t WHERE a = 'x'", Op: "db.query", Start: start, Duration: d / 2},
	}
}

func TestAcceptStoresRequests(t *testing.T) {
	e := newEnv(t, trace.Options{})
	c := e.caller(nil, nil)
	fast := request("GET /orders/1", 20*time.Millisecond, false)
	logs := []*trace.Log{
		{Resource: kalem, TraceID: fast[0].TraceID, SpanID: fast[0].ID, Time: time.Now(), Severity: trace.SeverityInfo, Body: "not stored"},
		{Resource: kalem, TraceID: fast[0].TraceID, SpanID: fast[0].ID, Time: time.Now(), Severity: trace.SeverityWarning, Body: "stock is low"},
	}
	if res := e.svc.Accept(t.Context(), c, fast, logs); res != (trace.Result{}) {
		t.Fatalf("refused: %+v", res)
	}
	// An exporter sends the same again when it saw no answer.
	e.svc.Accept(t.Context(), c, []*trace.Span{clone(fast[0]), clone(fast[1])}, nil)
	e.svc.Accept(t.Context(), c, request("GET /orders/2", 3*time.Second, false), nil)
	failed := request("GET /orders/3", 40*time.Millisecond, true)
	e.svc.Accept(t.Context(), c, failed, nil)
	e.drain(t)

	e.count(t, 3, `SELECT count(*) FROM trace_requests`)
	e.count(t, 1, `SELECT count(*) FROM trace_endpoints WHERE op = 'http.server' AND name = 'GET /orders/{id}'`)
	e.count(t, 8, `SELECT sum(span_count) FROM trace_spans`)
	e.count(t, 0, `SELECT count(*) FROM trace_spans WHERE spans::text LIKE '%''x''%'`)
	e.count(t, 1, `SELECT count(*) FROM logs WHERE body = 'stock is low' AND trace_id = $1`, fast[0].TraceID[:])
	e.count(t, 0, `SELECT count(*) FROM logs_recent`)
	e.count(t, 1, `SELECT count(*) FROM trace_marks WHERE reason = 3`)
	e.count(t, 1, `SELECT count(*) FROM trace_marks WHERE reason = 2 AND trace_id = $1`, failed[0].TraceID[:])
	for _, customer := range []string{"", "sivas"} {
		e.count(t, 3, `SELECT sum(count) FROM trace_hourly WHERE customer_key = $1`, customer)
		e.count(t, 3, `SELECT sum(b) FROM trace_hourly, unnest(buckets) b WHERE customer_key = $1`, customer)
		e.count(t, 1, `SELECT sum(failed) FROM trace_hourly WHERE customer_key = $1`, customer)
	}
	e.count(t, 8, `SELECT spans FROM usage_daily`)
	e.count(t, 1, `SELECT logs FROM usage_daily`)
}

func clone(s *trace.Span) *trace.Span { c := *s; return &c }

func TestAcceptSettings(t *testing.T) {
	e := newEnv(t, trace.Options{})
	info := []*trace.Log{{Resource: kalem, Severity: trace.SeverityInfo, Body: "an info line"}}
	e.svc.Accept(t.Context(), e.caller(&apiv1.TraceSettings{Disabled: true}, nil), request("GET /a", time.Millisecond, false), info)
	e.svc.Accept(t.Context(), e.caller(&apiv1.TraceSettings{DiscardLogs: true}, nil), nil, []*trace.Log{{Resource: kalem, Severity: trace.SeverityError, Body: "x"}})
	e.svc.Accept(t.Context(), e.caller(&apiv1.TraceSettings{MinLogLevel: ingestv1.Level_LEVEL_INFO, SlowThresholdMs: 5}, nil), request("GET /b", 10*time.Millisecond, false), info)
	e.drain(t)
	e.count(t, 1, `SELECT count(*) FROM trace_requests`)
	e.count(t, 0, `SELECT count(*) FROM logs`)
	e.count(t, 1, `SELECT count(*) FROM logs_recent WHERE body = 'an info line' AND trace_id IS NULL`)
	e.count(t, 1, `SELECT count(*) FROM trace_marks WHERE reason = 3`)
}

func TestAcceptLimits(t *testing.T) {
	e := newEnv(t, trace.Options{})
	// Six per minute: a burst of 20, which the first request uses up.
	c := e.caller(&apiv1.TraceSettings{SpansPerMinute: 6}, nil)
	var many []*trace.Span
	for range 15 {
		many = append(many, request("GET /a", time.Millisecond, false)...)
	}
	if res := e.svc.Accept(t.Context(), c, many, nil); res.Spans.Refusal != trace.Taken {
		t.Fatalf("a request above the burst must pass once: %+v", res)
	}
	log := func() []*trace.Log { return []*trace.Log{{Resource: kalem, Severity: trace.SeverityError, Body: "x"}} }
	res := e.svc.Accept(t.Context(), c, request("GET /a", time.Millisecond, false), log())
	if res.Spans.Refusal != trace.RateLimited || res.Spans.Refused != 2 || res.Spans.Retry < time.Second || res.Logs.Refusal != trace.Taken {
		t.Errorf("limited spans must not hold up logs: %+v", res)
	}
	if err := e.svc.FlushUsage(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.count(t, 2, `SELECT spans_dropped FROM usage_daily`)

	err := e.DB.InSystem(t.Context(), func(tx pgx.Tx) error {
		return store.AddTraceUsage(t.Context(), tx, store.TraceUsage{OrgID: e.Org.ID, Day: time.Now(), Logs: 1000})
	})
	if err != nil {
		t.Fatal(err)
	}
	fresh := trace.NewService(e.DB, slog.New(slog.DiscardHandler), trace.Options{SpansPerMinute: 1000, LogsPerMinute: 1000})
	res = fresh.Accept(t.Context(), e.caller(nil, &apiv1.OrganizationLimits{MonthlyLogs: 1000}), nil, log())
	if res.Logs.Refusal != trace.QuotaExhausted || res.Logs.Retry <= 0 {
		t.Errorf("quota: %+v", res)
	}
	tiny := trace.NewService(e.DB, slog.New(slog.DiscardHandler), trace.Options{SpansPerMinute: 1000, LogsPerMinute: 1000, QueueBytes: 10})
	res = tiny.Accept(t.Context(), e.caller(nil, nil), request("GET /a", time.Millisecond, false), nil)
	if res.Spans.Refusal != trace.Overloaded || tiny.QueueBytes() != 0 {
		t.Errorf("full queue: %+v, %d bytes counted", res, tiny.QueueBytes())
	}
}

// A project that was purged between two requests must not cost the others
// of the same batch their data.
func TestBadProjectDoesNotAffectOthers(t *testing.T) {
	e := newEnv(t, trace.Options{})
	gone := e.caller(nil, nil)
	gone.Key.Key.ProjectID = uuid.New()
	e.svc.Accept(t.Context(), gone, request("GET /gone", time.Millisecond, false), nil)
	e.svc.Accept(t.Context(), e.caller(nil, nil), request("GET /here", time.Millisecond, false), nil)
	e.drain(t)
	e.count(t, 1, `SELECT count(*) FROM trace_requests`)
	e.count(t, 1, `SELECT count(*) FROM trace_endpoints WHERE name = 'GET /here'`)
}

func TestKeepCopiesMarkedTraces(t *testing.T) {
	e := newEnv(t, trace.Options{KeepDelay: time.Nanosecond})
	c := e.caller(&apiv1.TraceSettings{MinLogLevel: ingestv1.Level_LEVEL_INFO}, nil)
	failed, fine := request("GET /a", time.Millisecond, true), request("GET /a", time.Millisecond, false)
	line := func(s *trace.Span, body string) *trace.Log {
		return &trace.Log{Resource: kalem, TraceID: s.TraceID, SpanID: s.ID, Severity: trace.SeverityInfo, Body: body}
	}
	e.svc.Accept(t.Context(), c, append(failed, fine...), []*trace.Log{line(failed[0], "of the failed one"), line(fine[0], "of the fine one")})
	e.drain(t)
	if err := e.svc.Keep(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Keep(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.count(t, 1, `SELECT count(*) FROM trace_spans_kept`)
	e.count(t, 1, `SELECT count(*) FROM trace_spans_kept WHERE trace_id = $1`, failed[0].TraceID[:])
	e.count(t, 1, `SELECT count(*) FROM logs`)
	e.count(t, 1, `SELECT count(*) FROM logs WHERE body = 'of the failed one'`)
	e.count(t, 1, `SELECT copies FROM trace_marks`)

	// The second copy an hour later takes what arrived in between and
	// repeats nothing.
	err := e.DB.InSystem(t.Context(), func(tx pgx.Tx) error {
		if err := store.InsertTraceSpans(t.Context(), tx, []store.TraceSpans{{ID: uuid.Must(uuid.NewV7()), ReceivedAt: time.Now(), OrgID: e.Org.ID,
			ProjectID: e.Project.ID, TraceID: failed[0].TraceID[:], SpanCount: 1, Spans: `{}`}}); err != nil {
			return err
		}
		_, err := tx.Exec(t.Context(), `UPDATE trace_marks SET created_at = created_at - interval '2 hours'`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Keep(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.count(t, 2, `SELECT count(*) FROM trace_spans_kept`)
	e.count(t, 1, `SELECT count(*) FROM logs`)
	e.count(t, 2, `SELECT copies FROM trace_marks`)
}

func TestErrorsMarkTheirTrace(t *testing.T) {
	e := newEnv(t, trace.Options{})
	id := newID()
	c, err := e.Service.Authenticate(t.Context(), e.Key, apiv1.ApiKeyScope_API_KEY_SCOPE_INGEST, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	res, _ := e.Service.Accept(t.Context(), c, []*ingestv1.Event{{Message: &ingestv1.Message{Formatted: "x"},
		Contexts: &ingestv1.Contexts{Trace: &ingestv1.TraceContext{TraceId: id.String()}}}})
	if res[0].GetOutcome() != ingestv1.EventOutcome_EVENT_OUTCOME_ACCEPTED {
		t.Fatalf("event: %v", res)
	}
	e.count(t, 1, `SELECT count(*) FROM events WHERE trace_id = $1`, id[:])
	e.count(t, 1, `SELECT count(*) FROM trace_marks WHERE trace_id = $1 AND reason = 1`, id[:])
}

func TestTraceRetention(t *testing.T) {
	e := newEnv(t, trace.Options{})
	e.svc.Accept(t.Context(), e.caller(&apiv1.TraceSettings{MinLogLevel: ingestv1.Level_LEVEL_DEBUG}, nil), request("GET /a", time.Millisecond, true),
		[]*trace.Log{{Resource: kalem, Severity: trace.SeverityInfo, Body: "a"}, {Resource: kalem, Severity: trace.SeverityError, Body: "b"}})
	e.drain(t)
	r := db.TraceRetention{Days: 2, KeptDays: 30, RequestDays: 14, LogDays: 30}
	if _, err := e.DB.ApplyTraceRetention(t.Context(), time.Now(), r); err != nil {
		t.Fatal(err)
	}
	e.count(t, 1, `SELECT count(*) FROM trace_spans`)
	if _, err := e.DB.ApplyTraceRetention(t.Context(), time.Now().AddDate(0, 0, 5), r); err != nil {
		t.Fatal(err)
	}
	e.count(t, 0, `SELECT count(*) FROM trace_spans`)
	e.count(t, 0, `SELECT count(*) FROM logs_recent`)
	e.count(t, 1, `SELECT count(*) FROM trace_requests`)
	e.count(t, 1, `SELECT count(*) FROM logs`)
	if _, err := e.DB.ApplyTraceRetention(t.Context(), time.Now().AddDate(0, 0, 40), r); err != nil {
		t.Fatal(err)
	}
	e.count(t, 0, `SELECT count(*) FROM logs`)
	e.count(t, 0, `SELECT count(*) FROM trace_requests`)
	e.count(t, 0, `SELECT count(*) FROM trace_marks`)
}
