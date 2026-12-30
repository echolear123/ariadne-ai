package store

import (
	"database/sql"
	"strings"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/model"
)

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func idArgs(ids []int64) []any {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return args
}

func emptyBookDetail(id int64) model.BookDetail {
	return model.BookDetail{
		BookSummary: model.BookSummary{
			ID:      id,
			Authors: []string{},
			Tags:    []string{},
			Formats: []string{},
		},
		Identifiers: map[string]string{},
		Custom:      map[string]any{},
		FormatFiles: []model.FormatFile{},
	}
}

// loadBookDetailsBatch 批量加载书目关联表，避免 list/search 的逐书 N+1 查询。
func loadBookDetailsBatch(q dbtx, ids []int64) ([]model.BookDetail, error) {
	result := make([]model.BookDetail, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	indexByID := make(map[int64]int, len(ids))
	for i, id := range ids {
		indexByID[id] = i
		result[i] = emptyBookDetail(id)
	}
	args := idArgs(ids)
	in := placeholders(len(ids))

	// 1. books 主表
	rows, err := q.Query(`SELECT id, title, sort, author_sort, timestamp, last_modified, pubdate,
		isbn, path, uuid, cover, rating FROM books WHERE id IN (`+in+`)`, args...)
	if err != nil {
		return nil, apperr.DB("failed to load books batch", map[string]any{"error": err.Error()})
	}
	found := make([]bool, len(ids))
	for rows.Next() {
		var (
			d             model.BookDetail
			pubdate, isbn sql.NullString
			cover         sql.NullString
		)
		if err := rows.Scan(
			&d.ID, &d.Title, &d.TitleSort, &d.AuthorSort, &d.Timestamp, &d.LastModified,
			&pubdate, &isbn, &d.Path, &d.UUID, &cover, &d.Rating,
		); err != nil {
			rows.Close()
			return nil, apperr.DB("failed to scan book batch", map[string]any{"error": err.Error()})
		}
		idx, ok := indexByID[d.ID]
		if !ok {
			continue
		}
		d.Pubdate = scanNullString(pubdate)
		d.ISBN = scanNullString(isbn)
		d.CoverFile = scanNullString(cover)
		d.HasCover = d.CoverFile != ""
		d.Identifiers = map[string]string{}
		d.Custom = map[string]any{}
		d.Authors = []string{}
		d.Tags = []string{}
		d.Formats = []string{}
		d.FormatFiles = []model.FormatFile{}
		result[idx] = d
		found[idx] = true
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, apperr.DB("failed to iterate books batch", map[string]any{"error": err.Error()})
	}
	rows.Close()
	for i, ok := range found {
		if !ok {
			return nil, apperr.NotFound("book not found", map[string]any{"book_id": ids[i]})
		}
	}

	// 2. 系列
	seriesRows, err := q.Query(`SELECT l.book, s.name, b.series_index
		FROM books_series_link l
		JOIN series s ON s.id = l.series
		JOIN books b ON b.id = l.book
		WHERE l.book IN (`+in+`)`, args...)
	if err != nil {
		return nil, apperr.DB("failed to load series batch", map[string]any{"error": err.Error()})
	}
	for seriesRows.Next() {
		var (
			bookID int64
			name   sql.NullString
			idx    sql.NullFloat64
		)
		if err := seriesRows.Scan(&bookID, &name, &idx); err != nil {
			seriesRows.Close()
			return nil, apperr.DB("failed to scan series batch", map[string]any{"error": err.Error()})
		}
		if pos, ok := indexByID[bookID]; ok && name.Valid {
			value := 1.0
			if idx.Valid {
				value = idx.Float64
			}
			result[pos].Series = &model.Series{Name: name.String, Index: value}
		}
	}
	if err := seriesRows.Err(); err != nil {
		seriesRows.Close()
		return nil, apperr.DB("failed to iterate series batch", map[string]any{"error": err.Error()})
	}
	seriesRows.Close()

	// 3. 作者
	authorRows, err := q.Query(`SELECT l.book, a.name
		FROM books_authors_link l JOIN authors a ON a.id = l.author
		WHERE l.book IN (`+in+`) ORDER BY l.book, l.position, a.id`, args...)
	if err != nil {
		return nil, apperr.DB("failed to load authors batch", map[string]any{"error": err.Error()})
	}
	for authorRows.Next() {
		var bookID int64
		var name string
		if err := authorRows.Scan(&bookID, &name); err != nil {
			authorRows.Close()
			return nil, apperr.DB("failed to scan authors batch", map[string]any{"error": err.Error()})
		}
		if pos, ok := indexByID[bookID]; ok {
			result[pos].Authors = append(result[pos].Authors, name)
		}
	}
	if err := authorRows.Err(); err != nil {
		authorRows.Close()
		return nil, apperr.DB("failed to iterate authors batch", map[string]any{"error": err.Error()})
	}
	authorRows.Close()

	// 4. 标签
	tagRows, err := q.Query(`SELECT l.book, t.name
		FROM books_tags_link l JOIN tags t ON t.id = l.tag
		WHERE l.book IN (`+in+`) ORDER BY l.book, t.name`, args...)
	if err != nil {
		return nil, apperr.DB("failed to load tags batch", map[string]any{"error": err.Error()})
	}
	for tagRows.Next() {
		var bookID int64
		var name string
		if err := tagRows.Scan(&bookID, &name); err != nil {
			tagRows.Close()
			return nil, apperr.DB("failed to scan tags batch", map[string]any{"error": err.Error()})
		}
		if pos, ok := indexByID[bookID]; ok {
			result[pos].Tags = append(result[pos].Tags, name)
		}
	}
	if err := tagRows.Err(); err != nil {
		tagRows.Close()
		return nil, apperr.DB("failed to iterate tags batch", map[string]any{"error": err.Error()})
	}
	tagRows.Close()

	// 5. 出版社（每书取第一条）
	pubRows, err := q.Query(`SELECT l.book, p.name
		FROM books_publishers_link l JOIN publishers p ON p.id = l.publisher
		WHERE l.book IN (`+in+`) ORDER BY l.book, p.id`, args...)
	if err != nil {
		return nil, apperr.DB("failed to load publishers batch", map[string]any{"error": err.Error()})
	}
	pubSeen := make(map[int64]bool, len(ids))
	for pubRows.Next() {
		var bookID int64
		var name string
		if err := pubRows.Scan(&bookID, &name); err != nil {
			pubRows.Close()
			return nil, apperr.DB("failed to scan publishers batch", map[string]any{"error": err.Error()})
		}
		if pos, ok := indexByID[bookID]; ok && !pubSeen[bookID] {
			pubSeen[bookID] = true
			result[pos].Publisher = name
		}
	}
	pubRows.Close()

	// 6. 语言（每书取第一条）
	langRows, err := q.Query(`SELECT bl.book, l.code
		FROM books_languages_link bl JOIN languages l ON l.id = bl.language
		WHERE bl.book IN (`+in+`) ORDER BY bl.book, l.id`, args...)
	if err != nil {
		return nil, apperr.DB("failed to load languages batch", map[string]any{"error": err.Error()})
	}
	langSeen := make(map[int64]bool, len(ids))
	for langRows.Next() {
		var bookID int64
		var code string
		if err := langRows.Scan(&bookID, &code); err != nil {
			langRows.Close()
			return nil, apperr.DB("failed to scan languages batch", map[string]any{"error": err.Error()})
		}
		if pos, ok := indexByID[bookID]; ok && !langSeen[bookID] {
			langSeen[bookID] = true
			result[pos].Language = code
		}
	}
	langRows.Close()

	// 7. 标识符
	idRows, err := q.Query(`SELECT book, type, value FROM identifiers
		WHERE book IN (`+in+`) ORDER BY book, type, value`, args...)
	if err != nil {
		return nil, apperr.DB("failed to load identifiers batch", map[string]any{"error": err.Error()})
	}
	for idRows.Next() {
		var bookID int64
		var typ, val string
		if err := idRows.Scan(&bookID, &typ, &val); err != nil {
			idRows.Close()
			return nil, apperr.DB("failed to scan identifiers batch", map[string]any{"error": err.Error()})
		}
		if pos, ok := indexByID[bookID]; ok {
			result[pos].Identifiers[typ] = val
		}
	}
	idRows.Close()

	// 8. 简介
	commentRows, err := q.Query(`SELECT book, text FROM comments WHERE book IN (`+in+`)`, args...)
	if err != nil {
		return nil, apperr.DB("failed to load comments batch", map[string]any{"error": err.Error()})
	}
	for commentRows.Next() {
		var bookID int64
		var text sql.NullString
		if err := commentRows.Scan(&bookID, &text); err != nil {
			commentRows.Close()
			return nil, apperr.DB("failed to scan comments batch", map[string]any{"error": err.Error()})
		}
		if pos, ok := indexByID[bookID]; ok {
			result[pos].Comments = scanNullString(text)
		}
	}
	commentRows.Close()

	// 9. 格式
	formatRows, err := q.Query(`SELECT book, format, name, size, sha256, added_at FROM formats
		WHERE book IN (`+in+`) ORDER BY book, id`, args...)
	if err != nil {
		return nil, apperr.DB("failed to load formats batch", map[string]any{"error": err.Error()})
	}
	for formatRows.Next() {
		var bookID int64
		var ff model.FormatFile
		if err := formatRows.Scan(&bookID, &ff.Format, &ff.Name, &ff.Size, &ff.SHA256, &ff.AddedAt); err != nil {
			formatRows.Close()
			return nil, apperr.DB("failed to scan formats batch", map[string]any{"error": err.Error()})
		}
		if pos, ok := indexByID[bookID]; ok {
			result[pos].FormatFiles = append(result[pos].FormatFiles, ff)
		}
	}
	formatRows.Close()
	for i := range result {
		result[i].FormatFiles = sortFormatFiles(result[i].FormatFiles)
		for _, ff := range result[i].FormatFiles {
			result[i].Formats = append(result[i].Formats, ff.Format)
		}
	}
	return result, nil
}
