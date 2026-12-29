// Package protocol 定义 ebook-core CLI 的严格 JSON 信封与错误码/退出码映射。
//
// 契约见 docs/ebook_contract.md 第 5 节。stdout 只能输出一个 JSON 对象，
// 诊断日志只能写 stderr。
package protocol

import (
	"encoding/json"
	"io"
)

const (
	// ContractVersion 与 docs/ebook_contract.md 的 contract_version 保持一致。
	ContractVersion = "1"
	// EngineVersion 是当前二进制版本；Phase 1 起随发布更新。
	EngineVersion = "0.1.0-dev"
)

// Meta 是信封中恒定存在的元信息。
type Meta struct {
	EngineVersion   string `json:"engine_version"`
	ContractVersion string `json:"contract_version"`
	ElapsedMS       int64  `json:"elapsed_ms,omitempty"`
}

// ErrorBody 描述失败信封中的结构化错误。
type ErrorBody struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details"`
}

// Success 是成功响应信封：ok=true，必有 data/warnings/meta。
type Success struct {
	OK       bool     `json:"ok"`
	Data     any      `json:"data"`
	Warnings []string `json:"warnings"`
	Meta     Meta     `json:"meta"`
}

// Failure 是失败响应信封：ok=false，必有 error/warnings/meta。
type Failure struct {
	OK       bool      `json:"ok"`
	Error    ErrorBody `json:"error"`
	Warnings []string  `json:"warnings"`
	Meta     Meta      `json:"meta"`
}

func newMeta() Meta {
	return Meta{
		EngineVersion:   EngineVersion,
		ContractVersion: ContractVersion,
	}
}

// OK 构造成功信封。warnings 始终序列化为数组而非 null。
func OK(data any) Success {
	return OKWithWarnings(data, nil)
}

// OKWithWarnings 构造带警告列表的成功信封。
func OKWithWarnings(data any, warnings []string) Success {
	if warnings == nil {
		warnings = []string{}
	}
	return Success{
		OK:       true,
		Data:     data,
		Warnings: warnings,
		Meta:     newMeta(),
	}
}

// Fail 构造失败信封。details 为空时序列化为 {} 而非 null。
func Fail(code, message string, details map[string]any) Failure {
	if details == nil {
		details = map[string]any{}
	}
	return Failure{
		OK:       false,
		Error:    ErrorBody{Code: code, Message: message, Details: details},
		Warnings: []string{},
		Meta:     newMeta(),
	}
}

// Write 将信封写成单行 UTF-8 JSON（不转义 HTML 字符），以换行结尾。
func Write(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// ExitCode 把错误码映射为进程退出码；空字符串表示成功（0）。
func ExitCode(code string) int {
	switch code {
	case "":
		return 0
	case "E_INVALID_INPUT":
		return 2
	case "E_NOT_FOUND":
		return 3
	case "E_DUPLICATE", "E_CONFLICT":
		return 4
	case "E_UNSUPPORTED_FORMAT":
		return 5
	case "E_PARSE_FAILED":
		return 6
	case "E_DB":
		return 7
	case "E_IO":
		return 8
	case "E_NOT_IMPLEMENTED":
		return 9
	default:
		return 1
	}
}
