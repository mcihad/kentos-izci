package sentry

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	ingestv1 "github.com/mcihad/kentos-izci/sdk/go/proto/izci/ingest/v1"
)

const oneException = `"exception":{"values":[{"type":"E","value":"boom","stacktrace":{"frames":[{"function":"f","lineno":3}]}}]}`

func mustDecode(t *testing.T, body string) *ingestv1.Event {
	t.Helper()
	ev, err := Decode([]byte(body))
	if err != nil {
		t.Fatalf("%s: %v", body, err)
	}
	return ev
}

// TestOddFieldKeepsEvent: a field of an unexpected type costs at most that
// field, never the event.
func TestOddFieldKeepsEvent(t *testing.T) {
	odd := []string{`[]`, `{}`, `null`, `5`, `1.5`, `true`, `"text"`, `["a",5,null,{"b":[]}]`, `{"a":{"b":1},"values":{"0":"x"}}`, `[[1],["a","b","c"]]`}
	typ := reflect.TypeFor[sentryEvent]()
	for i := range typ.NumField() {
		name := typ.Field(i).Tag.Get("json")
		if name == "type" || name == "exception" {
			continue // "type" selects the kind of event
		}
		for _, v := range odd {
			ev := mustDecode(t, `{"`+name+`":`+v+`,`+oneException+`}`)
			if len(ev.GetExceptions()) != 1 || ev.GetExceptions()[0].GetValue() != "boom" ||
				ev.GetExceptions()[0].GetStacktrace().GetFrames()[0].GetLineno() != 3 {
				t.Errorf("%s = %s: exception lost: %v", name, v, ev.GetExceptions())
			}
		}
	}
	for _, body := range []string{``, `[]`, `"x"`, `null`, `{"a":`, `{"level":"error"`} {
		if _, err := Decode([]byte(body)); err == nil {
			t.Errorf("%q must be refused", body)
		}
	}
	if _, err := Decode([]byte(`{"type":"transaction","transaction":"GET /"}`)); err != errTransaction {
		t.Errorf("a transaction is not an error event: %v", err)
	}
}

// TestOddListEntries: an unusual entry does not cost the list it is in.
func TestOddListEntries(t *testing.T) {
	ev := mustDecode(t, `{
	  "exception": {"values": [null, {"type": "KeyError", "value": 5}, "x",
	    {"type": "E", "value": {"code": 7}, "thread_id": 12,
	     "mechanism": {"type": "m", "handled": "false", "data": [], "exception_id": "1", "parent_id": "none"},
	     "stacktrace": {"frames": [null, {"function": "f", "lineno": "12", "colno": 4.0, "vars": [], "pre_context": ["a", 1],
	       "in_app": null, "instruction_addr": 4096}]}}]},
	  "breadcrumbs": [{"message": "first", "data": []}, 7, {"message": 42, "category": null, "data": "text"}, {"message": "last", "data": {"a": 1}}],
	  "threads": [{"id": 1, "crashed": "true"}],
	  "fingerprint": ["order", 5, 2.5, true],
	  "release": 12, "level": 40,
	  "tags": [["queue", 3], "x", ["a"], ["ok", true]]
	}`)
	excs := ev.GetExceptions()
	if len(excs) != 2 || excs[0].GetValue() != "5" || excs[1].GetValue() != `{"code": 7}` || excs[1].GetThreadId() != "12" {
		t.Fatalf("exceptions: %v", excs)
	}
	m := excs[1].GetMechanism()
	if m.Handled == nil || m.GetHandled() || m.GetExceptionId() != 1 || m.ParentId != nil {
		t.Errorf("mechanism: %v", m)
	}
	fr := excs[1].GetStacktrace().GetFrames()
	if len(fr) != 1 || fr[0].GetLineno() != 12 || fr[0].GetColno() != 4 || !slices.Equal(fr[0].GetPreContext(), []string{"a", "1"}) ||
		fr[0].InApp != nil || fr[0].GetInstructionAddr() != "0x1000" {
		t.Errorf("frames: %v", fr)
	}
	var crumbs []string
	for _, b := range ev.GetBreadcrumbs() {
		crumbs = append(crumbs, b.GetMessage())
	}
	if !slices.Equal(crumbs, []string{"first", "42", "last"}) {
		t.Errorf("breadcrumbs: %q", crumbs)
	}
	if len(ev.GetThreads()) != 1 || !ev.GetThreads()[0].GetCrashed() || ev.GetThreads()[0].GetId() != "1" {
		t.Errorf("threads: %v", ev.GetThreads())
	}
	if !slices.Equal(ev.GetFingerprint(), []string{"order", "5", "2.5", "true"}) {
		t.Errorf("fingerprint: %q", ev.GetFingerprint())
	}
	if ev.GetRelease() != "12" || ev.GetLevel() != ingestv1.Level_LEVEL_ERROR {
		t.Errorf("release %q, level %v", ev.GetRelease(), ev.GetLevel())
	}
	if tags := ev.GetTags(); len(tags) != 2 || tags["queue"] != "3" || tags["ok"] != "true" {
		t.Errorf("tags: %v", tags)
	}
	// A mechanism without a usable "handled" must not read as unhandled.
	ev = mustDecode(t, `{"exception":{"type":"E","value":"single","mechanism":{"type":"m","handled":"?"}}}`)
	if len(ev.GetExceptions()) != 1 || ev.GetExceptions()[0].GetMechanism().Handled != nil {
		t.Errorf("a single exception object: %v", ev.GetExceptions())
	}
}

