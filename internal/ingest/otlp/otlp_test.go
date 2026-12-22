package otlp_test

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	collogs "go.opentelemetry.io/proto/slim/otlp/collector/logs/v1"
	coltrace "go.opentelemetry.io/proto/slim/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/slim/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/slim/otlp/logs/v1"
	resourcepb "go.opentelemetry.io/proto/slim/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/slim/otlp/trace/v1"
	rpcstatus "google.golang.org/genproto/googleapis/rpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"

	apiv1 "github.com/mcihad/kentos-izci/gen/izci/api/v1"
	"github.com/mcihad/kentos-izci/internal/ingest/ingesttest"
	"github.com/mcihad/kentos-izci/internal/ingest/otlp"
	"github.com/mcihad/kentos-izci/internal/store"
)

const protobuf = "application/x-protobuf"

func newEnv(t *testing.T) *ingesttest.Env {
	t.Helper()
	e := ingesttest.New(t, ingesttest.Options{})
	otlp.NewHandler(e.Service, e.Traces, slog.New(slog.DiscardHandler)).Register(e.Mux.Handle)
	return e
}

func text(k, v string) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}}}
}

func integer(k string, v int64) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: v}}}
}

var (
	traceID  = bytes.Repeat([]byte{0xab}, 16)
	serverID = bytes.Repeat([]byte{0x01}, 8)
	queryID  = bytes.Repeat([]byte{0x02}, 8)
	resource = &resourcepb.Resource{Attributes: []*commonpb.KeyValue{text("service.name", "kentos"), text("service.version", "4.2.0"),
		text("deployment.environment.name", "Test"), text("host.name", "web-1"), text("telemetry.sdk.language", "go"),
		text("telemetry.sdk.name", "opentelemetry"), text("telemetry.sdk.version", "1.48.0")}}
	exceptionAttributes = []*commonpb.KeyValue{text("exception.type", "*pgconn.PgError"), text("exception.message", "deadlock detected"),
		text("exception.stacktrace", "goroutine 1 [running]:\ngithub.com/kentos/orders.Approve(0x1)\n\t/src/orders/approve.go:42 +0x1d\n")}
)

// failedRequest is a request whose query failed; both spans recorded the
// exception.
func failedRequest() *coltrace.ExportTraceServiceRequest {
	start := uint64(time.Now().Add(-time.Second).UnixNano())
	ex := []*tracepb.Span_Event{{Name: "exception", TimeUnixNano: start + 5e6, Attributes: exceptionAttributes}}
	failed := &tracepb.Status{Code: tracepb.Status_STATUS_CODE_ERROR}
	return &coltrace.ExportTraceServiceRequest{ResourceSpans: []*tracepb.ResourceSpans{{Resource: resource, ScopeSpans: []*tracepb.ScopeSpans{{Spans: []*tracepb.Span{
		{TraceId: traceID, SpanId: queryID, ParentSpanId: serverID, Name: "UPDATE orders", Kind: tracepb.Span_SPAN_KIND_CLIENT, StartTimeUnixNano: start, EndTimeUnixNano: start + 5e6,
			Status: failed, Events: ex, Attributes: []*commonpb.KeyValue{text("db.system.name", "postgresql"), text("db.query.text", "UPDATE orders SET a = 'gizli' WHERE id = $1")}},
		{TraceId: traceID, SpanId: serverID, Name: "POST", Kind: tracepb.Span_SPAN_KIND_SERVER, StartTimeUnixNano: start, EndTimeUnixNano: start + 9e6,
			Status: failed, Events: ex, Attributes: []*commonpb.KeyValue{text("http.request.method", "POST"), text("http.route", "/api/orders/{id}/approve"),
				integer("http.response.status_code", 500), text("url.path", "/api/orders/17/approve"), text("server.address", "kentos.example.com"),
				text("url.scheme", "https"), text("customer", "sivas"), text("client.address", "203.0.113.9")}},
	}}}}}}
}

