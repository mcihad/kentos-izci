package sentry

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/mcihad/kentos-izci/internal/ingest"
	"github.com/mcihad/kentos-izci/internal/metrics"
	"github.com/mcihad/kentos-izci/internal/trace"
)

// Sentry sends the steps of a request in two ways: as a "transaction" event
// with a list of spans, and, from newer SDKs, as "span" items holding a list
// of spans that are all alike. Log lines come as "log" items, and as
// "otel_log" items from SDKs that pass OpenTelemetry records on.

// SetTraces sets the service that stores transactions, spans and logs.
// Without it they are accepted and dropped.
func (h *Handler) SetTraces(s *trace.Service) { h.traces = s }

// traceItems collects the spans and log lines of an envelope.
type traceItems struct {
	spans []*trace.Span
	logs  []*trace.Log
}

// add decodes an item when it is of a kind traces are made of.
func (t *traceItems) add(it item, drift time.Duration) (known bool, err error) {
	switch it.typ {
	case "transaction":
		var spans []*trace.Span
		if spans, err = DecodeTransaction(it.payload, drift); err == nil {
			t.spans = append(t.spans, spans...)
		}
	case "span":
		var spans []*trace.Span
		if spans, err = DecodeSpans(it.payload, drift); err == nil {
			t.spans = append(t.spans, spans...)
		}
	case "log":
		var logs []*trace.Log
		if logs, err = DecodeLogs(it.payload, drift); err == nil {
			t.logs = append(t.logs, logs...)
		}
	case "otel_log":
		var l *trace.Log
		if l, err = decodeOTelLog(it.payload, drift); err == nil {
			t.logs = append(t.logs, l)
		}
	default:
		return false, nil
	}
	return true, err
}

// addTrace decodes an item traces are made of; it reports false for others.
// One that cannot be read is skipped without an error, as Sentry does: a
// problem in performance data must not look like a lost error.
func (h *Handler) addTrace(t *traceItems, it item, drift time.Duration) bool {
	known, err := t.add(it, drift)
	if err != nil {
		metrics.SentryItemInvalid(it.typ)
		h.log.Debug("envelope item skipped", slog.String("type", it.typ), slog.Any("err", err))
	}
	return known
}

func (t *traceItems) empty() bool { return len(t.spans) == 0 && len(t.logs) == 0 }

// acceptTraces stores spans and log lines and tells the SDK, with Sentry's
// rate limit header, which of the two it should stop sending. The request
// succeeds either way: errors of the same envelope are not affected, and the
// SDK goes on sending errors.
func (h *Handler) acceptTraces(r *http.Request, c *ingest.Caller, t traceItems, header http.Header) {
	if t.empty() || h.traces == nil {
		return
	}
	res := h.traces.Accept(r.Context(), c, t.spans, t.logs)
	limit := func(o trace.Outcome, categories string) {
		if o.Refusal == trace.Taken {
			return
		}
		scope := "project"
		if o.Refusal == trace.QuotaExhausted {
			scope = "organization:usage_exceeded"
		}
		value := fmt.Sprintf("%d:%s:%s", int(math.Ceil(o.Retry.Seconds())), categories, scope)
		if before := header.Get("X-Sentry-Rate-Limits"); before != "" {
			value = before + ", " + value
		}
		header.Set("X-Sentry-Rate-Limits", value)
	}
	limit(res.Spans, "transaction;span")
	limit(res.Logs, "log_item;log_byte")
}

// traceContext is contexts.trace, and with it the first span of a
// transaction.
type traceContext struct {
	TraceID      text           `json:"trace_id"`
	SpanID       text           `json:"span_id"`
	ParentSpanID text           `json:"parent_span_id"`
	Op           text           `json:"op"`
	Description  jsonText       `json:"description"`
	Status       text           `json:"status"`
	Data         map[string]any `json:"data"`
	Links        []spanLink     `json:"links"`
}

