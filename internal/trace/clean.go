package trace

import (
	"math"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mcihad/kentos-izci/internal/ingest"
)

// Limits of stored spans and log lines; what goes beyond them is cut.
const (
	maxNameLen       = 300
	maxEndpointName  = 200
	maxOpLen         = 64
	maxMessageLen    = 1 << 10
	maxAttributes    = 64
	maxKeyLen        = 128
	maxValueLen      = 1 << 10
	maxStatementLen  = 4 << 10
	maxListItems     = 32
	maxEvents        = 20
	maxLinks         = 16
	maxResourceAttrs = 32
	maxLogBody       = 8 << 10
	maxShort         = 64
	maxText          = 200

	maxDuration = 30 * 24 * time.Hour
)

// personalKeys are attributes about the person behind a request. Traces do
// not need them, the error event has them, and leaving them out keeps traces
// out of data subject requests.
var personalKeys = []string{"user.", "enduser.", "client.address", "client.port", "client.geo.", "geo.", "http.client_ip", "net.peer.ip",
	"net.sock.peer.", "network.peer.", "source.address", "source.port"}

// contentKeys carry the data an application works with: the values bound to
// queries, bodies of requests and conversations with language models. Query
// texts lose their values, so the values must not come back beside them.
// Sizes and counts ("http.request.body.size") stay.
var contentKeys = []string{"db.query.parameter.", "db.operation.parameter.", "db.sql.bindings", "db.params", "db.redis.parameters",
	"cloudflare.durable_object.query.bindings", "http.request.body.data", "http.response.body.data", "messaging.message.body.data",
	"gen_ai.input.messages", "gen_ai.output.messages", "gen_ai.prompt", "gen_ai.completion", "gen_ai.request.messages",
	"gen_ai.response.text", "gen_ai.response.tool_calls", "gen_ai.system_instructions", "gen_ai.tool.call.arguments",
	"gen_ai.tool.call.result", "gen_ai.tool.input", "gen_ai.tool.message", "gen_ai.tool.output"}

// contextKeys describe the machine and the runtime. Sentry SDKs repeat them
// on every span; they are kept once per piece, as resource attributes.
var contextKeys = []string{"app.", "browser.", "culture.", "device.", "os.", "process.", "runtime.", "host.", "container.", "k8s.", "cloud.",
	"telemetry.", "deployment.", "service.", "sentry.", "user_agent."}

func hasPrefix(key string, prefixes []string) bool {
	return slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(key, p) })
}

type cleaner struct {
	scrub *ingest.Scrubber
	// mysql is set while a span of a MySQL client is cleaned.
	mysql bool
}

