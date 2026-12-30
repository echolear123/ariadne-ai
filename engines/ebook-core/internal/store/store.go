// Package store 实现 library 的 SQLite 存储、双写 OPF、导入去重、全文索引与阅读读取。
package store

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	_ "modernc.org/sqlite"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/model"
	"ariadne/ebook-core/internal/plugin"
	"ariadne/ebook-core/internal/protocol"
	"ariadne/ebook-core/internal/textnorm"
)

const maxBookFileSize = 512 << 20 // 512 MiB

// Store 持有书库根目录与两个 SQLite 连接。
type Store struct {
	Root     string
	BooksDir string

	meta *sql.DB
	fts  *sql.DB

	readerCache *readerCache
}

type dbtx interface {
	Exec(query string, args ...any) (sql.Result, error)
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

func sqliteDSN(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	p := filepath.ToSlash(abs)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	u := &url.URL{Scheme: "file", Path: p}
	return u.String() + "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
}

func openSQLite(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", sqliteDSN(path))
	if err != nil {
		return nil, apperr.DB("failed to open sqlite database", map[string]any{"path": path, "error": err.Error()})
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, apperr.DB("failed to connect sqlite database", map[string]any{"path": path, "error": err.Error()})
	}
	return db, nil
}

// Open 打开（必要时初始化）书库。
func Open(root string) (*Store, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, apperr.IO("invalid library root", map[string]any{"root": root, "error": err.Error()})
	}
	booksDir := filepath.Join(absRoot, "books")
	if err := os.MkdirAll(booksDir, 0o755); err != nil {
		return nil, apperr.IO("failed to create library directory", map[string]any{"path": booksDir, "error": err.Error()})
	}

	meta, err := openSQLite(filepath.Join(absRoot, "metadata.db"))
	if err != nil {
		return nil, err
	}
	if err := migrateMetadata(meta); err != nil {
		_ = meta.Close()
		return nil, err
	}
	fts, err := openSQLite(filepath.Join(absRoot, "full-text-search.db"))
	if err != nil {
		_ = meta.Close()
		return nil, err
	}
	if err := migrateFTS(fts); err != nil {
		_ = meta.Close()
		_ = fts.Close()
		return nil, err
	}
	s := &Store{Root: absRoot, BooksDir: booksDir, meta: meta, fts: fts, readerCache: newReaderCache(8)}
	if err := s.ensureLibraryInfo(); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

// InitResult 是 init 命令响应。
type InitResult struct {
	LibraryRoot   string `json:"library_root"`
	MetadataDB    string `json:"metadata_db"`
	FTSDB         string `json:"fts_db"`
	SchemaVersion int    `json:"schema_version"`
	Created       bool   `json:"created"`
}

// Init 初始化书库并报告是否新建。
func Init(root string) (result InitResult, err error) {
	absRoot, absErr := filepath.Abs(root)
	if absErr != nil {
		return InitResult{}, apperr.IO("invalid library root", map[string]any{"root": root, "error": absErr.Error()})
	}
	_, statErr := os.Stat(filepath.Join(absRoot, "metadata.db"))
	created := os.IsNotExist(statErr)
	s, err := Open(absRoot)
	if err != nil {
		return InitResult{}, err
	}
	defer s.Close()
	return InitResult{
		LibraryRoot:   s.Root,
		MetadataDB:    filepath.Join(s.Root, "metadata.db"),
		FTSDB:         filepath.Join(s.Root, "full-text-search.db"),
		SchemaVersion: metadataSchemaVersion,
		Created:       created,
	}, nil
}

// InitResult 返回已打开 Store 的初始化信息（不重新执行迁移）。
func (s *Store) InitResult() InitResult {
	return InitResult{
		LibraryRoot:   s.Root,
		MetadataDB:    filepath.Join(s.Root, "metadata.db"),
		FTSDB:         filepath.Join(s.Root, "full-text-search.db"),
		SchemaVersion: metadataSchemaVersion,
		Created:       false,
	}
}

func (s *Store) ensureLibraryInfo() error {
	now := textnorm.NowISO(time.Now())
	items := []struct{ k, v string }{
		{"library_id", uuid.NewString()},
		{"created_at", now},
		{"engine_version", protocol.EngineVersion},
	}
	tx, err := s.meta.Begin()
	if err != nil {
		return apperr.DB("failed to begin library_info tx", map[string]any{"error": err.Error()})
	}
	defer tx.Rollback()
	for _, item := range items {
		if _, err := tx.Exec("INSERT OR IGNORE INTO library_info(key, value) VALUES (?, ?)", item.k, item.v); err != nil {
			return apperr.DB("failed to initialize library_info", map[string]any{"error": err.Error()})
		}
	}
	if err := tx.Commit(); err != nil {
		return apperr.DB("failed to commit library_info", map[string]any{"error": err.Error()})
	}
	return nil
}

// Close 关闭两个数据库连接。
func (s *Store) Close() error {
	var firstErr error
	if s.meta != nil {
		if err := s.meta.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if s.fts != nil {
		if err := s.fts.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// MetaDB 暴露元数据连接（仅供 commands 层 count 等只读需求）。
func (s *Store) MetaDB() *sql.DB { return s.meta }

// FTSDB 暴露全文索引连接（仅供同一模块使用）。
func (s *Store) FTSDB() *sql.DB { return s.fts }

func nowISO() string {
	return textnorm.NowISO(time.Now())
}

func nullIfEmpty(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

func scanNullString(ns sql.NullString) string {
	if ns.Valid {
		return ns.String
	}
	return ""
}

// bookDir 返回书籍目录绝对路径（校验不逃逸 books 目录）。
func (s *Store) bookDir(relPath string) (string, error) {
	clean := filepath.Clean(filepath.FromSlash(relPath))
	if relPath == "" || filepath.IsAbs(clean) || clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", apperr.IO("invalid book path", map[string]any{"path": relPath})
	}
	full := filepath.Join(s.BooksDir, clean)
	rel, err := filepath.Rel(s.BooksDir, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", apperr.IO("book path escapes library", map[string]any{"path": relPath})
	}
	return full, nil
}

func (s *Store) bookFilePath(bookPath, fileName string) (string, error) {
	if fileName == "" || strings.ContainsAny(fileName, `/\`) || fileName == "." || fileName == ".." {
		return "", apperr.IO("invalid format file name", map[string]any{"name": fileName})
	}
	dir, err := s.bookDir(bookPath)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, fileName), nil
}

// FormatFromPath 根据扩展名推断格式名。
func FormatFromPath(path string) string {
	ext := strings.TrimPrefix(filepath.Ext(path), ".")
	return textnorm.NormalizeFormat(ext)
}

// decodeFile 打开任意文件并用注册的 codec 解码。
func decodeFile(ctx context.Context, path, format string) (model.Book, error) {
	format = textnorm.NormalizeFormat(format)
	if format == "" {
		format = FormatFromPath(path)
	}
	codec, ok := plugin.LookupFormat(format)
	if !ok {
		return model.Book{}, apperr.UnsupportedFormat("unsupported format", map[string]any{"format": format, "path": path})
	}
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return model.Book{}, apperr.NotFound("file not found", map[string]any{"path": path})
		}
		return model.Book{}, apperr.IO("failed to stat file", map[string]any{"path": path, "error": err.Error()})
	}
	if info.IsDir() {
		return model.Book{}, apperr.Invalid("path is a directory", map[string]any{"path": path})
	}
	if info.Size() > maxBookFileSize {
		return model.Book{}, apperr.Invalid("file exceeds 512 MiB limit", map[string]any{"path": path, "size": info.Size()})
	}
	f, err := os.Open(path)
	if err != nil {
		return model.Book{}, apperr.IO("failed to open file", map[string]any{"path": path, "error": err.Error()})
	}
	defer f.Close()
	src := &fileSource{f: f, size: info.Size(), name: filepath.Base(path)}
	book, err := codec.Decode(ctx, src)
	if err != nil {
		return model.Book{}, err
	}
	return book, nil
}

// ParseFile 解析任意格式文件但不写库（供 parse 命令使用）。
func ParseFile(ctx context.Context, path, format string) (model.Book, string, error) {
	format = textnorm.NormalizeFormat(format)
	if format == "" {
		format = FormatFromPath(path)
	}
	book, err := decodeFile(ctx, path, format)
	if err != nil {
		return model.Book{}, format, err
	}
	if book.SourceFormat == "" {
		book.SourceFormat = format
	}
	return book, format, nil
}

type fileSource struct {
	f    *os.File
	size int64
	name string
}

func (s *fileSource) ReadAt(p []byte, off int64) (int, error) { return s.f.ReadAt(p, off) }
func (s *fileSource) Size() int64                             { return s.size }
func (s *fileSource) Name() string                            { return s.name }

// decodeBookFormat 从书库中解码指定书/格式的文件（命中 readerCache 时跳过磁盘解包）。
func (s *Store) decodeBookFormat(ctx context.Context, bookID int64, formatOpt string) (model.BookDetail, model.FormatFile, model.Book, error) {
	detail, err := s.GetBook(bookID)
	if err != nil {
		return model.BookDetail{}, model.FormatFile{}, model.Book{}, err
	}
	ff, err := pickFormat(detail, formatOpt)
	if err != nil {
		return model.BookDetail{}, model.FormatFile{}, model.Book{}, err
	}
	key := readerCacheKey{bookID: bookID, format: ff.Format, sha256: ff.SHA256}
	if s.readerCache != nil {
		if book, ok := s.readerCache.get(key); ok {
			return detail, ff, book, nil
		}
	}
	fullPath, err := s.bookFilePath(detail.Path, ff.Name)
	if err != nil {
		return model.BookDetail{}, model.FormatFile{}, model.Book{}, err
	}
	book, err := decodeFile(ctx, fullPath, ff.Format)
	if err != nil {
		return model.BookDetail{}, model.FormatFile{}, model.Book{}, err
	}
	if s.readerCache != nil {
		s.readerCache.put(key, book)
	}
	return detail, ff, book, nil
}

func contextErr(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return apperr.IO("operation canceled", map[string]any{"error": err.Error()})
	}
	return nil
}
