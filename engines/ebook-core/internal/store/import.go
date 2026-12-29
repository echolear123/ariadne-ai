package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/model"
	"ariadne/ebook-core/internal/plugin"
	"ariadne/ebook-core/internal/textnorm"
)

// ImportOptions 是 import 命令参数。
type ImportOptions struct {
	Path       string
	Format     string
	Metadata   MetadataPatch
	Dedupe     string
	OnConflict string
}

// ImportResult 是 import 命令响应。
type ImportResult struct {
	BookID      int64            `json:"book_id"`
	Status      string           `json:"status"`
	DuplicateOf *int64           `json:"duplicate_of"`
	Formats     []string         `json:"formats"`
	Book        model.BookDetail `json:"book"`
	Warnings    []string         `json:"warnings"`
}

// Import 导入单个文件入库（解析 → 元数据归一化 → 去重/合并 → 双写文件与 OPF → FTS）。
func (s *Store) Import(ctx context.Context, opts ImportOptions) (ImportResult, error) {
	if err := contextErr(ctx); err != nil {
		return ImportResult{}, err
	}
	if strings.TrimSpace(opts.Path) == "" {
		return ImportResult{}, apperr.Invalid("path is required", nil)
	}
	dedupe := strings.ToLower(strings.TrimSpace(opts.Dedupe))
	if dedupe == "" {
		dedupe = "sha256"
	}
	if dedupe != "sha256" && dedupe != "none" {
		return ImportResult{}, apperr.Invalid("dedupe must be sha256 or none", map[string]any{"dedupe": opts.Dedupe})
	}
	onConflict := strings.ToLower(strings.TrimSpace(opts.OnConflict))
	if onConflict == "" {
		onConflict = "error"
	}
	switch onConflict {
	case "error", "replace_format", "new_book":
	default:
		return ImportResult{}, apperr.Invalid("on_conflict must be error, replace_format or new_book", map[string]any{"on_conflict": opts.OnConflict})
	}
	format := textnorm.NormalizeFormat(opts.Format)
	if format == "" {
		format = FormatFromPath(opts.Path)
	}
	if _, ok := plugin.LookupFormat(format); !ok {
		return ImportResult{}, apperr.UnsupportedFormat("unsupported format", map[string]any{"format": format})
	}

	absPath, err := filepath.Abs(opts.Path)
	if err != nil {
		return ImportResult{}, apperr.Invalid("invalid path", map[string]any{"path": opts.Path})
	}
	book, err := decodeFile(ctx, absPath, format)
	if err != nil {
		return ImportResult{}, err
	}
	sha, size, err := sha256File(absPath)
	if err != nil {
		return ImportResult{}, err
	}

	warnings := []string{}
	detail := detailFromBook(book)
	if strings.TrimSpace(detail.Title) == "" {
		detail.Title = strings.TrimSpace(textnorm.FileNameStem(absPath))
		detail.TitleSort = ""
	}
	if strings.TrimSpace(detail.Title) == "" {
		detail.Title = "未命名"
	}
	if len(opts.Metadata) > 0 {
		if err := applyPatch(&detail, opts.Metadata); err != nil {
			return ImportResult{}, err
		}
	}
	if err := normalizeDetail(&detail); err != nil {
		return ImportResult{}, err
	}

	if dedupe == "sha256" {
		var existingID int64
		qerr := s.meta.QueryRow(`SELECT f.book FROM formats f WHERE f.sha256 = ? ORDER BY f.id LIMIT 1`, sha).Scan(&existingID)
		switch qerr {
		case nil:
			existing, gerr := s.GetBook(existingID)
			if gerr != nil {
				return ImportResult{}, gerr
			}
			dup := existingID
			return ImportResult{
				BookID:      existingID,
				Status:      "duplicate",
				DuplicateOf: &dup,
				Formats:     existing.Formats,
				Book:        existing,
				Warnings:    warnings,
			}, nil
		case sql.ErrNoRows:
		default:
			return ImportResult{}, apperr.DB("failed to check duplicate hash", map[string]any{"error": qerr.Error()})
		}

		var matchID int64
		qerr = s.meta.QueryRow(`SELECT id FROM books WHERE sort = ? AND author_sort = ? ORDER BY id LIMIT 1`, detail.TitleSort, detail.AuthorSort).Scan(&matchID)
		switch qerr {
		case nil:
			return s.importIntoExisting(ctx, matchID, absPath, format, sha, size, detail, book, onConflict, warnings)
		case sql.ErrNoRows:
		default:
			return ImportResult{}, apperr.DB("failed to check metadata match", map[string]any{"error": qerr.Error()})
		}
	}

	return s.importNewBook(ctx, absPath, format, sha, size, detail, book, warnings)
}

