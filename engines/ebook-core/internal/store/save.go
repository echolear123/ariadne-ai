package store

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/cover"
	"ariadne/ebook-core/internal/model"
	"ariadne/ebook-core/internal/textnorm"
)

func sha256File(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, apperr.IO("failed to open file", map[string]any{"path": path, "error": err.Error()})
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, apperr.IO("failed to hash file", map[string]any{"path": path, "error": err.Error()})
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		// Windows 上目标存在时 rename 可能失败，先移除再重试
		if removeErr := os.Remove(path); removeErr == nil {
			if retryErr := os.Rename(tmpName, path); retryErr == nil {
				cleanup = false
				return nil
			}
		}
		return err
	}
	cleanup = false
	return nil
}

func copyFile(srcPath, dstPath string) error {
	in, err := os.Open(srcPath)
	if err != nil {
		return apperr.IO("failed to open source file", map[string]any{"path": srcPath, "error": err.Error()})
	}
	defer in.Close()
	dir := filepath.Dir(dstPath)
	tmp, err := os.CreateTemp(dir, ".copy-*")
	if err != nil {
		return apperr.IO("failed to create temp file", map[string]any{"dir": dir, "error": err.Error()})
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return apperr.IO("failed to copy file", map[string]any{"src": srcPath, "dst": dstPath, "error": err.Error()})
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return apperr.IO("failed to chmod copied file", map[string]any{"error": err.Error()})
	}
	if err := tmp.Close(); err != nil {
		return apperr.IO("failed to close copied file", map[string]any{"error": err.Error()})
	}
	if err := os.Rename(tmpName, dstPath); err != nil {
		if removeErr := os.Remove(dstPath); removeErr == nil {
			if retryErr := os.Rename(tmpName, dstPath); retryErr == nil {
				cleanup = false
				return nil
			}
		}
		return apperr.IO("failed to place copied file", map[string]any{"dst": dstPath, "error": err.Error()})
	}
	cleanup = false
	return nil
}

func writeOPFFile(bookDir string, detail model.BookDetail) error {
	path := filepath.Join(bookDir, "metadata.opf")
	if err := writeFileAtomic(path, RenderOPF(detail), 0o644); err != nil {
		return apperr.IO("failed to write metadata.opf", map[string]any{"path": path, "error": err.Error()})
	}
	return nil
}

// writeBookCover 将封面与缩略图写入书目录并更新 detail。
func writeBookCover(bookDir string, book model.Book, detail *model.BookDetail) ([]string, error) {
	if len(book.CoverData) == 0 {
		return nil, nil
	}
	declared := ""
	if book.Cover != nil {
		declared = book.Cover.MediaType
	}
	mediaType := cover.DetectMediaType(book.CoverData, declared)
	ext := cover.ExtForMediaType(mediaType)
	coverName := "cover." + ext
	path := filepath.Join(bookDir, coverName)
	if err := writeFileAtomic(path, book.CoverData, 0o644); err != nil {
		return nil, apperr.IO("failed to write cover", map[string]any{"path": path, "error": err.Error()})
	}
	detail.CoverFile = coverName
	detail.HasCover = true
	warnings := []string{}
	if thumb, err := cover.MakeThumbnail(book.CoverData, cover.ThumbMaxSide); err != nil {
		warnings = append(warnings, fmt.Sprintf("thumbnail generation failed: %v", err))
	} else {
		thumbPath := filepath.Join(bookDir, "thumb.jpg")
		if err := writeFileAtomic(thumbPath, thumb, 0o644); err != nil {
			warnings = append(warnings, fmt.Sprintf("thumbnail write failed: %v", err))
		}
	}
	return warnings, nil
}

func seriesIndexValue(d model.BookDetail) float64 {
	if d.Series != nil {
		return d.Series.Index
	}
	return 1.0
}

func refreshDetailFormats(d *model.BookDetail) {
	d.FormatFiles = sortFormatFiles(d.FormatFiles)
	if d.Formats == nil {
		d.Formats = []string{}
	}
	d.Formats = d.Formats[:0]
	for _, ff := range d.FormatFiles {
		d.Formats = append(d.Formats, ff.Format)
	}
}

