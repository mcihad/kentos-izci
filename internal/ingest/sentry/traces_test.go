package sentry_test

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	sentrygo "github.com/getsentry/sentry-go"
	"github.com/jackc/pgx/v5"

	apiv1 "github.com/mcihad/kentos-izci/gen/izci/api/v1"
	"github.com/mcihad/kentos-izci/internal/ingest/ingesttest"
	"github.com/mcihad/kentos-izci/internal/ingest/sentry"
	"github.com/mcihad/kentos-izci/internal/store"
	"github.com/mcihad/kentos-izci/internal/trace"
)

func envelopeURL(e *ingesttest.Env) string {
	return fmt.Sprintf("%s/api/%d/envelope/?sentry_key=%s", e.Server.URL, e.Project.PublicID, e.Key)
}

func sdkFile(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/sdk/" + name + ".envelope")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func sum(t *testing.T, e *ingesttest.Env, sql string, args ...any) int {
	t.Helper()
	var n int
	e.Scalar(t, &n, sql, args...)
	return n
}

// TestSDKTracesAreStored sends what the SDKs of .NET, Python, Node and Dart
// sent.
func TestSDKTracesAreStored(t *testing.T) {
	e := newEnv(t, 0)
	for _, name := range []string{"dotnet-07-transaction", "python-03-transaction", "node-03-span",
		"aspnet7-03-transaction", "aspnet7-04-log", "dart-04-transaction", "dart-05-log"} {
		expectOK(t, post(t, envelopeURL(e), "application/x-sentry-envelope", "", sdkFile(t, name), nil))
	}
	if err := e.Traces.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		op, name, environment, release, customer string
		failed                                   bool
	}{
		{"task", "gece-raporu", "production", "tahsilat@3.0.2", "sivas", false},
		{"task", "nightly-report", "production", "platform@4.2.0", "", false},
		// An unhandled exception: the SDK says status 200 and "internal_error".
		{"http.server", "GET /api/belge/{id:int}", "production", "portal@2.4.1", "sivas", true},
		{"ui.load", "Görev listesi", "production", "saha@3.1.0", "", true},
	} {
		n := sum(t, e, `SELECT count(*) FROM trace_requests r JOIN trace_endpoints p ON p.id = r.endpoint_id
			WHERE p.op = $1 AND p.name = $2 AND r.environment = $3 AND r.release = $4 AND r.customer_key = $5 AND r.failed = $6`,
			tc.op, tc.name, tc.environment, tc.release, tc.customer, tc.failed)
		if n != 1 {
			t.Errorf("%s: %d requests", tc.name, n)
		}
	}
	if n := sum(t, e, `SELECT count(*) FROM trace_requests`); n != 5 {
		t.Errorf("%d requests, want 5", n)
	}
	for body, trace := range map[string]string{
		"Belge 5 imzalanamadı":             "3947a4e94be44060ac2a826274e485e6",
		"Belge 5 için 6 ek yavaş yüklendi": "3947a4e94be44060ac2a826274e485e6",
		"Senkronizasyon gecikti":           "8077099d4d6b4fd6b3feadc21abb14ff",
	} {
		if n := sum(t, e, `SELECT count(*) FROM logs WHERE body = $1 AND trace_id = decode($2, 'hex')`, body, trace); n != 1 {
			t.Errorf("log %q: %d lines", body, n)
		}
	}
	// The literals of a query are not kept.
	if n := sum(t, e, `SELECT count(*) FROM trace_spans WHERE spans::text LIKE '%Ayşe%' OR spans::text LIKE '%4711%' OR spans::text LIKE '%gizli-deger%'`); n != 0 {
		t.Error("a query literal or a secret of an address was stored")
	}
	// Nothing about the person behind the request.
	if n := sum(t, e, `SELECT count(*) FROM trace_spans WHERE spans::text LIKE '%example.com%' OR spans::text LIKE '%3310%'`); n != 0 {
		t.Error("personal data was stored with a trace")
	}
}