func (s *Store) importNewBook(
	ctx context.Context,
	absPath, format, sha string,
	size int64,
	detail model.BookDetail,
	book model.Book,
	warnings []string,
) (ImportResult, error) {
	now := nowISO()
	detail.ID = 0
	detail.UUID = uuid.NewString()
	detail.Timestamp = now
	detail.LastModified = now
	detail.CoverFile = ""
	detail.HasCover = false
	detail.FormatFiles = []model.FormatFile{}
	detail.Formats = []string{}

	tx, err := s.meta.Begin()
	if err != nil {
		return ImportResult{}, apperr.DB("failed to begin import transaction", map[string]any{"error": err.Error()})
	}
	committed := false
	var createdDir string
	defer func() {
		if !committed {
			_ = tx.Rollback()
			if createdDir != "" {
				_ = os.RemoveAll(createdDir)
			}
		}
	}()

	res, err := tx.Exec(`
		INSERT INTO books(title, sort, author_sort, timestamp, last_modified, pubdate, series_index, isbn, path, uuid, cover, rating)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		detail.Title, detail.TitleSort, detail.AuthorSort, now, now,
		nullIfEmpty(detail.Pubdate), seriesIndexValue(detail), nullIfEmpty(detail.ISBN),
		"", detail.UUID, nil, detail.Rating,
	)
	if err != nil {
		return ImportResult{}, apperr.DB("failed to insert book", map[string]any{"error": err.Error()})
	}
	id, err := res.LastInsertId()
	if err != nil {
		return ImportResult{}, apperr.DB("failed to read book id", map[string]any{"error": err.Error()})
	}
	detail.ID = id
	detail.Path = textnorm.BookRelPath(detail.AuthorSort, detail.TitleSort, id)
	dir, err := s.bookDir(detail.Path)
	if err != nil {
		return ImportResult{}, err
	}
	if _, statErr := os.Stat(dir); os.IsNotExist(statErr) {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return ImportResult{}, apperr.IO("failed to create book directory", map[string]any{"path": dir, "error": err.Error()})
		}
		createdDir = dir
	}
	fileName := textnorm.FileNameForTitle(detail.TitleSort, format)
	if err := copyFile(absPath, filepath.Join(dir, fileName)); err != nil {
		return ImportResult{}, err
	}
	coverWarnings, err := writeBookCover(dir, book, &detail)
	if err != nil {
		return ImportResult{}, err
	}
	warnings = append(warnings, coverWarnings...)

	detail.FormatFiles = append(detail.FormatFiles, model.FormatFile{
		Format: format, Name: fileName, Size: size, SHA256: sha, AddedAt: now,
	})
	refreshDetailFormats(&detail)

	if err := saveMetadataTx(tx, &detail); err != nil {
		return ImportResult{}, err
	}
	if _, err := tx.Exec(`
		INSERT INTO formats(book, format, name, size, sha256, added_at)
		VALUES (?, ?, ?, ?, ?, ?)`,
		id, format, fileName, size, sha, now); err != nil {
		return ImportResult{}, apperr.DB("failed to insert format row", map[string]any{"error": err.Error()})
	}
	if err := writeOPFFile(dir, detail); err != nil {
		return ImportResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return ImportResult{}, apperr.DB("failed to commit import", map[string]any{"error": err.Error()})
	}
	committed = true

	s.indexBookText(id, format, sha, size, book, &warnings)
	final, err := s.GetBook(id)
	if err != nil {
		return ImportResult{}, err
	}
	return ImportResult{
		BookID:      id,
		Status:      "imported",
		DuplicateOf: nil,
		Formats:     final.Formats,
		Book:        final,
		Warnings:    warnings,
	}, nil
}

func (s *Store) importIntoExisting(
	ctx context.Context,
	existingID int64,
	absPath, format, sha string,
	size int64,
	newDetail model.BookDetail,
	book model.Book,
	onConflict string,
	warnings []string,
) (ImportResult, error) {
	existing, err := s.GetBook(existingID)
	if err != nil {
		return ImportResult{}, err
	}
	var existingFormat *model.FormatFile
	for i := range existing.FormatFiles {
		if existing.FormatFiles[i].Format == format {
			ff := existing.FormatFiles[i]
			existingFormat = &ff
			break
		}
	}
	if existingFormat != nil {
		switch onConflict {
		case "error":
			return ImportResult{}, apperr.Conflict("book already has this format with different content", map[string]any{
				"existing_book_id": existingID,
				"format":           format,
			})
		case "new_book":
			return s.importNewBook(ctx, absPath, format, sha, size, newDetail, book, warnings)
		case "replace_format":
			// 继续按 replace_format 处理
		}
	}

	merged := cloneDetail(existing)
	if len(merged.Authors) == 0 && len(newDetail.Authors) > 0 {
		merged.Authors = append([]string(nil), newDetail.Authors...)
		if merged.AuthorSort == "" {
			merged.AuthorSort = newDetail.AuthorSort
		}
	}
	if len(merged.Tags) == 0 {
		merged.Tags = append([]string(nil), newDetail.Tags...)
	} else if len(newDetail.Tags) > 0 {
		merged.Tags = textnorm.NormalizeTags(append(merged.Tags, newDetail.Tags...))
	}
	if merged.Series == nil && newDetail.Series != nil {
		series := *newDetail.Series
		merged.Series = &series
	}
	if merged.Publisher == "" {
		merged.Publisher = newDetail.Publisher
	}
	if merged.Pubdate == "" {
		merged.Pubdate = newDetail.Pubdate
	}
	if merged.Language == "" {
		merged.Language = newDetail.Language
	}
	if merged.Rating == 0 {
		merged.Rating = newDetail.Rating
	}
	if merged.Comments == "" {
		merged.Comments = newDetail.Comments
	}
	if merged.ISBN == "" && newDetail.ISBN != "" {
		merged.ISBN = newDetail.ISBN
	}
	if merged.Identifiers == nil {
		merged.Identifiers = map[string]string{}
	}
	for k, v := range newDetail.Identifiers {
		if _, exists := merged.Identifiers[k]; !exists {
			merged.Identifiers[k] = v
		}
	}
	if err := normalizeDetail(&merged); err != nil {
		return ImportResult{}, err
	}

	fileName := ""
	if existingFormat != nil {
		fileName = existingFormat.Name
	} else {
		fileName = textnorm.FileNameForTitle(merged.TitleSort, format)
	}
	dir, err := s.bookDir(merged.Path)
	if err != nil {
		return ImportResult{}, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ImportResult{}, apperr.IO("failed to prepare book directory", map[string]any{"path": dir, "error": err.Error()})
	}
	now := nowISO()
	merged.LastModified = now

	tx, err := s.meta.Begin()
	if err != nil {
		return ImportResult{}, apperr.DB("failed to begin merge transaction", map[string]any{"error": err.Error()})
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	if merged.CoverFile == "" && len(book.CoverData) > 0 {
		coverWarnings, cerr := writeBookCover(dir, book, &merged)
		if cerr != nil {
			return ImportResult{}, cerr
		}
		warnings = append(warnings, coverWarnings...)
	}
	if err := copyFile(absPath, filepath.Join(dir, fileName)); err != nil {
		return ImportResult{}, err
	}
	if err := saveMetadataTx(tx, &merged); err != nil {
		return ImportResult{}, err
	}
	if existingFormat != nil {
		if _, err := tx.Exec(`UPDATE formats SET name = ?, size = ?, sha256 = ?, added_at = ? WHERE book = ? AND format = ?`,
			fileName, size, sha, now, existingID, format); err != nil {
			return ImportResult{}, apperr.DB("failed to update format row", map[string]any{"error": err.Error()})
		}
		for i := range merged.FormatFiles {
			if merged.FormatFiles[i].Format == format {
				merged.FormatFiles[i] = model.FormatFile{Format: format, Name: fileName, Size: size, SHA256: sha, AddedAt: now}
			}
		}
	} else {
		if _, err := tx.Exec(`INSERT INTO formats(book, format, name, size, sha256, added_at) VALUES (?, ?, ?, ?, ?, ?)`,
			existingID, format, fileName, size, sha, now); err != nil {
			return ImportResult{}, apperr.DB("failed to insert format row", map[string]any{"error": err.Error()})
		}
		merged.FormatFiles = append(merged.FormatFiles, model.FormatFile{Format: format, Name: fileName, Size: size, SHA256: sha, AddedAt: now})
	}
	refreshDetailFormats(&merged)
	if err := writeOPFFile(dir, merged); err != nil {
		return ImportResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return ImportResult{}, apperr.DB("failed to commit merge", map[string]any{"error": err.Error()})
	}
	committed = true

	s.indexBookText(existingID, format, sha, size, book, &warnings)
	final, err := s.GetBook(existingID)
	if err != nil {
		return ImportResult{}, err
	}
	return ImportResult{
		BookID:      existingID,
		Status:      "merged",
		DuplicateOf: nil,
		Formats:     final.Formats,
		Book:        final,
		Warnings:    warnings,
	}, nil
}
