// Package apperr 定义 ebook-core 的结构化错误与契约错误码构造器。
package apperr

import (
	"errors"
)

// Error 是可映射到 CLI 失败信封的错误类型。
type Error struct {
	Code    string
	Message string
	Details map[string]any
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

// New 构造错误（details 会被浅拷贝且保证非 nil）。
func New(code, message string, details map[string]any) *Error {
	copied := make(map[string]any, len(details))
	for k, v := range details {
		copied[k] = v
	}
	return &Error{Code: code, Message: message, Details: copied}
}

// From 提取 *Error；未知错误归类为 E_INTERNAL。
func From(err error) *Error {
	if err == nil {
		return nil
	}
	var ae *Error
	if errors.As(err, &ae) {
		if ae.Details == nil {
			ae.Details = map[string]any{}
		}
		return ae
	}
	return New("E_INTERNAL", err.Error(), map[string]any{})
}

func Invalid(message string, details map[string]any) *Error {
	return New("E_INVALID_INPUT", message, details)
}

func NotFound(message string, details map[string]any) *Error {
	return New("E_NOT_FOUND", message, details)
}

func Conflict(message string, details map[string]any) *Error {
	return New("E_CONFLICT", message, details)
}

func UnsupportedFormat(message string, details map[string]any) *Error {
	return New("E_UNSUPPORTED_FORMAT", message, details)
}

func ParseFailed(message string, details map[string]any) *Error {
	return New("E_PARSE_FAILED", message, details)
}

func DB(message string, details map[string]any) *Error {
	return New("E_DB", message, details)
}

func IO(message string, details map[string]any) *Error {
	return New("E_IO", message, details)
}

func NotImplemented(message string, details map[string]any) *Error {
	return New("E_NOT_IMPLEMENTED", message, details)
}
