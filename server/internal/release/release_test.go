package release

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// with returns the default manifest as JSON with one field replaced by a raw JSON value.
func with(t *testing.T, field, raw string) []byte {
	t.Helper()
	b, _ := json.Marshal(Default())
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	m[field] = json.RawMessage(raw)
	out, _ := json.Marshal(m)
	return out
}

// Test 1.
func TestDefaultParses(t *testing.T) {
	b, _ := json.Marshal(Default())
	got, err := Parse(b)
	if err != nil || got != Default() {
		t.Fatalf("got %+v, %v", got, err)
	}
}

// Tests 2 to 7: each boundary, rejected values name their field.
func TestFieldLimits(t *testing.T) {
	q := func(s string) string { return fmt.Sprintf("%q", s) }
	cases := []struct {
		field string
		bad   []string
		good  []string
	}{
		{"version", []string{q(""), q(strings.Repeat("a", 17))}, []string{q(strings.Repeat("a", 16))}},
		{"message", []string{q(strings.Repeat("a", 201))}, []string{q(strings.Repeat("a", 200))}},
		{"health_status", []string{"199", "600"}, []string{"200", "599"}},
		{"startup_delay_ms", []string{"-1", "20001"}, []string{"0", "20000"}},
		{"latency_ms", []string{"-1", "5001"}, []string{"0", "5000"}},
		{"error_rate", []string{"-0.01", "1.01"}, []string{"0", "1"}},
	}
	for _, c := range cases {
		for _, v := range c.bad {
			_, err := Parse(with(t, c.field, v))
			var fe *FieldError
			if !errors.As(err, &fe) || fe.Field != c.field || fe.Reason == "" {
				t.Errorf("%s=%.20s: want FieldError for %s, got %v", c.field, v, c.field, err)
			}
		}
		for _, v := range c.good {
			if _, err := Parse(with(t, c.field, v)); err != nil {
				t.Errorf("%s=%.20s: %v", c.field, v, err)
			}
		}
	}
}

// Test 8.
func TestUnknownField(t *testing.T) {
	_, err := Parse(with(t, "foo", "1"))
	var fe *FieldError
	if !errors.As(err, &fe) || fe.Field != "foo" {
		t.Fatalf("got %v", err)
	}
	// encoding/json would accept a mis-cased key; the manifest must not.
	_, err = Parse([]byte(`{"VERSION":"x","message":"","health_status":200,"startup_delay_ms":0,"latency_ms":0,"error_rate":0}`))
	if !errors.As(err, &fe) || fe.Field != "VERSION" {
		t.Fatalf("mis-cased key: got %v", err)
	}
}

// Test 9.
func TestWrongTypeAndTrailingData(t *testing.T) {
	_, err := Parse(with(t, "health_status", `"200"`))
	var fe *FieldError
	if !errors.As(err, &fe) || fe.Field != "health_status" {
		t.Fatalf("wrong type: got %v", err)
	}
	b, _ := json.Marshal(Default())
	for _, extra := range []string{"{}", " x", `{"a":1}`} {
		if _, err := Parse(append(b, extra...)); !errors.As(err, &fe) {
			t.Errorf("trailing %q accepted: %v", extra, err)
		}
	}
	if _, err := Parse([]byte("not json")); !errors.As(err, &fe) {
		t.Errorf("garbage accepted: %v", err)
	}
}
