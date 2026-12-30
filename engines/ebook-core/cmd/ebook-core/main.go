// ebook-core 是 Ariadne Library 的 Go 核心引擎入口。
//
// 调用约定与 JSON 信封见 docs/ebook_contract.md 第 5 节。
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ariadne/ebook-core/internal/apperr"
	_ "ariadne/ebook-core/internal/codec"
	"ariadne/ebook-core/internal/commands"
	"ariadne/ebook-core/internal/protocol"
	"ariadne/ebook-core/internal/serve"
)

const maxInputBytes = 1 << 20 // stdin JSON 上限 1 MiB

type parsedArgs struct {
	libraryRoot string
	command     string
	addr        string
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout))
}

// run 是可测试的入口：返回进程退出码，stdout 只写一个 JSON 信封。
func run(args []string, stdin io.Reader, stdout io.Writer) int {
	parsed, err := parseArgs(args)
	if err != nil {
		return writeFailure(stdout, "E_INVALID_INPUT", err.Error(), map[string]any{"args": args})
	}

	if parsed.command == "serve" {
		root, rerr := resolveLibraryRoot(parsed.libraryRoot)
		if rerr != nil {
			return writeFailure(stdout, "E_IO", rerr.Error(), map[string]any{})
		}
		if err := serve.Run(context.Background(), parsed.addr, root, stdout); err != nil {
			fmt.Fprintln(os.Stderr, "ebook-core serve error:", err)
			return 1
		}
		return 0
	}

	raw, err := io.ReadAll(io.LimitReader(stdin, maxInputBytes+1))
	if err != nil {
		return writeFailure(stdout, "E_IO", "failed to read stdin", map[string]any{"error": err.Error()})
	}
	if len(raw) > maxInputBytes {
		return writeFailure(stdout, "E_INVALID_INPUT", "stdin exceeds 1 MiB limit", map[string]any{"limit_bytes": maxInputBytes})
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		trimmed = []byte("{}")
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &payload); err != nil || payload == nil {
		return writeFailure(stdout, "E_INVALID_INPUT", "stdin must be a single JSON object", map[string]any{})
	}

	libraryRoot := parsed.libraryRoot
	if libraryRoot == "" {
		if rawRoot, ok := payload["library_root"]; ok {
			var root string
			if err := json.Unmarshal(rawRoot, &root); err != nil {
				return writeFailure(stdout, "E_INVALID_INPUT", "library_root must be a string", map[string]any{})
			}
			libraryRoot = strings.TrimSpace(root)
		}
	}
	if libraryRoot == "" {
		resolved, rerr := resolveLibraryRoot("")
		if rerr != nil {
			return writeFailure(stdout, "E_IO", rerr.Error(), map[string]any{})
		}
		libraryRoot = resolved
	}

	start := time.Now()
	data, warnings, execErr := commands.Execute(context.Background(), libraryRoot, parsed.command, trimmed)
	elapsed := time.Since(start).Milliseconds()
	if execErr != nil {
		ae := apperr.From(execErr)
		env := protocol.Fail(ae.Code, ae.Message, ae.Details)
		env.Meta.ElapsedMS = elapsed
		_ = protocol.Write(stdout, env)
		return protocol.ExitCode(ae.Code)
	}
	env := protocol.OKWithWarnings(data, warnings)
	env.Meta.ElapsedMS = elapsed
	if err := protocol.Write(stdout, env); err != nil {
		return protocol.ExitCode("E_INTERNAL")
	}
	return 0
}

func resolveLibraryRoot(flagRoot string) (string, error) {
	root := strings.TrimSpace(flagRoot)
	if root == "" {
		root = strings.TrimSpace(os.Getenv("ARIADNE_LIBRARY_ROOT"))
	}
	if root == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return "", fmt.Errorf("failed to determine working directory: %w", err)
		}
		root = filepath.Join(cwd, "library")
	}
	return root, nil
}

// parseArgs 解析 [--library-root <dir>] <command>。
func parseArgs(args []string) (parsedArgs, error) {
	var out parsedArgs
	for i := 0; i < len(args); {
		arg := args[i]
		switch {
		case arg == "--library-root":
			if i+1 >= len(args) || args[i+1] == "" {
				return out, fmt.Errorf("--library-root requires a non-empty value")
			}
			if out.libraryRoot != "" {
				return out, fmt.Errorf("--library-root specified more than once")
			}
			out.libraryRoot = args[i+1]
			i += 2
		case strings.HasPrefix(arg, "--library-root="):
			value := strings.TrimPrefix(arg, "--library-root=")
			if value == "" {
				return out, fmt.Errorf("--library-root requires a non-empty value")
			}
			if out.libraryRoot != "" {
				return out, fmt.Errorf("--library-root specified more than once")
			}
			out.libraryRoot = value
			i++
		case arg == "--addr":
			if i+1 >= len(args) || args[i+1] == "" {
				return out, fmt.Errorf("--addr requires a non-empty value")
			}
			if out.addr != "" {
				return out, fmt.Errorf("--addr specified more than once")
			}
			out.addr = args[i+1]
			i += 2
		case strings.HasPrefix(arg, "--addr="):
			value := strings.TrimPrefix(arg, "--addr=")
			if value == "" {
				return out, fmt.Errorf("--addr requires a non-empty value")
			}
			if out.addr != "" {
				return out, fmt.Errorf("--addr specified more than once")
			}
			out.addr = value
			i++
		case strings.HasPrefix(arg, "-"):
			return out, fmt.Errorf("unknown flag: %s", arg)
		default:
			if out.command != "" {
				return out, fmt.Errorf("unexpected argument: %s", arg)
			}
			out.command = arg
			i++
		}
	}
	if out.command == "" {
		return out, fmt.Errorf("missing command")
	}
	if out.addr != "" && out.command != "serve" {
		return out, fmt.Errorf("--addr is only supported by the serve command")
	}
	if out.command == "serve" && out.addr == "" {
		out.addr = "127.0.0.1:0"
	}
	return out, nil
}

func writeFailure(stdout io.Writer, code, message string, details map[string]any) int {
	if err := protocol.Write(stdout, protocol.Fail(code, message, details)); err != nil {
		return protocol.ExitCode("E_INTERNAL")
	}
	return protocol.ExitCode(code)
}
