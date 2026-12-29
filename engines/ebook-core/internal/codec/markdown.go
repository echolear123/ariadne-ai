package codec

import (
	"fmt"
	"html"
	"regexp"
	"strings"
)

var (
	mdOrderedRe = regexp.MustCompile(`^\d+\.\s+`)
	mdCodeRe    = regexp.MustCompile("`([^`]+)`")
	mdLinkRe    = regexp.MustCompile(`\[([^\]]+)\]\(([^)\s]+)\)`)
	mdBoldRe    = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	mdItalicRe  = regexp.MustCompile(`\*([^*]+)\*`)
)

// RenderMarkdown 将 Markdown 渲染为安全的 HTML 片段（基础排版子集）。
func RenderMarkdown(md string) string {
	md = strings.ReplaceAll(md, "\r\n", "\n")
	md = strings.ReplaceAll(md, "\r", "\n")
	lines := strings.Split(md, "\n")

	var out strings.Builder
	var para []string
	listKind := "" // "ul" / "ol"

	flushPara := func() {
		if len(para) == 0 {
			return
		}
		out.WriteString("<p>")
		out.WriteString(renderInlineMarkdown(strings.Join(para, " ")))
		out.WriteString("</p>\n")
		para = para[:0]
	}
	closeList := func() {
		if listKind != "" {
			out.WriteString("</" + listKind + ">\n")
			listKind = ""
		}
	}
	openList := func(kind string) {
		if listKind != kind {
			closeList()
			listKind = kind
			out.WriteString("<" + kind + ">\n")
		}
	}

	for i := 0; i < len(lines); i++ {
		raw := lines[i]
		trimmed := strings.TrimSpace(raw)

		// 围栏代码块
		if strings.HasPrefix(trimmed, "```") {
			flushPara()
			closeList()
			var codeLines []string
			i++
			for i < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[i]), "```") {
				codeLines = append(codeLines, lines[i])
				i++
			}
			out.WriteString("<pre><code>")
			out.WriteString(html.EscapeString(strings.Join(codeLines, "\n")))
			out.WriteString("</code></pre>\n")
			continue
		}

		if trimmed == "" {
			flushPara()
			closeList()
			continue
		}

		// ATX 标题
		if level, text, ok := parseATXHeading(trimmed); ok {
			flushPara()
			closeList()
			out.WriteString(fmt.Sprintf("<h%d>%s</h%d>\n", level, renderInlineMarkdown(text), level))
			continue
		}

		// 分隔线
		if trimmed == "---" || trimmed == "***" || trimmed == "___" {
			flushPara()
			closeList()
			out.WriteString("<hr/>\n")
			continue
		}

		// 引用
		if strings.HasPrefix(trimmed, ">") {
			flushPara()
			closeList()
			var quoted []string
			for i < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i]), ">") {
				q := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[i]), ">"))
				if q != "" {
					quoted = append(quoted, q)
				}
				i++
			}
			i--
			out.WriteString("<blockquote><p>")
			out.WriteString(renderInlineMarkdown(strings.Join(quoted, " ")))
			out.WriteString("</p></blockquote>\n")
			continue
		}

		// 无序列表
		if rest, ok := parseUnorderedItem(raw); ok {
			flushPara()
			openList("ul")
			out.WriteString("<li>" + renderInlineMarkdown(rest) + "</li>\n")
			continue
		}
		// 有序列表
		if mdOrderedRe.MatchString(strings.TrimSpace(raw)) {
			flushPara()
			openList("ol")
			rest := mdOrderedRe.ReplaceAllString(strings.TrimSpace(raw), "")
			out.WriteString("<li>" + renderInlineMarkdown(rest) + "</li>\n")
			continue
		}

		closeList()
		para = append(para, trimmed)
	}
	flushPara()
	closeList()
	return out.String()
}

func parseATXHeading(trimmed string) (int, string, bool) {
	level := 0
	for level < len(trimmed) && trimmed[level] == '#' {
		level++
	}
	if level == 0 || level > 6 || level >= len(trimmed) || trimmed[level] != ' ' {
		return 0, "", false
	}
	text := strings.TrimSpace(trimmed[level+1:])
	text = strings.TrimRight(text, "# ")
	if text == "" {
		return 0, "", false
	}
	return level, text, true
}

func parseUnorderedItem(raw string) (string, bool) {
	trimmed := strings.TrimLeft(raw, " \t")
	for _, prefix := range []string{"- ", "* ", "+ "} {
		if strings.HasPrefix(trimmed, prefix) {
			rest := strings.TrimSpace(trimmed[len(prefix):])
			if rest != "" {
				return rest, true
			}
		}
	}
	return "", false
}

func renderInlineMarkdown(s string) string {
	escaped := html.EscapeString(s)
	var codes []string
	escaped = mdCodeRe.ReplaceAllStringFunc(escaped, func(m string) string {
		inner := strings.TrimSuffix(strings.TrimPrefix(m, "`"), "`")
		codes = append(codes, "<code>"+inner+"</code>")
		return fmt.Sprintf("\x00CODE%d\x00", len(codes)-1)
	})
	escaped = mdLinkRe.ReplaceAllStringFunc(escaped, func(m string) string {
		parts := mdLinkRe.FindStringSubmatch(m)
		if len(parts) != 3 {
			return m
		}
		href := sanitizeMarkdownURL(parts[2])
		return `<a href="` + href + `" rel="noopener noreferrer">` + parts[1] + `</a>`
	})
	escaped = mdBoldRe.ReplaceAllString(escaped, "<strong>$1</strong>")
	escaped = mdItalicRe.ReplaceAllString(escaped, "<em>$1</em>")
	for i, code := range codes {
		escaped = strings.ReplaceAll(escaped, fmt.Sprintf("\x00CODE%d\x00", i), code)
	}
	return escaped
}

func sanitizeMarkdownURL(raw string) string {
	s := strings.TrimSpace(raw)
	low := strings.ToLower(s)
	if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") || strings.HasPrefix(low, "mailto:") ||
		strings.HasPrefix(s, "/") || strings.HasPrefix(s, "#") || strings.HasPrefix(s, "./") || strings.HasPrefix(s, "../") {
		return s
	}
	return "#"
}