func clip(s string, n int) string {
	s = strings.TrimSpace(ingest.Storable(s))
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func (c *cleaner) resource(r *Resource) *Resource {
	out := &Resource{Service: clip(r.Service, maxText), Environment: strings.ToLower(clip(r.Environment, maxShort)), Release: clip(r.Release, maxText),
		ServerName: clip(r.ServerName, 128), SDK: clip(r.SDK, 128), Platform: strings.ToLower(clip(r.Platform, 32)),
		Customer: strings.ToLower(clip(r.Customer, maxShort)), Tenant: clip(r.Tenant, maxShort)}
	if out.Environment == "" {
		out.Environment = "production"
	}
	out.Attributes = c.attributes(r.Attributes, maxResourceAttrs, nil)
	return out
}

func (c *cleaner) span(s *Span) {
	system, _ := s.Attributes["db.system.name"].(string)
	if system == "" {
		system, _ = s.Attributes["db.system"].(string)
	}
	c.mysql = system == "mysql" || system == "mariadb"
	s.Op = strings.ToLower(clip(s.Op, maxOpLen))
	s.Name = c.name(s)
	if s.Segment && !s.FixedName {
		s.Name = replaceIdentifiers(s.Name)
	}
	s.StatusMessage = c.scrub.Value(clip(s.StatusMessage, maxMessageLen))
	s.Duration = min(max(s.Duration, 0), maxDuration)
	s.Attributes = c.attributes(s.Attributes, maxAttributes, contextKeys)
	if len(s.Events) > maxEvents {
		s.Events = s.Events[:maxEvents]
	}
	for i := range s.Events {
		e := &s.Events[i]
		e.Name, e.Attributes = clip(e.Name, maxText), c.attributes(e.Attributes, maxListItems, nil)
	}
	if len(s.Links) > maxLinks {
		s.Links = s.Links[:maxLinks]
	}
}

// name cleans the description of a span: queries lose their values and
// addresses their secrets.
func (c *cleaner) name(s *Span) string {
	name := ingest.Storable(s.Name)
	switch {
	case s.Op == "db" || strings.HasPrefix(s.Op, "db."):
		name = maskSQL(name, c.mysql)
	case strings.Contains(name, "://") || strings.Contains(name, "?"):
		name = c.addressIn(name)
	}
	if name = clip(name, maxNameLen); name == "" {
		if name = s.Op; name == "" {
			name = "<unnamed>"
		}
	}
	return c.scrub.Value(name)
}

// addressIn cleans the last word of a name such as "GET https://…?a=b".
func (c *cleaner) addressIn(name string) string {
	head, addr := "", strings.TrimSpace(name)
	if i := strings.LastIndexByte(addr, ' '); i >= 0 {
		head, addr = addr[:i+1], addr[i+1:]
	}
	addr, _, _ = strings.Cut(addr, "#")
	addr, _, _ = strings.Cut(addr, "?")
	return head + withoutUserinfo(addr)
}

func withoutUserinfo(addr string) string {
	scheme, rest, ok := strings.Cut(addr, "://")
	if !ok {
		return addr
	}
	host, _, _ := strings.Cut(rest, "/")
	i := strings.LastIndexByte(host, '@')
	if i < 0 {
		return addr
	}
	return scheme + "://" + rest[i+1:]
}

// attributes bounds and scrubs attributes. Those of the person behind the
// request, the data it carried and those with a skipped prefix are left out.
func (c *cleaner) attributes(in map[string]any, limit int, skip []string) map[string]any {
	if len(in) == 0 {
		return nil
	}
	keys := make([]string, 0, len(in))
	for k := range in {
		if !hasPrefix(k, personalKeys) && !hasPrefix(k, contentKeys) && !hasPrefix(k, skip) {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	out := make(map[string]any, min(len(keys), limit))
	for _, k := range keys {
		if len(out) >= limit {
			break
		}
		v := c.value(k, in[k])
		if v == nil {
			continue
		}
		out[clip(k, maxKeyLen)] = v
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (c *cleaner) value(key string, v any) any {
	header := strings.HasPrefix(key, "http.request.header.") || strings.HasPrefix(key, "http.response.header.")
	if c.scrub.SensitiveKey(key) || (header && c.scrub.SensitiveHeader(key[strings.LastIndexByte(key, '.')+1:])) {
		return ingest.Filtered
	}
	switch x := v.(type) {
	case nil:
		return nil
	case bool:
		return x
	case int64:
		// JSON numbers beyond 2^53 lose digits in browsers.
		if x > 1<<53 || x < -(1<<53) {
			return strconv.FormatInt(x, 10)
		}
		return x
	case int:
		return c.value(key, int64(x))
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return nil
		}
		return x
	case string:
		return c.text(key, x)
	case []any:
		out := make([]any, 0, min(len(x), maxListItems))
		for _, item := range x {
			if len(out) >= maxListItems {
				break
			}
			if _, nested := item.([]any); nested {
				continue
			}
			if cleaned := c.value(key, item); cleaned != nil {
				out = append(out, cleaned)
			}
		}
		return out
	}
	return nil
}

func (c *cleaner) text(key, s string) string {
	switch key {
	case "db.query.text", "db.statement":
		return c.scrub.Value(clip(maskSQL(ingest.Storable(s), c.mysql), maxStatementLen))
	case "url.full", "http.url", "url", "http.target", "url.original", "http.request.header.referer":
		addr, query, found := strings.Cut(s, "?")
		addr = withoutUserinfo(addr)
		if found {
			query, _, _ = strings.Cut(query, "#")
			addr += "?" + c.scrub.QueryString(query)
		}
		return c.scrub.Value(clip(addr, maxValueLen))
	case "url.query", "http.query":
		return clip(c.scrub.QueryString(strings.TrimPrefix(s, "?")), maxValueLen)
	case "exception.stacktrace":
		return c.scrub.Value(clip(s, maxLogBody))
	}
	return c.scrub.Value(clip(s, maxValueLen))
}

func (c *cleaner) log(l *Log) {
	l.Logger = clip(l.Logger, 128)
	l.Body = c.scrub.Value(clip(l.Body, maxLogBody))
	l.Severity = min(max(l.Severity, 0), maxSeverity)
	if l.Severity == 0 {
		l.Severity = SeverityInfo
	}
	l.Attributes = c.attributes(l.Attributes, maxAttributes, contextKeys)
}

var (
	reUUID = regexp.MustCompile(`(?i)^[0-9a-f]{8}-?[0-9a-f]{4}-?[0-9a-f]{4}-?[0-9a-f]{4}-?[0-9a-f]{12}$`)
	reHex  = regexp.MustCompile(`(?i)^[0-9a-f]{16,}$`)
	reNum  = regexp.MustCompile(`^\d+([.,-]\d+)*$`)
)

// replaceIdentifiers turns the identifiers in the path of an endpoint name
// into "{id}", so that requests to the same page count together when the
// framework did not say which route it used.
func replaceIdentifiers(name string) string {
	if !strings.Contains(name, "/") {
		return name
	}
	words := strings.Split(name, " ")
	for w, word := range words {
		if !strings.Contains(word, "/") {
			continue
		}
		parts := strings.Split(word, "/")
		for i, p := range parts {
			if i > 0 && isIdentifier(p) {
				parts[i] = "{id}"
			}
		}
		words[w] = strings.Join(parts, "/")
	}
	return strings.Join(words, " ")
}

func isIdentifier(p string) bool {
	if p == "" {
		return false
	}
	if u, err := url.PathUnescape(p); err == nil {
		p = u
	}
	if reNum.MatchString(p) || reUUID.MatchString(p) || reHex.MatchString(p) {
		return true
	}
	// Long opaque keys: letters mixed with several digits.
	if len(p) < 20 || strings.ContainsAny(p, " .") {
		return false
	}
	digits := 0
	for _, r := range p {
		if r >= '0' && r <= '9' {
			digits++
		}
	}
	return digits >= 4
}
