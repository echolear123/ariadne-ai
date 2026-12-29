package search

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/textnorm"
)

// CompileOptions 控制 SQL 编译时全文临时表的命名。
type CompileOptions struct {
	// TextTable 将 text 子句的序号映射为临时表名（仅内部生成，不接受用户输入）。
	TextTable func(index int) string
}

func defaultTextTable(index int) string {
	return fmt.Sprintf("_ariadne_fts_%d", index)
}

// Compile 将 AST 编译为参数化 WHERE 片段与参数列表（表别名固定为 b=books）。
func Compile(q *Query, opts CompileOptions) (string, []any, error) {
	if q == nil || q.Root == nil {
		return "", nil, nil
	}
	if opts.TextTable == nil {
		opts.TextTable = defaultTextTable
	}
	return compileNode(q.Root, opts)
}

func compileNode(n *Node, opts CompileOptions) (string, []any, error) {
	if n == nil {
		return "", nil, nil
	}
	switch n.Kind {
	case "and", "or":
		leftSQL, leftArgs, err := compileNode(n.Left, opts)
		if err != nil {
			return "", nil, err
		}
		rightSQL, rightArgs, err := compileNode(n.Right, opts)
		if err != nil {
			return "", nil, err
		}
		op := " AND "
		if n.Kind == "or" {
			op = " OR "
		}
		args := append(leftArgs, rightArgs...)
		return "(" + leftSQL + op + rightSQL + ")", args, nil
	case "not":
		childSQL, args, err := compileNode(n.Left, opts)
		if err != nil {
			return "", nil, err
		}
		// 所有叶子条件都编译为 0/1 非空布尔表达式，NOT 不会因 NULL 漏判。
		return "(NOT (" + childSQL + "))", args, nil
	case "term":
		return compileTerm(n.Term, opts)
	default:
		return "", nil, apperr.Invalid("invalid query node", map[string]any{})
	}
}

func escapeLike(s string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return replacer.Replace(s)
}

func containsPattern(s string) string {
	return "%" + escapeLike(s) + "%"
}

const likeEscape = ` ESCAPE '\'`

func compareSQL(expr, op string) string {
	return fmt.Sprintf("COALESCE(%s, '') %s ?", expr, op)
}

func normalizeOp(op string) string {
	if op == "" {
		return "="
	}
	return op
}

