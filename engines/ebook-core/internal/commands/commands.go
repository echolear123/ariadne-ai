// Package commands 实现 ebook-core CLI 子命令分发（Phase 1 已落地命令集）。
package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/cover"
	"ariadne/ebook-core/internal/model"
	"ariadne/ebook-core/internal/plugin"
	"ariadne/ebook-core/internal/protocol"
	"ariadne/ebook-core/internal/scrape"
	"ariadne/ebook-core/internal/store"
	"ariadne/ebook-core/internal/textnorm"
)

var implementedCommands = map[string]bool{
	"version":          true,
	"init":             true,
	"import":           true,
	"parse":            true,
	"list":             true,
	"search":           true,
	"get":              true,
	"manifest":         true,
	"chapter":          true,
	"extract-resource": true,
	"update-metadata":  true,
	"delete":           true,
	"fts-reindex":      true,
	"rebuild":          true,
	"verify":           true,
	"convert":          true,
	"scrape":           true,
}

var knownCommands = map[string]bool{
	"version": true, "init": true, "import": true, "parse": true, "list": true,
	"get": true, "manifest": true, "chapter": true, "extract-resource": true,
	"update-metadata": true, "delete": true, "search": true, "fts-reindex": true,
	"rebuild": true, "verify": true, "convert": true, "export": true, "scrape": true,
	"column-list": true, "column-create": true,
}

// Capabilities 返回当前构建支持的命令与格式能力（排序稳定）。
func Capabilities() []string {
	caps := make([]string, 0, len(implementedCommands)+4)
	for cmd := range implementedCommands {
		caps = append(caps, "command:"+cmd)
	}
	for _, ext := range plugin.RegisteredFormats() {
		caps = append(caps, "format:"+ext)
	}
	sort.Strings(caps)
	return caps
}

// VersionData 是 version 命令响应。
type VersionData struct {
	EngineVersion   string   `json:"engine_version"`
	ContractVersion string   `json:"contract_version"`
	Capabilities    []string `json:"capabilities"`
}

func decodePayload(raw []byte, dest any) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		trimmed = []byte("{}")
	}
	if err := json.Unmarshal(trimmed, dest); err != nil {
		return apperr.Invalid("invalid request payload: "+err.Error(), map[string]any{})
	}
	return nil
}

func parsePatch(raw json.RawMessage) (store.MetadataPatch, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return store.MetadataPatch{}, nil
	}
	var patch store.MetadataPatch
	if err := json.Unmarshal(trimmed, &patch); err != nil {
		return nil, apperr.Invalid("metadata patch must be a JSON object", map[string]any{"error": err.Error()})
	}
	if patch == nil {
		patch = store.MetadataPatch{}
	}
	return patch, nil
}

// Execute 执行一个 CLI 命令，返回响应数据、warnings 与错误。
func Execute(ctx context.Context, libraryRoot, command string, rawPayload []byte) (any, []string, error) {
	return ExecuteWithStore(ctx, nil, libraryRoot, command, rawPayload)
}