type spanLink struct {
	TraceID text `json:"trace_id"`
	SpanID  text `json:"span_id"`
}

type transactionEvent struct {
	Transaction     text `json:"transaction"`
	TransactionInfo *struct {
		Source text `json:"source"`
	} `json:"transaction_info"`
	StartTimestamp json.RawMessage            `json:"start_timestamp"`
	Timestamp      json.RawMessage            `json:"timestamp"`
	Platform       text                       `json:"platform"`
	Release        text                       `json:"release"`
	Environment    text                       `json:"environment"`
	ServerName     text                       `json:"server_name"`
	Contexts       map[string]json.RawMessage `json:"contexts"`
	Tags           json.RawMessage            `json:"tags"`
	Request        *request                   `json:"request"`
	Spans          json.RawMessage            `json:"spans"`
	SDK            *sdkInfo                   `json:"sdk"`
}

type transactionSpan struct {
	TraceID        text            `json:"trace_id"`
	SpanID         text            `json:"span_id"`
	ParentSpanID   text            `json:"parent_span_id"`
	Op             text            `json:"op"`
	Description    jsonText        `json:"description"`
	Status         text            `json:"status"`
	StartTimestamp json.RawMessage `json:"start_timestamp"`
	Timestamp      json.RawMessage `json:"timestamp"`
	Data           map[string]any  `json:"data"`
	Tags           json.RawMessage `json:"tags"`
}

// DecodeTransaction reads a transaction event: its trace context is the
// request itself, "spans" are its steps.
func DecodeTransaction(data []byte, drift time.Duration) ([]*trace.Span, error) {
	var t transactionEvent
	if err := unmarshalObject(data, &t); err != nil {
		return nil, fmt.Errorf("invalid transaction JSON: %w", err)
	}
	var tc traceContext
	if raw := t.Contexts["trace"]; len(raw) > 0 {
		_ = unmarshalObject(raw, &tc)
	}
	traceID, ok := trace.ParseID(string(tc.TraceID))
	if !ok {
		return nil, errors.New("transaction without a trace id")
	}
	spanID, ok := trace.ParseSpanID(string(tc.SpanID))
	if !ok {
		return nil, errors.New("transaction without a span id")
	}
	start, okStart := parseTime(t.StartTimestamp)
	end, okEnd := parseTime(t.Timestamp)
	if !okStart || !okEnd {
		return nil, errors.New("transaction without start_timestamp or timestamp")
	}

	tags := pairs(t.Tags)
	customer, tenant := izciMapping(tags, t.Contexts).ids()
	res := &trace.Resource{Environment: string(t.Environment), Release: string(t.Release), ServerName: string(t.ServerName),
		Platform: platform(string(t.Platform), t.SDK), Customer: customer, Tenant: tenant, Attributes: map[string]any{}}
	if t.SDK != nil {
		res.SDK = strings.Trim(string(t.SDK.Name)+"/"+string(t.SDK.Version), "/")
	}
	for _, name := range []string{"runtime", "os"} {
		var c struct {
			Name    text `json:"name"`
			Version text `json:"version"`
		}
		if raw := t.Contexts[name]; len(raw) > 0 && unmarshalObject(raw, &c) == nil && c.Name != "" {
			res.Attributes[name+".name"], res.Attributes[name+".version"] = string(c.Name), string(c.Version)
		}
	}

	root := &trace.Span{Resource: res, TraceID: traceID, ID: spanID, Name: string(t.Transaction), Op: string(tc.Op), Segment: true,
		Start: start.Add(drift), Duration: end.Sub(start), Attributes: plainAttributes(tc.Data)}
	root.ParentID, _ = trace.ParseSpanID(string(tc.ParentSpanID))
	for _, l := range tc.Links {
		addLink(root, string(l.TraceID), string(l.SpanID))
	}
	if t.TransactionInfo != nil {
		root.FixedName = fixedSource(string(t.TransactionInfo.Source))
	}
	for k, v := range tags {
		if _, taken := root.Attributes[k]; !taken {
			root.Attributes[k] = v
		}
	}
	if t.Request != nil {
		setDefault(root.Attributes, "http.request.method", string(t.Request.Method))
		setDefault(root.Attributes, "url.full", string(t.Request.URL))
	}
	nameSegment(root)
	var response struct {
		StatusCode integer `json:"status_code"`
	}
	if raw := t.Contexts["response"]; len(raw) > 0 && unmarshalObject(raw, &response) == nil && response.StatusCode.set {
		root.HTTPStatus = int(response.StatusCode.value)
	}
	finishSpan(root, string(tc.Status))

	out := []*trace.Span{root}
	for _, s := range listOf[transactionSpan](t.Spans) {
		id, ok := trace.ParseSpanID(string(s.SpanID))
		if !ok {
			continue
		}
		start, okStart := parseTime(s.StartTimestamp)
		end, okEnd := parseTime(s.Timestamp)
		if !okStart {
			continue
		}
		if !okEnd {
			end = start
		}
		sp := &trace.Span{Resource: res, TraceID: traceID, ID: id, Name: string(s.Description), Op: string(s.Op),
			Start: start.Add(drift), Duration: end.Sub(start), Attributes: plainAttributes(s.Data)}
		sp.ParentID, _ = trace.ParseSpanID(string(s.ParentSpanID))
		for k, v := range pairs(s.Tags) {
			setDefault(sp.Attributes, k, v)
		}
		finishSpan(sp, string(s.Status))
		out = append(out, sp)
	}
	return out, nil
}

