// Package search 实现 Calibre 风格 Search DSL 的纯函数解析与参数化 SQL 编译。
package search

import (
	"fmt"
	"strings"

	"ariadne/ebook-core/internal/apperr"
)

const (
	MaxQueryBytes = 2048
	MaxTokens     = 128
	MaxParenDepth = 8
)

// Node 是布尔表达式 AST 节点。
type Node struct {
	Kind  string // "and" / "or" / "not" / "term"
	Left  *Node
	Right *Node
	Term  *Term
}

// Term 是叶子查询项。
type Term struct {
	Field          string
	Op             string
	Value          string
	IdentifierType string
	TextIndex      int
	Position       int
}

// Query 是解析结果。
type Query struct {
	Root      *Node
	TextTerms []*Term
}

// HasText 表示查询中包含全文子句。
func (q *Query) HasText() bool {
	return q != nil && len(q.TextTerms) > 0
}

var fieldAliases = map[string]string{
	"title":        "title",
	"author":       "author",
	"authors":      "author",
	"tag":          "tag",
	"tags":         "tag",
	"series":       "series",
	"series_index": "series_index",
	"publisher":    "publisher",
	"language":     "language",
	"lang":         "language",
	"isbn":         "isbn",
	"format":       "format",
	"id":           "id",
	"rating":       "rating",
	"pubdate":      "pubdate",
	"identifier":   "identifier",
	"has":          "has",
	"text":         "text",
	"fts":          "text",
}

func allowedOps(field string) map[string]bool {
	switch field {
	case "title", "series", "publisher":
		return map[string]bool{"": true, "=": true}
	case "series_index", "id", "rating", "pubdate":
		return map[string]bool{"": true, "=": true, "!=": true, ">": true, ">=": true, "<": true, "<=": true}
	default:
		return map[string]bool{"": true}
	}
}

type parser struct {
	src       string
	pos       int
	tokens    int
	depth     int
	textTerms []*Term
}

func invalidAt(pos int, message string, details map[string]any) error {
	if details == nil {
		details = map[string]any{}
	}
	details["position"] = pos
	return apperr.Invalid(message, details)
}

// Parse 解析 DSL 查询串为 AST；空查询返回 Root=nil。
func Parse(input string) (*Query, error) {
	if len(input) > MaxQueryBytes {
		return nil, apperr.Invalid("query exceeds byte limit", map[string]any{"limit_bytes": MaxQueryBytes, "length": len(input)})
	}
	p := &parser{src: input}
	p.skipSpaces()
	if p.pos >= len(p.src) {
		return &Query{TextTerms: []*Term{}}, nil
	}
	root, err := p.parseOr()
	if err != nil {
		return nil, err
	}
	p.skipSpaces()
	if p.pos != len(p.src) {
		return nil, invalidAt(p.pos, fmt.Sprintf("unexpected character %q", p.src[p.pos]), nil)
	}
	return &Query{Root: root, TextTerms: p.textTerms}, nil
}

func (p *parser) skipSpaces() {
	for p.pos < len(p.src) {
		switch p.src[p.pos] {
		case ' ', '\t', '\n', '\r':
			p.pos++
		default:
			return
		}
	}
}

func (p *parser) matchKeywordAt(pos int, kw string) (int, bool) {
	if pos+len(kw) > len(p.src) {
		return 0, false
	}
	if !strings.EqualFold(p.src[pos:pos+len(kw)], kw) {
		return 0, false
	}
	end := pos + len(kw)
	if end < len(p.src) {
		c := p.src[end]
		if !(c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '(' || c == ')') {
			return 0, false
		}
	}
	return end, true
}

func (p *parser) peekKeyword(kw string) bool {
	p.skipSpaces()
	_, ok := p.matchKeywordAt(p.pos, kw)
	return ok
}

func (p *parser) consumeKeyword(kw string) bool {
	p.skipSpaces()
	end, ok := p.matchKeywordAt(p.pos, kw)
	if ok {
		p.pos = end
	}
	return ok
}

func (p *parser) parseOr() (*Node, error) {
	left, err := p.parseAnd()
	if err != nil {
		return nil, err
	}
	for {
		p.skipSpaces()
		if !p.peekKeyword("or") {
			break
		}
		p.consumeKeyword("or")
		p.skipSpaces()
		if p.pos >= len(p.src) || p.src[p.pos] == ')' {
			return nil, invalidAt(p.pos, "expected expression after 'or'", nil)
		}
		right, err := p.parseAnd()
		if err != nil {
			return nil, err
		}
		left = &Node{Kind: "or", Left: left, Right: right}
	}
	return left, nil
}