// ExecuteWithStore 复用外部传入的 Store（serve 常驻模式），避免每次命令重复打开数据库与迁移。
// 当 s 为 nil 时回退为每次打开/关闭，与 CLI 行为完全一致。
func ExecuteWithStore(ctx context.Context, persistent *store.Store, libraryRoot, command string, rawPayload []byte) (any, []string, error) {
	if !knownCommands[command] {
		return nil, nil, apperr.Invalid("unknown command: "+command, map[string]any{"command": command})
	}
	if !implementedCommands[command] {
		return nil, nil, apperr.NotImplemented(fmt.Sprintf("command %q is not implemented in this build", command), map[string]any{"command": command})
	}
	if command == "version" {
		return VersionData{
			EngineVersion:   protocol.EngineVersion,
			ContractVersion: protocol.ContractVersion,
			Capabilities:    Capabilities(),
		}, nil, nil
	}
	payload := rawPayload
	if len(bytes.TrimSpace(payload)) == 0 {
		payload = []byte("{}")
	}

	switch command {
	case "init":
		if persistent != nil {
			return persistent.InitResult(), nil, nil
		}
		result, err := store.Init(libraryRoot)
		if err != nil {
			return nil, nil, err
		}
		return result, nil, nil

	case "parse":
		var req struct {
			Path   string `json:"path"`
			Format string `json:"format"`
		}
		if err := decodePayload(payload, &req); err != nil {
			return nil, nil, err
		}
		if strings.TrimSpace(req.Path) == "" {
			return nil, nil, apperr.Invalid("path is required", nil)
		}
		book, _, err := store.ParseFile(ctx, req.Path, req.Format)
		if err != nil {
			return nil, nil, err
		}
		book = model.NormalizeCollections(book)
		var coverInfo *model.ParseCoverInfo
		if len(book.CoverData) > 0 {
			declared := ""
			if book.Cover != nil {
				declared = book.Cover.MediaType
			}
			coverInfo = &model.ParseCoverInfo{
				MediaType: cover.DetectMediaType(book.CoverData, declared),
				Bytes:     len(book.CoverData),
			}
		}
		return struct {
			Book  model.Book            `json:"book"`
			Cover *model.ParseCoverInfo `json:"cover"`
		}{Book: book, Cover: coverInfo}, nil, nil

	case "convert":
		data, warnings, cerr := executeConvert(ctx, libraryRoot, persistent, payload)
		if cerr != nil {
			return nil, nil, cerr
		}
		return data, warnings, nil

	case "scrape":
		data, warnings, serr := executeScrape(ctx, libraryRoot, persistent, payload)
		if serr != nil {
			return nil, nil, serr
		}
		return data, warnings, nil
	}

	// 其余命令需要打开书库；serve 模式下复用常驻 Store
	s := persistent
	if s == nil {
		opened, err := store.Open(libraryRoot)
		if err != nil {
			return nil, nil, err
		}
		s = opened
		defer s.Close()
	}

	switch command {
	case "import":
		var req struct {
			Path       string          `json:"path"`
			Format     string          `json:"format"`
			Metadata   json.RawMessage `json:"metadata"`
			Dedupe     string          `json:"dedupe"`
			OnConflict string          `json:"on_conflict"`
		}
		if err := decodePayload(payload, &req); err != nil {
			return nil, nil, err
		}
		patch, perr := parsePatch(req.Metadata)
		if perr != nil {
			return nil, nil, perr
		}
		res, err := s.Import(ctx, store.ImportOptions{
			Path: req.Path, Format: req.Format, Metadata: patch,
			Dedupe: req.Dedupe, OnConflict: req.OnConflict,
		})
		if err != nil {
			return nil, nil, err
		}
		return res, res.Warnings, nil

	case "list":
		var req store.ListOptions
		if err := decodePayload(payload, &req); err != nil {
			return nil, nil, err
		}
		res, err := s.List(req)
		if err != nil {
			return nil, nil, err
		}
		return res, nil, nil

	case "search":
		var req store.SearchOptions
		if err := decodePayload(payload, &req); err != nil {
			return nil, nil, err
		}
		res, err := s.Search(ctx, req)
		if err != nil {
			return nil, nil, err
		}
		return res, nil, nil

	case "get":
		var req struct {
			BookID int64 `json:"book_id"`
		}
		if err := decodePayload(payload, &req); err != nil {
			return nil, nil, err
		}
		if req.BookID <= 0 {
			return nil, nil, apperr.Invalid("book_id must be positive", map[string]any{"book_id": req.BookID})
		}
		detail, err := s.GetBook(req.BookID)
		if err != nil {
			return nil, nil, err
		}
		return struct {
			Book model.BookDetail `json:"book"`
		}{Book: detail}, nil, nil

	case "update-metadata":
		var req struct {
			BookID   int64           `json:"book_id"`
			Reshelve *bool           `json:"reshelve"`
			Patch    json.RawMessage `json:"patch"`
		}
		if err := decodePayload(payload, &req); err != nil {
			return nil, nil, err
		}
		patch, perr := parsePatch(req.Patch)
		if perr != nil {
			return nil, nil, perr
		}
		res, err := s.UpdateMetadata(ctx, store.UpdateOptions{BookID: req.BookID, Reshelve: req.Reshelve, Patch: patch})
		if err != nil {
			return nil, nil, err
		}
		return res, nil, nil

	case "delete":
		var req struct {
			BookID     int64 `json:"book_id"`
			PurgeFiles *bool `json:"purge_files"`
		}
		if err := decodePayload(payload, &req); err != nil {
			return nil, nil, err
		}
		purge := true
		if req.PurgeFiles != nil {
			purge = *req.PurgeFiles
		}
		res, warnings, err := s.Delete(req.BookID, purge)
		if err != nil {
			return nil, nil, err
		}
		return res, warnings, nil

	case "manifest":
		var req struct {
			BookID int64  `json:"book_id"`
			Format string `json:"format"`
		}
		if err := decodePayload(payload, &req); err != nil {
			return nil, nil, err
		}
		res, err := s.Manifest(ctx, req.BookID, req.Format)
		if err != nil {
			return nil, nil, err
		}
		return res, nil, nil

	case "chapter":
		var req struct {
			BookID    int64  `json:"book_id"`
			Format    string `json:"format"`
			ChapterID string `json:"chapter_id"`
		}
		if err := decodePayload(payload, &req); err != nil {
			return nil, nil, err
		}
		res, err := s.Chapter(ctx, req.BookID, req.Format, req.ChapterID)
		if err != nil {
			return nil, nil, err
		}
		return res, nil, nil

	case "extract-resource":
		var req struct {
			BookID     int64  `json:"book_id"`
			Format     string `json:"format"`
			Href       string `json:"href"`
			Mode       string `json:"mode"`
			OutputPath string `json:"output_path"`
		}
		if err := decodePayload(payload, &req); err != nil {
			return nil, nil, err
		}
		res, err := s.ExtractResource(ctx, store.ExtractResourceOptions{
			BookID: req.BookID, Format: req.Format, Href: req.Href,
			Mode: req.Mode, OutputPath: req.OutputPath,
		})
		if err != nil {
			return nil, nil, err
		}
		return res, nil, nil

	case "fts-reindex":
		var req store.ReindexOptions
		if err := decodePayload(payload, &req); err != nil {
			return nil, nil, err
		}
		res, err := s.ReindexFTS(ctx, req)
		if err != nil {
			return nil, nil, err
		}
		warnings := make([]string, 0, len(res.Failed))
		for _, f := range res.Failed {
			warnings = append(warnings, fmt.Sprintf("reindex failed for book %d %s: %s: %s", f.BookID, f.Format, f.Code, f.Message))
		}
		return res, warnings, nil

	case "rebuild":
		var req struct {
			FromOPF *bool `json:"from_opf"`
		}
		if err := decodePayload(payload, &req); err != nil {
			return nil, nil, err
		}
		fromOPF := true
		if req.FromOPF != nil {
			fromOPF = *req.FromOPF
		}
		res, err := s.Rebuild(ctx, store.RebuildOptions{FromOPF: fromOPF})
		if err != nil {
			return nil, nil, err
		}
		return res, res.Warnings, nil

	case "verify":
		var req store.VerifyOptions
		if err := decodePayload(payload, &req); err != nil {
			return nil, nil, err
		}
		res, err := s.Verify(req)
		if err != nil {
			return nil, nil, err
		}
		return res, nil, nil
	}
	return nil, nil, apperr.NotImplemented("command not implemented", map[string]any{"command": command})
}

