package store

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/model"
	"ariadne/ebook-core/internal/search"
)

// SearchOptions 是 search 命令参数。
type SearchOptions struct {
	Query  string `json:"query"`
	Limit  int    `json:"limit"`
	Offset int    `json:"offset"`
	Sort   string `json:"sort"`
	Order  string `json:"order"`
}

// SearchHit 是单条搜索结果。
type SearchHit struct {
	Book    model.BookSummary `json:"book"`
	Snippet string            `json:"snippet,omitempty"`
	Rank    *float64          `json:"rank,omitempty"`
}

// SearchResult 是 search 响应。
type SearchResult struct {
	Total int         `json:"total"`
	Items []SearchHit `json:"items"`
}

func escapeLikePattern(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func (s *Store) ftsMatchText(raw string) ([]int64, error) {
	fq, err := search.BuildFTSTextQuery(raw)
	if err != nil {
		return nil, err
	}
	var sb strings.Builder
	args := make([]any, 0, len(fq.ShortTerms)+1)
	if fq.Match != "" {
		sb.WriteString("SELECT DISTINCT bt.book FROM books_fts JOIN books_text bt ON bt.id = books_fts.rowid WHERE books_fts MATCH ?")
		args = append(args, fq.Match)
	} else {
		sb.WriteString("SELECT DISTINCT bt.book FROM books_text bt WHERE 1 = 1")
	}
	for _, tok := range fq.ShortTerms {
		sb.WriteString(" AND bt.searchable_text LIKE ? ESCAPE '\\'")
		args = append(args, "%"+escapeLikePattern(tok)+"%")
	}
	sb.WriteString(" ORDER BY bt.book")
	rows, err := s.fts.Query(sb.String(), args...)
	if err != nil {
		return nil, apperr.DB("full-text search failed", map[string]any{"error": err.Error()})
	}
	defer rows.Close()
	ids := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, apperr.DB("failed to scan FTS result", map[string]any{"error": err.Error()})
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, apperr.DB("failed to iterate FTS results", map[string]any{"error": err.Error()})
	}
	return ids, nil
}

func (s *Store) textScore(bookID int64, tokens []string) float64 {
	rows, err := s.fts.Query("SELECT searchable_text FROM books_text WHERE book = ?", bookID)
	if err != nil {
		return 0
	}
	defer rows.Close()
	score := 0.0
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			continue
		}
		lower := strings.ToLower(text)
		for _, tok := range tokens {
			tl := strings.ToLower(tok)
			if tl == "" {
				continue
			}
			count := strings.Count(lower, tl)
			if len([]rune(tok)) >= 3 {
				score += float64(count) * 2
			} else {
				score += float64(count)
			}
		}
	}
	return score
}

func (s *Store) bestSnippet(bookID int64, rawQueries []string) string {
	rows, err := s.fts.Query("SELECT searchable_text FROM books_text WHERE book = ? ORDER BY id", bookID)
	if err != nil {
		return ""
	}
	defer rows.Close()
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			continue
		}
		for _, raw := range rawQueries {
			if snip := search.MakeSnippet(text, raw, 240); snip != "" {
				return snip
			}
		}
	}
	return ""
}