func (p *parser) parseAnd() (*Node, error) {
	left, err := p.parseNot()
	if err != nil {
		return nil, err
	}
	for {
		p.skipSpaces()
		if p.pos >= len(p.src) || p.src[p.pos] == ')' {
			break
		}
		if p.peekKeyword("or") {
			break
		}
		if p.peekKeyword("and") {
			p.consumeKeyword("and")
			p.skipSpaces()
			if p.pos >= len(p.src) || p.src[p.pos] == ')' {
				return nil, invalidAt(p.pos, "expected expression after 'and'", nil)
			}
		}
		right, err := p.parseNot()
		if err != nil {
			return nil, err
		}
		left = &Node{Kind: "and", Left: left, Right: right}
	}
	return left, nil
}

func (p *parser) parseNot() (*Node, error) {
	p.skipSpaces()
	if p.pos < len(p.src) && p.src[p.pos] == '-' {
		p.pos++
		p.skipSpaces()
		if p.pos >= len(p.src) || p.src[p.pos] == ')' {
			return nil, invalidAt(p.pos-1, "expected expression after '-'", nil)
		}
		child, err := p.parseNot()
		if err != nil {
			return nil, err
		}
		return &Node{Kind: "not", Left: child}, nil
	}
	if p.peekKeyword("not") {
		p.consumeKeyword("not")
		p.skipSpaces()
		if p.pos >= len(p.src) || p.src[p.pos] == ')' {
			return nil, invalidAt(p.pos, "expected expression after 'not'", nil)
		}
		child, err := p.parseNot()
		if err != nil {
			return nil, err
		}
		return &Node{Kind: "not", Left: child}, nil
	}
	return p.parsePrimary()
}

func (p *parser) parsePrimary() (*Node, error) {
	p.skipSpaces()
	if p.pos >= len(p.src) {
		return nil, invalidAt(p.pos, "unexpected end of query", nil)
	}
	if p.src[p.pos] == '(' {
		p.depth++
		if p.depth > MaxParenDepth {
			return nil, apperr.Invalid("parentheses nesting too deep", map[string]any{"limit": MaxParenDepth, "position": p.pos})
		}
		p.pos++
		p.skipSpaces()
		if p.pos < len(p.src) && p.src[p.pos] == ')' {
			return nil, invalidAt(p.pos, "empty parentheses", nil)
		}
		inner, err := p.parseOr()
		if err != nil {
			return nil, err
		}
		p.skipSpaces()
		if p.pos >= len(p.src) || p.src[p.pos] != ')' {
			return nil, invalidAt(p.pos, "missing closing parenthesis", nil)
		}
		p.pos++
		p.depth--
		return inner, nil
	}
	if p.src[p.pos] == ')' {
		return nil, invalidAt(p.pos, "unexpected ')'", nil)
	}
	return p.parseTerm()
}

func isTermPrefixStop(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '(' || c == ')' || c == ':' ||
		c == '"' || c == '=' || c == '!' || c == '<' || c == '>'
}

func isBareValueStop(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '(' || c == ')'
}

func (p *parser) readQuoted() (string, error) {
	start := p.pos
	if p.pos >= len(p.src) || p.src[p.pos] != '"' {
		return "", invalidAt(start, "expected quoted string", nil)
	}
	p.pos++
	var b strings.Builder
	for p.pos < len(p.src) {
		c := p.src[p.pos]
		if c == '\\' {
			if p.pos+1 >= len(p.src) {
				return "", invalidAt(p.pos, "unterminated escape in quoted string", nil)
			}
			next := p.src[p.pos+1]
			switch next {
			case '"', '\\':
				b.WriteByte(next)
			default:
				b.WriteByte('\\')
				b.WriteByte(next)
			}
			p.pos += 2
			continue
		}
		if c == '"' {
			p.pos++
			return b.String(), nil
		}
		b.WriteByte(c)
		p.pos++
	}
	return "", invalidAt(start, "unterminated quoted string", nil)
}

func (p *parser) readFieldValue() (string, error) {
	if p.pos < len(p.src) && p.src[p.pos] == '"' {
		val, err := p.readQuoted()
		if err != nil {
			return "", err
		}
		return val, nil
	}
	start := p.pos
	for p.pos < len(p.src) && !isBareValueStop(p.src[p.pos]) {
		p.pos++
	}
	return p.src[start:p.pos], nil
}

func (p *parser) readIdentifierPart(stopColon bool) (string, error) {
	if p.pos < len(p.src) && p.src[p.pos] == '"' {
		return p.readQuoted()
	}
	start := p.pos
	for p.pos < len(p.src) {
		c := p.src[p.pos]
		if isBareValueStop(c) || (stopColon && c == ':') {
			break
		}
		p.pos++
	}
	return p.src[start:p.pos], nil
}

