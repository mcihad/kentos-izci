package otlp

import (
	"strings"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/mcihad/kentos-izci/internal/trace"
	ingestv1 "github.com/mcihad/kentos-izci/sdk/go/proto/izci/ingest/v1"
)

// maxExceptions bounds the events made of one request.
const maxExceptions = 100

// eventNamespace derives event ids; it never changes.
var eventNamespace = uuid.MustParse("6f1c6a1e-2f0b-4c55-9d8e-0a3b7c9e4d21")

// exception is one an application recorded.
type exception struct {
	typ, message, stack string
	escaped             bool
	at                  time.Time
}

func exceptionOf(attrs map[string]any, at time.Time) (exception, bool) {
	e := exception{typ: textOf(attrs["exception.type"]), message: textOf(attrs["exception.message"]), stack: textOf(attrs["exception.stacktrace"]), at: at}
	switch v := attrs["exception.escaped"].(type) {
	case bool:
		e.escaped = v
	case string:
		e.escaped = strings.EqualFold(v, "true")
	}
	return e, e.typ != "" || e.message != ""
}

// errorEvents turns recorded exceptions into error events: those of spans
// that failed, and those of log records from error up. An exception that
// passes through several spans, or is recorded on a span and logged too,
// counts once: the id of its event depends on the trace, its type and its
// message only, so later copies are duplicates to the ingest service.
func errorEvents(project uuid.UUID, spans []*trace.Span, logs []*trace.Log) []*ingestv1.Event {
	segments := map[trace.ID]*trace.Span{}
	byID := map[trace.SpanID]*trace.Span{}
	for _, s := range spans {
		byID[s.ID] = s
		if s.Segment {
			segments[s.TraceID] = s
		}
	}
	index := map[string]int{}
	var out []*ingestv1.Event
	add := func(ev *ingestv1.Event) {
		if i, ok := index[ev.EventId]; ok {
			// Prefer the copy that says where it happened.
			if frames(out[i]) < frames(ev) {
				out[i] = ev
			}
			return
		}
		if len(out) < maxExceptions {
			index[ev.EventId] = len(out)
			out = append(out, ev)
		}
	}
	for _, s := range spans {
		for _, e := range s.Events {
			if e.Name != "exception" {
				continue
			}
			ex, ok := exceptionOf(e.Attributes, e.Time)
			if !ok || (s.Status != trace.StatusError && !ex.escaped) {
				continue
			}
			ev := newEvent(project, ex, s.Resource, s.TraceID, s.ID, ingestv1.Level_LEVEL_ERROR)
			describe(ev, s, segments[s.TraceID])
			add(ev)
		}
	}
	for _, l := range logs {
		if l.Severity < trace.SeverityError {
			continue
		}
		ex, ok := exceptionOf(l.Attributes, l.Time)
		if !ok {
			continue
		}
		level := ingestv1.Level_LEVEL_ERROR
		if l.Severity >= trace.SeverityFatal {
			level = ingestv1.Level_LEVEL_FATAL
		}
		ev := newEvent(project, ex, l.Resource, l.TraceID, l.SpanID, level)
		ev.Logger = l.Logger
		if l.Body != "" && l.Body != ex.message {
			ev.Message = &ingestv1.Message{Formatted: l.Body}
		}
		describe(ev, byID[l.SpanID], segments[l.TraceID])
		add(ev)
	}
	return out
}

func frames(ev *ingestv1.Event) int {
	n := 0
	for _, e := range ev.GetExceptions() {
		n += len(e.GetStacktrace().GetFrames())
	}
	return n
}

func newEvent(project uuid.UUID, ex exception, r *trace.Resource, traceID trace.ID, spanID trace.SpanID, level ingestv1.Level) *ingestv1.Event {
	seed := []string{project.String(), traceID.String(), ex.typ, ex.message}
	if traceID.IsZero() {
		seed = append(seed, ex.at.Format(time.RFC3339Nano), r.ServerName)
	}
	ev := &ingestv1.Event{
		EventId:  uuid.NewSHA1(eventNamespace, []byte(strings.Join(seed, "\x00"))).String(),
		Platform: r.Platform, Level: level, ServerName: r.ServerName, Release: r.Release, Environment: r.Environment,
		Exceptions: exceptionChain(ex, r.Platform),
		Sdk:        &ingestv1.Sdk{Name: "opentelemetry"},
	}
	if _, version, ok := strings.Cut(r.SDK, "/"); ok {
		ev.Sdk.Version = version
	}
	if !ex.at.IsZero() {
		ev.Timestamp = timestamppb.New(ex.at)
	}
	if last := ev.Exceptions[len(ev.Exceptions)-1]; ex.escaped {
		handled := false
		last.Mechanism = &ingestv1.Mechanism{Type: "opentelemetry", Handled: &handled}
	}
	if r.Service != "" {
		ev.Tags = map[string]string{"service": r.Service}
	}
	if r.Customer != "" {
		ev.Customer = &ingestv1.Customer{Id: r.Customer}
	}
	if r.Tenant != "" {
		ev.Tenant = &ingestv1.Tenant{Id: r.Tenant}
	}
	if !traceID.IsZero() {
		ev.Contexts = &ingestv1.Contexts{Trace: &ingestv1.TraceContext{TraceId: traceID.String(), SpanId: spanID.String()}}
	}
	return ev
}

// describe adds what the span and the request it belongs to know.
func describe(ev *ingestv1.Event, span, segment *trace.Span) {
	if span != nil {
		if t := ev.GetContexts().GetTrace(); t != nil {
			t.Op, t.ParentSpanId = span.Op, span.ParentID.String()
		}
	}
	if segment == nil {
		if span == nil || !span.Segment {
			return
		}
		segment = span
	}
	ev.Transaction = segment.Name
	a := segment.Attributes
	if method := firstText(a, "http.request.method", "http.method"); method != "" {
		ev.Request = &ingestv1.Request{Method: method, Route: firstText(a, "http.route"), Url: requestURL(a),
			QueryString: strings.TrimPrefix(firstText(a, "url.query"), "?")}
	}
	if id := firstText(a, "user.id", "enduser.id"); id != "" {
		ev.User = &ingestv1.User{Id: id, Email: firstText(a, "user.email"), Username: firstText(a, "user.name")}
	}
}

func requestURL(a map[string]any) string {
	if u := firstText(a, "url.full", "http.url"); u != "" {
		return u
	}
	path := firstText(a, "url.path", "http.target")
	host := firstText(a, "server.address", "http.host")
	if path == "" || host == "" {
		return path
	}
	scheme := firstNonEmpty(firstText(a, "url.scheme", "http.scheme"), "http")
	if port := firstText(a, "server.port"); port != "" && port != "80" && port != "443" && !strings.Contains(host, ":") {
		host += ":" + port
	}
	return scheme + "://" + host + path
}