// saveMetadataTx 将明细完整写回 metadata.db（不含 formats 表，由调用方管理）。
// 调用前 books 行必须已存在。
func saveMetadataTx(tx dbtx, d *model.BookDetail) error {
	_, err := tx.Exec(`
		UPDATE books SET title=?, sort=?, author_sort=?, last_modified=?, pubdate=?,
		       series_index=?, isbn=?, path=?, cover=?, rating=?
		WHERE id=?`,
		d.Title, d.TitleSort, d.AuthorSort, d.LastModified, nullIfEmpty(d.Pubdate),
		seriesIndexValue(*d), nullIfEmpty(d.ISBN), d.Path, nullIfEmpty(d.CoverFile), d.Rating, d.ID,
	)
	if err != nil {
		return apperr.DB("failed to update book row", map[string]any{"book_id": d.ID, "error": err.Error()})
	}

	cleanupQueries := []string{
		"DELETE FROM books_authors_link WHERE book = ?",
		"DELETE FROM books_tags_link WHERE book = ?",
		"DELETE FROM books_publishers_link WHERE book = ?",
		"DELETE FROM books_series_link WHERE book = ?",
		"DELETE FROM books_languages_link WHERE book = ?",
		"DELETE FROM identifiers WHERE book = ?",
		"DELETE FROM comments WHERE book = ?",
	}
	for _, q := range cleanupQueries {
		if _, err := tx.Exec(q, d.ID); err != nil {
			return apperr.DB("failed to clear book metadata", map[string]any{"book_id": d.ID, "error": err.Error()})
		}
	}

	// authors
	for pos, name := range d.Authors {
		sortName := textnorm.AuthorSort(name)
		if _, err := tx.Exec("INSERT OR IGNORE INTO authors(name, sort) VALUES (?, ?)", name, sortName); err != nil {
			return apperr.DB("failed to upsert author", map[string]any{"error": err.Error()})
		}
		var authorID int64
		if err := tx.QueryRow("SELECT id FROM authors WHERE name = ? COLLATE NOCASE", name).Scan(&authorID); err != nil {
			return apperr.DB("failed to load author id", map[string]any{"error": err.Error()})
		}
		if _, err := tx.Exec("INSERT OR IGNORE INTO books_authors_link(book, author, position) VALUES (?, ?, ?)", d.ID, authorID, pos); err != nil {
			return apperr.DB("failed to link author", map[string]any{"error": err.Error()})
		}
	}

	// tags
	for _, tag := range d.Tags {
		if _, err := tx.Exec("INSERT OR IGNORE INTO tags(name) VALUES (?)", tag); err != nil {
			return apperr.DB("failed to upsert tag", map[string]any{"error": err.Error()})
		}
		var tagID int64
		if err := tx.QueryRow("SELECT id FROM tags WHERE name = ? COLLATE NOCASE", tag).Scan(&tagID); err != nil {
			return apperr.DB("failed to load tag id", map[string]any{"error": err.Error()})
		}
		if _, err := tx.Exec("INSERT OR IGNORE INTO books_tags_link(book, tag) VALUES (?, ?)", d.ID, tagID); err != nil {
			return apperr.DB("failed to link tag", map[string]any{"error": err.Error()})
		}
	}

	// publisher
	if strings.TrimSpace(d.Publisher) != "" {
		if _, err := tx.Exec("INSERT OR IGNORE INTO publishers(name) VALUES (?)", d.Publisher); err != nil {
			return apperr.DB("failed to upsert publisher", map[string]any{"error": err.Error()})
		}
		var pubID int64
		if err := tx.QueryRow("SELECT id FROM publishers WHERE name = ? COLLATE NOCASE", d.Publisher).Scan(&pubID); err != nil {
			return apperr.DB("failed to load publisher id", map[string]any{"error": err.Error()})
		}
		if _, err := tx.Exec("INSERT OR IGNORE INTO books_publishers_link(book, publisher) VALUES (?, ?)", d.ID, pubID); err != nil {
			return apperr.DB("failed to link publisher", map[string]any{"error": err.Error()})
		}
	}

	// series
	if d.Series != nil && strings.TrimSpace(d.Series.Name) != "" {
		name := d.Series.Name
		if _, err := tx.Exec("INSERT OR IGNORE INTO series(name, sort) VALUES (?, ?)", name, textnorm.TitleSort(name)); err != nil {
			return apperr.DB("failed to upsert series", map[string]any{"error": err.Error()})
		}
		var seriesID int64
		if err := tx.QueryRow("SELECT id FROM series WHERE name = ? COLLATE NOCASE", name).Scan(&seriesID); err != nil {
			return apperr.DB("failed to load series id", map[string]any{"error": err.Error()})
		}
		if _, err := tx.Exec("INSERT OR REPLACE INTO books_series_link(book, series) VALUES (?, ?)", d.ID, seriesID); err != nil {
			return apperr.DB("failed to link series", map[string]any{"error": err.Error()})
		}
	}

	// language
	if strings.TrimSpace(d.Language) != "" {
		if _, err := tx.Exec("INSERT OR IGNORE INTO languages(code, name) VALUES (?, '')", d.Language); err != nil {
			return apperr.DB("failed to upsert language", map[string]any{"error": err.Error()})
		}
		var langID int64
		if err := tx.QueryRow("SELECT id FROM languages WHERE code = ? COLLATE NOCASE", d.Language).Scan(&langID); err != nil {
			return apperr.DB("failed to load language id", map[string]any{"error": err.Error()})
		}
		if _, err := tx.Exec("INSERT OR IGNORE INTO books_languages_link(book, language) VALUES (?, ?)", d.ID, langID); err != nil {
			return apperr.DB("failed to link language", map[string]any{"error": err.Error()})
		}
	}

	// identifiers（按 type 排序保证确定性）
	idKeys := make([]string, 0, len(d.Identifiers))
	for k := range d.Identifiers {
		idKeys = append(idKeys, k)
	}
	sort.Strings(idKeys)
	for _, typ := range idKeys {
		val := strings.TrimSpace(d.Identifiers[typ])
		typ = strings.ToLower(strings.TrimSpace(typ))
		if typ == "" || val == "" {
			continue
		}
		if _, err := tx.Exec("INSERT OR IGNORE INTO identifiers(book, type, value) VALUES (?, ?, ?)", d.ID, typ, val); err != nil {
			return apperr.DB("failed to insert identifier", map[string]any{"error": err.Error()})
		}
	}

	// comments
	if strings.TrimSpace(d.Comments) != "" {
		if _, err := tx.Exec("INSERT OR REPLACE INTO comments(book, text) VALUES (?, ?)", d.ID, d.Comments); err != nil {
			return apperr.DB("failed to save comments", map[string]any{"error": err.Error()})
		}
	}
	return nil
}