// TestStreamedSDKTracesAreStored sends one request that went from a browser
// (@sentry/browser 11) through Node (@sentry/node 11) to Python (sentry-python
// 3). These SDKs send spans as they end, without tags, and call pages and
// requests by a general name.
func TestStreamedSDKTracesAreStored(t *testing.T) {
	e := newEnv(t, 0)
	for _, name := range []string{"browser11-01-span", "browser11-02-span", "browser11-03-log", "browser11-04-event",
		"node11-01-span", "node11-02-log", "node11-03-trace_metric", "node11-04-event",
		"python3-01-span", "python3-02-log", "python3-03-event", "node10-01-transaction", "node10-02-log"} {
		expectOK(t, post(t, envelopeURL(e), "application/x-sentry-envelope", "", sdkFile(t, name), nil))
	}
	if err := e.Traces.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	const chain = "8d8f5f69d66c4764940e6f017214a4af"
	for _, tc := range []struct {
		op, name, release, server string
		failed                    bool
	}{
		{"pageload", "/", "portal@11.29.0", "", false},
		{"navigation", "/liste/{id}", "portal@11.29.0", "", false},
		{"http.server", "GET /api/belge/:id", "api@11.29.0", "", true},
		{"http.server", "GET /borc/{id}", "hesap@3.1.0", "web-01", true},
		{"http.server", "GET /api/belge/:id", "api@10.78.2", "web-01", true},
	} {
		if n := sum(t, e, `SELECT count(*) FROM trace_requests r JOIN trace_endpoints p ON p.id = r.endpoint_id
			WHERE p.op = $1 AND p.name = $2 AND r.release = $3 AND r.server_name = $4 AND r.customer_key = 'sivas-belediyesi' AND r.failed = $5`,
			tc.op, tc.name, tc.release, tc.server, tc.failed); n != 1 {
			t.Errorf("%s of %s: %d requests", tc.name, tc.release, n)
		}
	}
	if n := sum(t, e, `SELECT count(DISTINCT spans->'r') FROM trace_spans WHERE trace_id = decode($1, 'hex')`, chain); n != 3 {
		t.Errorf("the request went through %d applications, want 3", n)
	}
	// Calls show the address, not only the host.
	if n := sum(t, e, `SELECT count(*) FROM trace_spans WHERE spans::text LIKE '%"GET http://127.0.0.1:5345/borc/7"%'`); n != 1 {
		t.Error("the call from Node to Python has no address")
	}
	for body, want := range map[string]struct{ server, logger string }{
		"Belge açılamadı 7":              {"", "auto.log.console"},
		"Belge %s için borç okunamadı 7": {"web-01", "auto.log.console"},
		"Borç 7 gecikmeli hesaplandı":    {"web-01", "hesap"},
		// Without parameters the SDK sends no template.
		"Borç bölünemedi": {"web-01", "hesap"},
	} {
		if n := sum(t, e, `SELECT count(*) FROM logs WHERE body = $1 AND trace_id = decode($2, 'hex') AND span_id IS NOT NULL
			AND server_name = $3 AND logger = $4 AND customer_key = 'sivas-belediyesi'`, body, chain, want.server, want.logger); n != 1 {
			t.Errorf("log %q: %d lines", body, n)
		}
	}
	if n := sum(t, e, `SELECT count(*) FROM events WHERE trace_id = decode($1, 'hex')`, chain); n != 3 {
		t.Errorf("%d errors belong to the request, want 3", n)
	}
	for _, secret := range []string{"gizli-", "10000000146", "Ayşe", "example.com", "3310", "mehmet"} {
		if n := sum(t, e, `SELECT count(*) FROM trace_spans WHERE spans::text LIKE '%' || $1 || '%'`, secret); n != 0 {
			t.Errorf("%q was stored with a trace", secret)
		}
		if n := sum(t, e, `SELECT count(*) FROM logs WHERE body || attributes::text LIKE '%' || $1 || '%'`, secret); n != 0 {
			t.Errorf("%q was stored with a log line", secret)
		}
	}
}