func (p *parser) parseTerm() (*Node, error) {
	start := p.pos
	p.tokens++
	if p.tokens > MaxTokens {
		return nil, apperr.Invalid("query has too many terms", map[string]any{"limit": MaxTokens, "position": start})
	}
	if p.src[p.pos] == '"' {
		val, err := p.readQuoted()
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(val) == "" {
			return nil, invalidAt(start, "query term must not be empty", nil)
		}
		return &Node{Kind: "term", Term: &Term{Field: "bare", Value: val, Position: start}}, nil
	}

	prefixStart := p.pos
	for p.pos < len(p.src) && !isTermPrefixStop(p.src[p.pos]) {
		p.pos++
	}
	prefix := p.src[prefixStart:p.pos]
	isFieldOp := p.pos < len(p.src) && (p.src[p.pos] == '=' || p.src[p.pos] == '!' || p.src[p.pos] == '<' || p.src[p.pos] == '>')
	hasColon := p.pos < len(p.src) && p.src[p.pos] == ':'
	if !hasColon && !isFieldOp {
		if prefix == "" {
			return nil, invalidAt(p.pos, fmt.Sprintf("unexpected character %q", p.src[p.pos]), nil)
		}
		// 裸词不能包含比较运算符；如果遇到说明语法错误
		if p.pos < len(p.src) && p.src[p.pos] != ')' && p.src[p.pos] != '(' &&
			p.src[p.pos] != ' ' && p.src[p.pos] != '\t' && p.src[p.pos] != '\n' && p.src[p.pos] != '\r' {
			return nil, invalidAt(p.pos, fmt.Sprintf("unexpected character %q", p.src[p.pos]), nil)
		}
		if strings.TrimSpace(prefix) == "" {
			return nil, invalidAt(start, "query term must not be empty", nil)
		}
		return &Node{Kind: "term", Term: &Term{Field: "bare", Value: prefix, Position: start}}, nil
	}
	// 字段模式（支持 field:value、field:>=value 与 field=value）
	if prefix == "" {
		return nil, invalidAt(start, "missing field name before ':'", nil)
	}
	fieldRaw := strings.ToLower(prefix)
	field, ok := fieldAliases[fieldRaw]
	if !ok {
		return nil, apperr.Invalid("unknown search field: "+fieldRaw, map[string]any{"field": fieldRaw, "position": start})
	}
	if hasColon {
		p.pos++ // consume ':'
	}

	op := ""
	if p.pos < len(p.src) {
		rest := p.src[p.pos:]
		switch {
		case strings.HasPrefix(rest, ">="):
			op = ">="
			p.pos += 2
		case strings.HasPrefix(rest, "<="):
			op = "<="
			p.pos += 2
		case strings.HasPrefix(rest, "!="):
			op = "!="
			p.pos += 2
		case strings.HasPrefix(rest, ">"):
			op = ">"
			p.pos++
		case strings.HasPrefix(rest, "<"):
			op = "<"
			p.pos++
		case strings.HasPrefix(rest, "="):
			op = "="
			p.pos++
		}
	}
	if !allowedOps(field)[op] {
		return nil, apperr.Invalid(fmt.Sprintf("operator %q is not allowed for field %q", op, field), map[string]any{"field": field, "position": start})
	}
	if isFieldOp && !hasColon && op == "" {
		return nil, invalidAt(p.pos, fmt.Sprintf("invalid operator near %q", p.src[start:p.pos+1]), map[string]any{"field": field})
	}

	term := &Term{Field: field, Op: op, Position: start}
	if field == "identifier" {
		typ, err := p.readIdentifierPart(true)
		if err != nil {
			return nil, err
		}
		typ = strings.TrimSpace(typ)
		if typ == "" {
			return nil, invalidAt(p.pos, "identifier type must not be empty", map[string]any{"field": "identifier"})
		}
		if p.pos >= len(p.src) || p.src[p.pos] != ':' {
			return nil, invalidAt(p.pos, "identifier expects format identifier:<type>:<value>", map[string]any{"field": "identifier"})
		}
		p.pos++
		val, err := p.readIdentifierPart(false)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(val) == "" {
			return nil, invalidAt(p.pos, "identifier value must not be empty", map[string]any{"field": "identifier"})
		}
		term.IdentifierType = typ
		term.Value = val
	} else {
		val, err := p.readFieldValue()
		if err != nil {
			return nil, err
		}
		if val == "" {
			return nil, invalidAt(p.pos, "field value must not be empty", map[string]any{"field": field})
		}
		term.Value = val
	}

	if field == "has" && !strings.EqualFold(strings.TrimSpace(term.Value), "cover") {
		return nil, apperr.Invalid("has: only supports cover", map[string]any{"field": "has", "value": term.Value, "position": start})
	}
	if field == "text" {
		if strings.TrimSpace(term.Value) == "" {
			return nil, invalidAt(start, "text query must not be empty", map[string]any{"field": "text"})
		}
		term.TextIndex = len(p.textTerms)
		p.textTerms = append(p.textTerms, term)
	}
	return &Node{Kind: "term", Term: term}, nil
}
