package sentry_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
)

// TestUnreadableItemsAreSkipped: one bad item does not cost the rest of the
// envelope.
func TestUnreadableItemsAreSkipped(t *testing.T) {
	e := newEnv(t, 0)
	url := fmt.Sprintf("%s/api/%d/envelope/", e.Server.URL, e.Project.PublicID)
	auth := map[string]string{"X-Sentry-Auth": "Sentry sentry_key=" + e.Key}
	const id = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	good := `{"event_id":"` + id + `","exception":{"values":[{"type":"E","value":"kept"}]}}`
	out := expectOK(t, post(t, url, "application/x-sentry-envelope", "", envelope(`{"event_id":"`+id+`"}`,
		[2]string{"session", `"broken"`}, [2]string{"check_in", `{"check_in_id":"x"}`}, [2]string{"user_report", `[]`},
		[2]string{"event", good}, [2]string{"attachment", "log line"}), auth))
	if out["id"] != id {
		t.Errorf("answer: %v", out)
	}
	count := func(sql string) (n int) {
		t.Helper()
		e.Scalar(t, &n, sql)
		return n
	}
	if count(`SELECT count(*) FROM events`) != 1 || count(`SELECT count(*) FROM event_attachments`) != 1 {
		t.Error("the event and its attachment must be stored")
	}

	// The sender learns about an unreadable event, but its session counts
	// and its attachment has nothing to belong to.
	status := func(body []byte) (int, string) {
		t.Helper()
		res := post(t, url, "application/x-sentry-envelope", "", body, auth)
		defer res.Body.Close()
		msg, _ := io.ReadAll(res.Body)
		return res.StatusCode, strings.TrimSpace(string(msg))
	}
	code, msg := status(envelope(`{"event_id":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}`, [2]string{"event", `{"exception":`},
		[2]string{"session", `{"sid":"s1","init":true,"errors":1,"attrs":{"release":"kalem@9.0.0"}}`}, [2]string{"attachment", "orphan"}))
	if code != http.StatusBadRequest || !strings.Contains(msg, "invalid Sentry event JSON") {
		t.Errorf("unreadable event: %d %s", code, msg)
	}
	e.Service.SessionRecorder().Flush(context.Background(), e.DB, slog.New(slog.DiscardHandler))
	if count(`SELECT coalesce(sum(errored), 0) FROM release_sessions WHERE release = 'kalem@9.0.0'`) != 1 {
		t.Error("the session next to an unreadable event must count")
	}
	// Events without any content are refused; their files are not kept either.
	if code, _ := status(envelope(`{"event_id":"cccccccccccccccccccccccccccccccc"}`, [2]string{"event", `{"level":"error"}`},
		[2]string{"attachment", "orphan"})); code != http.StatusBadRequest {
		t.Errorf("empty event: %d", code)
	}
	if count(`SELECT count(*) FROM event_attachments`) != 1 {
		t.Error("attachments of refused events must be dropped")
	}
	if code, _ := status(envelope(`{}`, [2]string{"session", `[]`})); code != http.StatusBadRequest {
		t.Errorf("an envelope without a single readable item: %d", code)
	}
	if code, msg := status(envelope(`{}`, [2]string{"event", `{"type":"transaction","transaction":"GET /"}`})); code != http.StatusOK || msg != "{}" {
		t.Errorf("a transaction in an event item: %d %s", code, msg)
	}
}

// TestLegacyStore: old SDKs send transactions to the store endpoint too, and
// wrap the message into an object.
func TestLegacyStore(t *testing.T) {
	e := newEnv(t, 0)
	url := fmt.Sprintf("%s/api/%d/store/", e.Server.URL, e.Project.PublicID)
	auth := map[string]string{"X-Sentry-Auth": "Sentry sentry_key=" + e.Key}
	if out := expectOK(t, post(t, url, "application/json", "", []byte(`{"type":"transaction","transaction":"GET /"}`), auth)); len(out) != 0 {
		t.Errorf("a transaction has no event id: %v", out)
	}
	expectOK(t, post(t, url, "application/json", "", []byte(`{"message":{"message":"Kuyruk %s doldu","params":["rapor"]},"culprit":"app.queue","level":30}`), auth))
	ev, _ := lastEvent(t, e)
	if ev["message"].(map[string]any)["formatted"] != "Kuyruk rapor doldu" || ev["transaction"] != "app.queue" || ev["level"] != "LEVEL_WARNING" {
		t.Errorf("legacy event: %v", ev)
	}
	var n int
	if e.Scalar(t, &n, `SELECT count(*) FROM events`); n != 1 {
		t.Errorf("stored %d events, want only the message", n)
	}
}

