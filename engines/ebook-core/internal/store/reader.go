package store

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/codec"
	"ariadne/ebook-core/internal/model"
	"ariadne/ebook-core/internal/plugin"
)

// DecodeFormat 解码书库内指定书的格式文件（供 convert 等命令使用）。
func (s *Store) DecodeFormat(ctx context.Context, bookID int64, format string) (model.BookDetail, model.FormatFile, model.Book, error) {
	if bookID <= 0 {
		return model.BookDetail{}, model.FormatFile{}, model.Book{}, apperr.Invalid("book_id must be positive", map[string]any{"book_id": bookID})
	}
	return s.decodeBookFormat(ctx, bookID, format)
}

// Manifest 返回阅读器所需的清单（只读，多格式解包在 Go 内完成）。
func (s *Store) Manifest(ctx context.Context, bookID int64, format string) (model.ManifestResponse, error) {
	if err := contextErr(ctx); err != nil {
		return model.ManifestResponse{}, err
	}
	if bookID <= 0 {
		return model.ManifestResponse{}, apperr.Invalid("book_id must be positive", map[string]any{"book_id": bookID})
	}
	_, ff, book, err := s.decodeBookFormat(ctx, bookID, format)
	if err != nil {
		return model.ManifestResponse{}, err
	}
	resp := model.ManifestResponse{
		BookID:    bookID,
		Format:    ff.Format,
		Spine:     book.Spine,
		TOC:       book.TOC,
		Resources: book.Resources,
		Chapters:  make([]model.ChapterRef, 0, len(book.Chapters)),
	}
	if resp.Spine == nil {
		resp.Spine = []model.SpineItem{}
	}
	if resp.TOC == nil {
		resp.TOC = []model.TOCNode{}
	}
	if resp.Resources == nil {
		resp.Resources = []model.Resource{}
	}
	for _, ch := range book.Chapters {
		resp.Chapters = append(resp.Chapters, model.ChapterRef{
			ID: ch.ID, Title: ch.Title, Href: ch.Href, CFIBase: ch.CFIBase,
		})
	}
	return resp, nil
}

// Chapter 返回单个章节内容（ChapterDoc）。
func (s *Store) Chapter(ctx context.Context, bookID int64, format, chapterID string) (model.ChapterDoc, error) {
	if err := contextErr(ctx); err != nil {
		return model.ChapterDoc{}, err
	}
	if bookID <= 0 {
		return model.ChapterDoc{}, apperr.Invalid("book_id must be positive", map[string]any{"book_id": bookID})
	}
	detail, ff, book, err := s.decodeBookFormat(ctx, bookID, format)
	if err != nil {
		return model.ChapterDoc{}, err
	}
	_ = detail
	if len(book.Chapters) == 0 {
		return model.ChapterDoc{}, apperr.NotFound("book has no chapters", map[string]any{"book_id": bookID, "format": ff.Format})
	}
	idx := -1
	if strings.TrimSpace(chapterID) == "" {
		idx = 0
	} else {
		for i := range book.Chapters {
			if book.Chapters[i].ID == chapterID {
				idx = i
				break
			}
		}
	}
	if idx < 0 {
		return model.ChapterDoc{}, apperr.NotFound("chapter not found", map[string]any{"book_id": bookID, "chapter_id": chapterID})
	}
	ch := book.Chapters[idx]
	allowed := make(map[string]bool, len(book.Resources))
	for _, r := range book.Resources {
		allowed[r.Href] = true
	}
	content := codec.RewriteResourceRefs(ch.HTML, ch.Href, bookID, ff.Format, allowed)
	doc := model.ChapterDoc{
		BookID:    bookID,
		Format:    ff.Format,
		ChapterID: ch.ID,
		Title:     ch.Title,
		Href:      ch.Href,
		CFIBase:   ch.CFIBase,
		Content:   content,
		Text:      ch.Text,
		CharCount: utf8.RuneCountInString(ch.Text),
	}
	if idx > 0 {
		prev := book.Chapters[idx-1].ID
		doc.PrevChapterID = &prev
	}
	if idx+1 < len(book.Chapters) {
		next := book.Chapters[idx+1].ID
		doc.NextChapterID = &next
	}
	return doc, nil
}

// ExtractResourceOptions 是 extract-resource 命令参数。
type ExtractResourceOptions struct {
	BookID     int64
	Format     string
	Href       string
	Mode       string
	OutputPath string
}

