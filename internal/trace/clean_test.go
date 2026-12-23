package trace

import (
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mcihad/kentos-izci/internal/ingest"
)

func TestMaskSQL(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"SELECT * FROM citizens WHERE tc = '12345678901' AND age > 30", "SELECT * FROM citizens WHERE tc = ? AND age > ?"},
		{"select a from t where id = $1 and b = @p0 and c = :name", "select a from t where id = $1 and b = @p0 and c = :name"},
		{"SELECT 'it''s', 'a\\'b', x", "SELECT ?, x"},
		{"SELECT \"Ad Soyad\" FROM \"Table1\" t1", "SELECT \"Ad Soyad\" FROM \"Table1\" t1"},
		{"INSERT INTO t (a, b) VALUES (1, 'x'), (2, 'y'),\n (3, 'z')", "INSERT INTO t (a, b) VALUES (?)"},
		{"SELECT 1 -- user 12345678901\nFROM t /* secret 99 */ WHERE a IN (1,2,3)", "SELECT ? FROM t WHERE a IN (?)"},
		{"SELECT $$secret 123$$, $q$other$q$ FROM t2", "SELECT ? FROM t2"},
		{"SELECT -1.5e10, 0xFF, col1", "SELECT -?, col1"},
		{"UPDATE t SET a = 'never closed", "UPDATE t SET a = ?"},
		{"SELECT şehir FROM iller WHERE ad = 'Sivas'", "SELECT şehir FROM iller WHERE ad = ?"},
		{"", ""},
	} {
		if got := maskSQL(tc.in, false); got != tc.want {
			t.Errorf("maskSQL(%q)\n got %q\nwant %q", tc.in, got, tc.want)
		}
	}
}

func TestMaskSQLOfMySQL(t *testing.T) {
	c := cleaner{scrub: ingest.NewScrubber(nil, nil)}
	s := &Span{Op: "db.query", Name: "SELECT `ad` FROM t WHERE ad = \"Ayşe\"", Attributes: map[string]any{"db.system": "mysql"}}
	if c.span(s); s.Name != "SELECT `ad` FROM t WHERE ad = ?" {
		t.Errorf("name %q", s.Name)
	}
}

func FuzzMaskSQL(f *testing.F) {
	f.Add("SELECT 'a' FROM $x$ b")
	f.Add("$1$2$$")
	f.Fuzz(func(t *testing.T, q string) {
		out := maskSQL(q, false)
		if strings.Contains(out, "'") {
			t.Fatalf("a quoted text is left in %q", out)
		}
	})
}