type spanItem struct {
	Name           jsonText                   `json:"name"`
	TraceID        text                       `json:"trace_id"`
	SpanID         text                       `json:"span_id"`
	ParentSpanID   text                       `json:"parent_span_id"`
	StartTimestamp json.RawMessage            `json:"start_timestamp"`
	EndTimestamp   json.RawMessage            `json:"end_timestamp"`
	IsSegment      flag                       `json:"is_segment"`
	Status         text                       `json:"status"`
	Attributes     map[string]json.RawMessage `json:"attributes"`
	Links          []spanLink                 `json:"links"`

	// Fields of the first version of the item, which held a single span.
	Timestamp   json.RawMessage `json:"timestamp"`
	Description jsonText        `json:"description"`
	Op          text            `json:"op"`
	Data        map[string]any  `json:"data"`
	SegmentID   text            `json:"segment_id"`
	Platform    text            `json:"platform"`

	// attrs holds Attributes and Data, decoded.
	attrs map[string]any
}

func (s *spanItem) segment() bool {
	return s.IsSegment.value || (s.SegmentID != "" && s.SegmentID == s.SpanID)
}

// shareSegmentContext gives the steps of a request the customer, tenant and
// server of the request itself. Steps that ended before the application named
// the customer lack it, and would look like those of another application.
func shareSegmentContext(items []*spanItem) {
	type key struct{ trace, segment text }
	shared := map[key]map[string]string{}
	for _, s := range items {
		if !s.segment() {
			continue
		}
		// The Python SDK has the name of its own host here; others have the
		// address the client asked for.
		if strings.HasPrefix(textAttr(s.attrs, "sentry.sdk.name"), "sentry.python") {
			setDefault(s.attrs, serverKey, textAttr(s.attrs, "server.address"))
			delete(s.attrs, "server.address")
		}
		values := map[string]string{serverKey: textAttr(s.attrs, serverKey)}
		for _, keys := range [][]string{customerKeys, tenantKeys} {
			for _, k := range keys {
				setDefaultText(values, keys[0], textAttr(s.attrs, k))
			}
		}
		shared[key{s.TraceID, s.SpanID}] = values
	}
	for _, s := range items {
		values, ok := shared[key{s.TraceID, text(firstNonEmpty(string(s.SegmentID), textAttr(s.attrs, "sentry.segment.id")))}]
		if !ok || s.segment() {
			continue
		}
		if textAttr(s.attrs, "server.address") == values[serverKey] {
			delete(s.attrs, "server.address")
		}
		for k, v := range values {
			setDefault(s.attrs, k, v)
		}
	}
}