// Search 执行 DSL + FTS 全文联合检索。
func (s *Store) Search(ctx context.Context, opts SearchOptions) (SearchResult, error) {
	if err := contextErr(ctx); err != nil {
		return SearchResult{}, err
	}
	limit := opts.Limit
	if limit == 0 {
		limit = 50
	}
	if limit < 1 || limit > 500 {
		return SearchResult{}, apperr.Invalid("limit must be between 1 and 500", map[string]any{"limit": opts.Limit})
	}
	if opts.Offset < 0 {
		return SearchResult{}, apperr.Invalid("offset must be >= 0", map[string]any{"offset": opts.Offset})
	}
	sortField := strings.ToLower(strings.TrimSpace(opts.Sort))
	order := strings.ToLower(strings.TrimSpace(opts.Order))
	orderProvided := order != ""
	if order == "" {
		order = "asc"
	}
	if order != "asc" && order != "desc" {
		return SearchResult{}, apperr.Invalid("order must be asc or desc", map[string]any{"order": opts.Order})
	}
	switch sortField {
	case "", "title", "authors", "timestamp", "pubdate", "rating", "series_index", "id", "rank":
	default:
		return SearchResult{}, apperr.Invalid("unsupported sort field", map[string]any{"sort": opts.Sort})
	}

	q, err := search.Parse(opts.Query)
	if err != nil {
		return SearchResult{}, err
	}
	if q.Root == nil {
		return SearchResult{Total: 0, Items: []SearchHit{}}, nil
	}
	hasText := q.HasText()
	if sortField == "rank" && !hasText {
		return SearchResult{}, apperr.Invalid("sort=rank requires a text: clause", nil)
	}
	rankMode := hasText && (sortField == "" || sortField == "rank")
	if sortField == "" && !hasText {
		sortField = "title"
	}
	if rankMode {
		if !orderProvided {
			order = "desc"
		}
	} else if sortField == "" {
		sortField = "title"
	}

	// 先在各 text 子句上执行 FTS/LIKE 查询，得到候选书 id 集合
	textResults := make(map[int][]int64, len(q.TextTerms))
	rawTextQueries := make([]string, 0, len(q.TextTerms))
	allTokens := make([]string, 0)
	for _, term := range q.TextTerms {
		ids, ferr := s.ftsMatchText(term.Value)
		if ferr != nil {
			return SearchResult{}, ferr
		}
		textResults[term.TextIndex] = ids
		rawTextQueries = append(rawTextQueries, term.Value)
		allTokens = append(allTokens, strings.Fields(term.Value)...)
	}

	tx, err := s.meta.Begin()
	if err != nil {
		return SearchResult{}, apperr.DB("failed to begin search transaction", map[string]any{"error": err.Error()})
	}
	tempTables := make([]string, 0, len(q.TextTerms))
	cleanupTemp := func() {
		for _, table := range tempTables {
			_, _ = s.meta.Exec("DROP TABLE IF EXISTS temp." + table)
		}
	}
	defer func() {
		_ = tx.Rollback()
		cleanupTemp()
	}()

	for _, term := range q.TextTerms {
		table := fmt.Sprintf("_ariadne_fts_%d", term.TextIndex)
		tempTables = append(tempTables, table)
		if _, err := tx.Exec("DROP TABLE IF EXISTS temp." + table); err != nil {
			return SearchResult{}, apperr.DB("failed to reset temp table", map[string]any{"error": err.Error()})
		}
		if _, err := tx.Exec("CREATE TEMP TABLE " + table + " (book_id INTEGER PRIMARY KEY)"); err != nil {
			return SearchResult{}, apperr.DB("failed to create temp table", map[string]any{"error": err.Error()})
		}
		for _, id := range textResults[term.TextIndex] {
			if _, err := tx.Exec("INSERT OR IGNORE INTO temp."+table+" (book_id) VALUES (?)", id); err != nil {
				return SearchResult{}, apperr.DB("failed to populate temp table", map[string]any{"error": err.Error()})
			}
		}
	}

	where, args, err := search.Compile(q, search.CompileOptions{
		TextTable: func(index int) string { return fmt.Sprintf("_ariadne_fts_%d", index) },
	})
	if err != nil {
		return SearchResult{}, err
	}

	var total int
	countSQL := "SELECT COUNT(*) FROM books b"
	if where != "" {
		countSQL += " WHERE " + where
	}
	if err := tx.QueryRow(countSQL, args...).Scan(&total); err != nil {
		return SearchResult{}, apperr.DB("failed to count search results", map[string]any{"error": err.Error()})
	}

	pageIDs := make([]int64, 0)
	ranks := map[int64]float64{}
	if rankMode {
		query := "SELECT b.id FROM books b"
		if where != "" {
			query += " WHERE " + where
		}
		query += " ORDER BY b.id ASC"
		rows, err := tx.Query(query, args...)
		if err != nil {
			return SearchResult{}, apperr.DB("failed to execute search", map[string]any{"error": err.Error()})
		}
		allIDs := make([]int64, 0)
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return SearchResult{}, apperr.DB("failed to scan search result", map[string]any{"error": err.Error()})
			}
			allIDs = append(allIDs, id)
		}
		rows.Close()
		for _, id := range allIDs {
			ranks[id] = s.textScore(id, allTokens)
		}
		sort.SliceStable(allIDs, func(i, j int) bool {
			si, sj := ranks[allIDs[i]], ranks[allIDs[j]]
			if si != sj {
				if order == "asc" {
					return si < sj
				}
				return si > sj
			}
			return allIDs[i] < allIDs[j]
		})
		if opts.Offset < len(allIDs) {
			end := opts.Offset + limit
			if end > len(allIDs) {
				end = len(allIDs)
			}
			pageIDs = append(pageIDs, allIDs[opts.Offset:end]...)
		}
	} else {
		query := fmt.Sprintf("SELECT b.id FROM books b")
		if where != "" {
			query += " WHERE " + where
		}
		query += fmt.Sprintf(" ORDER BY %s %s, b.id ASC LIMIT ? OFFSET ?", sortExpression(sortField), strings.ToUpper(order))
		queryArgs := append(append([]any{}, args...), limit, opts.Offset)
		rows, err := tx.Query(query, queryArgs...)
		if err != nil {
			return SearchResult{}, apperr.DB("failed to execute search", map[string]any{"error": err.Error()})
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return SearchResult{}, apperr.DB("failed to scan search result", map[string]any{"error": err.Error()})
			}
			pageIDs = append(pageIDs, id)
		}
		rows.Close()
	}

	details, derr := loadBookDetailsBatch(tx, pageIDs)
	if derr != nil {
		return SearchResult{}, derr
	}
	items := make([]SearchHit, 0, len(details))
	for i, detail := range details {
		id := pageIDs[i]
		hit := SearchHit{Book: detail.BookSummary}
		if hasText {
			if snip := s.bestSnippet(id, rawTextQueries); snip != "" {
				hit.Snippet = snip
			}
			if rankMode {
				if rank, ok := ranks[id]; ok {
					r := rank
					hit.Rank = &r
				}
			}
		}
		items = append(items, hit)
	}
	if err := tx.Commit(); err != nil {
		return SearchResult{}, apperr.DB("failed to finish search", map[string]any{"error": err.Error()})
	}
	// 提交后清理临时表（defer 仍会调用 cleanupTemp，重复 DROP 无害）
	cleanupTemp()
	return SearchResult{Total: total, Items: items}, nil
}
