package sentry

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
)

// Sentry's own ingest (Relay) accepts events whose fields have unexpected
// types: it drops the value that does not fit and keeps the rest. SDKs rely
// on that. PHP sends empty objects as [], Python sends logging arguments as
// an object, and applications put numbers where text is expected. The types
// below convert what can be converted and never fail, so that one odd field
// does not cost the whole event.

var errNotObject = errors.New("expected a JSON object")

// unmarshalObject decodes a JSON object into v. Fields whose type does not
// match stay empty; only malformed JSON and other values than objects are
// errors.
func unmarshalObject(data []byte, v any) error {
	if data = bytes.TrimSpace(data); len(data) == 0 || data[0] != '{' {
		if len(data) > 0 && !json.Valid(data) {
			return errors.New("malformed JSON")
		}
		return errNotObject
	}
	return unmarshal(data, v)
}

// unmarshal decodes JSON into v and skips values of an unexpected type.
func unmarshal(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	// encoding/json fills everything else before it reports a type mismatch.
	var mismatch *json.UnmarshalTypeError
	if err := dec.Decode(v); err != nil && !errors.As(err, &mismatch) {
		return err
	}
	return nil
}

// text is a string field that also takes numbers and booleans. Objects,
// arrays and null leave it empty.
type text string

// UnmarshalJSON implements json.Unmarshaler.
func (t *text) UnmarshalJSON(raw []byte) error {
	*t = ""
	switch raw = bytes.TrimSpace(raw); {
	case len(raw) == 0 || string(raw) == "null" || raw[0] == '{' || raw[0] == '[':
	case raw[0] == '"':
		*t = text(rawString(raw))
	default:
		*t = text(raw)
	}
	return nil
}

// jsonText is text that keeps objects and arrays as JSON, for fields that
// carry free-form content such as exception values.
type jsonText string

// UnmarshalJSON implements json.Unmarshaler.
func (t *jsonText) UnmarshalJSON(raw []byte) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) > 0 && (raw[0] == '{' || raw[0] == '[') {
		*t = jsonText(strings.ToValidUTF8(string(raw), "�"))
		return nil
	}
	var s text
	_ = s.UnmarshalJSON(raw)
	*t = jsonText(s)
	return nil
}

// flag is an optional boolean. Anything but a boolean (or its text form)
// counts as absent.
type flag struct{ set, value bool }

// UnmarshalJSON implements json.Unmarshaler.
func (f *flag) UnmarshalJSON(raw []byte) error {
	var s text
	_ = s.UnmarshalJSON(raw)
	switch strings.ToLower(string(s)) {
	case "true":
		*f = flag{true, true}
	case "false":
		*f = flag{true, false}
	default:
		*f = flag{}
	}
	return nil
}

func (f flag) ptr() *bool {
	if !f.set {
		return nil
	}
	return &f.value
}

// integer is an optional whole number, also given as text ("12", "0x1f") or
// with a fraction. Anything else counts as absent.
type integer struct {
	set   bool
	value int64
}

// UnmarshalJSON implements json.Unmarshaler.
func (n *integer) UnmarshalJSON(raw []byte) error {
	*n = integer{}
	var t text
	_ = t.UnmarshalJSON(raw)
	s := strings.ToLower(strings.TrimSpace(string(t)))
	if hex, ok := strings.CutPrefix(s, "0x"); ok {
		if i, err := strconv.ParseInt(hex, 16, 64); err == nil {
			*n = integer{true, i}
		}
	} else if i, err := strconv.ParseInt(s, 10, 64); err == nil {
		*n = integer{true, i}
	} else if f, err := strconv.ParseFloat(s, 64); err == nil && math.Abs(f) < 1<<62 {
		*n = integer{true, int64(f)}
	}
	return nil
}

// positive returns the number, or 0 when it is absent or negative.
func (n integer) positive() int64 { return max(n.value, 0) }

func (n integer) int32Ptr() *int32 {
	if !n.set || int64(int32(n.value)) != n.value {
		return nil
	}
	v := int32(n.value)
	return &v
}

func stringsOf(list []text) []string {
	if len(list) == 0 {
		return nil
	}
	out := make([]string, len(list))
	for i, t := range list {
		out[i] = string(t)
	}
	return out
}