// TestSegmentContextIsShared decodes a request of which one step ended before
// the application named the customer, and one calls a database elsewhere.
func TestSegmentContextIsShared(t *testing.T) {
	attr := func(pairs ...string) string {
		list := []string{`"sentry.sdk.name":{"type":"string","value":"sentry.python"}`, `"sentry.segment.id":{"type":"string","value":"b7ad6b7169203331"}`}
		for i := 0; i < len(pairs); i += 2 {
			list = append(list, `"`+pairs[i]+`":{"type":"string","value":"`+pairs[i+1]+`"}`)
		}
		return `"attributes":{` + strings.Join(list, ",") + `}`
	}
	span := func(id, rest string) string {
		return `{"trace_id":"` + traceA + `","span_id":"` + id + `","start_timestamp":1797946375,"end_timestamp":1797946376,` + rest + `}`
	}
	spans, err := sentry.DecodeSpans([]byte(`{"version":2,"items":[`+strings.Join([]string{
		span("0000000000000001", `"name":"hazırlık","is_segment":false,`+attr("server.address", "web-01")),
		span("0000000000000002", `"name":"SELECT 1","is_segment":false,`+attr("server.address", "db-01", "sentry.op", "db")),
		span(spanA, `"name":"generic WSGI request","is_segment":true,`+attr("server.address", "web-01", "customer_id", "sivas", "tenant", "merkez",
			"sentry.op", "http.server", "sentry.segment.name.source", "route", "http.request.method", "GET", "url.full", "http://web/borc/7?a=b")),
	}, ",")+`]}`), 0)
	if err != nil || len(spans) != 3 {
		t.Fatalf("%d spans, %v", len(spans), err)
	}
	for _, s := range spans {
		if r := s.Resource; r != spans[0].Resource || r.Customer != "sivas" || r.Tenant != "merkez" || r.ServerName != "web-01" {
			t.Errorf("%s: %+v", s.Name, r)
		}
	}
	if got := spans[1].Attributes["server.address"]; got != "db-01" {
		t.Errorf("the address of the database became %v", got)
	}
	if s := spans[2]; s.Name != "GET /borc/7" || s.FixedName {
		t.Errorf("request is called %q (fixed: %v)", s.Name, s.FixedName)
	}
}

