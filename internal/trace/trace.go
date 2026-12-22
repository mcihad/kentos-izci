// Package trace stores the steps (spans) and log lines of requests, so that
// an error can be shown together with what its request did, and so that slow
// and failing endpoints can be found.
//
// Two protocols feed it: envelopes of Sentry SDKs (internal/ingest/sentry)
// and OpenTelemetry (internal/ingest/otlp). Both are converted to the types
// of this file and handed to Service.Accept, which cleans and scrubs them,
// applies limits of their own and queues them for a background writer.
//
// Traces are the first thing izci gives up under load: they have their own
// queue, limits and quota, and nothing here ever delays or refuses an error.
//
// Every trace is kept for a short time (TRACE_DAYS), because whether a
// request failed is known only afterwards. Traces of errors, failed and slow
// requests and a sample of the others are marked and copied to a store that
// keeps them longer (keep.go).
package trace

import (
	"encoding/hex"
	"strings"
	"time"
)

// ID is a W3C trace id.
type ID [16]byte

// SpanID is a W3C span id.
type SpanID [8]byte

// IsZero reports whether the id is missing.
func (id ID) IsZero() bool { return id == ID{} }

// IsZero reports whether the id is missing.
func (id SpanID) IsZero() bool { return id == SpanID{} }

// String renders the id in lowercase hexadecimal; empty when it is missing.
func (id ID) String() string {
	if id.IsZero() {
		return ""
	}
	return hex.EncodeToString(id[:])
}

// String renders the id in lowercase hexadecimal; empty when it is missing.
func (id SpanID) String() string {
	if id.IsZero() {
		return ""
	}
	return hex.EncodeToString(id[:])
}

// ParseID reads a trace id of 32 hexadecimal characters, with or without
// the dashes of a UUID.
func ParseID(s string) (ID, bool) {
	var id ID
	if len(s) == 36 && s[8] == '-' && s[13] == '-' && s[18] == '-' && s[23] == '-' {
		s = s[:8] + s[9:13] + s[14:18] + s[19:23] + s[24:]
	}
	if len(s) != 32 {
		return ID{}, false
	}
	if _, err := hex.Decode(id[:], []byte(s)); err != nil {
		return ID{}, false
	}
	return id, !id.IsZero()
}

// ParseSpanID reads a span id of 16 hexadecimal characters.
func ParseSpanID(s string) (SpanID, bool) {
	var id SpanID
	if len(s) != 16 {
		return SpanID{}, false
	}
	if _, err := hex.Decode(id[:], []byte(s)); err != nil {
		return SpanID{}, false
	}
	return id, !id.IsZero()
}

// Kind is the role of a span, with OpenTelemetry's numbers.
type Kind int8

// Span kinds.
const (
	KindUnspecified Kind = 0
	KindInternal    Kind = 1
	KindServer      Kind = 2
	KindClient      Kind = 3
	KindProducer    Kind = 4
	KindConsumer    Kind = 5
)

// Status is the outcome of a span, with OpenTelemetry's numbers.
type Status int8

// Span outcomes.
const (
	StatusUnset Status = 0
	StatusOK    Status = 1
	StatusError Status = 2
)

// Resource describes the program that recorded spans or log lines.
type Resource struct {
	// Service is the name the program calls itself, e.g. "kentos".
	Service     string
	Environment string
	Release     string
	ServerName  string
	// SDK is "name/version" of the library that recorded the data.
	SDK string
	// Platform is izci's platform name, e.g. "csharp" or "go".
	Platform string
	Customer string
	Tenant   string
	// Attributes describe the program further.
	Attributes map[string]any
}

// Span is one timed step of a trace. Attribute values are string, bool,
// int64, float64 or lists of them.
type Span struct {
	Resource *Resource
	TraceID  ID
	ID       SpanID
	ParentID SpanID
	// Name is a short description, e.g. "GET /api/orders/{id}" or a query.
	Name string
	// Op is the kind of work, e.g. "http.server" or "db.query".
	Op            string
	Kind          Kind
	Status        Status
	StatusMessage string
	Start         time.Time
	Duration      time.Duration
	Attributes    map[string]any
	Events        []Event
	Links         []Link
	// Segment marks the span with which a service entered the trace: the
	// request it answered, the job it ran or the page it loaded.
	Segment bool
	// Failed marks a segment that ended with a fault of the service, unlike
	// a request it refused.
	Failed bool
	// HTTPStatus is the answered status code of a segment, 0 when unknown.
	HTTPStatus int
	// FixedName is set when Name is known to hold no identifiers, such as a
	// route pattern; other segment names have theirs replaced.
	FixedName bool
}

// NameByPath names a request or page after its path when the SDK chose a name
// that says nothing about it, such as the bare method. Identifiers in the
// path are replaced later.
func (s *Span) NameByPath(method, path string) {
	path, _, _ = strings.Cut(path, "?")
	if strings.Contains(s.Name, "/") || !strings.HasPrefix(path, "/") {
		return
	}
	s.Name, s.FixedName = strings.TrimSpace(method+" "+path), false
}

// Event is something that happened during a span.
type Event struct {
	Name       string
	Time       time.Time
	Attributes map[string]any
}

// Link points to a span of another trace.
type Link struct {
	TraceID ID
	SpanID  SpanID
}

// Severity numbers of OpenTelemetry at which its levels begin.
const (
	SeverityTrace   = 1
	SeverityDebug   = 5
	SeverityInfo    = 9
	SeverityWarning = 13
	SeverityError   = 17
	SeverityFatal   = 21
	maxSeverity     = 24
)

// Log is one log line.
type Log struct {
	Resource   *Resource
	TraceID    ID
	SpanID     SpanID
	Time       time.Time
	Severity   int
	Logger     string
	Body       string
	Attributes map[string]any
}

// refusals are the statuses of requests a service answered correctly by
// refusing them, in the words of gRPC and Sentry.
var refusals = map[string]bool{"not_found": true, "invalid_argument": true, "unauthenticated": true, "permission_denied": true,
	"already_exists": true, "failed_precondition": true, "resource_exhausted": true, "out_of_range": true, "cancelled": true, "canceled": true, "aborted": true}

// IsFailure reports whether a request ended with a fault of the service. An
// HTTP error status decides; otherwise the span's status does, unless message
// names a refusal such as "not_found". A successful HTTP status is no proof:
// ASP.NET Core answers 500 only after the Sentry SDK has finished the
// transaction of an unhandled exception, which then says 200.
func IsFailure(status Status, message string, httpStatus int) bool {
	if httpStatus >= 400 {
		return httpStatus >= 500
	}
	return status == StatusError && !refusals[message]
}
