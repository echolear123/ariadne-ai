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

	"ariadne/ebook-core/internal/apperr"
	_ "ariadne/ebook-core/internal/codec"
	"ariadne/ebook-core/internal/commands"
	"ariadne/ebook-core/internal/protocol"
)

const maxInputBytes = 1 << 20 // stdin JSON 上限 1 MiB

type parsedArgs struct {
	libraryRoot string
	command     string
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
		libraryRoot = strings.TrimSpace(os.Getenv("ARIADNE_LIBRARY_ROOT"))
	}
	if libraryRoot == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return writeFailure(stdout, "E_IO", "failed to determine working directory", map[string]any{"error": err.Error()})
		}
		libraryRoot = filepath.Join(cwd, "library")
	}

	data, warnings, execErr := commands.Execute(context.Background(), libraryRoot, parsed.command, trimmed)
	if execErr != nil {
		ae := apperr.From(execErr)
		return writeFailure(stdout, ae.Code, ae.Message, ae.Details)
	}
	if err := protocol.Write(stdout, protocol.OKWithWarnings(data, warnings)); err != nil {
		return protocol.ExitCode("E_INTERNAL")
	}
	return 0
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
	return out, nil
}

func writeFailure(stdout io.Writer, code, message string, details map[string]any) int {
	if err := protocol.Write(stdout, protocol.Fail(code, message, details)); err != nil {
		return protocol.ExitCode("E_INTERNAL")
	}
	return protocol.ExitCode(code)
}
