// Package otlp receives traces and logs over OpenTelemetry's protocol, with
// the standard addresses (/v1/traces, /v1/logs and gRPC) and with the
// addresses Sentry SDKs build from a DSN
// (/api/{project}/integration/otlp/v1/…).
//
// Exceptions that a service without a Sentry SDK recorded on a span or a log
// line become error events, and with them issues.
package otlp

import (
	"encoding/json"
	"strings"
	"time"

	commonpb "go.opentelemetry.io/proto/slim/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/slim/otlp/logs/v1"
	resourcepb "go.opentelemetry.io/proto/slim/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/slim/otlp/trace/v1"

	"github.com/mcihad/kentos-izci/internal/trace"
)

// Bits of a span's flags: whether the sender knows, and whether the parent
// is a span of another process.
const (
	flagKnowsRemote = 0x100
	flagRemote      = 0x200
)

var platforms = map[string]string{"dotnet": "dotnet", "java": "java", "nodejs": "node", "webjs": "javascript", "python": "python", "go": "go",
	"php": "php", "ruby": "ruby", "rust": "rust", "erlang": "elixir", "cpp": "native", "swift": "cocoa"}

func convertResource(r *resourcepb.Resource) *trace.Resource {
	attrs := attributes(r.GetAttributes())
	take := func(keys ...string) string {
		out := ""
		for _, k := range keys {
			if v, ok := attrs[k]; ok {
				if out == "" {
					out = textOf(v)
				}
				delete(attrs, k)
			}
		}
		return out
	}
	out := &trace.Resource{
		Service: take("service.name"), Release: take("service.version"),
		Environment: take("deployment.environment.name", "deployment.environment"),
		ServerName:  take("host.name", "service.instance.id"),
		Platform:    platforms[take("telemetry.sdk.language")],
	}
	out.SDK = strings.Trim(take("telemetry.distro.name", "telemetry.sdk.name")+"/"+take("telemetry.distro.version", "telemetry.sdk.version"), "/")
	out.Customer, out.Tenant = takeCustomer(attrs)
	if strings.HasPrefix(out.Service, "unknown_service") {
		out.Service = ""
	}
	out.Attributes = attrs
	return out
}

// takeCustomer removes and returns the customer and tenant attributes, with
// the names events use for them as tags.
func takeCustomer(attrs map[string]any) (customer, tenant string) {
	take := func(name string) string {
		out := ""
		for _, k := range []string{"izci." + name, name, name + ".id", name + "_id"} {
			if v, ok := attrs[k]; ok {
				if out == "" {
					out = textOf(v)
				}
				delete(attrs, k)
			}
		}
		return out
	}
	return take("customer"), take("tenant")
}

// convertSpans reads the spans of a request.
func convertSpans(in []*tracepb.ResourceSpans) []*trace.Span {
	var out []*trace.Span
	for _, rs := range in {
		base := convertResource(rs.GetResource())
		type names struct{ customer, tenant string }
		byTrace := map[trace.ID]names{}
		first := len(out)
		for _, ss := range rs.GetScopeSpans() {
			for _, s := range ss.GetSpans() {
				sp := convertSpan(s)
				if sp == nil {
					continue
				}
				if c, t := takeCustomer(sp.Attributes); c != "" || t != "" {
					// The request says for whom it works; its steps may not.
					if known, ok := byTrace[sp.TraceID]; !ok || sp.Segment || known.customer == "" {
						byTrace[sp.TraceID] = names{c, t}
					}
				}
				sp.Resource = base
				out = append(out, sp)
			}
		}
		resources := map[names]*trace.Resource{}
		for _, sp := range out[first:] {
			n, ok := byTrace[sp.TraceID]
			if !ok {
				continue
			}
			if resources[n] == nil {
				resources[n] = withCustomer(base, n.customer, n.tenant)
			}
			sp.Resource = resources[n]
		}
	}
	return out
}

func withCustomer(r *trace.Resource, customer, tenant string) *trace.Resource {
	c := *r
	if customer != "" {
		c.Customer = customer
	}
	if tenant != "" {
		c.Tenant = tenant
	}
	return &c
}

