package serve

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func postJSON(t *testing.T, url, body string) (int, map[string]any) {
	t.Helper()
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("post %s: %v", url, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var env map[string]any
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("invalid json response %q: %v", string(raw), err)
	}
	return resp.StatusCode, env
}

func TestRPCHandlerReusesEnvelopeAndStore(t *testing.T) {
	root := t.TempDir()
	srv, err := New(root)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// version 成功信封
	status, env := postJSON(t, ts.URL+"/rpc/version", `{}`)
	if status != 200 || env["ok"] != true {
		t.Fatalf("version: status=%d env=%v", status, env)
	}
	meta, _ := env["meta"].(map[string]any)
	if meta["engine_version"] == "" || meta["contract_version"] != "1" {
		t.Fatalf("unexpected meta: %v", meta)
	}

	// list 复用同一个 Store 与 schema
	status, env = postJSON(t, ts.URL+"/rpc/list", `{"limit":10}`)
	if status != 200 || env["ok"] != true {
		t.Fatalf("list: status=%d env=%v", status, env)
	}
	f2, _ := env["data"].(map[string]any)
	if f2["total"] != float64(0) {
		t.Fatalf("expected empty library, got %v", f2)
	}

	// 非法 JSON 请求体
	status, env = postJSON(t, ts.URL+"/rpc/list", `not-json`)
	if status != 200 || env["ok"] != false {
		t.Fatalf("malformed: status=%d env=%v", status, env)
	}
	errObj, _ := env["error"].(map[string]any)
	if errObj["code"] != "E_INVALID_INPUT" {
		t.Fatalf("malformed error code = %v", errObj)
	}

	// 未知命令返回错误信封而不是崩溃
	status, env = postJSON(t, ts.URL+"/rpc/unknown", `{}`)
	if status != 200 || env["ok"] != false {
		t.Fatalf("unknown: status=%d env=%v", status, env)
	}

	// 仅允许 POST
	resp, err := http.Get(ts.URL + "/rpc/version")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405, got %d", resp.StatusCode)
	}
}

func TestRunPrintsAddressOnFirstLineAndServes(t *testing.T) {
	root := t.TempDir()
	pr, pw := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() { errCh <- Run(ctx, "127.0.0.1:0", root, pw) }()

	lineCh := make(chan string, 1)
	go func() {
		br := bufio.NewReader(pr)
		line, _ := br.ReadString('\n')
		lineCh <- line
	}()
	var addr string
	select {
	case line := <-lineCh:
		addr = strings.TrimSpace(line)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for serve address")
	}
	if !strings.Contains(addr, "127.0.0.1:") {
		t.Fatalf("unexpected address line: %q", addr)
	}

	status, env := postJSON(t, "http://"+addr+"/rpc/version", `{}`)
	if status != 200 || env["ok"] != true {
		t.Fatalf("version via Run: status=%d env=%v", status, env)
	}
	// 空 body 等价于 {}
	resp, err := http.Post("http://"+addr+"/rpc/list", "application/json", bytes.NewReader(nil))
	if err != nil {
		t.Fatalf("empty body post: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("empty body status=%d", resp.StatusCode)
	}

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Run returned error after cancel: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not stop after context cancel")
	}
	_ = pr.Close()
}