// DecodeSpans reads a "span" item: a list of spans, or one span from SDKs of
// the first version.
func DecodeSpans(data []byte, drift time.Duration) ([]*trace.Span, error) {
	var list struct {
		Items []json.RawMessage `json:"items"`
	}
	if err := unmarshalObject(data, &list); err != nil {
		return nil, fmt.Errorf("invalid span JSON: %w", err)
	}
	if list.Items == nil {
		list.Items = []json.RawMessage{data}
	}
	items := make([]*spanItem, 0, len(list.Items))
	for _, raw := range list.Items {
		var s spanItem
		if unmarshalObject(raw, &s) != nil {
			continue
		}
		s.attrs = typedAttributes(s.Attributes)
		for k, v := range plainAttributes(s.Data) {
			if _, taken := s.attrs[k]; !taken {
				s.attrs[k] = v
			}
		}
		items = append(items, &s)
	}
	shareSegmentContext(items)
	resources := resourceCache{}
	var out []*trace.Span
	for _, s := range items {
		if sp := convertSpanItem(s, drift, resources); sp != nil {
			out = append(out, sp)
		}
	}
	if len(out) == 0 && len(list.Items) > 0 {
		return nil, errors.New("no readable span")
	}
	return out, nil
}

func convertSpanItem(s *spanItem, drift time.Duration, resources resourceCache) *trace.Span {
	traceID, ok := trace.ParseID(string(s.TraceID))
	if !ok {
		return nil
	}
	id, ok := trace.ParseSpanID(string(s.SpanID))
	if !ok {
		return nil
	}
	start, ok := parseTime(s.StartTimestamp)
	if !ok {
		return nil
	}
	end, ok := parseTime(s.EndTimestamp)
	if !ok {
		if end, ok = parseTime(s.Timestamp); !ok {
			end = start
		}
	}
	attrs := s.attrs
	name := firstNonEmpty(string(s.Name), string(s.Description), textAttr(attrs, "sentry.description"))
	sp := &trace.Span{Resource: resources.of(attrs, string(s.Platform)), TraceID: traceID, ID: id, Name: name,
		Op: firstNonEmpty(string(s.Op), textAttr(attrs, "sentry.op")), Start: start.Add(drift), Duration: end.Sub(start), Attributes: attrs,
		Segment: s.segment()}
	sp.ParentID, _ = trace.ParseSpanID(string(s.ParentSpanID))
	if sp.Segment {
		sp.FixedName = fixedSource(firstNonEmpty(textAttr(attrs, "sentry.segment.name.source"), textAttr(attrs, "sentry.span.source")))
		nameSegment(sp)
	}
	nameCall(sp)
	for _, l := range s.Links {
		addLink(sp, string(l.TraceID), string(l.SpanID))
	}
	finishSpan(sp, string(s.Status))
	return sp
}

type logItem struct {
	Timestamp      json.RawMessage            `json:"timestamp"`
	TraceID        text                       `json:"trace_id"`
	SpanID         text                       `json:"span_id"`
	Level          text                       `json:"level"`
	SeverityNumber integer                    `json:"severity_number"`
	Body           jsonText                   `json:"body"`
	Attributes     map[string]json.RawMessage `json:"attributes"`
}

