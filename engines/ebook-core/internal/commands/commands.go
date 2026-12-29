// Package commands 实现 ebook-core CLI 子命令分发（Phase 1 已落地命令集）。
package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/cover"
	"ariadne/ebook-core/internal/model"
	"ariadne/ebook-core/internal/plugin"
	"ariadne/ebook-core/internal/protocol"
	"ariadne/ebook-core/internal/store"
)

var implementedCommands = map[string]bool{
	"version":          true,
	"init":             true,
	"import":           true,
	"parse":            true,
	"list":             true,
	"get":              true,
	"manifest":         true,
	"chapter":          true,
	"extract-resource": true,
	"update-metadata":  true,
	"delete":           true,
	"fts-reindex":      true,
	"rebuild":          true,
	"verify":           true,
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
	}

	// 其余命令需要打开书库
	s, err := store.Open(libraryRoot)
	if err != nil {
		return nil, nil, err
	}
	defer s.Close()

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
