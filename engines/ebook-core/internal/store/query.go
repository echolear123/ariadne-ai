package store

import (
	"database/sql"
	"fmt"
	"sort"
	"strings"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/model"
)

var formatPriority = map[string]int{
	"EPUB": 1, "PDF": 2, "AZW3": 3, "MOBI": 4, "CBZ": 5, "TXT": 6, "MD": 7,
}

func sortFormatNames(formats []string) []string {
	out := append([]string(nil), formats...)
	sort.SliceStable(out, func(i, j int) bool {
		pi, okI := formatPriority[out[i]]
		pj, okJ := formatPriority[out[j]]
		if !okI {
			pi = 99
		}
		if !okJ {
			pj = 99
		}
		if pi != pj {
			return pi < pj
		}
		return out[i] < out[j]
	})
	return out
}

func sortFormatFiles(files []model.FormatFile) []model.FormatFile {
	out := append([]model.FormatFile(nil), files...)
	sort.SliceStable(out, func(i, j int) bool {
		pi, okI := formatPriority[out[i].Format]
		pj, okJ := formatPriority[out[j].Format]
		if !okI {
			pi = 99
		}
		if !okJ {
			pj = 99
		}
		if pi != pj {
			return pi < pj
		}
		return out[i].Format < out[j].Format
	})
	return out
}

// ListOptions 是 list 命令参数。
type ListOptions struct {
	Limit  int    `json:"limit"`
	Offset int    `json:"offset"`
	Sort   string `json:"sort"`
	Order  string `json:"order"`
}

// ListResult 是 list 响应。
type ListResult struct {
	Total int                 `json:"total"`
	Items []model.BookSummary `json:"items"`
}

func normalizeListOptions(opts ListOptions) (ListOptions, error) {
	if opts.Limit == 0 {
		opts.Limit = 50
	}
	if opts.Limit < 1 || opts.Limit > 500 {
		return opts, apperr.Invalid("limit must be between 1 and 500", map[string]any{"limit": opts.Limit})
	}
	if opts.Offset < 0 {
		return opts, apperr.Invalid("offset must be >= 0", map[string]any{"offset": opts.Offset})
	}
	if opts.Sort == "" {
		opts.Sort = "title"
	}
	switch opts.Sort {
	case "title", "authors", "timestamp", "pubdate", "rating", "series_index", "id":
	default:
		return opts, apperr.Invalid("unsupported sort field", map[string]any{"sort": opts.Sort})
	}
	if opts.Order == "" {
		opts.Order = "asc"
	}
	opts.Order = strings.ToLower(opts.Order)
	if opts.Order != "asc" && opts.Order != "desc" {
		return opts, apperr.Invalid("order must be asc or desc", map[string]any{"order": opts.Order})
	}
	return opts, nil
}

func sortExpression(field string) string {
	switch field {
	case "title":
		return "b.sort"
	case "authors":
		return "b.author_sort"
	case "timestamp":
		return "b.timestamp"
	case "pubdate":
		return "b.pubdate"
	case "rating":
		return "b.rating"
	case "series_index":
		return "b.series_index"
	case "id":
		return "b.id"
	default:
		return "b.sort"
	}
}

func (s *Store) listBooks(q dbtx, opts ListOptions) (ListResult, error) {
	norm, err := normalizeListOptions(opts)
	if err != nil {
		return ListResult{}, err
	}
	var total int
	if err := q.QueryRow("SELECT COUNT(*) FROM books").Scan(&total); err != nil {
		return ListResult{}, apperr.DB("failed to count books", map[string]any{"error": err.Error()})
	}
	query := fmt.Sprintf(
		"SELECT b.id FROM books b ORDER BY %s %s, b.id ASC LIMIT ? OFFSET ?",
		sortExpression(norm.Sort), strings.ToUpper(norm.Order),
	)
	rows, err := q.Query(query, norm.Limit, norm.Offset)
	if err != nil {
		return ListResult{}, apperr.DB("failed to query books", map[string]any{"error": err.Error()})
	}
	defer rows.Close()
	ids := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return ListResult{}, apperr.DB("failed to scan book id", map[string]any{"error": err.Error()})
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return ListResult{}, apperr.DB("failed to iterate books", map[string]any{"error": err.Error()})
	}
	details, err := loadBookDetailsBatch(q, ids)
	if err != nil {
		return ListResult{}, err
	}
	items := make([]model.BookSummary, 0, len(details))
	for _, detail := range details {
		items = append(items, detail.BookSummary)
	}
	return ListResult{Total: total, Items: items}, nil
}

// List 返回书目列表。
func (s *Store) List(opts ListOptions) (ListResult, error) {
	return s.listBooks(s.meta, opts)
}

// GetBook 返回完整书目详情。
func (s *Store) GetBook(bookID int64) (model.BookDetail, error) {
	return loadBookDetail(s.meta, bookID)
}