// ConvertData 是 convert 命令响应。
type ConvertData struct {
	OutputPath string   `json:"output_path"`
	Format     string   `json:"format"`
	Bytes      int      `json:"bytes"`
	Warnings   []string `json:"warnings"`
}

func executeConvert(ctx context.Context, libraryRoot string, persistent *store.Store, payload []byte) (ConvertData, []string, error) {
	var req struct {
		BookID     int64  `json:"book_id"`
		SourcePath string `json:"source_path"`
		Format     string `json:"format"`
		From       string `json:"from"`
		To         string `json:"to"`
		OutputPath string `json:"output_path"`
	}
	if err := decodePayload(payload, &req); err != nil {
		return ConvertData{}, nil, err
	}
	hasBook := req.BookID > 0
	hasSource := strings.TrimSpace(req.SourcePath) != ""
	if hasBook == hasSource {
		return ConvertData{}, nil, apperr.Invalid("exactly one of book_id or source_path is required", nil)
	}
	if hasBook && req.BookID < 0 {
		return ConvertData{}, nil, apperr.Invalid("book_id must be positive", map[string]any{"book_id": req.BookID})
	}
	to := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(req.To), "."))
	switch to {
	case "epub", "md", "txt":
	default:
		return ConvertData{}, nil, apperr.Invalid("to must be one of epub, md, txt", map[string]any{"to": req.To})
	}
	outFormat := strings.ToUpper(to)
	outputPath := strings.TrimSpace(req.OutputPath)
	if outputPath == "" {
		return ConvertData{}, nil, apperr.Invalid("output_path is required", nil)
	}
	parent := filepath.Dir(outputPath)
	if st, err := os.Stat(parent); err != nil || !st.IsDir() {
		return ConvertData{}, nil, apperr.IO("output_path parent directory does not exist", map[string]any{"output_path": outputPath})
	}

	var book model.Book
	if hasSource {
		decoded, _, err := store.ParseFile(ctx, req.SourcePath, req.From)
		if err != nil {
			return ConvertData{}, nil, err
		}
		book = decoded
	} else {
		s := persistent
		if s == nil {
			opened, err := store.Open(libraryRoot)
			if err != nil {
				return ConvertData{}, nil, err
			}
			s = opened
			defer s.Close()
		}
		format := strings.TrimSpace(req.Format)
		if format == "" {
			detail, gerr := s.GetBook(req.BookID)
			if gerr != nil {
				return ConvertData{}, nil, gerr
			}
			for _, want := range []string{"EPUB", "AZW3", "MOBI", "PDF", "TXT", "MD", "CBZ"} {
				for _, have := range detail.Formats {
					if have == want {
						format = want
						break
					}
				}
				if format != "" {
					break
				}
			}
		}
		_, _, decoded, derr := s.DecodeFormat(ctx, req.BookID, format)
		if derr != nil {
			return ConvertData{}, nil, derr
		}
		book = decoded
	}

	codec, ok := plugin.LookupFormat(outFormat)
	if !ok || codec.Encode == nil {
		return ConvertData{}, nil, apperr.UnsupportedFormat("conversion to format is not supported", map[string]any{"to": outFormat})
	}
	raw, err := codec.Encode(ctx, book, plugin.EncodeOptions{Format: outFormat})
	if err != nil {
		return ConvertData{}, nil, err
	}
	if err := os.WriteFile(outputPath, raw, 0o644); err != nil {
		return ConvertData{}, nil, apperr.IO("failed to write converted file", map[string]any{"output_path": outputPath, "error": err.Error()})
	}
	return ConvertData{
		OutputPath: outputPath,
		Format:     outFormat,
		Bytes:      len(raw),
		Warnings:   []string{},
	}, nil, nil
}

