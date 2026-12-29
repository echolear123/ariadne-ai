package store

import (
	"context"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/google/uuid"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/model"
	"ariadne/ebook-core/internal/protocol"
	"ariadne/ebook-core/internal/textnorm"
)

// RebuildOptions 是 rebuild 命令参数。
type RebuildOptions struct {
	FromOPF bool
}

// RebuildResult 是 rebuild 响应。
type RebuildResult struct {
	BooksFound     int      `json:"books_found"`
	BooksRestored  int      `json:"books_restored"`
	FormatsIndexed int      `json:"formats_indexed"`
	Untracked      []string `json:"untracked"`
	Warnings       []string `json:"warnings"`
}

type rebuildFile struct {
	Format  string
	Name    string
	AbsPath string
	Size    int64
	SHA256  string
}

type rebuildBook struct {
	RelPath   string
	AbsDir    string
	HasID     bool
	DirID     int64
	Detail    model.BookDetail
	Files     []rebuildFile
	CoverFile string
}

var rebuildKnownExts = map[string]bool{
	"epub": true, "pdf": true, "txt": true, "md": true,
	"mobi": true, "azw3": true, "cbz": true,
}

func isImageFileName(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp":
		return true
	}
	return false
}

// Rebuild 扫描书目录（metadata.opf + 格式文件）并重建两个 SQLite 库。
func (s *Store) Rebuild(ctx context.Context, opts RebuildOptions) (RebuildResult, error) {
	if err := contextErr(ctx); err != nil {
		return RebuildResult{}, err
	}
	result := RebuildResult{Untracked: []string{}, Warnings: []string{}}

	// 扫描文件
	dirFiles := map[string][]string{}
	err := filepath.WalkDir(s.BooksDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		relDir, relErr := filepath.Rel(s.BooksDir, filepath.Dir(p))
		if relErr != nil {
			return nil
		}
		key := filepath.ToSlash(relDir)
		dirFiles[key] = append(dirFiles[key], p)
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		return result, apperr.IO("failed to scan books directory", map[string]any{"error": err.Error()})
	}

	bookDirs := make([]string, 0)
	for dir, files := range dirFiles {
		if dir == "." || dir == "" {
			continue
		}
		hasFormat := false
		for _, f := range files {
			ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(f), "."))
			if rebuildKnownExts[ext] {
				hasFormat = true
				break
			}
		}
		if hasFormat {
			bookDirs = append(bookDirs, dir)
		}
	}
	sort.Strings(bookDirs)

	bookSet := map[string]bool{}
	for _, d := range bookDirs {
		bookSet[d] = true
	}
	untracked := map[string]bool{}
	allowedForBookDir := map[string]map[string]bool{}

	books := make([]rebuildBook, 0, len(bookDirs))
	for _, relPath := range bookDirs {
		if err := contextErr(ctx); err != nil {
			return result, err
		}
		absDir := filepath.Join(s.BooksDir, filepath.FromSlash(relPath))
		files := append([]string(nil), dirFiles[relPath]...)
		sort.Strings(files)
		allowed := map[string]bool{"metadata.opf": true, "thumb.jpg": true}

		rb := rebuildBook{RelPath: relPath, AbsDir: absDir}
		base := path.Base(relPath)
		if id, ok := textnorm.ParseDirID(base); ok {
			rb.HasID = true
			rb.DirID = id
		}

		// OPF
		var parsed opfParsed
		hasParsed := false
		opfAbs := filepath.Join(absDir, "metadata.opf")
		if opts.FromOPF {
			if data, rerr := os.ReadFile(opfAbs); rerr == nil {
				if p, perr := ParseOPF(data); perr == nil {
					parsed = p
					hasParsed = true
				} else {
					result.Warnings = append(result.Warnings, "failed to parse metadata.opf in "+relPath+": "+perr.Error())
				}
			}
		}

		// 格式文件
		for _, f := range files {
			name := filepath.Base(f)
			ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
			if !rebuildKnownExts[ext] {
				if isImageFileName(name) && strings.HasPrefix(strings.ToLower(name), "cover") {
					allowed[name] = true
					rb.CoverFile = name
				}
				continue
			}
			allowed[name] = true
			sum, size, herr := sha256File(f)
			if herr != nil {
				return result, herr
			}
			rb.Files = append(rb.Files, rebuildFile{
				Format:  textnorm.NormalizeFormat(ext),
				Name:    name,
				AbsPath: f,
				Size:    size,
				SHA256:  sum,
			})
		}
		allowedForBookDir[relPath] = allowed

		var detail model.BookDetail
		if hasParsed && strings.TrimSpace(parsed.Metadata.Title) != "" {
			detail = detailFromBook(model.Book{Metadata: parsed.Metadata})
			if strings.TrimSpace(parsed.AuthorSort) != "" {
				detail.AuthorSort = parsed.AuthorSort
			}
			if parsed.UUID != "" {
				detail.UUID = parsed.UUID
			}
			if parsed.CoverFile != "" {
				if _, ok := allowed[parsed.CoverFile]; ok {
					rb.CoverFile = parsed.CoverFile
				} else if st, statErr := os.Stat(filepath.Join(absDir, parsed.CoverFile)); statErr == nil && !st.IsDir() {
					rb.CoverFile = parsed.CoverFile
					allowed[parsed.CoverFile] = true
				}
			}
		} else {
			// 无有效 OPF：用格式解析补齐元数据
			decoded := false
			for _, f := range rb.Files {
				book, derr := decodeFile(ctx, f.AbsPath, f.Format)
				if derr != nil {
					result.Warnings = append(result.Warnings, "failed to decode "+path.Join(relPath, f.Name)+": "+apperr.From(derr).Message)
					continue
				}
				detail = detailFromBook(book)
				decoded = true
				break
			}
			if !decoded {
				fallbackTitle := strings.TrimSpace(base)
				if rb.HasID {
					if idx := strings.LastIndex(fallbackTitle, " ("); idx > 0 {
						fallbackTitle = strings.TrimSpace(fallbackTitle[:idx])
					}
				}
				if fallbackTitle == "" {
					fallbackTitle = "未命名"
				}
				detail = model.BookDetail{BookSummary: model.BookSummary{Title: fallbackTitle}, Identifiers: map[string]string{}, Custom: map[string]any{}}
			}
		}
		detail.Path = relPath
		detail.UUID = uuid.NewString()
		if hasParsed && parsed.UUID != "" {
			detail.UUID = parsed.UUID
		}
		if rb.CoverFile != "" {
			detail.CoverFile = rb.CoverFile
			detail.HasCover = true
		}
		now := nowISO()
		detail.Timestamp = now
		detail.LastModified = now
		detail.FormatFiles = make([]model.FormatFile, 0, len(rb.Files))
		for _, f := range rb.Files {
			detail.FormatFiles = append(detail.FormatFiles, model.FormatFile{
				Format: f.Format, Name: f.Name, Size: f.Size, SHA256: f.SHA256, AddedAt: now,
			})
		}
		detail.Formats = []string{}
		refreshDetailFormats(&detail)
		if strings.TrimSpace(detail.Title) == "" {
			detail.Title = strings.TrimSpace(base)
		}
		if err := normalizeDetail(&detail); err != nil {
			result.Warnings = append(result.Warnings, "invalid metadata for "+relPath+": "+apperr.From(err).Message)
			return result, err
		}
		rb.Detail = detail
		books = append(books, rb)
	}

	// 未跟踪文件
	for dir, files := range dirFiles {
		if bookSet[dir] {
			allowed := allowedForBookDir[dir]
			for _, f := range files {
				name := filepath.Base(f)
				if allowed[name] || strings.HasPrefix(name, ".tmp-") || strings.HasPrefix(name, ".copy-") {
					continue
				}
				rel, _ := filepath.Rel(s.BooksDir, f)
				untracked[filepath.ToSlash(rel)] = true
			}
			continue
		}
		for _, f := range files {
			rel, _ := filepath.Rel(s.BooksDir, f)
			untracked[filepath.ToSlash(rel)] = true
		}
	}
	for rel := range untracked {
		result.Untracked = append(result.Untracked, rel)
	}
	sort.Strings(result.Untracked)
	result.BooksFound = len(books)

	// 保留 library_info 后重建数据库
	if err := s.resetDatabases(); err != nil {
		return result, err
	}

	// 分配 ID
	maxID := int64(0)
	for _, b := range books {
		if b.HasID && b.DirID > maxID {
			maxID = b.DirID
		}
	}
	nextID := maxID + 1

	tx, err := s.meta.Begin()
	if err != nil {
		return result, apperr.DB("failed to begin rebuild transaction", map[string]any{"error": err.Error()})
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	assigned := make([]int64, len(books))
	for i := range books {
		b := &books[i]
		alreadyUsed := containsID(assigned[:i], b.DirID)
		var useID int64
		if b.HasID && !alreadyUsed {
			useID = b.DirID
			if useID > maxID {
				maxID = useID
			}
		} else {
			if b.HasID {
				result.Warnings = append(result.Warnings, "duplicate directory id for "+b.RelPath+", reassigning")
			}
			useID = nextID
			nextID++
		}
		for containsID(assigned[:i], useID) {
			useID = nextID
			nextID++
		}
		assigned[i] = useID
		if useID >= nextID {
			nextID = useID + 1
		}
		if err := insertRestoredBook(tx, useID, b); err != nil {
			return result, err
		}
		b.Detail.ID = useID
		if err := writeOPFFile(b.AbsDir, b.Detail); err != nil {
			result.Warnings = append(result.Warnings, "failed to rewrite OPF in "+b.RelPath+": "+err.Error())
		}
		result.BooksRestored++
	}
	if err := tx.Commit(); err != nil {
		return result, apperr.DB("failed to commit rebuild", map[string]any{"error": err.Error()})
	}
	committed = true

	// 全量重建 FTS
	for i := range books {
		b := &books[i]
		for _, f := range b.Files {
			if err := contextErr(ctx); err != nil {
				return result, err
			}
			book, derr := decodeFile(ctx, f.AbsPath, f.Format)
			if derr != nil {
				ae := apperr.From(derr)
				_ = s.writeFTSText(b.Detail.ID, f.Format, f.SHA256, f.Size, "", ae.Code+": "+ae.Message)
				result.Warnings = append(result.Warnings, "failed to index "+path.Join(b.RelPath, f.Name)+": "+ae.Message)
				continue
			}
			text := bookSearchableText(book)
			if err := s.indexFTSText(b.Detail.ID, f.Format, f.SHA256, f.Size, text); err != nil {
				result.Warnings = append(result.Warnings, "failed to write FTS for "+path.Join(b.RelPath, f.Name)+": "+err.Error())
				continue
			}
			result.FormatsIndexed++
		}
	}
	return result, nil
}