// TestGoSDKTraces lets the unmodified sentry-go SDK send a transaction, its
// spans, a log line and an error of the same request.
func TestGoSDKTraces(t *testing.T) {
	e := newEnv(t, 0)
	client, err := sentrygo.NewClient(sentrygo.ClientOptions{
		Dsn: sentry.DSN(e.Server.URL, e.Key, e.Project.PublicID), EnableTracing: true, TracesSampleRate: 1,
		Environment: "staging", Release: "kalem@2.1.0", ServerName: "web-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	hub := sentrygo.NewHub(client, sentrygo.NewScope())
	hub.Scope().SetTag("customer", "sivas")
	ctx := sentrygo.SetHubOnContext(t.Context(), hub)
	tx := sentrygo.StartTransaction(ctx, "GET /orders/:id", sentrygo.WithOpName("http.server"), sentrygo.WithTransactionSource(sentrygo.SourceRoute))
	child := tx.StartChild("db.sql.query", sentrygo.WithDescription("SELECT * FROM citizens WHERE tc = '12345678901'"))
	child.Finish()
	sentrygo.NewLogger(tx.Context()).Error().String("order", "A-7").Emit("order was not found")
	hub.Scope().SetSpan(tx)
	hub.CaptureException(errors.New("order was not found"))
	tx.Status = sentrygo.SpanStatusInternalError
	tx.Finish()
	if !hub.Flush(10 * time.Second) {
		t.Fatal("sentry-go could not flush")
	}
	if err := e.Traces.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	id := tx.TraceID[:]
	if n := sum(t, e, `SELECT count(*) FROM trace_requests r JOIN trace_endpoints p ON p.id = r.endpoint_id
		WHERE trace_id = $1 AND p.name = 'GET /orders/:id' AND failed AND environment = 'staging' AND release = 'kalem@2.1.0' AND server_name = 'web-1'
		  AND customer_key = 'sivas'`, id); n != 1 {
		t.Errorf("%d requests, want 1", n)
	}
	if n := sum(t, e, `SELECT span_count FROM trace_spans WHERE trace_id = $1 AND spans::text LIKE '%tc = ?%' AND spans::text NOT LIKE '%12345678901%'`, id); n != 2 {
		t.Errorf("%d spans, want 2", n)
	}
	if n := sum(t, e, `SELECT count(*) FROM logs WHERE trace_id = $1 AND severity = 17 AND environment = 'staging' AND attributes->>'order' = 'A-7'`, id); n != 1 {
		t.Errorf("%d log lines, want 1", n)
	}
	if n := sum(t, e, `SELECT count(*) FROM events WHERE trace_id = $1`, id); n != 1 {
		t.Errorf("%d error events, want 1", n)
	}
}

const (
	traceA = "0af7651916cd43dd8448eb211c80319c"
	spanA  = "b7ad6b7169203331"
	spanB  = "b7ad6b7169203332"
)

func TestDecodeTransaction(t *testing.T) {
	spans, err := sentry.DecodeTransaction([]byte(`{"type":"transaction","transaction":"POST /api/orders/17","transaction_info":{"source":"url"},
		"platform":"csharp","start_timestamp":"2026-10-01T10:00:00.000Z","timestamp":1790848800.25,"release":"kalem@2","environment":"Test",
		"server_name":"web-1","tags":{"izci.customer":"sivas","queue":"a"},"contexts":{"izci":{"tenant":"t1"},"response":{"status_code":503},
		"runtime":{"name":".NET","version":"10.0"},
		"trace":{"trace_id":"`+traceA+`","span_id":"`+spanA+`","op":"http.server","status":"unavailable","data":{"retry":2}}},
		"request":{"method":"POST","url":"https://kalem.example.com/api/orders/17?token=1"},"sdk":{"name":"sentry.dotnet","version":"6.4.0"},
		"spans":[{"span_id":"`+spanB+`","parent_span_id":"`+spanA+`","op":"db.query","description":"SELECT 1","status":"ok",
		"start_timestamp":1790848800.1,"timestamp":1790848800.15,"data":{"db.system":"postgresql"}},{"span_id":"bad"},"not an object"]}`), time.Second)
	if err != nil || len(spans) != 2 {
		t.Fatalf("%d spans, %v", len(spans), err)
	}
	root, query := spans[0], spans[1]
	if root.TraceID.String() != traceA || root.ID.String() != spanA || !root.Segment || root.FixedName || root.Name != "POST /api/orders/17" ||
		root.Op != "http.server" || root.Kind != trace.KindServer || root.HTTPStatus != 503 || !root.Failed || root.Status != trace.StatusError {
		t.Errorf("root: %+v", root)
	}
	if want := time.Date(2026, 10, 1, 10, 0, 1, 0, time.UTC); !root.Start.Equal(want) || root.Duration.Round(time.Millisecond) != 250*time.Millisecond {
		t.Errorf("times: %v %v, want %v with the clock of the sender corrected", root.Start, root.Duration, want)
	}
	if root.Attributes["queue"] != "a" || root.Attributes["retry"] != int64(2) || root.Attributes["http.request.method"] != "POST" {
		t.Errorf("attributes: %v", root.Attributes)
	}
	r := root.Resource
	if r.Customer != "sivas" || r.Tenant != "t1" || r.SDK != "sentry.dotnet/6.4.0" || r.Platform != "dotnet" || r.ServerName != "web-1" || r.Attributes["runtime.name"] != ".NET" {
		t.Errorf("resource: %+v", r)
	}
	if query.ParentID != root.ID || query.TraceID != root.TraceID || query.Op != "db.query" || query.Segment || query.Resource != r ||
		query.Status != trace.StatusOK || query.Duration.Round(time.Millisecond) != 50*time.Millisecond {
		t.Errorf("query: %+v", query)
	}
	for _, bad := range []string{`{}`, `[]`, `{"contexts":{"trace":{"trace_id":"` + traceA + `","span_id":"` + spanA + `"}}}`} {
		if _, err := sentry.DecodeTransaction([]byte(bad), 0); err == nil {
			t.Errorf("%s was read", bad)
		}
	}
}

func TestDecodeSpans(t *testing.T) {
	spans, err := sentry.DecodeSpans([]byte(`{"version":2,"items":[
		{"name":"GET /orders/:id","trace_id":"`+traceA+`","span_id":"`+spanA+`","is_segment":true,"start_timestamp":1790848800,"end_timestamp":1790848801.5,
		 "status":"error","links":[{"trace_id":"`+strings.Repeat("ab", 16)+`","span_id":"`+spanB+`"}],
		 "attributes":{"sentry.op":{"type":"string","value":"http.server"},"sentry.segment.name.source":{"type":"string","value":"route"},
		 "http.response.status_code":{"type":"integer","value":404},"sentry.release":{"type":"string","value":"a@1"},"customer":{"type":"string","value":"izmir"},
		 "sentry.sdk.name":{"type":"string","value":"sentry.javascript.node"},"sentry.sdk.version":{"type":"string","value":"11.0.0"},"os.name":{"type":"string","value":"Linux"}}},
		{"name":"fetch","trace_id":"`+traceA+`","span_id":"`+spanB+`","parent_span_id":"`+spanA+`","start_timestamp":1790848800,"end_timestamp":1790848801,
		 "attributes":{"sentry.op":{"type":"string","value":"http.client"},"sentry.release":{"type":"string","value":"a@1"},"customer":{"type":"string","value":"izmir"},
		 "sentry.sdk.name":{"type":"string","value":"sentry.javascript.node"},"sentry.sdk.version":{"type":"string","value":"11.0.0"}}},
		{"name":"without ids"}]}`), 0)
	if err != nil || len(spans) != 2 {
		t.Fatalf("%d spans, %v", len(spans), err)
	}
	s := spans[0]
	if !s.Segment || !s.FixedName || s.Op != "http.server" || s.HTTPStatus != 404 || s.Failed || s.Duration != 1500*time.Millisecond || len(s.Links) != 1 {
		t.Errorf("segment: %+v", s)
	}
	if s.Resource.Release != "a@1" || s.Resource.Customer != "izmir" || s.Resource.Platform != "node" || s.Resource.Attributes["os.name"] != "Linux" {
		t.Errorf("resource: %+v", s.Resource)
	}
	if spans[1].Resource != s.Resource || spans[1].Kind != trace.KindClient {
		t.Errorf("the second span: %+v", spans[1])
	}
	// The first version of the item holds one span.
	one, err := sentry.DecodeSpans([]byte(`{"trace_id":"`+traceA+`","span_id":"`+spanA+`","segment_id":"`+spanA+`","op":"ui.load","description":"/home",
		"start_timestamp":1790848800,"timestamp":1790848801,"data":{"sentry.environment":"test"}}`), 0)
	if err != nil || len(one) != 1 || one[0].Name != "/home" || !one[0].Segment || one[0].Resource.Environment != "test" || one[0].Duration != time.Second {
		t.Errorf("first version: %+v, %v", one, err)
	}
}

func TestDecodeLogs(t *testing.T) {
	logs, err := sentry.DecodeLogs([]byte(`{"items":[
		{"timestamp":1790848800.5,"trace_id":"`+traceA+`","span_id":"`+spanA+`","level":"warn","severity_number":13,"body":"Stok azaldı: 3",
		 "attributes":{"sentry.message.template":{"type":"string","value":"Stok azaldı: {Count}"},"sentry.message.parameter.Count":{"type":"integer","value":3},
		 "sentry.environment":{"type":"string","value":"production"},"server.address":{"type":"string","value":"web-1"},"logger.name":{"type":"string","value":"Kalem.Stok"},
		 "order":{"type":"string","value":"A-7"}}},
		{"timestamp":1790848800.6,"trace_id":"`+traceA+`","level":"error","body":"hata"},{"level":"info","body":""}]}`), 0)
	if err != nil || len(logs) != 2 {
		t.Fatalf("%d logs, %v", len(logs), err)
	}
	l := logs[0]
	if l.Severity != 13 || l.Body != "Stok azaldı: 3" || l.Logger != "Kalem.Stok" || l.TraceID.String() != traceA || l.SpanID.String() != spanA ||
		l.Resource.ServerName != "web-1" || l.Resource.Environment != "production" || l.Attributes["order"] != "A-7" {
		t.Errorf("log: %+v %+v", l, l.Resource)
	}
	if logs[1].Severity != trace.SeverityError {
		t.Errorf("severity from the level: %d", logs[1].Severity)
	}
}

// Limited traces answer 200 with Sentry's header, and only for traces: the
// SDK keeps sending errors, and the error of the same envelope is stored.
func TestLimitedTracesDoNotStopErrors(t *testing.T) {
	e := newEnv(t, 0)
	err := e.DB.InSystem(t.Context(), func(tx pgx.Tx) error {
		if _, err := tx.Exec(t.Context(), `UPDATE organizations SET limits = '{"monthly_spans":"1","monthly_logs":"1"}' WHERE id = $1`, e.Org.ID); err != nil {
			return err
		}
		return store.AddTraceUsage(t.Context(), tx, store.TraceUsage{OrgID: e.Org.ID, Day: time.Now(), Spans: 1, Logs: 1})
	})
	if err != nil {
		t.Fatal(err)
	}
	now := float64(time.Now().UnixMilli()) / 1000
	span := fmt.Sprintf(`{"items":[{"name":"a","trace_id":%q,"span_id":%q,"is_segment":true,"start_timestamp":%f,"end_timestamp":%f}]}`, traceA, spanA, now, now)
	log := fmt.Sprintf(`{"items":[{"timestamp":%f,"trace_id":%q,"level":"error","body":"x"}]}`, now, traceA)
	res := post(t, envelopeURL(e), "application/x-sentry-envelope", "", envelope(`{}`, [2]string{"span", span}, [2]string{"log", log},
		[2]string{"event", `{"message":"yine de saklanır","contexts":{"trace":{"trace_id":"` + traceA + `"}}}`}), nil)
	expectOK(t, res)
	limits := res.Header.Get("X-Sentry-Rate-Limits")
	if !strings.Contains(limits, ":transaction;span:organization:usage_exceeded") || !strings.Contains(limits, ":log_item;log_byte:organization:usage_exceeded") ||
		strings.Contains(limits, "error") || strings.Contains(limits, "default") || res.Header.Get("Retry-After") != "" {
		t.Errorf("X-Sentry-Rate-Limits: %q, Retry-After: %q", limits, res.Header.Get("Retry-After"))
	}
	if n := sum(t, e, `SELECT count(*) FROM events WHERE trace_id IS NOT NULL`); n != 1 {
		t.Errorf("%d events stored, want 1", n)
	}
}

// Traces a project turned off, and those izci cannot read, are not an error
// for the SDK.
func TestUnwantedTracesAreAccepted(t *testing.T) {
	e := newEnv(t, 0)
	err := e.DB.InSystem(t.Context(), func(tx pgx.Tx) error {
		_, err := store.UpdateProject(t.Context(), tx, e.Project.ID, e.Project.Name, e.Project.Platform,
			&apiv1.ProjectSettings{Traces: &apiv1.TraceSettings{Disabled: true}})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	expectOK(t, post(t, envelopeURL(e), "application/x-sentry-envelope", "", sdkFile(t, "python-03-transaction"), nil))
	res := post(t, envelopeURL(e), "application/x-sentry-envelope", "", envelope(`{}`, [2]string{"transaction", `{"spans":3}`}, [2]string{"span", `7`}, [2]string{"log", `[]`}), nil)
	expectOK(t, res)
	if err := e.Traces.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := sum(t, e, `SELECT count(*) FROM trace_spans`); n != 0 {
		t.Errorf("%d rows of a project that turned traces off", n)
	}
}
