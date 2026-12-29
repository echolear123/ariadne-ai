package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/model"
	"ariadne/ebook-core/internal/textnorm"
)

// UpdateOptions 是 update-metadata 命令参数。
type UpdateOptions struct {
	BookID   int64
	Reshelve *bool
	Patch    MetadataPatch
}

// UpdateResult 是 update-metadata 响应。
type UpdateResult struct {
	Book          model.BookDetail `json:"book"`
	ChangedFields []string         `json:"changed_fields"`
	Reshelved     bool             `json:"reshelved"`
	Formats       []string         `json:"formats"`
}

type movedPath struct {
	from string
	to   string
}

func reverseMoves(moves []movedPath) {
	for i := len(moves) - 1; i >= 0; i-- {
		_ = os.Rename(moves[i].to, moves[i].from)
	}
}

// UpdateMetadata 更新书目元数据、重写 OPF，并在需要时移动书目录/文件。
func (s *Store) UpdateMetadata(ctx context.Context, opts UpdateOptions) (UpdateResult, error) {
	if err := contextErr(ctx); err != nil {
		return UpdateResult{}, err
	}
	if opts.BookID <= 0 {
		return UpdateResult{}, apperr.Invalid("book_id must be positive", map[string]any{"book_id": opts.BookID})
	}
	reshelve := true
	if opts.Reshelve != nil {
		reshelve = *opts.Reshelve
	}
	tx, err := s.meta.Begin()
	if err != nil {
		return UpdateResult{}, apperr.DB("failed to begin update transaction", map[string]any{"error": err.Error()})
	}
	committed := false
	var moves []movedPath
	defer func() {
		if !committed {
			_ = tx.Rollback()
			reverseMoves(moves)
		}
	}()

	before, err := loadBookDetail(tx, opts.BookID)
	if err != nil {
		return UpdateResult{}, err
	}
	updated := cloneDetail(before)
	if err := applyPatch(&updated, opts.Patch); err != nil {
		return UpdateResult{}, err
	}
	if err := normalizeDetail(&updated); err != nil {
		return UpdateResult{}, err
	}
	changed := computeChangedFields(before, updated)
	updated.LastModified = nowISO()

	oldPath := before.Path
	newPath := oldPath
	renamedFormats := make([]model.FormatFile, 0)
	reshelved := false

	if reshelve {
		newPath = textnorm.BookRelPath(updated.AuthorSort, updated.TitleSort, updated.ID)
		oldDir, derr := s.bookDir(oldPath)
		if derr != nil {
			return UpdateResult{}, derr
		}
		newDir, derr := s.bookDir(newPath)
		if derr != nil {
			return UpdateResult{}, derr
		}
		if _, statErr := os.Stat(oldDir); statErr != nil {
			return UpdateResult{}, apperr.IO("book directory not found", map[string]any{"path": oldPath, "error": statErr.Error()})
		}
		// 计算格式文件名变更
		for i := range updated.FormatFiles {
			ff := &updated.FormatFiles[i]
			newName := textnorm.FileNameForTitle(updated.TitleSort, ff.Format)
			if newName != ff.Name {
				renamedFormats = append(renamedFormats, model.FormatFile{Format: ff.Format, Name: newName})
				ff.Name = newName
			}
		}
		if newPath != oldPath {
			if _, statErr := os.Stat(newDir); statErr == nil {
				return UpdateResult{}, apperr.Conflict("target book directory already exists", map[string]any{"path": newPath})
			}
			if err := os.MkdirAll(filepath.Dir(newDir), 0o755); err != nil {
				return UpdateResult{}, apperr.IO("failed to create parent directory", map[string]any{"error": err.Error()})
			}
			if err := os.Rename(oldDir, newDir); err != nil {
				return UpdateResult{}, apperr.IO("failed to move book directory", map[string]any{"from": oldPath, "to": newPath, "error": err.Error()})
			}
			moves = append(moves, movedPath{from: oldDir, to: newDir})
			reshelved = true
		}
		// 在（可能已移动的）目录内重命名格式文件
		targetDir := newDir
		for i := range updated.FormatFiles {
			ff := &updated.FormatFiles[i]
			// 通过重命名计划查找旧名
			oldName := ""
			for _, rn := range renamedFormats {
				if rn.Format == ff.Format {
					// 旧名：before 中同格式文件名
					for _, prev := range before.FormatFiles {
						if prev.Format == ff.Format {
							oldName = prev.Name
							break
						}
					}
					break
				}
			}
			if oldName == "" || oldName == ff.Name {
				continue
			}
			from := filepath.Join(targetDir, oldName)
			to := filepath.Join(targetDir, ff.Name)
			if err := os.Rename(from, to); err != nil {
				return UpdateResult{}, apperr.IO("failed to rename format file", map[string]any{"from": oldName, "to": ff.Name, "error": err.Error()})
			}
			moves = append(moves, movedPath{from: from, to: to})
		}
		updated.Path = newPath
		// 更新 FormatFiles 中 name（已在上面就地修改 ff.Name，同时保证 slice 中元素）
	} else {
		updated.Path = oldPath
	}

	if err := saveMetadataTx(tx, &updated); err != nil {
		return UpdateResult{}, err
	}
	for _, rn := range renamedFormats {
		if _, err := tx.Exec("UPDATE formats SET name = ? WHERE book = ? AND format = ?", rn.Name, updated.ID, rn.Format); err != nil {
			return UpdateResult{}, apperr.DB("failed to update format name", map[string]any{"error": err.Error()})
		}
	}

	finalDir, err := s.bookDir(updated.Path)
	if err != nil {
		return UpdateResult{}, err
	}
	if err := writeOPFFile(finalDir, updated); err != nil {
		return UpdateResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return UpdateResult{}, apperr.DB("failed to commit metadata update", map[string]any{"error": err.Error()})
	}
	committed = true

	final, err := s.GetBook(opts.BookID)
	if err != nil {
		return UpdateResult{}, err
	}
	if changed == nil {
		changed = []string{}
	}
	return UpdateResult{
		Book:          final,
		ChangedFields: changed,
		Reshelved:     reshelved,
		Formats:       final.Formats,
	}, nil
}

