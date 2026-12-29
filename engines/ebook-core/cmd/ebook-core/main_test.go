package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"

	"ariadne/ebook-core/internal/protocol"
)

type decodedEnvelope struct {
	OK       bool           `json:"ok"`
	Data     map[string]any `json:"data"`
	Error    *decodedError  `json:"error"`
	Warnings []string       `json:"warnings"`
	Meta     map[string]any `json:"meta"`
}

type decodedError struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details"`
}

func decodeSingleEnvelope(t *testing.T, stdout string) decodedEnvelope {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(stdout))
	var env decodedEnvelope
	if err := dec.Decode(&env); err != nil {
		t.Fatalf("stdout is not valid JSON: %v (raw=%q)", err, stdout)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		t.Fatalf("stdout must contain exactly one JSON object, trailing=%v err=%v", trailing, err)
	}
	return env
}

func TestRun(t *testing.T) {
	cases := []struct {
		name         string
		args         []string
		stdin        string
		wantExit     int
		wantOK       bool
		wantError    string
		checkDetails func(t *testing.T, env decodedEnvelope)
	}{
		{
			name:     "version with empty stdin",
			args:     []string{"version"},
			stdin:    "",
			wantExit: 0,
			wantOK:   true,
			checkDetails: func(t *testing.T, env decodedEnvelope) {
				if env.Data["engine_version"] == "" {
					t.Fatalf("engine_version must be non-empty")
				}
				if env.Data["contract_version"] != protocol.ContractVersion {
					t.Fatalf("contract_version = %v, want %q", env.Data["contract_version"], protocol.ContractVersion)
				}
				if caps, ok := env.Data["capabilities"].([]any); !ok || caps == nil {
					t.Fatalf("capabilities must be a JSON array, got %#v", env.Data["capabilities"])
				}
			},
		},
		{
			name:     "version accepts library-root flag and empty object",
			args:     []string{"--library-root", "/tmp/library", "version"},
			stdin:    `{}`,
			wantExit: 0,
			wantOK:   true,
		},
		{
			name:     "version accepts equals form",
			args:     []string{"--library-root=/tmp/library", "version"},
			stdin:    `{"library_root": "/ignored"}`,
			wantExit: 0,
			wantOK:   true,
		},
		{
			name:      "invalid stdin json",
			args:      []string{"version"},
			stdin:     `{"broken":`,
			wantExit:  2,
			wantOK:    false,
			wantError: "E_INVALID_INPUT",
		},
		{
			name:      "stdin must be object",
			args:      []string{"version"},
			stdin:     `[]`,
			wantExit:  2,
			wantOK:    false,
			wantError: "E_INVALID_INPUT",
		},
		{
			name:      "missing command",
			args:      []string{},
			stdin:     ``,
			wantExit:  2,
			wantOK:    false,
			wantError: "E_INVALID_INPUT",
		},
		{
			name:      "unknown command",
			args:      []string{"frobnicate"},
			stdin:     `{}`,
			wantExit:  2,
			wantOK:    false,
			wantError: "E_INVALID_INPUT",
			checkDetails: func(t *testing.T, env decodedEnvelope) {
				if env.Error.Details["command"] != "frobnicate" {
					t.Fatalf("details.command = %v, want frobnicate", env.Error.Details["command"])
				}
			},
		},
		{
			name:      "known command not implemented",
			args:      []string{"export"},
			stdin:     `{}`,
			wantExit:  9,
			wantOK:    false,
			wantError: "E_NOT_IMPLEMENTED",
			checkDetails: func(t *testing.T, env decodedEnvelope) {
				if env.Error.Details["command"] != "export" {
					t.Fatalf("details.command = %v, want export", env.Error.Details["command"])
				}
			},
		},
		{
			name:      "missing library root value",
			args:      []string{"--library-root"},
			stdin:     ``,
			wantExit:  2,
			wantOK:    false,
			wantError: "E_INVALID_INPUT",
		},
		{
			name:      "unknown flag",
			args:      []string{"--nope", "version"},
			stdin:     ``,
			wantExit:  2,
			wantOK:    false,
			wantError: "E_INVALID_INPUT",
		},
		{
			name:      "extra positional argument",
			args:      []string{"version", "extra"},
			stdin:     ``,
			wantExit:  2,
			wantOK:    false,
			wantError: "E_INVALID_INPUT",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout bytes.Buffer
			exitCode := run(tc.args, strings.NewReader(tc.stdin), &stdout)
			if exitCode != tc.wantExit {
				t.Fatalf("exit code = %d, want %d", exitCode, tc.wantExit)
			}
			env := decodeSingleEnvelope(t, stdout.String())
			if env.OK != tc.wantOK {
				t.Fatalf("ok = %v, want %v", env.OK, tc.wantOK)
			}
			if tc.wantOK {
				if env.Data == nil {
					t.Fatalf("success envelope missing data")
				}
				if env.Error != nil {
					t.Fatalf("success envelope must not contain error: %#v", env.Error)
				}
			} else {
				if env.Error == nil {
					t.Fatalf("failure envelope missing error")
				}
				if env.Error.Code != tc.wantError {
					t.Fatalf("error.code = %q, want %q", env.Error.Code, tc.wantError)
				}
				if env.Data != nil {
					t.Fatalf("failure envelope must not contain data")
				}
			}
			if env.Warnings == nil {
				t.Fatalf("warnings must be an array, got null")
			}
			if env.Meta["contract_version"] != protocol.ContractVersion {
				t.Fatalf("meta.contract_version = %v", env.Meta["contract_version"])
			}
			if tc.checkDetails != nil {
				tc.checkDetails(t, env)
			}
		})
	}
}

