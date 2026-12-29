package search

import (
	"strings"
	"testing"

	"ariadne/ebook-core/internal/apperr"
)

func TestParseValidQueries(t *testing.T) {
	cases := []struct {
		name      string
		query     string
		hasText   bool
		textCount int
	}{
		{name: "empty", query: "   ", hasText: false},
		{name: "simple field", query: "author:刘慈欣"},
		{name: "implicit and", query: "author:刘慈欣 tag:科幻"},
		{name: "explicit boolean and group", query: `author:刘慈欣 and (tag:科幻 OR tag:小说) and not isbn:9780306406157`},
		{name: "text clause", query: `author:刘慈欣 and text:"三体 黑暗森林"`, hasText: true, textCount: 1},
		{name: "alias fields", query: `authors:"Author A" tags:科幻 lang:zh fts:地球`, hasText: true, textCount: 1},
		{name: "comparisons", query: `rating:>=4 series_index:<3 id:>1 pubdate:>=2024-01-01`},
		{name: "title exact", query: `title="The Hobbit"`},
		{name: "title exact colon op", query: `title:="The Hobbit"`},
		{name: "rating comparison no colon", query: `rating>=4`},
		{name: "identifier", query: `identifier:google:abc123`},
		{name: "identifier quoted", query: `identifier:"google":"abc 123"`},
		{name: "has cover", query: `has:cover`},
		{name: "not has cover", query: `-has:cover`},
		{name: "bare term", query: `三体`},
		{name: "bare quoted phrase", query: `"three body"`},
		{name: "injection title", query: `title:"x' OR 1=1 --"`},
		{name: "injection text", query: `text:"\" OR 1=1 --"`, hasText: true, textCount: 1},
		{name: "title colon inside value", query: `title:foo:bar`},
		{name: "escaping quote and backslash", query: `title:"a \"b\" \\ c"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q, err := Parse(tc.query)
			if err != nil {
				t.Fatalf("Parse(%q) error = %v", tc.query, err)
			}
			if q.HasText() != tc.hasText {
				t.Fatalf("HasText() = %v, want %v", q.HasText(), tc.hasText)
			}
			if len(q.TextTerms) != tc.textCount {
				t.Fatalf("TextTerms = %d, want %d", len(q.TextTerms), tc.textCount)
			}
		})
	}
}

func TestParseEscapesAndInjectionLiteral(t *testing.T) {
	q, err := Parse(`title:"x' OR 1=1 --"`)
	if err != nil {
		t.Fatal(err)
	}
	if q.Root.Term.Value != `x' OR 1=1 --` {
		t.Fatalf("value = %q", q.Root.Term.Value)
	}
	q, err = Parse(`text:"\" OR 1=1 --"`)
	if err != nil {
		t.Fatal(err)
	}
	if q.TextTerms[0].Value != `" OR 1=1 --` {
		t.Fatalf("text value = %q", q.TextTerms[0].Value)
	}
	q, err = Parse(`title:"a \"b\" \\ c"`)
	if err != nil {
		t.Fatal(err)
	}
	if q.Root.Term.Value != `a "b" \ c` {
		t.Fatalf("escaped value = %q", q.Root.Term.Value)
	}
}

func TestParseInvalidQueries(t *testing.T) {
	cases := []struct {
		name  string
		query string
	}{
		{name: "unknown field", query: "foo:bar"},
		{name: "missing field", query: ":value"},
		{name: "missing value", query: "title:"},
		{name: "empty quoted value", query: `title:""`},
		{name: "unterminated quote", query: `title:"abc`},
		{name: "unterminated escape", query: `title:"abc\`},
		{name: "empty parens", query: "()"},
		{name: "missing close paren", query: "(title:x"},
		{name: "unexpected close paren", query: "title:x)"},
		{name: "trailing and", query: "title:x and"},
		{name: "trailing or", query: "title:x or"},
		{name: "operator not allowed author", query: "author:>=x"},
		{name: "operator not allowed tags", query: "tag!=x"},
		{name: "bad has", query: "has:series"},
		{name: "empty text", query: `text:""`},
		{name: "identifier missing value", query: "identifier:google:"},
		{name: "identifier missing colon", query: "identifier:google"},
		{name: "lone minus", query: "-"},
		{name: "lone not", query: "not"},
		{name: "bad operator token", query: "title!x"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Parse(tc.query); err == nil {
				t.Fatalf("Parse(%q) should fail", tc.query)
			} else if apperr.From(err).Code != "E_INVALID_INPUT" {
				t.Fatalf("error code = %s (%v)", apperr.From(err).Code, err)
			}
		})
	}
}

func TestParseLimits(t *testing.T) {
	// 长度上限
	if _, err := Parse(strings.Repeat("a", MaxQueryBytes+1)); err == nil {
		t.Fatalf("expected query length error")
	}
	// 嵌套过深
	deep := strings.Repeat("(", MaxParenDepth+1) + "title:x" + strings.Repeat(")", MaxParenDepth+1)
	if _, err := Parse(deep); err == nil {
		t.Fatalf("expected nesting depth error")
	}
	// 最大允许深度可通过
	okDepth := strings.Repeat("(", MaxParenDepth) + "title:x" + strings.Repeat(")", MaxParenDepth)
	if _, err := Parse(okDepth); err != nil {
		t.Fatalf("depth %d should be accepted: %v", MaxParenDepth, err)
	}
	// token 上限
	many := strings.Repeat("a ", MaxTokens) + "b"
	if _, err := Parse(many); err == nil {
		t.Fatalf("expected token limit error")
	}
	exact := strings.TrimSpace(strings.Repeat("a ", MaxTokens))
	if _, err := Parse(exact); err != nil {
		t.Fatalf("token limit %d should pass: %v", MaxTokens, err)
	}
}