func compileTerm(t *Term, opts CompileOptions) (string, []any, error) {
	if t == nil {
		return "", nil, apperr.Invalid("empty query term", nil)
	}
	if t.Field != "bare" && t.Field != "has" && t.Field != "identifier" && t.Field != "text" && strings.TrimSpace(t.Value) == "" {
		return "", nil, apperr.Invalid("query value must not be empty", map[string]any{"field": t.Field})
	}
	switch t.Field {
	case "title":
		if t.Op == "=" {
			return "b.title = ? COLLATE NOCASE", []any{t.Value}, nil
		}
		return "b.title LIKE ?" + likeEscape, []any{containsPattern(t.Value)}, nil

	case "author":
		return "EXISTS (SELECT 1 FROM books_authors_link l JOIN authors a ON a.id = l.author WHERE l.book = b.id AND a.name LIKE ?" + likeEscape + ")",
			[]any{containsPattern(t.Value)}, nil

	case "tag":
		return "EXISTS (SELECT 1 FROM books_tags_link l JOIN tags t ON t.id = l.tag WHERE l.book = b.id AND t.name LIKE ?" + likeEscape + ")",
			[]any{containsPattern(t.Value)}, nil

	case "series":
		if t.Op == "=" {
			return "EXISTS (SELECT 1 FROM books_series_link l JOIN series s ON s.id = l.series WHERE l.book = b.id AND s.name = ? COLLATE NOCASE)",
				[]any{t.Value}, nil
		}
		return "EXISTS (SELECT 1 FROM books_series_link l JOIN series s ON s.id = l.series WHERE l.book = b.id AND s.name LIKE ?" + likeEscape + ")",
			[]any{containsPattern(t.Value)}, nil

	case "series_index":
		v, err := strconv.ParseFloat(strings.TrimSpace(t.Value), 64)
		if err != nil {
			return "", nil, apperr.Invalid("series_index must be numeric", map[string]any{"field": "series_index", "value": t.Value})
		}
		return fmt.Sprintf("b.series_index %s ?", normalizeOp(t.Op)), []any{v}, nil

	case "publisher":
		if t.Op == "=" {
			return "EXISTS (SELECT 1 FROM books_publishers_link l JOIN publishers p ON p.id = l.publisher WHERE l.book = b.id AND p.name = ? COLLATE NOCASE)",
				[]any{t.Value}, nil
		}
		return "EXISTS (SELECT 1 FROM books_publishers_link l JOIN publishers p ON p.id = l.publisher WHERE l.book = b.id AND p.name LIKE ?" + likeEscape + ")",
			[]any{containsPattern(t.Value)}, nil

	case "language":
		code := textnorm.NormalizeLanguage(t.Value)
		return "EXISTS (SELECT 1 FROM books_languages_link bl JOIN languages l ON l.id = bl.language WHERE bl.book = b.id AND (l.code = ? COLLATE NOCASE OR l.name LIKE ?" + likeEscape + "))",
			[]any{code, containsPattern(t.Value)}, nil

	case "isbn":
		norm, ok := textnorm.NormalizeISBN(t.Value)
		if !ok {
			return "", nil, apperr.Invalid("invalid isbn in query", map[string]any{"field": "isbn", "value": t.Value})
		}
		return "(COALESCE(b.isbn, '') = ? OR EXISTS (SELECT 1 FROM identifiers i WHERE i.book = b.id AND i.type = 'isbn' AND i.value = ?))",
			[]any{norm, norm}, nil

	case "format":
		format := textnorm.NormalizeFormat(t.Value)
		if format == "" {
			return "", nil, apperr.Invalid("format must not be empty", map[string]any{"field": "format"})
		}
		return "EXISTS (SELECT 1 FROM formats f WHERE f.book = b.id AND f.format = ? COLLATE NOCASE)",
			[]any{format}, nil

	case "identifier":
		typ := strings.ToLower(strings.TrimSpace(t.IdentifierType))
		val := strings.TrimSpace(t.Value)
		if typ == "" || val == "" {
			return "", nil, apperr.Invalid("identifier requires type and value", map[string]any{"field": "identifier"})
		}
		return "EXISTS (SELECT 1 FROM identifiers i WHERE i.book = b.id AND i.type = ? COLLATE NOCASE AND i.value = ?)",
			[]any{typ, val}, nil

	case "id":
		v, err := strconv.ParseInt(strings.TrimSpace(t.Value), 10, 64)
		if err != nil || v < 0 {
			return "", nil, apperr.Invalid("id must be a non-negative integer", map[string]any{"field": "id", "value": t.Value})
		}
		return fmt.Sprintf("b.id %s ?", normalizeOp(t.Op)), []any{v}, nil

	case "rating":
		v, err := strconv.Atoi(strings.TrimSpace(t.Value))
		if err != nil || v < 0 || v > 5 {
			return "", nil, apperr.Invalid("rating must be an integer between 0 and 5", map[string]any{"field": "rating", "value": t.Value})
		}
		return fmt.Sprintf("b.rating %s ?", normalizeOp(t.Op)), []any{v}, nil

	case "pubdate":
		return compilePubdate(t)

	case "has":
		if !strings.EqualFold(strings.TrimSpace(t.Value), "cover") {
			return "", nil, apperr.Invalid("has: only supports cover", map[string]any{"field": "has"})
		}
		return "(b.cover IS NOT NULL AND b.cover <> '')", nil, nil

	case "text":
		table := opts.TextTable(t.TextIndex)
		if table == "" || strings.ContainsAny(table, " \t;'\"") {
			return "", nil, apperr.Invalid("invalid FTS table name", map[string]any{"index": t.TextIndex})
		}
		return "(b.id IN (SELECT book_id FROM " + table + "))", nil, nil

	case "bare":
		pattern := containsPattern(t.Value)
		sql := "(b.title LIKE ?" + likeEscape +
			" OR EXISTS (SELECT 1 FROM books_authors_link l JOIN authors a ON a.id = l.author WHERE l.book = b.id AND a.name LIKE ?" + likeEscape + ")" +
			" OR EXISTS (SELECT 1 FROM books_tags_link l JOIN tags t ON t.id = l.tag WHERE l.book = b.id AND t.name LIKE ?" + likeEscape + ")" +
			" OR EXISTS (SELECT 1 FROM books_series_link l JOIN series s ON s.id = l.series WHERE l.book = b.id AND s.name LIKE ?" + likeEscape + ")" +
			" OR EXISTS (SELECT 1 FROM books_publishers_link l JOIN publishers p ON p.id = l.publisher WHERE l.book = b.id AND p.name LIKE ?" + likeEscape + ")" +
			" OR EXISTS (SELECT 1 FROM identifiers i WHERE i.book = b.id AND (i.value LIKE ?" + likeEscape + " OR i.type LIKE ?" + likeEscape + "))" +
			" OR COALESCE(b.isbn, '') LIKE ?" + likeEscape + ")"
		return sql, []any{pattern, pattern, pattern, pattern, pattern, pattern, pattern, pattern}, nil

	default:
		return "", nil, apperr.Invalid("unknown search field: "+t.Field, map[string]any{"field": t.Field})
	}
}