// DecodeLogs reads a "log" item.
func DecodeLogs(data []byte, drift time.Duration) ([]*trace.Log, error) {
	var list struct {
		Items []json.RawMessage `json:"items"`
	}
	if err := unmarshalObject(data, &list); err != nil {
		return nil, fmt.Errorf("invalid log JSON: %w", err)
	}
	if list.Items == nil {
		list.Items = []json.RawMessage{data}
	}
	resources := resourceCache{}
	var out []*trace.Log
	for _, raw := range list.Items {
		var l logItem
		if unmarshalObject(raw, &l) != nil || l.Body == "" {
			continue
		}
		attrs := typedAttributes(l.Attributes)
		// On a log line this is the host that wrote it, not one that was
		// called.
		setDefault(attrs, serverKey, textAttr(attrs, "server.address"))
		delete(attrs, "server.address")
		row := &trace.Log{Body: string(l.Body), Severity: severityOf(int(l.SeverityNumber.value), string(l.Level)),
			Logger:   firstNonEmpty(textAttr(attrs, "logger.name"), textAttr(attrs, "sentry.logger.name"), textAttr(attrs, "sentry.origin")),
			Resource: resources.of(attrs, ""), Attributes: attrs}
		row.TraceID, _ = trace.ParseID(string(l.TraceID))
		if row.SpanID, _ = trace.ParseSpanID(string(l.SpanID)); row.SpanID.IsZero() {
			row.SpanID, _ = trace.ParseSpanID(textAttr(attrs, "sentry.trace.parent_span_id"))
		}
		if t, ok := parseTime(l.Timestamp); ok {
			row.Time = t.Add(drift)
		}
		out = append(out, row)
	}
	if len(out) == 0 && len(list.Items) > 0 {
		return nil, errors.New("no readable log line")
	}
	return out, nil
}

// decodeOTelLog reads an "otel_log" item, an OpenTelemetry log record as
// JSON.
func decodeOTelLog(data []byte, drift time.Duration) (*trace.Log, error) {
	type anyValue struct {
		String text            `json:"string_value"`
		Camel  text            `json:"stringValue"`
		Bool   json.RawMessage `json:"bool_value"`
		Int    json.RawMessage `json:"int_value"`
		Double json.RawMessage `json:"double_value"`
	}
	value := func(v anyValue) any {
		if s := firstNonEmpty(string(v.String), string(v.Camel)); s != "" {
			return s
		}
		for _, raw := range []json.RawMessage{v.Bool, v.Int, v.Double} {
			if len(raw) > 0 && string(raw) != "null" {
				if a, ok := plainValue(raw); ok {
					return a
				}
			}
		}
		return nil
	}
	var r struct {
		Time       text     `json:"time_unix_nano"`
		Severity   integer  `json:"severity_number"`
		Text       text     `json:"severity_text"`
		Body       anyValue `json:"body"`
		TraceID    text     `json:"trace_id"`
		SpanID     text     `json:"span_id"`
		Attributes []struct {
			Key   text     `json:"key"`
			Value anyValue `json:"value"`
		} `json:"attributes"`
	}
	if err := unmarshalObject(data, &r); err != nil {
		return nil, fmt.Errorf("invalid log record JSON: %w", err)
	}
	body, _ := value(r.Body).(string)
	if body == "" {
		return nil, errors.New("log record without a body")
	}
	attrs := map[string]any{}
	for _, a := range r.Attributes {
		if v := value(a.Value); v != nil {
			attrs[string(a.Key)] = v
		}
	}
	l := &trace.Log{Body: body, Severity: severityOf(int(r.Severity.value), string(r.Text)), Resource: resourceCache{}.of(attrs, ""), Attributes: attrs}
	l.TraceID, _ = trace.ParseID(string(r.TraceID))
	l.SpanID, _ = trace.ParseSpanID(string(r.SpanID))
	if n, err := strconv.ParseInt(string(r.Time), 10, 64); err == nil && n > 0 {
		l.Time = time.Unix(0, n).UTC().Add(drift)
	}
	return l, nil
}