// TestPHPShapes: sentry-php sends headers as lists, empty arrays for empty
// objects, and the stack trace of a captured message at the event level.
func TestPHPShapes(t *testing.T) {
	ev := mustDecode(t, `{"platform":"php","message":"Kuyruk doldu","extra":[],"modules":[],"user":[],
	  "stacktrace":{"frames":[{"filename":"/app/public/index.php","function":"handle","lineno":12,"in_app":true}]},
	  "request":{"url":"https://api.example.com/","method":"GET","headers":{"Host":["api.example.com"],"Accept":["text/html","application/json"]},
	    "query_string":{"id":["1","2"],"page":3}}}`)
	if th := ev.GetThreads(); len(th) != 1 || !th[0].GetCurrent() || th[0].GetStacktrace().GetFrames()[0].GetLineno() != 12 {
		t.Errorf("event-level stack trace: %v", th)
	}
	h := ev.GetRequest().GetHeaders()
	if len(h) != 2 || h[0].GetValue() != "api.example.com" || h[1].GetValue() != "text/html, application/json" {
		t.Errorf("headers: %v", h)
	}
	if q := ev.GetRequest().GetQueryString(); q != "id=1&id=2&page=3" {
		t.Errorf("query string: %q", q)
	}
	ev = mustDecode(t, `{"exception":[{"type":"E","value":"v"}],"stacktrace":{"frames":[{"function":"f"}]}}`)
	if len(ev.GetThreads()) != 0 || len(ev.GetExceptions()[0].GetStacktrace().GetFrames()) != 1 {
		t.Errorf("the stack trace belongs to the only exception: %v", ev)
	}
}

func TestMessageParameters(t *testing.T) {
	for _, c := range []struct{ body, want, params string }{
		// Python: logger.error("order %(id)s", {"id": 7})
		{`{"logentry":{"message":"order %(id)s","params":{"id":7},"formatted":"order 7"}}`, "order 7", "id=7"},
		{`{"logentry":{"message":"order %(id)s by %(who)s","params":{"id":7}}}`, "order 7 by %(who)s", "id=7"},
		// JavaScript: captureMessage(parameterize`…`) leaves formatting to the server.
		{`{"logentry":{"message":"user %s has %d items, 100%%","params":["Ayşe",3]}}`, "user Ayşe has 3 items, 100%", "Ayşe 3"},
		{`{"logentry":{"message":"{} of {}, {1} again","params":["a","b"]}}`, "a of b, b again", "a b"},
		{`{"logentry":{"message":"stock low for {Product}"}}`, "stock low for {Product}", ""},
		{`{"message":{"message":"a %s","params":["b"]}}`, "a b", "b"},
		{`{"message":"plain 100%"}`, "plain 100%", ""},
		{`{"message":5}`, "5", ""},
	} {
		m := mustDecode(t, c.body).GetMessage()
		if m.GetFormatted() != c.want || strings.Join(m.GetParams(), " ") != c.params {
			t.Errorf("%s: %q %q", c.body, m.GetFormatted(), m.GetParams())
		}
	}
}

