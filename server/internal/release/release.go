// Package release is the release manifest: what the editor holds and what an instance runs.
package release

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"unicode/utf8"
)

// Release is one release manifest: what the page's editor holds and what an instance runs.
type Release struct {
	Version        string  `json:"version"`
	Message        string  `json:"message"`
	HealthStatus   int     `json:"health_status"`
	StartupDelayMS int     `json:"startup_delay_ms"`
	LatencyMS      int     `json:"latency_ms"`
	ErrorRate      float64 `json:"error_rate"`
}

// FieldError names the manifest field that failed so the page can point at it.
type FieldError struct{ Field, Reason string }

func (e *FieldError) Error() string { return e.Field + ": " + e.Reason }

// Default is the manifest Blue starts with at startup and after a restart.
func Default() Release {
	return Release{Version: "1.0", Message: "Hello from version 1", HealthStatus: 200, LatencyMS: 20}
}

// jsonFields are the exact key names. encoding/json matches keys case-insensitively, so
// {"VERSION":"x"} would otherwise pass the strict decoder.
var jsonFields = map[string]bool{"version": true, "message": true, "health_status": true,
	"startup_delay_ms": true, "latency_ms": true, "error_rate": true}

// Parse decodes one strict JSON object (unknown or mis-cased fields and trailing data are
// errors) and validates it.
func Parse(b []byte) (Release, error) {
	var keys map[string]json.RawMessage
	if json.Unmarshal(b, &keys) == nil { // a syntax or type error is left to the strict decode below
		for k := range keys {
			if !jsonFields[k] {
				return Release{}, &FieldError{Field: k, Reason: "unknown field"}
			}
		}
	}
	var r Release
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return Release{}, decodeError(err)
	}
	// A second Decode that finds anything but EOF means data followed the object.
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return Release{}, &FieldError{Reason: "unexpected data after the JSON object"}
	}
	return r, r.Validate()
}

var unknownField = regexp.MustCompile(`^json: unknown field "(.*)"$`)

// decodeError turns encoding/json's errors into a FieldError with the field name when it has one.
func decodeError(err error) error {
	var te *json.UnmarshalTypeError
	if errors.As(err, &te) {
		return &FieldError{Field: te.Field, Reason: fmt.Sprintf("must be a %s, got a JSON %s", te.Type, te.Value)}
	}
	// encoding/json offers no typed error for an unknown field, only this message.
	if m := unknownField.FindStringSubmatch(err.Error()); m != nil {
		return &FieldError{Field: m[1], Reason: "unknown field"}
	}
	return &FieldError{Reason: "not valid JSON: " + err.Error()}
}

// Validate checks the limits of the brief: version 1 to 16 characters, message at most 200,
// health_status 200..599 (a real HTTP status), startup_delay_ms 0..20000, latency_ms 0..5000,
// error_rate 0..1 (a probability).
func (r Release) Validate() error {
	switch {
	case r.Version == "" || utf8.RuneCountInString(r.Version) > 16:
		return &FieldError{"version", "must be 1 to 16 characters"}
	case utf8.RuneCountInString(r.Message) > 200:
		return &FieldError{"message", "must be at most 200 characters"}
	case r.HealthStatus < 200 || r.HealthStatus > 599:
		return &FieldError{"health_status", "must be between 200 and 599"}
	case r.StartupDelayMS < 0 || r.StartupDelayMS > 20000:
		return &FieldError{"startup_delay_ms", "must be between 0 and 20000"}
	case r.LatencyMS < 0 || r.LatencyMS > 5000:
		return &FieldError{"latency_ms", "must be between 0 and 5000"}
	case r.ErrorRate < 0 || r.ErrorRate > 1:
		return &FieldError{"error_rate", "must be between 0 and 1"}
	}
	return nil
}
