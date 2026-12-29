package search

import (
	"strings"
	"unicode/utf8"
)

// MakeSnippet 从正文中截取包含首个命中词的纯文本片段（≤maxRunes，不含 HTML）。
func MakeSnippet(text, rawQuery string, maxRunes int) string {
	if maxRunes <= 0 {
		maxRunes = 240
	}
	if strings.TrimSpace(text) == "" {
		return ""
	}
	tokens := strings.Fields(rawQuery)
	if len(tokens) == 0 {
		return ""
	}
	// 统一空白，构造以命中为中心的片段
	flat := collapseWhitespaceForSnippet(text)
	lowerFlat := strings.ToLower(flat)
	hitByte := -1
	for _, tok := range tokens {
		if idx := strings.Index(lowerFlat, strings.ToLower(tok)); idx >= 0 {
			if hitByte == -1 || idx < hitByte {
				hitByte = idx
			}
		}
	}
	if hitByte < 0 {
		return ""
	}
	rs := []rune(flat)
	hitRune := utf8.RuneCountInString(flat[:hitByte])
	start := hitRune - maxRunes/3
	if start < 0 {
		start = 0
	}
	end := start + maxRunes
	if end > len(rs) {
		end = len(rs)
		if end-maxRunes > 0 {
			start = end - maxRunes
		} else {
			start = 0
		}
	}
	snippet := strings.TrimSpace(string(rs[start:end]))
	return snippet
}

func collapseWhitespaceForSnippet(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\t", " ")
	var b strings.Builder
	space := false
	for _, r := range s {
		if r == ' ' || r == '\u00a0' {
			if b.Len() == 0 || space {
				continue
			}
			space = true
			b.WriteRune(' ')
			continue
		}
		space = false
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}