// TestMessageExpansionIsBounded: the server fills templates, so a small body
// must not turn into a huge message.
func TestMessageExpansionIsBounded(t *testing.T) {
	param := strings.Repeat("ş", 1<<20)
	many := strings.Repeat(`"x",`, 100_000) + `"x"`
	for _, body := range []string{
		`{"logentry":{"message":"` + strings.Repeat("{0}", 5000) + `","params":["` + param + `"]}}`,
		`{"logentry":{"message":"` + strings.Repeat("{0}", 1<<20) + `","params":["` + param + `"]}}`,
		`{"logentry":{"message":"` + strings.Repeat("%(a)s", 3000) + `","params":[` + many + `]}}`,
	} {
		start := time.Now()
		if n := len(mustDecode(t, body).GetMessage().GetFormatted()); n > 6<<20 {
			t.Errorf("the message grew to %d bytes", n)
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("formatting took %v", d)
		}
	}
}

// TestLargeNumbers: 64-bit ids survive although Struct numbers are doubles.
func TestLargeNumbers(t *testing.T) {
	_, items := fixture(t, "dotnet7-01-event-attachment-session.envelope")
	ev := mustDecode(t, string(itemOf(t, items, "event").payload))
	if v := ev.GetExtra().GetFields()["orderId"].GetStringValue(); v != "9007199254740993" {
		t.Errorf("orderId = %v", ev.GetExtra())
	}
	f := mustDecode(t, `{"extra":{"small":17,"max":9007199254740991,"neg":-9007199254740993,"huge":123456789012345678901234567890,"inf":1e999,"frac":0.5}}`).
		GetExtra().GetFields()
	if f["small"].GetNumberValue() != 17 || f["max"].GetNumberValue() != 9007199254740991 || f["frac"].GetNumberValue() != 0.5 ||
		f["neg"].GetStringValue() != "-9007199254740993" || f["huge"].GetStringValue() != "123456789012345678901234567890" ||
		f["inf"].GetStringValue() != "1e999" {
		t.Errorf("numbers: %v", f)
	}
}

func TestTimestamps(t *testing.T) {
	want := time.Date(2026, 12, 15, 5, 47, 58, 500_000_000, time.UTC)
	for _, s := range []string{`"2026-12-15T05:47:58.5Z"`, `"2026-12-15T08:47:58.5+03:00"`, `"2026-12-15T08:47:58.5+0300"`,
		`"2026-12-15T05:47:58.5"`, `"2026-12-15 05:47:58.5"`, `1797313678.5`, `"1797313678.5"`} {
		if got, ok := parseTime([]byte(s)); !ok || !got.Equal(want) {
			t.Errorf("%s: %v %v", s, got, ok)
		}
	}
	// Not representable or certainly not meant; .NET's MinValue among them.
	for _, s := range []string{``, `null`, `{}`, `""`, `0`, `-5`, `"0001-01-01T00:00:00+03:00"`, `1797313678500000`, `1e999`, `"soon"`} {
		if got, ok := parseTime([]byte(s)); ok {
			t.Errorf("%s: accepted as %v", s, got)
		}
	}
}

func TestInferIPSetting(t *testing.T) {
	for body, want := range map[string]bool{
		`{"sdk":{"name":"sentry.javascript.browser","settings":{"infer_ip":"never"}}}`: true,
		`{"sdk":{"settings":{"infer_ip":"auto"}}}`:                                     false,
		`{"sdk":{"settings":[]},"extra":{"infer_ip":"never"}}`:                         false,
		`{}`: false,
	} {
		if got := forbidsIPInference([]byte(body)); got != want {
			t.Errorf("%s: %v", body, got)
		}
	}
}

func TestUnhandledSessions(t *testing.T) {
	_, items := fixture(t, "dotnet7-08-session.envelope")
	u, err := DecodeSession(itemOf(t, items, "session").payload, 0)
	if err != nil || u.Status != "unhandled" || u.Errors != 1 {
		t.Fatalf("session: %+v %v", u, err)
	}
	agg, err := DecodeSessionAggregates([]byte(`{"aggregates":[{"started":"2026-12-15T05:00:00Z","exited":7,"errored":2,"unhandled":3}],"attrs":{"release":"api@1.0.0"}}`), 0)
	if err != nil || len(agg) != 1 || agg[0].Errored != 5 || agg[0].Crashed != 0 {
		t.Fatalf("aggregates: %+v %v", agg, err)
	}
}