func compilePubdate(t *Term) (string, []any, error) {
	val := strings.TrimSpace(t.Value)
	op := t.Op
	if val == "" {
		return "", nil, apperr.Invalid("pubdate must not be empty", map[string]any{"field": "pubdate"})
	}
	periodPrefix := ""
	startISO := ""
	if len(val) >= 4 && allDigits(val[:4]) {
		switch len(val) {
		case 4:
			if _, err := time.Parse("2006", val); err != nil {
				return "", nil, apperr.Invalid("invalid pubdate", map[string]any{"field": "pubdate", "value": t.Value})
			}
			periodPrefix = val
			startISO = val + "-01-01T00:00:00Z"
		case 7:
			if _, err := time.Parse("2006-01", val); err != nil {
				return "", nil, apperr.Invalid("invalid pubdate", map[string]any{"field": "pubdate", "value": t.Value})
			}
			periodPrefix = val
			startISO = val + "-01T00:00:00Z"
		case 10:
			if _, err := time.Parse("2006-01-02", val); err != nil {
				return "", nil, apperr.Invalid("invalid pubdate", map[string]any{"field": "pubdate", "value": t.Value})
			}
			periodPrefix = val
			startISO = val + "T00:00:00Z"
		}
	}
	if periodPrefix == "" {
		iso, ok := textnorm.NormalizeDate(val)
		if !ok {
			return "", nil, apperr.Invalid("invalid pubdate", map[string]any{"field": "pubdate", "value": t.Value})
		}
		startISO = iso
	}
	expr := "COALESCE(b.pubdate, '')"
	switch op {
	case "", "=":
		if periodPrefix != "" {
			return expr + " LIKE ?" + likeEscape, []any{periodPrefix + "%"}, nil
		}
		return expr + " = ?", []any{startISO}, nil
	case "!=":
		if periodPrefix != "" {
			return expr + " NOT LIKE ?" + likeEscape, []any{periodPrefix + "%"}, nil
		}
		return expr + " <> ?", []any{startISO}, nil
	default:
		return fmt.Sprintf("%s %s ?", expr, op), []any{startISO}, nil
	}
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// FTSQuery 根据 text 子句的值拆分词，构造 FTS5 MATCH 表达式与短词 LIKE 回退条件。
type FTSTextQuery struct {
	Match      string   // 长词（>=3 runes）的 FTS5 MATCH 串；为空表示无长词
	ShortTerms []string // 1-2 rune 的短词
	Tokens     []string // 全部词（用于 snippet/rank）
}

// BuildFTSTextQuery 纯函数：将 text 子句值拆词并构造查询。
func BuildFTSTextQuery(raw string) (FTSTextQuery, error) {
	tokens := strings.Fields(raw)
	if len(tokens) == 0 {
		return FTSTextQuery{}, apperr.Invalid("text query must not be empty", map[string]any{"field": "text"})
	}
	out := FTSTextQuery{Tokens: tokens}
	longParts := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		if len([]rune(tok)) >= 3 {
			longParts = append(longParts, `"`+strings.ReplaceAll(tok, `"`, `""`)+`"`)
		} else {
			out.ShortTerms = append(out.ShortTerms, tok)
		}
	}
	out.Match = strings.Join(longParts, " AND ")
	return out, nil
}