func convertSpan(s *tracepb.Span) *trace.Span {
	sp := &trace.Span{Name: s.GetName(), Kind: trace.Kind(min(max(s.GetKind(), 0), 5)), StatusMessage: s.GetStatus().GetMessage(),
		Start: unixNano(s.GetStartTimeUnixNano()), Attributes: attributes(s.GetAttributes())}
	if copy(sp.TraceID[:], s.GetTraceId()) != 16 || copy(sp.ID[:], s.GetSpanId()) != 8 || sp.TraceID.IsZero() || sp.ID.IsZero() || sp.Start.IsZero() {
		return nil
	}
	copy(sp.ParentID[:], s.GetParentSpanId())
	if end := s.GetEndTimeUnixNano(); end > s.GetStartTimeUnixNano() {
		sp.Duration = time.Duration(end - s.GetStartTimeUnixNano())
	}
	switch s.GetStatus().GetCode() {
	case tracepb.Status_STATUS_CODE_OK:
		sp.Status = trace.StatusOK
	case tracepb.Status_STATUS_CODE_ERROR:
		sp.Status = trace.StatusError
	}
	for _, e := range s.GetEvents() {
		sp.Events = append(sp.Events, trace.Event{Name: e.GetName(), Time: unixNano(e.GetTimeUnixNano()), Attributes: attributes(e.GetAttributes())})
	}
	for _, l := range s.GetLinks() {
		var link trace.Link
		if copy(link.TraceID[:], l.GetTraceId()) == 16 && copy(link.SpanID[:], l.GetSpanId()) == 8 {
			sp.Links = append(sp.Links, link)
		}
	}
	sp.HTTPStatus = statusCode(sp.Attributes)
	sp.Segment = isSegment(sp, s.GetFlags())
	sp.Op = operation(sp)
	if sp.Segment {
		nameSegment(sp)
		sp.Failed = trace.IsFailure(sp.Status, "", sp.HTTPStatus)
	}
	return sp
}

// isSegment reports whether the service entered the trace with this span. A
// call to another system that nothing asked for, such as a query of a
// background loop, is not a request.
func isSegment(s *trace.Span, flags uint32) bool {
	if s.Kind == trace.KindClient || s.Kind == trace.KindProducer {
		return false
	}
	if s.ParentID.IsZero() {
		return true
	}
	if flags&flagKnowsRemote != 0 {
		return flags&flagRemote != 0
	}
	return s.Kind == trace.KindServer || s.Kind == trace.KindConsumer
}

// operation names the kind of work in the words Sentry uses, so that both
// protocols read alike.
func operation(s *trace.Span) string {
	has := func(keys ...string) bool {
		for _, k := range keys {
			if _, ok := s.Attributes[k]; ok {
				return true
			}
		}
		return false
	}
	switch s.Kind {
	case trace.KindServer:
		if has("rpc.system", "rpc.system.name") {
			return "rpc.server"
		}
		return "http.server"
	case trace.KindClient:
		switch {
		case has("db.system", "db.system.name"):
			return "db.query"
		case has("rpc.system", "rpc.system.name"):
			return "rpc.client"
		case has("http.request.method", "http.method", "url.full", "http.url"):
			return "http.client"
		case has("messaging.system"):
			return "queue.publish"
		}
		return "client"
	case trace.KindProducer:
		return "queue.publish"
	case trace.KindConsumer:
		return "queue.process"
	}
	if s.Segment {
		return "task"
	}
	return ""
}

// nameSegment prefers the route over the name an instrumentation chose,
// which may be the bare method or hold the address itself.
func nameSegment(s *trace.Span) {
	if s.Op != "http.server" {
		return
	}
	method := firstText(s.Attributes, "http.request.method", "http.method")
	if route := firstText(s.Attributes, "http.route"); route != "" {
		if !strings.HasPrefix(route, "/") {
			route = "/" + route
		}
		s.Name, s.FixedName = strings.TrimSpace(method+" "+route), true
		return
	}
	if strings.Contains(s.Name, "/") {
		return
	}
	path := firstText(s.Attributes, "url.path", "http.target")
	path, _, _ = strings.Cut(path, "?")
	if path != "" {
		s.Name = strings.TrimSpace(method + " " + path)
	}
}

