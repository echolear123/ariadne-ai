// Package plugin 声明格式编解码与刮削器的声明式注册表。
//
// 契约见 docs/ebook_contract.md §7。解码/编码函数必须保持无状态，输入输出
// 均通过参数传递；文件、DB、网络等 I/O 由外层 adapter 完成。
package plugin

import (
	"context"
	"io"
	"sort"
	"strings"
	"sync"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/model"
)

// Source 是只读字节源抽象。
type Source interface {
	io.ReaderAt
	Size() int64
	Name() string
}

// BytesSource 是基于内存字节的 Source。
type BytesSource struct {
	name string
	data []byte
}

func NewBytesSource(name string, data []byte) *BytesSource {
	return &BytesSource{name: name, data: data}
}

func (s *BytesSource) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off > int64(len(s.data)) {
		return 0, io.EOF
	}
	n := copy(p, s.data[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func (s *BytesSource) Size() int64  { return int64(len(s.data)) }
func (s *BytesSource) Name() string { return s.name }

// EncodeOptions 是编码目标的可选参数（Phase 2 起使用）。
type EncodeOptions struct {
	Format string
}

// DecodeFunc 将格式字节解码为 OEBBook（不可修改入参 Source）。
type DecodeFunc func(ctx context.Context, src Source) (model.Book, error)

// EncodeFunc 将 OEBBook 编码为目标格式字节；为 nil 表示只读格式。
type EncodeFunc func(ctx context.Context, book model.Book, opts EncodeOptions) ([]byte, error)

// ExtractedResource 是解包出的单个资源。
type ExtractedResource struct {
	Data      []byte
	MediaType string
}

// ResourceExtractFunc 从容器中解出指定 href 的资源（用于 chapter 资源代理）。
type ResourceExtractFunc func(ctx context.Context, src Source, href string) (ExtractedResource, error)

// FormatCodec 描述一个已注册的格式编解码器。
type FormatCodec struct {
	Ext             string
	Decode          DecodeFunc
	Encode          EncodeFunc
	ExtractResource ResourceExtractFunc
}

// ScrapeQuery 是刮削查询条件（Phase 2 使用）。
type ScrapeQuery struct {
	ISBN    string
	Title   string
	Authors []string
}

// FetchFunc 由外层 HTTP 适配器注入，避免纯解析函数直接联网。
type FetchFunc func(ctx context.Context, method, url string, headers map[string]string) (status int, body []byte, err error)

// ScrapeFunc 返回候选元数据列表。
type ScrapeFunc func(ctx context.Context, q ScrapeQuery, fetch FetchFunc) ([]model.ScrapeCandidate, error)

var (
	registryMu sync.RWMutex
	codecs     = map[string]FormatCodec{}
	scrapers   = map[string]ScrapeFunc{}
)

// RegisterFormat 注册格式编解码器（ext 归一化为大写；重复注册以最后一次为准）。
func RegisterFormat(ext string, decode DecodeFunc, encode EncodeFunc) error {
	normalized := strings.ToUpper(strings.TrimPrefix(strings.TrimSpace(ext), "."))
	if normalized == "" {
		return apperr.Invalid("format ext must not be empty", nil)
	}
	if decode == nil {
		return apperr.Invalid("decode function must not be nil", map[string]any{"format": normalized})
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	existing := codecs[normalized]
	codecs[normalized] = FormatCodec{
		Ext:             normalized,
		Decode:          decode,
		Encode:          encode,
		ExtractResource: existing.ExtractResource,
	}
	return nil
}

// RegisterResourceExtractor 为已注册格式挂载资源解包函数。
func RegisterResourceExtractor(ext string, fn ResourceExtractFunc) error {
	normalized := strings.ToUpper(strings.TrimPrefix(strings.TrimSpace(ext), "."))
	registryMu.Lock()
	defer registryMu.Unlock()
	codec, ok := codecs[normalized]
	if !ok {
		return apperr.Invalid("format must be registered before resource extractor", map[string]any{"format": normalized})
	}
	codec.ExtractResource = fn
	codecs[normalized] = codec
	return nil
}

// LookupFormat 查询格式编解码器。
func LookupFormat(ext string) (FormatCodec, bool) {
	normalized := strings.ToUpper(strings.TrimPrefix(strings.TrimSpace(ext), "."))
	registryMu.RLock()
	defer registryMu.RUnlock()
	codec, ok := codecs[normalized]
	return codec, ok
}

// RegisteredFormats 返回已注册格式（排序）。
func RegisteredFormats() []string {
	registryMu.RLock()
	defer registryMu.RUnlock()
	out := make([]string, 0, len(codecs))
	for ext := range codecs {
		out = append(out, ext)
	}
	sort.Strings(out)
	return out
}

// RegisterScraper 注册元数据刮削器。
func RegisterScraper(name string, scrape ScrapeFunc) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return apperr.Invalid("scraper name must not be empty", nil)
	}
	if scrape == nil {
		return apperr.Invalid("scraper function must not be nil", map[string]any{"name": name})
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	scrapers[name] = scrape
	return nil
}

// LookupScraper 查询刮削器。
func LookupScraper(name string) (ScrapeFunc, bool) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	fn, ok := scrapers[name]
	return fn, ok
}
