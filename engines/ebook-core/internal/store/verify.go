package store

import (
	"database/sql"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/textnorm"
)

// VerifyOptions 是 verify 命令参数。
type VerifyOptions struct {
	CheckHashes bool `json:"check_hashes"`
	CheckFTS    bool `json:"check_fts"`
}

// VerifyIssue 是校验问题项。
type VerifyIssue struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	BookID   *int64 `json:"book_id,omitempty"`
	Path     string `json:"path,omitempty"`
	Format   string `json:"format,omitempty"`
	Message  string `json:"message"`
}

// VerifyResult 是 verify 响应。
type VerifyResult struct {
	OK             bool          `json:"ok"`
	CheckedBooks   int           `json:"checked_books"`
	CheckedFormats int           `json:"checked_formats"`
	Issues         []VerifyIssue `json:"issues"`
}

func int64Ptr(v int64) *int64 { return &v }

// Verify 校验书库文件、哈希、OPF 与全文索引状态。
func (s *Store) Verify(opts VerifyOptions) (VerifyResult, error) {
	result := VerifyResult{Issues: []VerifyIssue{}}
	addIssue := func(issue VerifyIssue) {
		result.Issues = append(result.Issues, issue)
	}

	rows, err := s.meta.Query("SELECT id FROM books ORDER BY id")
	if err != nil {
		return result, apperr.DB("failed to list books for verify", map[string]any{"error": err.Error()})
	}
	ids := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return result, apperr.DB("failed to scan book id", map[string]any{"error": err.Error()})
		}
		ids = append(ids, id)
	}
	rows.Close()

	knownFiles := map[string]bool{}
	for _, id := range ids {
		detail, err := s.GetBook(id)
		if err != nil {
			return result, err
		}
		result.CheckedBooks++
		bookID := detail.ID
		dir, dirErr := s.bookDir(detail.Path)
		dirExists := false
		if dirErr == nil {
			if st, statErr := os.Stat(dir); statErr == nil && st.IsDir() {
				dirExists = true
			}
		}
		if !dirExists {
			addIssue(VerifyIssue{
				Code: "PATH_MISMATCH", Severity: "error", BookID: int64Ptr(bookID),
				Path: detail.Path, Message: "book directory missing",
			})
		} else {
			expected := textnorm.BookRelPath(detail.AuthorSort, detail.TitleSort, detail.ID)
			if detail.Path != expected {
				addIssue(VerifyIssue{
					Code: "PATH_MISMATCH", Severity: "warning", BookID: int64Ptr(bookID),
					Path: detail.Path, Message: "book path differs from canonical path " + expected,
				})
			}
		}
		// OPF
		knownFiles[path.Join(detail.Path, "metadata.opf")] = true
		knownFiles[path.Join(detail.Path, "thumb.jpg")] = true
		if dirExists {
			if _, err := os.Stat(filepath.Join(dir, "metadata.opf")); err != nil {
				addIssue(VerifyIssue{
					Code: "MISSING_OPF", Severity: "warning", BookID: int64Ptr(bookID),
					Path: path.Join(detail.Path, "metadata.opf"), Message: "metadata.opf is missing",
				})
			}
		}
		if detail.CoverFile != "" {
			knownFiles[path.Join(detail.Path, detail.CoverFile)] = true
			if dirExists {
				if _, err := os.Stat(filepath.Join(dir, detail.CoverFile)); err != nil {
					addIssue(VerifyIssue{
						Code: "COVER_MISSING", Severity: "warning", BookID: int64Ptr(bookID),
						Path: path.Join(detail.Path, detail.CoverFile), Message: "cover file is missing",
					})
				}
			}
		}
		for _, ff := range detail.FormatFiles {
			result.CheckedFormats++
			rel := path.Join(detail.Path, ff.Name)
			knownFiles[rel] = true
			fullPath, ferr := s.bookFilePath(detail.Path, ff.Name)
			if ferr != nil {
				addIssue(VerifyIssue{
					Code: "PATH_MISMATCH", Severity: "error", BookID: int64Ptr(bookID),
					Path: rel, Format: ff.Format, Message: ferr.Error(),
				})
				continue
			}
			st, statErr := os.Stat(fullPath)
			if statErr != nil || st.IsDir() {
				addIssue(VerifyIssue{
					Code: "MISSING_FORMAT_FILE", Severity: "error", BookID: int64Ptr(bookID),
					Path: rel, Format: ff.Format, Message: "format file is missing",
				})
				continue
			}
			if st.Size() != ff.Size {
				addIssue(VerifyIssue{
					Code: "SIZE_MISMATCH", Severity: "error", BookID: int64Ptr(bookID),
					Path: rel, Format: ff.Format, Message: "file size differs from database",
				})
			}
			if opts.CheckHashes {
				sum, _, herr := sha256File(fullPath)
				if herr != nil {
					return result, herr
				}
				if sum != ff.SHA256 {
					addIssue(VerifyIssue{
						Code: "HASH_MISMATCH", Severity: "error", BookID: int64Ptr(bookID),
						Path: rel, Format: ff.Format, Message: "sha256 differs from database",
					})
				}
			}
			if opts.CheckFTS {
				var errMsg string
				qerr := s.fts.QueryRow("SELECT err_msg FROM books_text WHERE book = ? AND format = ?", bookID, ff.Format).Scan(&errMsg)
				switch {
				case qerr == sql.ErrNoRows:
					addIssue(VerifyIssue{
						Code: "FTS_MISSING", Severity: "warning", BookID: int64Ptr(bookID),
						Format: ff.Format, Message: "no books_text row",
					})
				case qerr != nil:
					return result, apperr.DB("failed to query FTS for verify", map[string]any{"error": qerr.Error()})
				case strings.TrimSpace(errMsg) != "":
					addIssue(VerifyIssue{
						Code: "FTS_ERROR", Severity: "warning", BookID: int64Ptr(bookID),
						Format: ff.Format, Message: errMsg,
					})
				}
			}
		}
	}

	// 孤儿文件扫描
	untracked := make([]string, 0)
	walkErr := filepath.WalkDir(s.BooksDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, relErr := filepath.Rel(s.BooksDir, p)
		if relErr != nil {
			return nil
		}
		posix := filepath.ToSlash(rel)
		if knownFiles[posix] {
			return nil
		}
		// 忽略临时文件与缩略图等系统文件
		base := path.Base(posix)
		if strings.HasPrefix(base, ".tmp-") || strings.HasPrefix(base, ".copy-") {
			return nil
		}
		untracked = append(untracked, posix)
		return nil
	})
	if walkErr != nil && !os.IsNotExist(walkErr) {
		return result, apperr.IO("failed to scan books directory", map[string]any{"error": walkErr.Error()})
	}
	sort.Strings(untracked)
	for _, rel := range untracked {
		addIssue(VerifyIssue{
			Code: "ORPHAN_FILE", Severity: "warning", Path: rel, Message: "file is not tracked by any book",
		})
	}

	result.OK = true
	for _, issue := range result.Issues {
		if issue.Severity == "error" {
			result.OK = false
			break
		}
	}
	return result, nil
}
