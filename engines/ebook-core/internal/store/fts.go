package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strings"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/model"
)

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// bookSearchableText 将章节正文拼接为全文索引文本。
func bookSearchableText(book model.Book) string {
	parts := make([]string, 0, len(book.Chapters))
	for _, ch := range book.Chapters {
		text := strings.TrimSpace(ch.Text)
		if text == "" {
			continue
		}
		parts = append(parts, text)
	}
	return strings.Join(parts, "\n\n")
}

func (s *Store) writeFTSText(bookID int64, format, formatHash string, formatSize int64, text, errMsg string) error {
	textHash := sha256Hex([]byte(text))
	now := nowISO()
	_, err := s.fts.Exec(`
		INSERT INTO books_text(book, format, format_size, format_hash, text_hash, searchable_text, err_msg, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(book, format) DO UPDATE SET
		  format_size = excluded.format_size,
		  format_hash = excluded.format_hash,
		  text_hash = excluded.text_hash,
		  searchable_text = excluded.searchable_text,
		  err_msg = excluded.err_msg,
		  updated_at = excluded.updated_at`,
		bookID, format, formatSize, formatHash, textHash, text, errMsg, now,
	)
	if err != nil {
		return apperr.DB("failed to write FTS row", map[string]any{"book_id": bookID, "format": format, "error": err.Error()})
	}
	_, _ = s.fts.Exec("DELETE FROM dirtied_formats WHERE book = ? AND format = ?", bookID, format)
	return nil
}

func (s *Store) indexFTSText(bookID int64, format, formatHash string, formatSize int64, text string) error {
	text = strings.TrimSpace(text)
	errMsg := ""
	if text == "" {
		errMsg = "EMPTY_TEXT"
	}
	return s.writeFTSText(bookID, format, formatHash, formatSize, text, errMsg)
}

func (s *Store) enqueueDirty(bookID int64, format string) error {
	_, err := s.fts.Exec(`
		INSERT INTO dirtied_formats(book, format, in_progress, queued_at)
		VALUES (?, ?, 0, ?)
		ON CONFLICT(book, format) DO UPDATE SET in_progress = 0, queued_at = excluded.queued_at`,
		bookID, format, nowISO(),
	)
	if err != nil {
		return apperr.DB("failed to enqueue dirty format", map[string]any{"error": err.Error()})
	}
	return nil
}

// indexBookText 将解码结果写入 FTS；失败时仅返回 warning 并入队。
func (s *Store) indexBookText(bookID int64, format, formatHash string, formatSize int64, book model.Book, warnings *[]string) {
	text := bookSearchableText(book)
	if err := s.indexFTSText(bookID, format, formatHash, formatSize, text); err != nil {
		*warnings = append(*warnings, fmt.Sprintf("full-text index failed for book %d %s: %s", bookID, format, err.Error()))
		if qerr := s.enqueueDirty(bookID, format); qerr != nil {
			*warnings = append(*warnings, fmt.Sprintf("enqueue dirty format failed: %s", qerr.Error()))
		}
	}
}

// ReindexOptions 是 fts-reindex 命令参数。
type ReindexOptions struct {
	BookIDs []int64 `json:"book_ids"`
	Force   bool    `json:"force"`
}

// ReindexFailure 是单格式重建失败项。
type ReindexFailure struct {
	BookID  int64  `json:"book_id"`
	Format  string `json:"format"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ReindexResult 是 fts-reindex 响应。
type ReindexResult struct {
	Indexed int              `json:"indexed"`
	Skipped int              `json:"skipped"`
	Failed  []ReindexFailure `json:"failed"`
}

// ReindexFTS 重建所选书目的全文索引。
func (s *Store) ReindexFTS(ctx context.Context, opts ReindexOptions) (ReindexResult, error) {
	result := ReindexResult{Failed: []ReindexFailure{}}
	ids := opts.BookIDs
	if len(ids) == 0 {
		rows, err := s.meta.Query("SELECT id FROM books ORDER BY id")
		if err != nil {
			return result, apperr.DB("failed to list books for reindex", map[string]any{"error": err.Error()})
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return result, apperr.DB("failed to scan book id", map[string]any{"error": err.Error()})
			}
			ids = append(ids, id)
		}
		rows.Close()
	}

	for _, bookID := range ids {
		if err := contextErr(ctx); err != nil {
			return result, err
		}
		detail, err := s.GetBook(bookID)
		if err != nil {
			ae := apperr.From(err)
			if ae.Code == "E_NOT_FOUND" {
				return result, err
			}
			return result, err
		}
		for _, ff := range detail.FormatFiles {
			if err := contextErr(ctx); err != nil {
				return result, err
			}
			if !opts.Force {
				var existingHash, existingErr string
				err := s.fts.QueryRow("SELECT format_hash, err_msg FROM books_text WHERE book = ? AND format = ?", bookID, ff.Format).Scan(&existingHash, &existingErr)
				if err == nil && existingHash == ff.SHA256 && existingErr == "" {
					var dirty int
					if derr := s.fts.QueryRow("SELECT COUNT(*) FROM dirtied_formats WHERE book = ? AND format = ?", bookID, ff.Format).Scan(&dirty); derr != nil {
						return result, apperr.DB("failed to query dirty queue", map[string]any{"error": derr.Error()})
					}
					if dirty == 0 {
						result.Skipped++
						continue
					}
				}
				if err != nil && err != sql.ErrNoRows {
					return result, apperr.DB("failed to query FTS state", map[string]any{"error": err.Error()})
				}
			}
			fullPath, perr := s.bookFilePath(detail.Path, ff.Name)
			if perr != nil {
				code := apperr.From(perr).Code
				result.Failed = append(result.Failed, ReindexFailure{BookID: bookID, Format: ff.Format, Code: code, Message: perr.Error()})
				_ = s.writeFTSText(bookID, ff.Format, ff.SHA256, ff.Size, "", code+": "+perr.Error())
				continue
			}
			book, derr := decodeFile(ctx, fullPath, ff.Format)
			if derr != nil {
				ae := apperr.From(derr)
				result.Failed = append(result.Failed, ReindexFailure{BookID: bookID, Format: ff.Format, Code: ae.Code, Message: ae.Message})
				_ = s.writeFTSText(bookID, ff.Format, ff.SHA256, ff.Size, "", ae.Code+": "+ae.Message)
				continue
			}
			text := bookSearchableText(book)
			if err := s.indexFTSText(bookID, ff.Format, ff.SHA256, ff.Size, text); err != nil {
				ae := apperr.From(err)
				result.Failed = append(result.Failed, ReindexFailure{BookID: bookID, Format: ff.Format, Code: ae.Code, Message: ae.Message})
				continue
			}
			result.Indexed++
		}
	}
	return result, nil
}

// DeleteFTS 清除一本书在 FTS 库中的所有记录。
func (s *Store) deleteFTSBook(bookID int64) error {
	if _, err := s.fts.Exec("DELETE FROM books_text WHERE book = ?", bookID); err != nil {
		return apperr.DB("failed to delete FTS rows", map[string]any{"book_id": bookID, "error": err.Error()})
	}
	if _, err := s.fts.Exec("DELETE FROM dirtied_formats WHERE book = ?", bookID); err != nil {
		return apperr.DB("failed to delete dirty rows", map[string]any{"book_id": bookID, "error": err.Error()})
	}
	return nil
}