// ProviderError 是单个元数据源的失败信息。
type ProviderError struct {
	Provider string `json:"provider"`
	Code     string `json:"code"`
	Message  string `json:"message"`
}

// ScrapeData 是 scrape 命令响应。
type ScrapeData struct {
	Candidates     []model.ScrapeCandidate `json:"candidates"`
	ProviderErrors []ProviderError         `json:"provider_errors"`
}

func executeScrape(ctx context.Context, libraryRoot string, persistent *store.Store, payload []byte) (ScrapeData, []string, error) {
	var req struct {
		BookID    int64    `json:"book_id"`
		ISBN      string   `json:"isbn"`
		Title     string   `json:"title"`
		Authors   []string `json:"authors"`
		Providers []string `json:"providers"`
	}
	if err := decodePayload(payload, &req); err != nil {
		return ScrapeData{}, nil, err
	}
	query := plugin.ScrapeQuery{}
	if req.BookID > 0 {
		s := persistent
		if s == nil {
			opened, err := store.Open(libraryRoot)
			if err != nil {
				return ScrapeData{}, nil, err
			}
			s = opened
			defer s.Close()
		}
		detail, gerr := s.GetBook(req.BookID)
		if gerr != nil {
			return ScrapeData{}, nil, gerr
		}
		query.ISBN = detail.ISBN
		query.Title = detail.Title
		query.Authors = append([]string(nil), detail.Authors...)
	} else if req.BookID < 0 {
		return ScrapeData{}, nil, apperr.Invalid("book_id must be positive", map[string]any{"book_id": req.BookID})
	}
	if raw := strings.TrimSpace(req.ISBN); raw != "" {
		norm, ok := textnorm.NormalizeISBN(raw)
		if !ok {
			return ScrapeData{}, nil, apperr.Invalid("invalid isbn", map[string]any{"field": "isbn", "value": req.ISBN})
		}
		query.ISBN = norm
	}
	if title := strings.TrimSpace(req.Title); title != "" {
		query.Title = title
	}
	if len(req.Authors) > 0 {
		query.Authors = append([]string(nil), req.Authors...)
	}
	if strings.TrimSpace(query.ISBN) == "" && strings.TrimSpace(query.Title) == "" && len(query.Authors) == 0 {
		return ScrapeData{}, nil, apperr.Invalid("at least one of book_id, isbn, title or authors is required", nil)
	}
	providers := req.Providers
	if len(providers) == 0 {
		providers = []string{"openlibrary", "google_books"}
	}
	result := ScrapeData{
		Candidates:     []model.ScrapeCandidate{},
		ProviderErrors: []ProviderError{},
	}
	for _, name := range providers {
		name = strings.TrimSpace(name)
		fn, ok := plugin.LookupScraper(name)
		if !ok {
			result.ProviderErrors = append(result.ProviderErrors, ProviderError{
				Provider: name, Code: "E_INVALID_INPUT", Message: "unknown metadata provider",
			})
			continue
		}
		cands, err := fn(ctx, query, scrape.DefaultFetch)
		if err != nil {
			ae := apperr.From(err)
			result.ProviderErrors = append(result.ProviderErrors, ProviderError{
				Provider: name, Code: ae.Code, Message: ae.Message,
			})
			continue
		}
		for _, cand := range cands {
			if strings.TrimSpace(cand.Provider) == "" {
				cand.Provider = name
			}
			result.Candidates = append(result.Candidates, cand)
		}
	}
	return result, nil, nil
}
