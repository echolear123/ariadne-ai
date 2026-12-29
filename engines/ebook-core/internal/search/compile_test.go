package search

import (
	"strings"
	"testing"

	"ariadne/ebook-core/internal/apperr"
)

func compileQuery(t *testing.T, raw string) (string, []any, error) {
	t.Helper()
	q, err := Parse(raw)
	if err != nil {
		return "", nil, err
	}
	return Compile(q, CompileOptions{})
}

func TestCompileFieldSQL(t *testing.T) {
	cases := []struct {
		name     string
		query    string
		wantSQL  []string
		wantArgs []any
	}{
		{
			name:     "title contains",
			query:    "title:三体",
			wantSQL:  []string{"b.title LIKE ? ESCAPE '\\'"},
			wantArgs: []any{"%三体%"},
		},
		{
			name:     "title exact",
			query:    `title="The Hobbit"`,
			wantSQL:  []string{"b.title = ? COLLATE NOCASE"},
			wantArgs: []any{"The Hobbit"},
		},
		{
			name:     "author exists",
			query:    "author:刘慈欣",
			wantSQL:  []string{"EXISTS (SELECT 1 FROM books_authors_link", "a.name LIKE ? ESCAPE '\\'"},
			wantArgs: []any{"%刘慈欣%"},
		},
		{
			name:     "tag exists",
			query:    "tag:科幻",
			wantSQL:  []string{"EXISTS (SELECT 1 FROM books_tags_link", "t.name LIKE ? ESCAPE '\\'"},
			wantArgs: []any{"%科幻%"},
		},
		{
			name:     "series exact",
			query:    "series:=基地",
			wantSQL:  []string{"s.name = ? COLLATE NOCASE"},
			wantArgs: []any{"基地"},
		},
		{
			name:     "series index comparison",
			query:    "series_index:>=2.5",
			wantSQL:  []string{"b.series_index >= ?"},
			wantArgs: []any{2.5},
		},
		{
			name:     "publisher contains",
			query:    "publisher:出版社",
			wantSQL:  []string{"p.name LIKE ? ESCAPE '\\'"},
			wantArgs: []any{"%出版社%"},
		},
		{
			name:     "language normalized",
			query:    "lang:zh-CN",
			wantSQL:  []string{"l.code = ? COLLATE NOCASE", "l.name LIKE ? ESCAPE '\\'"},
			wantArgs: []any{"zh", "%zh-CN%"},
		},
		{
			name:     "isbn normalized",
			query:    "isbn:978-0-306-40615-7",
			wantSQL:  []string{"i.type = 'isbn'", "i.value = ?"},
			wantArgs: []any{"9780306406157", "9780306406157"},
		},
		{
			name:     "format normalized",
			query:    "format:epub",
			wantSQL:  []string{"f.format = ? COLLATE NOCASE"},
			wantArgs: []any{"EPUB"},
		},
		{
			name:     "identifier",
			query:    "identifier:google:abc123",
			wantSQL:  []string{"i.type = ? COLLATE NOCASE", "i.value = ?"},
			wantArgs: []any{"google", "abc123"},
		},
		{
			name:     "id comparison",
			query:    "id:>10",
			wantSQL:  []string{"b.id > ?"},
			wantArgs: []any{int64(10)},
		},
		{
			name:     "rating comparison",
			query:    "rating:>=4",
			wantSQL:  []string{"b.rating >= ?"},
			wantArgs: []any{4},
		},
		{
			name:     "pubdate year prefix",
			query:    "pubdate:2024",
			wantSQL:  []string{"COALESCE(b.pubdate, '') LIKE ? ESCAPE '\\'"},
			wantArgs: []any{"2024%"},
		},
		{
			name:     "pubdate comparison",
			query:    "pubdate:>=2024-01-15",
			wantSQL:  []string{"COALESCE(b.pubdate, '') >= ?"},
			wantArgs: []any{"2024-01-15T00:00:00Z"},
		},
		{
			name:     "pubdate not equals includes null",
			query:    "pubdate:!=2024",
			wantSQL:  []string{"COALESCE(b.pubdate, '') NOT LIKE ? ESCAPE '\\'"},
			wantArgs: []any{"2024%"},
		},
		{
			name:     "has cover",
			query:    "has:cover",
			wantSQL:  []string{"b.cover IS NOT NULL AND b.cover <> ''"},
			wantArgs: nil,
		},
		{
			name:     "text uses temp table",
			query:    `text:"三体"`,
			wantSQL:  []string{"b.id IN (SELECT book_id FROM _ariadne_fts_0)"},
			wantArgs: nil,
		},
		{
			name:     "bare term broad match",
			query:    "三体",
			wantSQL:  []string{"b.title LIKE ? ESCAPE '\\'", "books_authors_link", "books_tags_link", "identifiers"},
			wantArgs: []any{"%三体%", "%三体%", "%三体%", "%三体%", "%三体%", "%三体%", "%三体%", "%三体%"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sql, args, err := compileQuery(t, tc.query)
			if err != nil {
				t.Fatalf("compile error = %v", err)
			}
			for _, frag := range tc.wantSQL {
				if !strings.Contains(sql, frag) {
					t.Fatalf("SQL missing %q:\n%s", frag, sql)
				}
			}
			if len(args) != len(tc.wantArgs) {
				t.Fatalf("args = %#v, want %#v", args, tc.wantArgs)
			}
			for i := range args {
				if args[i] != tc.wantArgs[i] {
					t.Fatalf("arg[%d] = %#v, want %#v", i, args[i], tc.wantArgs[i])
				}
			}
		})
	}
}