func TestRunRejectsOversizedStdin(t *testing.T) {
	var stdout bytes.Buffer
	exitCode := run([]string{"version"}, strings.NewReader(strings.Repeat(" ", maxInputBytes+1)), &stdout)
	if exitCode != 2 {
		t.Fatalf("exit code = %d, want 2", exitCode)
	}
	env := decodeSingleEnvelope(t, stdout.String())
	if env.Error == nil || env.Error.Code != "E_INVALID_INPUT" {
		t.Fatalf("error = %#v, want E_INVALID_INPUT", env.Error)
	}
}

func TestRunInitImportListWorkflow(t *testing.T) {
	root := t.TempDir() + string(os.PathSeparator) + "library"
	bookFile := t.TempDir() + string(os.PathSeparator) + "cli-book.txt"
	if err := os.WriteFile(bookFile, []byte("第一章 开始\n正文。"), 0o644); err != nil {
		t.Fatalf("write book: %v", err)
	}
	runEnvelope := func(args []string, input string) (int, decodedEnvelope) {
		t.Helper()
		var stdout bytes.Buffer
		code := run(args, strings.NewReader(input), &stdout)
		return code, decodeSingleEnvelope(t, stdout.String())
	}

	code, env := runEnvelope([]string{"--library-root", root, "init"}, `{}`)
	if code != 0 || !env.OK || env.Data["created"] != true {
		t.Fatalf("init: code=%d env=%#v", code, env)
	}
	importPayload, _ := json.Marshal(map[string]any{
		"path":     bookFile,
		"metadata": map[string]any{"title": "CLI 测试", "authors": []string{"CLI Author"}},
	})
	code, env = runEnvelope([]string{"--library-root", root, "import"}, string(importPayload))
	if code != 0 || !env.OK {
		t.Fatalf("import: code=%d env=%#v", code, env)
	}
	if env.Data["status"] != "imported" || env.Data["book_id"] != float64(1) {
		t.Fatalf("import data = %#v", env.Data)
	}
	code, env = runEnvelope([]string{"--library-root", root, "list"}, `{}`)
	if code != 0 || !env.OK || env.Data["total"] != float64(1) {
		t.Fatalf("list: code=%d env=%#v", code, env)
	}
	// stdin 中的 library_root 也可解析（无 --library-root 参数）
	code, env = runEnvelope([]string{"list"}, `{"library_root":`+mustJSONString(t, root)+`}`)
	if code != 0 || !env.OK || env.Data["total"] != float64(1) {
		t.Fatalf("list via stdin library_root: code=%d env=%#v", code, env)
	}
}

func mustJSONString(t *testing.T, v string) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return string(b)
}