// DeleteResult 是 delete 命令响应。
type DeleteResult struct {
	BookID  int64 `json:"book_id"`
	Deleted bool  `json:"deleted"`
}

// Delete 删除书目（数据库 + FTS + 可选文件）。
func (s *Store) Delete(bookID int64, purgeFiles bool) (DeleteResult, []string, error) {
	if bookID <= 0 {
		return DeleteResult{}, nil, apperr.Invalid("book_id must be positive", map[string]any{"book_id": bookID})
	}
	detail, err := s.GetBook(bookID)
	if err != nil {
		return DeleteResult{}, nil, err
	}
	tx, err := s.meta.Begin()
	if err != nil {
		return DeleteResult{}, nil, apperr.DB("failed to begin delete transaction", map[string]any{"error": err.Error()})
	}
	res, err := tx.Exec("DELETE FROM books WHERE id = ?", bookID)
	if err != nil {
		_ = tx.Rollback()
		return DeleteResult{}, nil, apperr.DB("failed to delete book", map[string]any{"error": err.Error()})
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		_ = tx.Rollback()
		return DeleteResult{}, nil, apperr.NotFound("book not found", map[string]any{"book_id": bookID})
	}
	if err := tx.Commit(); err != nil {
		return DeleteResult{}, nil, apperr.DB("failed to commit delete", map[string]any{"error": err.Error()})
	}
	warnings := []string{}
	if err := s.deleteFTSBook(bookID); err != nil {
		warnings = append(warnings, err.Error())
	}
	if purgeFiles && strings.TrimSpace(detail.Path) != "" {
		dir, derr := s.bookDir(detail.Path)
		if derr != nil {
			warnings = append(warnings, derr.Error())
		} else if rerr := os.RemoveAll(dir); rerr != nil {
			warnings = append(warnings, "failed to remove book directory: "+rerr.Error())
		}
	}
	return DeleteResult{BookID: bookID, Deleted: true}, warnings, nil
}
