package protocol

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestSuccessEnvelopeJSON(t *testing.T) {
	var buf bytes.Buffer
	if err := Write(&buf, OK(map[string]any{"x": "<tag>"})); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	if !strings.HasSuffix(buf.String(), "\n") {
		t.Fatalf("envelope must end with newline, got %q", buf.String())
	}
	if strings.Contains(buf.String(), `\u003c`) {
		t.Fatalf("Write() must not escape HTML characters: %s", buf.String())
	}

	var decoded map[string]any
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatalf("stdout is not valid JSON: %v", err)
	}
	if decoded["ok"] != true {
		t.Fatalf("ok = %v, want true", decoded["ok"])
	}
	if _, ok := decoded["data"]; !ok {
		t.Fatalf("success envelope missing data field")
	}
	if _, ok := decoded["error"]; ok {
		t.Fatalf("success envelope must not contain error field")
	}
	warnings, ok := decoded["warnings"].([]any)
	if !ok || len(warnings) != 0 {
		t.Fatalf("warnings = %#v, want empty array", decoded["warnings"])
	}
	meta, ok := decoded["meta"].(map[string]any)
	if !ok {
		t.Fatalf("meta missing or wrong type")
	}
	if meta["contract_version"] != ContractVersion {
		t.Fatalf("contract_version = %v, want %q", meta["contract_version"], ContractVersion)
	}
	if meta["engine_version"] != EngineVersion {
		t.Fatalf("engine_version = %v, want %q", meta["engine_version"], EngineVersion)
	}
}

func TestFailureEnvelopeJSON(t *testing.T) {
	cases := []struct {
		name    string
		details map[string]any
	}{
		{name: "nil details becomes empty object", details: nil},
		{name: "details preserved", details: map[string]any{"command": "init"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := Write(&buf, Fail("E_INVALID_INPUT", "bad input", tc.details)); err != nil {
				t.Fatalf("Write() error = %v", err)
			}
			var decoded map[string]any
			if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
				t.Fatalf("stdout is not valid JSON: %v", err)
			}
			if decoded["ok"] != false {
				t.Fatalf("ok = %v, want false", decoded["ok"])
			}
			if _, ok := decoded["data"]; ok {
				t.Fatalf("failure envelope must not contain data field")
			}
			errBody, ok := decoded["error"].(map[string]any)
			if !ok {
				t.Fatalf("error missing or wrong type")
			}
			if errBody["code"] != "E_INVALID_INPUT" || errBody["message"] != "bad input" {
				t.Fatalf("unexpected error body: %#v", errBody)
			}
			if _, ok := errBody["details"].(map[string]any); !ok {
				t.Fatalf("error.details must be an object, got %#v", errBody["details"])
			}
			if _, ok := decoded["warnings"].([]any); !ok {
				t.Fatalf("warnings must be array, got %#v", decoded["warnings"])
			}
		})
	}
}

func TestExitCodeTable(t *testing.T) {
	cases := []struct {
		code string
		want int
	}{
		{code: "", want: 0},
		{code: "E_INTERNAL", want: 1},
		{code: "E_INVALID_INPUT", want: 2},
		{code: "E_NOT_FOUND", want: 3},
		{code: "E_DUPLICATE", want: 4},
		{code: "E_CONFLICT", want: 4},
		{code: "E_UNSUPPORTED_FORMAT", want: 5},
		{code: "E_PARSE_FAILED", want: 6},
		{code: "E_DB", want: 7},
		{code: "E_IO", want: 8},
		{code: "E_NOT_IMPLEMENTED", want: 9},
		{code: "E_WHATEVER", want: 1},
	}
	for _, tc := range cases {
		t.Run(tc.code, func(t *testing.T) {
			if got := ExitCode(tc.code); got != tc.want {
				t.Fatalf("ExitCode(%q) = %d, want %d", tc.code, got, tc.want)
			}
		})
	}
}
