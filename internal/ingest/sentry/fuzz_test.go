package sentry

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
)

// FuzzEnvelope feeds arbitrary bytes to the envelope parser and the item
// decoders: whatever a client sends, they return an error instead of
// panicking.
func FuzzEnvelope(f *testing.F) {
	files, _ := filepath.Glob(filepath.Join("testdata", "sdk", "*.envelope"))
	for _, name := range files {
		if data, err := os.ReadFile(name); err == nil {
			f.Add(data)
		}
	}
	f.Add([]byte("{}\n{\"type\":\"event\",\"length\":2}\n{}\n"))
	f.Add([]byte("{\"event_id\":\"9ec79c33ec9942ab8353589fcb2e04dc\"}\n{\"type\":\"attachment\",\"length\":3}\nabc"))
	f.Add([]byte("{}\n{\"type\":\"log\"}\n{\"items\":[{\"timestamp\":1,\"body\":\"x\",\"attributes\":{\"a\":{\"value\":[1,{}]}}}]}\n"))
	f.Add([]byte("{}\n{\"type\":\"otel_log\"}\n{\"body\":{\"string_value\":\"x\"},\"attributes\":[{\"key\":\"a\",\"value\":{\"int_value\":\"1\"}}]}\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		_, items, err := parseEnvelope(data)
		if err != nil {
			return
		}
		for _, it := range items {
			decodeItem(it)
		}
	})
}

// FuzzDecodeEvent feeds arbitrary JSON to the event decoder; every event it
// returns can be stored.
func FuzzDecodeEvent(f *testing.F) {
	files, _ := filepath.Glob(filepath.Join("testdata", "sdk", "*.envelope"))
	for _, name := range files {
		data, err := os.ReadFile(name)
		if err != nil {
			continue
		}
		if _, items, err := parseEnvelope(data); err == nil {
			for _, it := range items {
				if it.typ == "event" || it.typ == "transaction" {
					f.Add(it.payload)
				}
			}
		}
	}
	f.Add([]byte(`{"exception":{"values":[{"type":"E","value":"v","stacktrace":{"frames":[{"lineno":-1}]}}]}}`))
	f.Add([]byte(`{"message":{"message":"%s {0}","params":[1,{}]},"timestamp":"0001-01-01T00:00:00+03:00","extra":{"n":1e999}}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		ev, err := Decode(data)
		if err != nil {
			return
		}
		// Events are stored as JSON, which refuses what protobuf cannot
		// represent (years after 9999, infinite numbers, invalid UTF-8).
		if _, err := protojson.Marshal(ev); err != nil {
			t.Fatalf("a decoded event cannot be stored: %v", err)
		}
	})
}

// decodeItem runs the decoder of an item's type.
func decodeItem(it item) {
	const drift = time.Hour
	switch it.typ {
	case "event":
		_, _ = Decode(it.payload)
	case "feedback":
		_, _ = DecodeFeedback(it.payload, drift)
	case "user_report":
		_, _ = DecodeUserReport(it.payload)
	case "session":
		_, _ = DecodeSession(it.payload, drift)
	case "sessions":
		_, _ = DecodeSessionAggregates(it.payload, drift)
	case "check_in":
		_, _ = DecodeCheckIn(it.payload, drift)
	default:
		_, _ = new(traceItems).add(it, drift)
	}
}