// TestNULCharacters: PostgreSQL stores no NUL characters. They are removed
// instead of failing the event or, for sessions, every later write.
func TestNULCharacters(t *testing.T) {
	e := newEnv(t, 0)
	url := fmt.Sprintf("%s/api/%d/envelope/", e.Server.URL, e.Project.PublicID)
	auth := map[string]string{"X-Sentry-Auth": "Sentry sentry_key=" + e.Key}
	event := `{"release":"a\u0000pi@1","tags":{"k\u0000":"v\u0000"},"extra":{"k\u0000":["\u0000x"]},
	  "exception":{"values":[{"type":"class@anonymous\u0000/app/a.php:3$0","value":"a\u0000b",
	    "stacktrace":{"frames":[{"filename":"https://a.example/js/a%00b.js","function":"f\u0000","vars":{"\u0000*\u0000id":"7"}}]}}]},
	  "breadcrumbs":[{"message":"m","data":{"a":"\u0000"}}]}`
	longEnv := strings.Repeat("ş", 40) // cut in the middle of a letter at 64 bytes
	expectOK(t, post(t, url, "application/x-sentry-envelope", "", envelope(`{}`, [2]string{"event", event},
		[2]string{"feedback", `{"contexts":{"feedback":{"message":"dondu\u0000","name":"Ay\u0000şe","contact_email":"a@example.com"}}}`},
		[2]string{"check_in", `{"monitor_slug":"yedek","status":"ok","environment":"pro\u0000d","release":"a\u0000pi@1","monitor_config":{"schedule":{"type":"crontab","value":"0 3 * * *"}}}`},
		[2]string{"session", `{"sid":"s1","init":true,"attrs":{"release":"a\u0000pi@1","environment":"pro\u0000d"}}`},
		[2]string{"session", `{"sid":"s2","init":true,"attrs":{"release":"api@1","environment":"` + longEnv + `"}}`}), auth))
	ev, _ := lastEvent(t, e)
	blob, _ := json.Marshal(ev)
	if ev["release"] != "api@1" || bytes.Contains(blob, []byte(`\u0000`)) || !bytes.Contains(blob, []byte("class@anonymous/app/a.php")) {
		t.Errorf("stored event: %s", blob)
	}
	e.Service.SessionRecorder().Flush(context.Background(), e.DB, slog.New(slog.DiscardHandler))
	var started, feedback int
	e.Scalar(t, &started, `SELECT coalesce(sum(started), 0) FROM release_sessions WHERE release = 'api@1'`)
	e.Scalar(t, &feedback, `SELECT count(*) FROM user_feedback WHERE message = 'dondu' AND name = 'Ayşe'`)
	if started != 2 || feedback != 1 {
		t.Errorf("sessions %d, feedback %d", started, feedback)
	}
	if st := monitorEnv(t, e, "yedek", "prod"); st.status != "ok" {
		t.Errorf("check-in: %+v", st)
	}
	cron := fmt.Sprintf("%s/api/%d/cron/yedek/%s/?status=ok&environment=pro%%00d&release=%%00%%ff", e.Server.URL, e.Project.PublicID, e.Key)
	res := post(t, cron, "", "", nil, nil)
	res.Body.Close()
	if res.StatusCode != http.StatusAccepted {
		t.Errorf("check-in by URL: %d", res.StatusCode)
	}
}

// TestIPInferenceSetting: browser SDKs state whether the sender's address
// may be recorded as the user's.
func TestIPInferenceSetting(t *testing.T) {
	e := newEnv(t, 0)
	url := fmt.Sprintf("%s/api/%d/envelope/?sentry_key=%s", e.Server.URL, e.Project.PublicID, e.Key)
	for _, c := range []struct{ name, sdk, user, want string }{
		{"older SDK", `{"name":"sentry.javascript.browser"}`, `{}`, "127.0.0.1"},
		{"auto", `{"settings":{"infer_ip":"auto"}}`, `{}`, "127.0.0.1"},
		{"never", `{"settings":{"infer_ip":"never"}}`, `{"id":"7"}`, ""},
		{"never with a placeholder", `{"settings":{"infer_ip":"never"}}`, `{"ip_address":"{{auto}}"}`, ""},
		{"never with an explicit address", `{"settings":{"infer_ip":"never"}}`, `{"ip_address":"203.0.113.9"}`, "203.0.113.9"},
	} {
		event := `{"platform":"javascript","message":"` + c.name + `","sdk":` + c.sdk + `,"user":` + c.user + `}`
		expectOK(t, post(t, url, "text/plain", "", envelope(`{}`, [2]string{"event", event}), nil))
		ev, cols := lastEvent(t, e)
		if ev["message"].(map[string]any)["formatted"] != c.name || cols["ip"] != c.want {
			t.Errorf("%s: stored address %q, want %q", c.name, cols["ip"], c.want)
		}
	}
}