// severityOf prefers the level's name: SDKs number their levels
// differently, the names agree.
func severityOf(number int, level string) int {
	base := 0
	switch strings.ToLower(level) {
	case "trace":
		base = trace.SeverityTrace
	case "debug":
		base = trace.SeverityDebug
	case "info", "information", "log":
		base = trace.SeverityInfo
	case "warn", "warning":
		base = trace.SeverityWarning
	case "error":
		base = trace.SeverityError
	case "fatal", "critical":
		base = trace.SeverityFatal
	}
	if base == 0 || (number >= base && number < base+4) {
		return number
	}
	return base
}

// Attributes that name the server, customer and tenant of a span or log line.
// Tags do not reach them in SDKs that stream spans; applications set these as
// attributes, under the names they use for tags.
const serverKey = "server_name"

var (
	customerKeys = []string{"customer", "customer_id", "customer.id", "izci.customer", "izci.customer_id"}
	tenantKeys   = []string{"tenant", "tenant_id", "tenant.id", "izci.tenant", "izci.tenant_id"}
)

// resourceCache shares the resource of items that name the same one.
type resourceCache map[string]*trace.Resource

// of builds the resource from the context SDKs repeat on every span and log
// line, and removes what it used.
func (c resourceCache) of(attrs map[string]any, platformName string) *trace.Resource {
	take := func(keys ...string) string {
		out := ""
		for _, k := range keys {
			if v, ok := attrs[k]; ok {
				if out == "" {
					out = anyString(v)
				}
				delete(attrs, k)
			}
		}
		return out
	}
	name := textAttr(attrs, "sentry.sdk.name")
	r := &trace.Resource{
		Environment: take("sentry.environment"), Release: take("sentry.release"),
		ServerName: take(serverKey, "sentry.server_name", "server.address.host"),
		SDK:        strings.Trim(name+"/"+textAttr(attrs, "sentry.sdk.version"), "/"),
		Service:    take("service.name"),
		Customer:   take(customerKeys...), Tenant: take(tenantKeys...),
	}
	r.Platform = platform(platformName, &sdkInfo{Name: text(name)})
	key := strings.Join([]string{r.Environment, r.Release, r.ServerName, r.SDK, r.Service, r.Customer, r.Tenant, r.Platform}, "\x00")
	if known, ok := c[key]; ok {
		return known
	}
	r.Attributes = map[string]any{}
	for _, k := range []string{"os.name", "os.version", "process.runtime.name", "process.runtime.version", "process.runtime.engine.name",
		"process.runtime.engine.version", "browser.name", "browser.version", "device.family", "device.model", "app.version"} {
		if v, ok := attrs[k]; ok {
			r.Attributes[k] = v
		}
	}
	c[key] = r
	return r
}

func addLink(s *trace.Span, traceID, spanID string) {
	t, okTrace := trace.ParseID(traceID)
	p, okSpan := trace.ParseSpanID(spanID)
	if okTrace && okSpan {
		s.Links = append(s.Links, trace.Link{TraceID: t, SpanID: p})
	}
}

// fixedSource reports whether a transaction name of that source holds no
// identifiers: everything but a raw address.
func fixedSource(source string) bool {
	switch source {
	case "", "url", "unknown":
		return false
	}
	return true
}

// nameSegment gives a request or page a name of its own. SDKs that stream
// spans call every page "Pageload" and every request without a route "GET";
// the Python SDK calls them "generic WSGI request".
func nameSegment(s *trace.Span) {
	if s.FixedName && !strings.HasPrefix(s.Name, "generic ") {
		return
	}
	method := ""
	switch s.Op {
	case "http.server":
		method = firstNonEmpty(textAttr(s.Attributes, "http.request.method"), textAttr(s.Attributes, "http.method"))
	case "pageload", "navigation":
	default:
		return
	}
	path := textAttr(s.Attributes, "url.path")
	if path == "" {
		if u, err := url.Parse(textAttr(s.Attributes, "url.full")); err == nil {
			path = u.EscapedPath()
		}
	}
	s.NameByPath(method, path)
}

