// Package serve 提供 ebook-core 常驻 HTTP RPC 服务。
// 复用与 CLI 完全一致的 JSON 信封与命令处理器，同时复用 Store 连接与 reader LRU 缓存。
package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/commands"
	"ariadne/ebook-core/internal/protocol"
	"ariadne/ebook-core/internal/store"
)

const maxInputBytes = 1 << 20 // 与 CLI stdin 上限一致：1 MiB

// Server 持有常驻 Store（SQLite 连接池 + reader LRU）。
type Server struct {
	root  string
	store *store.Store
}

// New 打开书库并执行一次 schema 迁移；后续 RPC 请求复用该 Store。
func New(libraryRoot string) (*Server, error) {
	s, err := store.Open(libraryRoot)
	if err != nil {
		return nil, err
	}
	return &Server{root: s.Root, store: s}, nil
}

// Close 关闭底层 SQLite 连接。
func (s *Server) Close() error {
	if s == nil || s.store == nil {
		return nil
	}
	return s.store.Close()
}

// Handler 返回 HTTP handler，暴露 POST /rpc/<command>。
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/rpc/", s.handleRPC)
	return mux
}

func (s *Server) handleRPC(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if r.Method != http.MethodPost {
		env := protocol.Fail("E_INVALID_INPUT", "method not allowed", map[string]any{"method": r.Method})
		w.WriteHeader(http.StatusMethodNotAllowed)
		_ = protocol.Write(w, env)
		return
	}
	command := strings.TrimPrefix(r.URL.Path, "/rpc/")
	if command == "" || strings.Contains(command, "/") {
		env := protocol.Fail("E_INVALID_INPUT", "invalid rpc path", map[string]any{"path": r.URL.Path})
		w.WriteHeader(http.StatusNotFound)
		_ = protocol.Write(w, env)
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxInputBytes+1))
	if err != nil {
		env := protocol.Fail("E_IO", "failed to read request body", map[string]any{"error": err.Error()})
		_ = protocol.Write(w, env)
		return
	}
	if len(raw) > maxInputBytes {
		env := protocol.Fail("E_INVALID_INPUT", "request body exceeds 1 MiB limit", map[string]any{"limit_bytes": maxInputBytes})
		_ = protocol.Write(w, env)
		return
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		trimmed = []byte("{}")
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &payload); err != nil || payload == nil {
		env := protocol.Fail("E_INVALID_INPUT", "request body must be a single JSON object", map[string]any{})
		_ = protocol.Write(w, env)
		return
	}

	start := time.Now()
	data, warnings, execErr := commands.ExecuteWithStore(r.Context(), s.store, s.root, command, trimmed)
	elapsed := time.Since(start).Milliseconds()
	if execErr != nil {
		ae := apperr.From(execErr)
		env := protocol.Fail(ae.Code, ae.Message, ae.Details)
		env.Meta.ElapsedMS = elapsed
		_ = protocol.Write(w, env)
		return
	}
	env := protocol.OKWithWarnings(data, warnings)
	env.Meta.ElapsedMS = elapsed
	_ = protocol.Write(w, env)
}

// Run 启动常驻服务并把实际监听地址作为 stdout 首行输出。
func Run(ctx context.Context, addr, libraryRoot string, ready io.Writer) error {
	if strings.TrimSpace(addr) == "" {
		addr = "127.0.0.1:0"
	}
	s, err := New(libraryRoot)
	if err != nil {
		return err
	}
	defer s.Close()

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	if ready != nil {
		if _, err := fmt.Fprintln(ready, ln.Addr().String()); err != nil {
			_ = ln.Close()
			return err
		}
		if f, ok := ready.(interface{ Sync() error }); ok {
			_ = f.Sync()
		}
	}

	httpSrv := &http.Server{Handler: s.Handler()}
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = httpSrv.Shutdown(shutdownCtx)
		case <-done:
		}
	}()
	err = httpSrv.Serve(ln)
	close(done)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