func containsID(ids []int64, want int64) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}

// assignedIDUsed 判断目录 ID 是否已在先前分配中使用（忽略 0 占位）。
func insertRestoredBook(tx dbtx, id int64, b *rebuildBook) error {
	d := &b.Detail
	if d.UUID == "" {
		d.UUID = uuid.NewString()
	}
	now := nowISO()
	d.Timestamp = now
	d.LastModified = now
	res, err := tx.Exec(`
		INSERT INTO books(id, title, sort, author_sort, timestamp, last_modified, pubdate, series_index, isbn, path, uuid, cover, rating)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, d.Title, d.TitleSort, d.AuthorSort, d.Timestamp, d.LastModified,
		nullIfEmpty(d.Pubdate), seriesIndexValue(*d), nullIfEmpty(d.ISBN),
		d.Path, d.UUID, nullIfEmpty(d.CoverFile), d.Rating,
	)
	if err != nil {
		return apperr.DB("failed to restore book row", map[string]any{"book_id": id, "error": err.Error()})
	}
	_, _ = res.LastInsertId()
	d.ID = id
	if err := saveMetadataTx(tx, d); err != nil {
		return err
	}
	for _, ff := range d.FormatFiles {
		if _, err := tx.Exec(`
			INSERT INTO formats(book, format, name, size, sha256, added_at)
			VALUES (?, ?, ?, ?, ?, ?)`,
			id, ff.Format, ff.Name, ff.Size, ff.SHA256, ff.AddedAt); err != nil {
			return apperr.DB("failed to restore format row", map[string]any{"book_id": id, "format": ff.Format, "error": err.Error()})
		}
	}
	return nil
}

func (s *Store) resetDatabases() error {
	info := map[string]string{}
	if rows, err := s.meta.Query("SELECT key, value FROM library_info"); err == nil {
		for rows.Next() {
			var k, v string
			if rows.Scan(&k, &v) == nil {
				info[k] = v
			}
		}
		rows.Close()
	}
	if s.meta != nil {
		_ = s.meta.Close()
		s.meta = nil
	}
	if s.fts != nil {
		_ = s.fts.Close()
		s.fts = nil
	}
	metaPath := filepath.Join(s.Root, "metadata.db")
	ftsPath := filepath.Join(s.Root, "full-text-search.db")
	for _, p := range []string{
		metaPath, metaPath + "-wal", metaPath + "-shm", metaPath + "-journal",
		ftsPath, ftsPath + "-wal", ftsPath + "-shm", ftsPath + "-journal",
	} {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return apperr.IO("failed to remove old database file", map[string]any{"path": p, "error": err.Error()})
		}
	}
	meta, err := openSQLite(metaPath)
	if err != nil {
		return err
	}
	if err := migrateMetadata(meta); err != nil {
		_ = meta.Close()
		return err
	}
	fts, err := openSQLite(ftsPath)
	if err != nil {
		_ = meta.Close()
		return err
	}
	if err := migrateFTS(fts); err != nil {
		_ = meta.Close()
		_ = fts.Close()
		return err
	}
	s.meta = meta
	s.fts = fts
	libraryID := info["library_id"]
	if libraryID == "" {
		libraryID = uuid.NewString()
	}
	createdAt := info["created_at"]
	if createdAt == "" {
		createdAt = nowISO()
	}
	for _, kv := range [][2]string{
		{"library_id", libraryID},
		{"created_at", createdAt},
		{"engine_version", protocol.EngineVersion},
	} {
		if _, err := s.meta.Exec("INSERT OR REPLACE INTO library_info(key, value) VALUES (?, ?)", kv[0], kv[1]); err != nil {
			return apperr.DB("failed to restore library_info", map[string]any{"error": err.Error()})
		}
	}
	return nil
}