// nameCall shows the address of a request or file, of which SDKs that stream
// spans name the host only: "GET api.example.com".
func nameCall(s *trace.Span) {
	if s.Op != "http.client" && !strings.HasPrefix(s.Op, "resource.") {
		return
	}
	addr := textAttr(s.Attributes, "url.full")
	if strings.Contains(s.Name, "/") || !strings.Contains(addr, "://") {
		return
	}
	addr, _, _ = strings.Cut(addr, "?")
	s.Name, s.FixedName = strings.TrimSpace(textAttr(s.Attributes, "http.request.method")+" "+addr), false
}

// finishSpan derives the kind, status and outcome of a span.
func finishSpan(s *trace.Span, status string) {
	if s.HTTPStatus == 0 {
		s.HTTPStatus = httpStatusOf(s.Attributes)
	}
	switch op := strings.ToLower(s.Op); {
	case strings.HasPrefix(op, "http.server"):
		s.Kind = trace.KindServer
	case strings.HasPrefix(op, "http.client"), op == "db", strings.HasPrefix(op, "db."), strings.HasPrefix(op, "cache."), strings.HasPrefix(op, "rpc.client"):
		s.Kind = trace.KindClient
	case strings.HasPrefix(op, "queue.publish"):
		s.Kind = trace.KindProducer
	case strings.HasPrefix(op, "queue.process"), strings.HasPrefix(op, "queue.receive"):
		s.Kind = trace.KindConsumer
	}
	status = strings.ToLower(status)
	switch status {
	case "", "unset", "unknown":
	case "ok":
		s.Status = trace.StatusOK
	default:
		s.Status = trace.StatusError
		if status != "error" {
			s.StatusMessage = status
		}
	}
	if s.Segment {
		s.Failed = trace.IsFailure(s.Status, status, s.HTTPStatus)
		if s.Failed && s.Status == trace.StatusUnset {
			s.Status = trace.StatusError
		}
	}
}

func httpStatusOf(attrs map[string]any) int {
	for _, k := range []string{"http.response.status_code", "http.status_code"} {
		n, err := strconv.Atoi(anyString(attrs[k]))
		if err == nil && n >= 100 && n < 600 {
			return n
		}
	}
	return 0
}

// typedAttributes reads {"key": {"type": …, "value": …}}.
func typedAttributes(in map[string]json.RawMessage) map[string]any {
	out := make(map[string]any, len(in))
	for k, raw := range in {
		var a struct {
			Value json.RawMessage `json:"value"`
		}
		value := raw
		if json.Unmarshal(raw, &a) == nil && a.Value != nil {
			value = a.Value
		}
		if v, ok := plainValue(value); ok {
			out[k] = v
		}
	}
	return out
}

func plainValue(raw json.RawMessage) (any, bool) {
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return nil, false
	}
	return plainAny(v)
}

// plainAttributes converts decoded JSON to attribute values; objects become
// their JSON text.
func plainAttributes(in map[string]any) map[string]any {
	out := make(map[string]any, len(in)+4)
	for k, v := range in {
		if p, ok := plainAny(v); ok {
			out[k] = p
		}
	}
	return out
}

func plainAny(v any) (any, bool) {
	switch x := v.(type) {
	case nil:
		return nil, false
	case string, bool:
		return x, true
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return i, true
		}
		f, err := x.Float64()
		return f, err == nil
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1<<53 {
			return int64(x), true
		}
		return x, true
	case []any:
		out := make([]any, 0, len(x))
		for _, item := range x {
			if p, ok := plainAny(item); ok {
				out = append(out, p)
			}
		}
		return out, true
	}
	return anyString(v), true
}

func setDefaultText(values map[string]string, key, value string) {
	if values[key] == "" && value != "" {
		values[key] = value
	}
}

func setDefault(attrs map[string]any, key, value string) {
	if _, taken := attrs[key]; !taken && value != "" {
		attrs[key] = value
	}
}

func textAttr(attrs map[string]any, key string) string {
	if v, ok := attrs[key]; ok {
		return anyString(v)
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