func TestCompileLikeEscaping(t *testing.T) {
	q, err := Parse(`title:"50%_off\\"`)
	if err != nil {
		t.Fatal(err)
	}
	sql, args, err := Compile(q, CompileOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sql, "ESCAPE '\\'") {
		t.Fatalf("missing ESCAPE clause: %s", sql)
	}
	if len(args) != 1 || args[0] != `%50\%\_off\\%` {
		t.Fatalf("escaped args = %#v", args)
	}
}

func TestCompileInjectionIsParameterized(t *testing.T) {
	cases := []string{
		`title:"x' OR 1=1 --"`,
		`author:"'); DROP TABLE books; --"`,
		`x'--`,
		`text:"\" OR 1=1 --"`,
	}
	for _, raw := range cases {
		q, err := Parse(raw)
		if err != nil {
			t.Fatalf("Parse(%q) error = %v", raw, err)
		}
		sql, args, err := Compile(q, CompileOptions{})
		if err != nil {
			t.Fatalf("Compile(%q) error = %v", raw, err)
		}
		lower := strings.ToLower(sql)
		if strings.Contains(lower, "drop table") || strings.Contains(lower, "or 1=1") || strings.Contains(lower, "--") {
			t.Fatalf("SQL appears to contain raw user input for %q: %s", raw, sql)
		}
		if strings.Contains(sql, "?") && len(args) == 0 {
			t.Fatalf("expected bind args for %q", raw)
		}
		for _, arg := range args {
			if s, ok := arg.(string); ok {
				if strings.Contains(s, "DROP TABLE") && strings.Contains(sql, s) {
					t.Fatalf("user value leaked into SQL")
				}
			}
		}
	}
}

func TestCompileNotNullSafetyAndNesting(t *testing.T) {
	sql, _, err := compileQuery(t, "not author:Missing and (tag:a or tag:b)")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sql, "(NOT (EXISTS") {
		t.Fatalf("NOT should wrap EXISTS predicate: %s", sql)
	}
	if !strings.Contains(sql, " AND ") || !strings.Contains(sql, " OR ") {
		t.Fatalf("boolean structure missing: %s", sql)
	}
	// NOT (NOT x) 仍能参数化
	sql, args, err := compileQuery(t, "not not title:x")
	if err != nil || len(args) != 1 {
		t.Fatalf("double not = (%s, %#v, %v)", sql, args, err)
	}
}

func TestCompileErrors(t *testing.T) {
	cases := []struct {
		query string
		code  string
	}{
		{query: "isbn:123", code: "E_INVALID_INPUT"},
		{query: "id:abc", code: "E_INVALID_INPUT"},
		{query: "rating:9", code: "E_INVALID_INPUT"},
		{query: "pubdate:2024-13-40", code: "E_INVALID_INPUT"},
		{query: "series_index:notnum", code: "E_INVALID_INPUT"},
		{query: "format:", code: "E_INVALID_INPUT"},
	}
	for _, tc := range cases {
		_, _, err := compileQuery(t, tc.query)
		if err == nil {
			t.Fatalf("compile(%q) should fail", tc.query)
		}
		if apperr.From(err).Code != tc.code {
			t.Fatalf("compile(%q) code = %s, want %s", tc.query, apperr.From(err).Code, tc.code)
		}
	}
}

func TestBuildFTSTextQuery(t *testing.T) {
	q, err := BuildFTSTextQuery(`三体世界 黑暗森林 森林 a`)
	if err != nil {
		t.Fatal(err)
	}
	if q.Match != `"三体世界" AND "黑暗森林"` {
		t.Fatalf("Match = %q", q.Match)
	}
	if len(q.ShortTerms) != 2 || q.ShortTerms[0] != "森林" || q.ShortTerms[1] != "a" {
		t.Fatalf("ShortTerms = %#v", q.ShortTerms)
	}
	if len(q.Tokens) != 4 {
		t.Fatalf("Tokens = %#v", q.Tokens)
	}
	if _, err := BuildFTSTextQuery("   "); err == nil {
		t.Fatalf("empty text query should error")
	}
}

func TestMakeSnippet(t *testing.T) {
	text := strings.Repeat("前文", 100) + "这里出现关键字三体世界" + strings.Repeat("后文", 100)
	snip := MakeSnippet(text, "三体世界", 240)
	if snip == "" || !strings.Contains(snip, "三体世界") {
		t.Fatalf("snippet = %q", snip)
	}
	if len([]rune(snip)) > 240 {
		t.Fatalf("snippet too long: %d", len([]rune(snip)))
	}
	if got := MakeSnippet("hello world", "missing", 240); got != "" {
		t.Fatalf("missing snippet = %q", got)
	}
	if got := MakeSnippet("a\n\nb  c", "b", 240); got != "a b c" {
		t.Fatalf("collapsed snippet = %q", got)
	}
}