func post(t *testing.T, e *ingesttest.Env, path, contentType string, body []byte, header map[string]string) (int, http.Header, []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, e.Server.URL+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", contentType)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return res.StatusCode, res.Header, out
}

func marshal(t *testing.T, m proto.Message) []byte {
	t.Helper()
	b, err := proto.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func count(t *testing.T, e *ingesttest.Env, want int, sql string, args ...any) {
	t.Helper()
	var n int
	e.Scalar(t, &n, sql, args...)
	if n != want {
		t.Errorf("%s: %d, want %d", sql, n, want)
	}
}

func flush(t *testing.T, e *ingesttest.Env) {
	t.Helper()
	if err := e.Traces.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
}

const wantRequest = `SELECT count(*) FROM trace_requests r JOIN trace_endpoints p ON p.id = r.endpoint_id
	WHERE p.op = 'http.server' AND p.name = 'POST /api/orders/{id}/approve' AND r.failed AND r.http_status = 500 AND r.environment = 'test'
	  AND r.release = '4.2.0' AND r.server_name = 'web-1' AND r.customer_key = 'sivas'`

// TestStandardEndpoint covers a program without a Sentry SDK: its requests
// are stored and its exceptions become one issue, however often the exporter
// repeats the request.
func TestStandardEndpoint(t *testing.T) {
	e := newEnv(t)
	body := marshal(t, failedRequest())
	var zipped bytes.Buffer
	zw := gzip.NewWriter(&zipped)
	_, _ = zw.Write(body)
	_ = zw.Close()
	for i, send := range []func() (int, http.Header, []byte){
		func() (int, http.Header, []byte) {
			return post(t, e, "/v1/traces", protobuf, body, map[string]string{"X-Izci-Key": e.Key})
		},
		func() (int, http.Header, []byte) {
			return post(t, e, "/v1/traces", protobuf, zipped.Bytes(), map[string]string{"Authorization": "Bearer " + e.Key, "Content-Encoding": "gzip"})
		},
	} {
		status, header, res := send()
		if status != http.StatusOK || header.Get("Content-Type") != protobuf || len(res) != 0 {
			t.Fatalf("request %d: %d %q %q", i, status, header.Get("Content-Type"), res)
		}
	}
	flush(t, e)
	count(t, e, 1, wantRequest)
	count(t, e, 0, `SELECT count(*) FROM trace_spans WHERE spans::text LIKE '%gizli%' OR spans::text LIKE '%203.0.113.9%'`)
	count(t, e, 1, `SELECT count(*) FROM issues`)
	count(t, e, 1, `SELECT count(*) FROM events WHERE trace_id = $1 AND environment = 'test' AND customer_key = 'sivas'
		AND transaction = 'POST /api/orders/{id}/approve' AND payload->'exceptions'->0->>'type' = '*pgconn.PgError'
		AND payload->'exceptions'->0->'stacktrace'->'frames'->0->>'function' = 'Approve'
		AND payload->'request'->>'url' = 'https://kentos.example.com/api/orders/17/approve'`, traceID)
	count(t, e, 1, `SELECT count(*) FROM trace_marks WHERE reason = 1`)
}

// TestSentryEndpoint covers UseOtlp of the .NET SDK and OTLPIntegration of
// the Python SDK: the address and header they use, and that exceptions, which
// those SDKs report themselves, open no second issue.
func TestSentryEndpoint(t *testing.T) {
	e := newEnv(t)
	base := fmt.Sprintf("/api/%d/integration/otlp/v1/", e.Project.PublicID)
	body := marshal(t, failedRequest())
	for path, auth := range map[string]string{
		base + "traces":  "sentry sentry_key=" + e.Key,
		base + "traces/": "Sentry sentry_version=7, sentry_client=sentry.python/2.70.0, sentry_key=" + e.Key,
	} {
		if status, _, res := post(t, e, path, protobuf, body, map[string]string{"X-Sentry-Auth": auth}); status != http.StatusOK {
			t.Errorf("%s: %d %s", path, status, res)
		}
	}
	if status, _, _ := post(t, e, "/api/999999/integration/otlp/v1/traces", protobuf, body, map[string]string{"X-Sentry-Auth": "Sentry sentry_key=" + e.Key}); status != http.StatusUnauthorized {
		t.Errorf("the key of another project: %d", status)
	}
	flush(t, e)
	count(t, e, 1, wantRequest)
	count(t, e, 0, `SELECT count(*) FROM events`)
}

func TestJSONAndLogs(t *testing.T) {
	e := newEnv(t)
	key := map[string]string{"X-Izci-Key": e.Key}
	now := time.Now().UnixNano()
	res := `"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"site"}},{"key":"telemetry.sdk.language","value":{"stringValue":"nodejs"}}]}`
	span := fmt.Sprintf(`{"resourceSpans":[{%s,"scopeSpans":[{"spans":[{"traceId":"5B8EFFF798038103D269B633813FC60C","spanId":"eee19b7ec3c1b174",
		"name":"GET /p/7","kind":2,"startTimeUnixNano":"%d","endTimeUnixNano":"%d","unknownField":1,"attributes":[{"key":"n","value":{"intValue":"7"}}]}]}]}]}`, res, now, now+1e6)
	if status, header, body := post(t, e, "/v1/traces", "application/json; charset=utf-8", []byte(span), key); status != http.StatusOK || header.Get("Content-Type") != "application/json" || string(body) != "{}" {
		t.Errorf("json: %d %q %s", status, header.Get("Content-Type"), body)
	}
	record := func(severity int, body, extra string) string {
		return fmt.Sprintf(`{"timeUnixNano":"%d","severityNumber":%d,"body":{"stringValue":%q},"traceId":"5b8efff798038103d269b633813fc60c","spanId":"eee19b7ec3c1b174"%s}`, now, severity, body, extra)
	}
	logs := fmt.Sprintf(`{"resourceLogs":[{%s,"scopeLogs":[{"scope":{"name":"site.pay"},"logRecords":[%s,%s,%s]}]}]}`, res, record(9, "started", ""), record(13, "slow answer", ""),
		record(17, "payment failed", `,"attributes":[{"key":"exception.type","value":{"stringValue":"TypeError"}},{"key":"exception.message","value":{"stringValue":"x is undefined"}}]`))
	if status, _, body := post(t, e, "/v1/logs", "application/json", []byte(logs), key); status != http.StatusOK {
		t.Errorf("logs: %d %s", status, body)
	}
	flush(t, e)
	count(t, e, 1, `SELECT count(*) FROM trace_requests r JOIN trace_endpoints p ON p.id = r.endpoint_id WHERE encode(trace_id, 'hex') = '5b8efff798038103d269b633813fc60c' AND p.name = 'GET /p/{id}'`)
	count(t, e, 2, `SELECT count(*) FROM logs WHERE logger = 'site.pay' AND encode(trace_id, 'hex') = '5b8efff798038103d269b633813fc60c'`)
	count(t, e, 1, `SELECT count(*) FROM events WHERE payload->'message'->>'formatted' = 'payment failed' AND payload->'exceptions'->0->>'type' = 'TypeError'`)
}

func TestExceptionsCanBeIgnored(t *testing.T) {
	e := newEnv(t)
	settings(t, e, &apiv1.TraceSettings{IgnoreOtlpExceptions: true})
	if status, _, _ := post(t, e, "/v1/traces", protobuf, marshal(t, failedRequest()), map[string]string{"X-Izci-Key": e.Key}); status != http.StatusOK {
		t.Errorf("status %d", status)
	}
	flush(t, e)
	count(t, e, 1, wantRequest)
	count(t, e, 0, `SELECT count(*) FROM events`)
}

func settings(t *testing.T, e *ingesttest.Env, s *apiv1.TraceSettings) {
	t.Helper()
	err := e.DB.InSystem(t.Context(), func(tx pgx.Tx) error {
		_, err := store.UpdateProject(t.Context(), tx, e.Project.ID, e.Project.Name, e.Project.Platform, &apiv1.ProjectSettings{Traces: s})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestRefusals(t *testing.T) {
	e := newEnv(t)
	settings(t, e, &apiv1.TraceSettings{SpansPerMinute: 6})
	key := map[string]string{"X-Izci-Key": e.Key}
	body := marshal(t, failedRequest())
	statusOf := func(b []byte) *rpcstatus.Status {
		s := new(rpcstatus.Status)
		if err := proto.Unmarshal(b, s); err != nil {
			t.Errorf("the error is not a google.rpc.Status: %q", b)
		}
		return s
	}
	if status, _, res := post(t, e, "/v1/traces", protobuf, body, nil); status != http.StatusUnauthorized || statusOf(res).GetMessage() == "" {
		t.Errorf("without a key: %d %q", status, res)
	}
	if status, _, res := post(t, e, "/v1/traces", protobuf, []byte("not protobuf"), key); status != http.StatusBadRequest || statusOf(res).GetCode() != int32(connect.CodeInvalidArgument) {
		t.Errorf("unreadable: %d %q", status, res)
	}
	if status, _, _ := post(t, e, "/v1/metrics", protobuf, []byte("anything"), key); status != http.StatusOK {
		t.Errorf("metrics: %d", status)
	}
	if status, _, _ := post(t, e, "/v1/metrics", protobuf, nil, nil); status != http.StatusUnauthorized {
		t.Errorf("metrics without a key: %d", status)
	}
	var status int
	var header http.Header
	for range 12 { // two spans each; the burst is 20
		status, header, _ = post(t, e, "/v1/traces", protobuf, body, key)
	}
	if status != http.StatusTooManyRequests || header.Get("Retry-After") == "" {
		t.Errorf("above the limit: %d, Retry-After %q", status, header.Get("Retry-After"))
	}
	path := fmt.Sprintf("/api/%d/integration/otlp/v1/traces", e.Project.PublicID)
	_, header, _ = post(t, e, path, protobuf, body, map[string]string{"X-Sentry-Auth": "sentry sentry_key=" + e.Key})
	if !strings.HasSuffix(header.Get("X-Sentry-Rate-Limits"), ":transaction;span:project") {
		t.Errorf("X-Sentry-Rate-Limits: %q", header.Get("X-Sentry-Rate-Limits"))
	}
}

func TestQuotaIsPartialSuccess(t *testing.T) {
	e := newEnv(t)
	err := e.DB.InSystem(t.Context(), func(tx pgx.Tx) error {
		if _, err := tx.Exec(t.Context(), `UPDATE organizations SET limits = '{"monthly_spans":"1"}' WHERE id = $1`, e.Org.ID); err != nil {
			return err
		}
		return store.AddTraceUsage(t.Context(), tx, store.TraceUsage{OrgID: e.Org.ID, Day: time.Now(), Spans: 1})
	})
	if err != nil {
		t.Fatal(err)
	}
	status, _, body := post(t, e, "/v1/traces", protobuf, marshal(t, failedRequest()), map[string]string{"X-Izci-Key": e.Key})
	res := new(coltrace.ExportTraceServiceResponse)
	if err := proto.Unmarshal(body, res); err != nil || status != http.StatusOK || res.GetPartialSuccess().GetRejectedSpans() != 2 {
		t.Errorf("%d %v %v", status, res, err)
	}
	// The error still counts: it has a quota of its own.
	count(t, e, 1, `SELECT count(*) FROM events`)
}

func TestGRPC(t *testing.T) {
	e := newEnv(t)
	h2c := &http.Transport{Protocols: new(http.Protocols)}
	h2c.Protocols.SetUnencryptedHTTP2(true)
	client := &http.Client{Transport: h2c}
	const services = "/opentelemetry.proto.collector."
	spans := connect.NewClient[coltrace.ExportTraceServiceRequest, coltrace.ExportTraceServiceResponse](client, e.Server.URL+services+"trace.v1.TraceService/Export", connect.WithGRPC(), connect.WithSendGzip())
	req := connect.NewRequest(failedRequest())
	if _, err := spans.CallUnary(t.Context(), req); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("without a key: %v", err)
	}
	req.Header().Set("x-izci-key", e.Key)
	if _, err := spans.CallUnary(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	logs := connect.NewClient[collogs.ExportLogsServiceRequest, collogs.ExportLogsServiceResponse](client, e.Server.URL+services+"logs.v1.LogsService/Export", connect.WithGRPC())
	lines := connect.NewRequest(&collogs.ExportLogsServiceRequest{ResourceLogs: []*logspb.ResourceLogs{{Resource: resource, ScopeLogs: []*logspb.ScopeLogs{{LogRecords: []*logspb.LogRecord{
		{SeverityText: "Error", Body: text("", "grpc line").Value}}}}}}})
	lines.Header().Set("x-izci-key", e.Key)
	if _, err := logs.CallUnary(t.Context(), lines); err != nil {
		t.Fatal(err)
	}
	numbers := connect.NewClient[emptypb.Empty, emptypb.Empty](client, e.Server.URL+services+"metrics.v1.MetricsService/Export", connect.WithGRPC())
	empty := connect.NewRequest(new(emptypb.Empty))
	empty.Header().Set("x-izci-key", e.Key)
	if _, err := numbers.CallUnary(t.Context(), empty); err != nil {
		t.Error(err)
	}
	flush(t, e)
	count(t, e, 1, wantRequest)
	count(t, e, 1, `SELECT count(*) FROM logs WHERE body = 'grpc line' AND severity = 17`)
	count(t, e, 1, `SELECT count(*) FROM events`)

	settings(t, e, &apiv1.TraceSettings{})
	var cerr *connect.Error
	_, err := spans.CallUnary(t.Context(), req)
	if !errors.As(err, &cerr) || cerr.Code() != connect.CodeUnavailable || len(cerr.Details()) == 0 {
		t.Errorf("a stopped writer must ask for a retry: %v", err)
	}
}

// TestSegments checks which spans count as requests.
func TestSegments(t *testing.T) {
	e := newEnv(t)
	start := uint64(time.Now().UnixNano())
	id := func(b byte) []byte { return bytes.Repeat([]byte{b}, 8) }
	span := func(b byte, name string, kind tracepb.Span_SpanKind, parent []byte, flags uint32) *tracepb.Span {
		return &tracepb.Span{TraceId: traceID, SpanId: id(b), ParentSpanId: parent, Name: name, Kind: kind, Flags: flags, StartTimeUnixNano: start, EndTimeUnixNano: start + 1e6}
	}
	req := &coltrace.ExportTraceServiceRequest{ResourceSpans: []*tracepb.ResourceSpans{{Resource: resource, ScopeSpans: []*tracepb.ScopeSpans{{Spans: []*tracepb.Span{
		span(1, "nightly", tracepb.Span_SPAN_KIND_INTERNAL, nil, 0),
		span(2, "SELECT 1", tracepb.Span_SPAN_KIND_CLIENT, nil, 0),
		span(3, "GET /called", tracepb.Span_SPAN_KIND_SERVER, id(9), 0x300),
		span(4, "GET /inside", tracepb.Span_SPAN_KIND_SERVER, id(3), 0x100),
		span(5, "step", tracepb.Span_SPAN_KIND_INTERNAL, id(1), 0),
		span(6, "orders process", tracepb.Span_SPAN_KIND_CONSUMER, id(9), 0),
	}}}}}}
	if status, _, body := post(t, e, "/v1/traces", protobuf, marshal(t, req), map[string]string{"X-Izci-Key": e.Key}); status != http.StatusOK {
		t.Fatalf("%d %s", status, body)
	}
	flush(t, e)
	count(t, e, 3, `SELECT count(*) FROM trace_requests`)
	count(t, e, 3, `SELECT count(*) FROM trace_endpoints WHERE (op, name) IN (('task', 'nightly'), ('http.server', 'GET /called'), ('queue.process', 'orders process'))`)
}