func TestReplaceIdentifiers(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"GET /api/orders/42", "GET /api/orders/{id}"},
		{"GET /api/orders/42/lines/7", "GET /api/orders/{id}/lines/{id}"},
		{"GET /files/550e8400-e29b-41d4-a716-446655440000/raw", "GET /files/{id}/raw"},
		{"GET /t/0123456789abcdef0123", "GET /t/{id}"},
		{"GET /v2/users", "GET /v2/users"},
		{"GET /izmir/su-kesintisi", "GET /izmir/su-kesintisi"},
		{"GET /token/aZ81kd02mvTq4pLx9QeR", "GET /token/{id}"},
		{"nightly-report 42", "nightly-report 42"},
		{"GET /", "GET /"},
	} {
		if got := replaceIdentifiers(tc.in); got != tc.want {
			t.Errorf("replaceIdentifiers(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCleanSpan(t *testing.T) {
	c := cleaner{scrub: ingest.NewScrubber(nil, nil)}
	s := &Span{Name: "GET https://user:pw@api.example.com/pay?token=abc#x", Op: "HTTP.Client", Attributes: map[string]any{
		"user.email": "a@example.com", "client.address": "203.0.113.7", "url.full": "https://u:p@h.example/p?token=abc&page=2",
		"db.query.text": "SELECT * FROM t WHERE a = 'x'", "http.request.header.authorization": "Bearer abc", "password": "x",
		"device.model": "M5", "sentry.sdk.name": "x", "http.response.status_code": int64(200), "big": int64(1) << 60,
		"list": []any{"a", int64(1), []any{"nested"}, nil}, "nothing": nil, "order.kind": "water"}}
	c.span(s)
	if s.Name != "GET https://api.example.com/pay" || s.Op != "http.client" {
		t.Errorf("name %q op %q", s.Name, s.Op)
	}
	want := map[string]any{"http.request.header.authorization": ingest.Filtered, "password": ingest.Filtered,
		"db.query.text": "SELECT * FROM t WHERE a = ?", "http.response.status_code": int64(200), "big": "1152921504606846976", "order.kind": "water"}
	for k, v := range want {
		if s.Attributes[k] != v {
			t.Errorf("%s = %v, want %v", k, s.Attributes[k], v)
		}
	}
	for _, k := range []string{"user.email", "client.address", "device.model", "sentry.sdk.name", "nothing"} {
		if v, ok := s.Attributes[k]; ok {
			t.Errorf("%s is kept: %v", k, v)
		}
	}
	if u, _ := s.Attributes["url.full"].(string); strings.Contains(u, "abc") || strings.Contains(u, "u:p") || !strings.Contains(u, "page=2") {
		t.Errorf("url.full = %q", u)
	}
	if l, _ := s.Attributes["list"].([]any); len(l) != 2 {
		t.Errorf("list = %v", s.Attributes["list"])
	}
}

// Sentry SDKs send bound values, bodies and prompts unless they are told not
// to; none of them may be kept beside the masked query.
func TestCleanDropsContent(t *testing.T) {
	c := cleaner{scrub: ingest.NewScrubber(nil, nil)}
	in := func() map[string]any {
		return map[string]any{"db.query.text": "SELECT * FROM t WHERE ad = $1", "db.query.parameter.0": "Ayşe Yılmaz", "db.query.parameter.ad": "Ayşe Yılmaz",
			"db.operation.parameter.ad": "Ayşe Yılmaz", "db.sql.bindings": []any{"Ayşe Yılmaz"}, "db.params": "Ayşe Yılmaz",
			"http.request.body.data": `{"ad":"Ayşe Yılmaz"}`, "http.response.body.data": `{"ad":"Ayşe Yılmaz"}`, "http.request.body.size": int64(20),
			"gen_ai.input.messages": "Ayşe Yılmaz", "gen_ai.tool.call.arguments": "Ayşe Yılmaz", "gen_ai.usage.input_tokens": int64(12),
			"db.response.returned_rows": int64(1)}
	}
	s := &Span{Op: "db", Name: "SELECT * FROM t WHERE ad = $1", Attributes: in(), Events: []Event{{Name: "e", Attributes: in()}}}
	c.span(s)
	l := &Log{Body: "x", Attributes: in()}
	c.log(l)
	for where, got := range map[string]map[string]any{"span": s.Attributes, "event": s.Events[0].Attributes, "log": l.Attributes} {
		keys := slices.Sorted(maps.Keys(got))
		want := []string{"db.query.text", "db.response.returned_rows", "gen_ai.usage.input_tokens", "http.request.body.size"}
		if !slices.Equal(keys, want) {
			t.Errorf("%s keeps %q, want %q", where, keys, want)
		}
	}
}

func TestQuantile(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	buckets := make([]int64, Buckets)
	var all []time.Duration
	var longest time.Duration
	for range 20_000 {
		d := time.Duration(r.ExpFloat64() * float64(120*time.Millisecond))
		all, longest = append(all, d), max(longest, d)
		buckets[BucketOf(d)]++
	}
	slices.Sort(all)
	for _, q := range []float64{.5, .75, .95, .99} {
		exact, got := all[int(q*float64(len(all)))], Quantile(buckets, q, longest)
		if ratio := float64(got) / float64(exact); ratio < .9 || ratio > 1.1 {
			t.Errorf("p%v = %v, exactly %v", q*100, got, exact)
		}
	}
	if got := Quantile(make([]int64, Buckets), .5, 0); got != 0 {
		t.Errorf("without requests: %v", got)
	}
	last := make([]int64, Buckets)
	last[BucketOf(3*time.Hour)] = 1
	if got := Quantile(last, .95, 3*time.Hour); got != 3*time.Hour {
		t.Errorf("last bucket: %v", got)
	}
	if BucketOf(0) != 0 || BucketOf(time.Millisecond) != 0 || BucketOf(time.Millisecond+time.Microsecond) != 1 {
		t.Error("bucket bounds")
	}
}

func TestIsFailure(t *testing.T) {
	for _, c := range []struct {
		status  Status
		message string
		http    int
		want    bool
	}{
		{StatusUnset, "", 200, false},
		{StatusError, "", 503, true},
		{StatusUnset, "", 500, true},
		{StatusError, "internal_error", 404, false},
		{StatusError, "not_found", 0, false},
		{StatusError, "timeout talking to the database", 0, true},
		// Sentry's .NET SDK after an unhandled exception.
		{StatusError, "internal_error", 200, true},
		{StatusError, "cancelled", 200, false},
	} {
		if got := IsFailure(c.status, c.message, c.http); got != c.want {
			t.Errorf("IsFailure(%v, %q, %d) = %v", c.status, c.message, c.http, got)
		}
	}
}

func TestParseIDs(t *testing.T) {
	if id, ok := ParseID("CC5C69AD741843FF8DD9003082ABF43A"); !ok || id.String() != "cc5c69ad741843ff8dd9003082abf43a" {
		t.Error("upper case trace id")
	}
	if id, ok := ParseID("cc5c69ad-7418-43ff-8dd9-003082abf43a"); !ok || id.String() != "cc5c69ad741843ff8dd9003082abf43a" {
		t.Error("trace id with dashes")
	}
	for _, s := range []string{"", "xyz", strings.Repeat("0", 32), strings.Repeat("g", 32)} {
		if _, ok := ParseID(s); ok {
			t.Errorf("trace id %q accepted", s)
		}
	}
	if _, ok := ParseSpanID("0000000000000000"); ok {
		t.Error("zero span id accepted")
	}
}

func TestSampled(t *testing.T) {
	n := 0
	for range 20_000 {
		var id ID
		for i := range id {
			id[i] = byte(rand.IntN(256))
		}
		if Sampled(id, 5) {
			n++
		}
		if Sampled(id, 0) || !Sampled(id, 100) {
			t.Fatal("0 and 100 percent must be exact")
		}
	}
	if n < 800 || n > 1200 {
		t.Errorf("%d of 20000 sampled at 5 percent", n)
	}
}