// convertLogs reads the log records of a request.
func convertLogs(in []*logspb.ResourceLogs) []*trace.Log {
	var out []*trace.Log
	for _, rl := range in {
		base := convertResource(rl.GetResource())
		for _, sl := range rl.GetScopeLogs() {
			for _, r := range sl.GetLogRecords() {
				l := &trace.Log{Resource: base, Logger: sl.GetScope().GetName(), Severity: int(r.GetSeverityNumber()),
					Body: textOf(valueOf(r.GetBody())), Time: unixNano(r.GetTimeUnixNano()), Attributes: attributes(r.GetAttributes())}
				if l.Time.IsZero() {
					l.Time = unixNano(r.GetObservedTimeUnixNano())
				}
				if copy(l.TraceID[:], r.GetTraceId()) != 16 {
					l.TraceID = trace.ID{}
				}
				if copy(l.SpanID[:], r.GetSpanId()) != 8 {
					l.SpanID = trace.SpanID{}
				}
				if l.Severity == 0 {
					l.Severity = severityOf(r.GetSeverityText())
				}
				if l.Body == "" {
					l.Body = firstNonEmpty(textOf(l.Attributes["exception.message"]), r.GetEventName())
				}
				if c, t := takeCustomer(l.Attributes); c != "" || t != "" {
					l.Resource = withCustomer(base, c, t)
				}
				out = append(out, l)
			}
		}
	}
	return out
}

func severityOf(name string) int {
	switch strings.ToLower(name) {
	case "trace":
		return trace.SeverityTrace
	case "debug":
		return trace.SeverityDebug
	case "warn", "warning":
		return trace.SeverityWarning
	case "error":
		return trace.SeverityError
	case "fatal", "critical":
		return trace.SeverityFatal
	}
	return 0
}

func unixNano(n uint64) time.Time {
	if n == 0 || n > 1<<63-1 {
		return time.Time{}
	}
	return time.Unix(0, int64(n)).UTC()
}

func attributes(in []*commonpb.KeyValue) map[string]any {
	out := make(map[string]any, len(in))
	for _, kv := range in {
		if v := valueOf(kv.GetValue()); v != nil {
			out[kv.GetKey()] = v
		}
	}
	return out
}

// maxDepth bounds nested lists and maps.
const maxDepth = 8

// valueOf converts a value; maps become their JSON text and bytes are left
// out.
func valueOf(v *commonpb.AnyValue) any {
	switch x := plain(v, 0).(type) {
	case map[string]any:
		b, err := json.Marshal(x)
		if err != nil {
			return nil
		}
		return string(b)
	default:
		return x
	}
}

func plain(v *commonpb.AnyValue, depth int) any {
	if depth > maxDepth {
		return nil
	}
	switch x := v.GetValue().(type) {
	case *commonpb.AnyValue_StringValue:
		return x.StringValue
	case *commonpb.AnyValue_BoolValue:
		return x.BoolValue
	case *commonpb.AnyValue_IntValue:
		return x.IntValue
	case *commonpb.AnyValue_DoubleValue:
		return x.DoubleValue
	case *commonpb.AnyValue_ArrayValue:
		out := make([]any, 0, len(x.ArrayValue.GetValues()))
		for _, item := range x.ArrayValue.GetValues() {
			if p := plain(item, depth+1); p != nil {
				out = append(out, p)
			}
		}
		return out
	case *commonpb.AnyValue_KvlistValue:
		out := make(map[string]any, len(x.KvlistValue.GetValues()))
		for _, kv := range x.KvlistValue.GetValues() {
			if p := plain(kv.GetValue(), depth+1); p != nil {
				out[kv.GetKey()] = p
			}
		}
		return out
	}
	return nil
}

func textOf(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	}
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

func firstText(attrs map[string]any, keys ...string) string {
	for _, k := range keys {
		if s := textOf(attrs[k]); s != "" {
			return s
		}
	}
	return ""
}

func firstNonEmpty(list ...string) string {
	for _, s := range list {
		if s != "" {
			return s
		}
	}
	return ""
}

func statusCode(attrs map[string]any) int {
	for _, k := range []string{"http.response.status_code", "http.status_code"} {
		if n, ok := attrs[k].(int64); ok && n >= 100 && n < 600 {
			return int(n)
		}
	}
	return 0
}