func loadBookDetail(q dbtx, id int64) (model.BookDetail, error) {
	var d model.BookDetail
	d.Identifiers = map[string]string{}
	d.Custom = map[string]any{}
	d.Authors = []string{}
	d.Tags = []string{}
	d.Formats = []string{}
	d.FormatFiles = []model.FormatFile{}

	var (
		pubdate, isbn, cover sql.NullString
	)
	err := q.QueryRow(`
		SELECT id, title, sort, author_sort, timestamp, last_modified, pubdate,
		       isbn, path, uuid, cover, rating
		FROM books WHERE id = ?`, id).Scan(
		&d.ID, &d.Title, &d.TitleSort, &d.AuthorSort, &d.Timestamp, &d.LastModified,
		&pubdate, &isbn, &d.Path, &d.UUID, &cover, &d.Rating,
	)
	if err == sql.ErrNoRows {
		return model.BookDetail{}, apperr.NotFound("book not found", map[string]any{"book_id": id})
	}
	if err != nil {
		return model.BookDetail{}, apperr.DB("failed to load book", map[string]any{"book_id": id, "error": err.Error()})
	}
	d.Pubdate = scanNullString(pubdate)
	d.ISBN = scanNullString(isbn)
	d.CoverFile = scanNullString(cover)
	d.HasCover = d.CoverFile != ""

	// 系列
	var (
		seriesName  sql.NullString
		seriesIndex sql.NullFloat64
	)
	if err := q.QueryRow(`
		SELECT s.name, b.series_index
		FROM books_series_link l
		JOIN series s ON s.id = l.series
		JOIN books b ON b.id = l.book
		WHERE l.book = ?`, id).Scan(&seriesName, &seriesIndex); err == nil && seriesName.Valid {
		idx := 1.0
		if seriesIndex.Valid {
			idx = seriesIndex.Float64
		}
		d.Series = &model.Series{Name: seriesName.String, Index: idx}
	}

	// 作者
	rows, err := q.Query(`SELECT a.name FROM books_authors_link l JOIN authors a ON a.id = l.author WHERE l.book = ? ORDER BY l.position, a.id`, id)
	if err != nil {
		return model.BookDetail{}, apperr.DB("failed to load authors", map[string]any{"book_id": id, "error": err.Error()})
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return model.BookDetail{}, apperr.DB("failed to scan author", map[string]any{"error": err.Error()})
		}
		d.Authors = append(d.Authors, name)
	}
	rows.Close()

	// 标签
	rows, err = q.Query(`SELECT t.name FROM books_tags_link l JOIN tags t ON t.id = l.tag WHERE l.book = ? ORDER BY t.name`, id)
	if err != nil {
		return model.BookDetail{}, apperr.DB("failed to load tags", map[string]any{"book_id": id, "error": err.Error()})
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return model.BookDetail{}, apperr.DB("failed to scan tag", map[string]any{"error": err.Error()})
		}
		d.Tags = append(d.Tags, name)
	}
	rows.Close()

	// 出版社
	var publisher sql.NullString
	if err := q.QueryRow(`SELECT p.name FROM books_publishers_link l JOIN publishers p ON p.id = l.publisher WHERE l.book = ? LIMIT 1`, id).Scan(&publisher); err == nil {
		d.Publisher = publisher.String
	}

	// 语言
	var lang sql.NullString
	if err := q.QueryRow(`SELECT l.code FROM books_languages_link bl JOIN languages l ON l.id = bl.language WHERE bl.book = ? ORDER BY l.id LIMIT 1`, id).Scan(&lang); err == nil {
		d.Language = lang.String
	}

	// 标识符
	rows, err = q.Query(`SELECT type, value FROM identifiers WHERE book = ? ORDER BY type, value`, id)
	if err != nil {
		return model.BookDetail{}, apperr.DB("failed to load identifiers", map[string]any{"book_id": id, "error": err.Error()})
	}
	for rows.Next() {
		var typ, val string
		if err := rows.Scan(&typ, &val); err != nil {
			rows.Close()
			return model.BookDetail{}, apperr.DB("failed to scan identifier", map[string]any{"error": err.Error()})
		}
		d.Identifiers[typ] = val
	}
	rows.Close()

	// 简介
	var comments sql.NullString
	if err := q.QueryRow(`SELECT text FROM comments WHERE book = ?`, id).Scan(&comments); err == nil {
		d.Comments = comments.String
	}

	// 格式
	rows, err = q.Query(`SELECT format, name, size, sha256, added_at FROM formats WHERE book = ? ORDER BY id`, id)
	if err != nil {
		return model.BookDetail{}, apperr.DB("failed to load formats", map[string]any{"book_id": id, "error": err.Error()})
	}
	for rows.Next() {
		var ff model.FormatFile
		if err := rows.Scan(&ff.Format, &ff.Name, &ff.Size, &ff.SHA256, &ff.AddedAt); err != nil {
			rows.Close()
			return model.BookDetail{}, apperr.DB("failed to scan format", map[string]any{"error": err.Error()})
		}
		d.FormatFiles = append(d.FormatFiles, ff)
	}
	rows.Close()
	d.FormatFiles = sortFormatFiles(d.FormatFiles)
	for _, ff := range d.FormatFiles {
		d.Formats = append(d.Formats, ff.Format)
	}
	return d, nil
}

func pickFormat(detail model.BookDetail, formatOpt string) (model.FormatFile, error) {
	if len(detail.FormatFiles) == 0 {
		return model.FormatFile{}, apperr.NotFound("book has no formats", map[string]any{"book_id": detail.ID})
	}
	if strings.TrimSpace(formatOpt) != "" {
		want := normalizeFormatName(formatOpt)
		for _, ff := range detail.FormatFiles {
			if ff.Format == want {
				return ff, nil
			}
		}
		return model.FormatFile{}, apperr.NotFound("format not found for book", map[string]any{"book_id": detail.ID, "format": want})
	}
	return detail.FormatFiles[0], nil
}

func normalizeFormatName(f string) string {
	return strings.ToUpper(strings.TrimPrefix(strings.TrimSpace(f), "."))
}