// ExtractResourceResult 是 extract-resource 响应。
type ExtractResourceResult struct {
	Href          string `json:"href"`
	MediaType     string `json:"media_type"`
	Size          int    `json:"size"`
	SHA256        string `json:"sha256"`
	ContentBase64 string `json:"content_base64,omitempty"`
	OutputPath    string `json:"output_path,omitempty"`
}

const maxResourceBase64Bytes = 8 << 20 // 8 MiB

// ExtractResource 从原始格式文件解包白名单内的资源。
func (s *Store) ExtractResource(ctx context.Context, opts ExtractResourceOptions) (ExtractResourceResult, error) {
	if err := contextErr(ctx); err != nil {
		return ExtractResourceResult{}, err
	}
	if opts.BookID <= 0 {
		return ExtractResourceResult{}, apperr.Invalid("book_id must be positive", map[string]any{"book_id": opts.BookID})
	}
	href := strings.TrimSpace(opts.Href)
	if href == "" {
		return ExtractResourceResult{}, apperr.Invalid("href is required", nil)
	}
	mode := strings.ToLower(strings.TrimSpace(opts.Mode))
	if mode == "" {
		mode = "base64"
	}
	if mode != "base64" && mode != "file" {
		return ExtractResourceResult{}, apperr.Invalid("mode must be base64 or file", map[string]any{"mode": opts.Mode})
	}
	if mode == "file" && strings.TrimSpace(opts.OutputPath) == "" {
		return ExtractResourceResult{}, apperr.Invalid("output_path is required in file mode", nil)
	}

	detail, ff, book, err := s.decodeBookFormat(ctx, opts.BookID, opts.Format)
	if err != nil {
		return ExtractResourceResult{}, err
	}
	allowed := false
	for _, r := range book.Resources {
		if r.Href == href {
			allowed = true
			break
		}
	}
	if !allowed {
		return ExtractResourceResult{}, apperr.NotFound("resource not found in manifest", map[string]any{
			"book_id": opts.BookID, "format": ff.Format, "href": href,
		})
	}
	codecInfo, ok := plugin.LookupFormat(ff.Format)
	if !ok {
		return ExtractResourceResult{}, apperr.UnsupportedFormat("unsupported format", map[string]any{"format": ff.Format})
	}
	if codecInfo.ExtractResource == nil {
		return ExtractResourceResult{}, apperr.UnsupportedFormat("resource extraction is not supported for this format", map[string]any{"format": ff.Format})
	}
	fullPath, err := s.bookFilePath(detail.Path, ff.Name)
	if err != nil {
		return ExtractResourceResult{}, err
	}
	info, err := os.Stat(fullPath)
	if err != nil {
		if os.IsNotExist(err) {
			return ExtractResourceResult{}, apperr.IO("format file not found", map[string]any{"path": fullPath})
		}
		return ExtractResourceResult{}, apperr.IO("failed to stat format file", map[string]any{"path": fullPath, "error": err.Error()})
	}
	f, err := os.Open(fullPath)
	if err != nil {
		return ExtractResourceResult{}, apperr.IO("failed to open format file", map[string]any{"path": fullPath, "error": err.Error()})
	}
	defer f.Close()
	res, err := codecInfo.ExtractResource(ctx, &fileSource{f: f, size: info.Size(), name: filepath.Base(fullPath)}, href)
	if err != nil {
		return ExtractResourceResult{}, err
	}
	mediaType := res.MediaType
	if mediaType == "" {
		mediaType = "application/octet-stream"
	}
	result := ExtractResourceResult{
		Href:      href,
		MediaType: mediaType,
		Size:      len(res.Data),
		SHA256:    sha256Hex(res.Data),
	}
	if mode == "base64" {
		if len(res.Data) > maxResourceBase64Bytes {
			return ExtractResourceResult{}, apperr.Invalid("resource too large for base64 mode", map[string]any{
				"limit_bytes": maxResourceBase64Bytes,
				"size":        len(res.Data),
			})
		}
		result.ContentBase64 = base64.StdEncoding.EncodeToString(res.Data)
		return result, nil
	}
	outputPath := strings.TrimSpace(opts.OutputPath)
	parent := filepath.Dir(outputPath)
	parentInfo, statErr := os.Stat(parent)
	if statErr != nil || !parentInfo.IsDir() {
		return ExtractResourceResult{}, apperr.IO("output_path parent directory does not exist", map[string]any{"output_path": outputPath})
	}
	if err := writeFileAtomic(outputPath, res.Data, 0o644); err != nil {
		return ExtractResourceResult{}, apperr.IO("failed to write resource", map[string]any{"output_path": outputPath, "error": err.Error()})
	}
	result.OutputPath = outputPath
	return result, nil
}
