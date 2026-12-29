package codec

import (
	"bytes"
	"net/url"
	"path"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/net/html"
)

var disallowedTags = map[string]bool{
	"script": true, "style": true, "iframe": true, "object": true, "embed": true,
	"form": true, "input": true, "button": true, "select": true, "textarea": true,
	"link": true, "meta": true, "base": true, "noscript": true, "template": true,
	"canvas": true, "frame": true, "frameset": true, "title": true, "head": true,
}

var blockTags = map[string]bool{
	"p": true, "div": true, "br": true, "li": true, "tr": true, "td": true, "th": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"blockquote": true, "pre": true, "section": true, "article": true, "header": true,
	"footer": true, "table": true, "ul": true, "ol": true, "hr": true, "figure": true,
	"figcaption": true, "aside": true, "nav": true, "main": true,
}

var urlAttrs = map[string]bool{
	"href": true, "src": true, "xlink:href": true, "poster": true, "background": true,
}

// parseFragmentWrapper 将 HTML 片段包装为文档并返回 body 节点。
func parseFragmentWrapper(fragment string) (*html.Node, error) {
	doc, err := html.Parse(strings.NewReader("<html><body>" + fragment + "</body></html>"))
	if err != nil {
		return nil, err
	}
	body := findBody(doc)
	if body == nil {
		return &html.Node{Type: html.ElementNode, Data: "body"}, nil
	}
	return body, nil
}

func findBody(n *html.Node) *html.Node {
	if n.Type == html.ElementNode && n.Data == "body" {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if found := findBody(c); found != nil {
			return found
		}
	}
	return nil
}

func renderChildren(n *html.Node) string {
	var buf bytes.Buffer
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		_ = html.Render(&buf, c)
	}
	return buf.String()
}

func attrLower(a html.Attribute) string {
	return strings.ToLower(a.Key)
}

func isDangerousURL(v string) bool {
	s := strings.ToLower(strings.TrimSpace(v))
	for _, p := range []string{"javascript:", "vbscript:", "data:text/html", "data:image/svg", "file:"} {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func sanitizeNode(n *html.Node) {
	// 深度优先处理子节点，收集需要移除的节点
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling
		if c.Type == html.ElementNode {
			tag := strings.ToLower(c.Data)
			if disallowedTags[tag] {
				n.RemoveChild(c)
				c = next
				continue
			}
			sanitizeNode(c)
			kept := c.Attr[:0]
			for _, a := range c.Attr {
				key := attrLower(a)
				if strings.HasPrefix(key, "on") || key == "srcdoc" || key == "formaction" || key == "srcset" || key == "http-equiv" {
					continue
				}
				if key == "style" {
					low := strings.ToLower(a.Val)
					if strings.Contains(low, "javascript:") || strings.Contains(low, "expression(") || strings.Contains(low, "@import") || strings.Contains(low, "behavior:") {
						continue
					}
				}
				if urlAttrs[key] && isDangerousURL(a.Val) {
					continue
				}
				if key == "src" && strings.HasPrefix(strings.ToLower(strings.TrimSpace(a.Val)), "data:") &&
					!strings.HasPrefix(strings.ToLower(strings.TrimSpace(a.Val)), "data:image/") {
					continue
				}
				kept = append(kept, a)
			}
			c.Attr = kept
		}
		c = next
	}
}

// SanitizeHTMLFragment 清洗 HTML 片段（移除脚本/事件属性/危险 URL）。
func SanitizeHTMLFragment(fragment string) string {
	body, err := parseFragmentWrapper(fragment)
	if err != nil {
		return ""
	}
	sanitizeNode(body)
	return renderChildren(body)
}

// TextFromHTMLFragment 从 HTML 片段提取纯文本（块级元素换行，空白折叠）。
func TextFromHTMLFragment(fragment string) string {
	body, err := parseFragmentWrapper(fragment)
	if err != nil {
		return ""
	}
	return textFromNode(body)
}

func textFromNode(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node.Type == html.ElementNode {
			tag := strings.ToLower(node.Data)
			if tag == "script" || tag == "style" || tag == "noscript" || tag == "template" {
				return
			}
			if tag == "br" {
				b.WriteByte('\n')
				return
			}
			if blockTags[tag] {
				b.WriteByte('\n')
			}
			for c := node.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
			if blockTags[tag] {
				b.WriteByte('\n')
			} else if tag == "td" || tag == "th" {
				b.WriteByte(' ')
			}
			return
		}
		if node.Type == html.TextNode {
			b.WriteString(node.Data)
			return
		}
		for c := node.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return normalizeExtractedText(b.String())
}

func normalizeExtractedText(raw string) string {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.ReplaceAll(raw, "\r", "\n")
	lines := strings.Split(raw, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.Map(func(r rune) rune {
			if r == '\u00a0' {
				return ' '
			}
			if unicode.IsSpace(r) && r != ' ' {
				return ' '
			}
			if r == '\t' {
				return ' '
			}
			return r
		}, line)
		// 折叠连续空格
		var b strings.Builder
		space := false
		for _, r := range line {
			if r == ' ' {
				if b.Len() == 0 || space {
					continue
				}
				space = true
				b.WriteRune(r)
				continue
			}
			space = false
			b.WriteRune(r)
		}
		line = strings.TrimSpace(b.String())
		if line != "" {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

// BodyExtraction 是 XHTML 文档正文抽取结果。
type BodyExtraction struct {
	HTML    string
	Text    string
	Heading string
}

// ExtractXHTMLBody 从完整 XHTML/HTML 文档中提取清洗后的 body 内部 HTML、纯文本与首个标题。
func ExtractXHTMLBody(data []byte) BodyExtraction {
	doc, err := html.Parse(bytes.NewReader(data))
	if err != nil {
		return BodyExtraction{}
	}
	body := findBody(doc)
	if body == nil {
		return BodyExtraction{}
	}
	heading := firstHeadingText(body)
	sanitizeNode(body)
	return BodyExtraction{
		HTML:    renderChildren(body),
		Text:    textFromNode(body),
		Heading: heading,
	}
}

func firstHeadingText(body *html.Node) string {
	var found string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if found != "" {
			return
		}
		if n.Type == html.ElementNode {
			switch strings.ToLower(n.Data) {
			case "h1", "h2", "h3":
				txt := singleLineText(n)
				if txt != "" {
					found = txt
					return
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(body)
	return found
}

func singleLineText(n *html.Node) string {
	return strings.Join(strings.Fields(textFromNode(n)), " ")
}

// RewriteResourceRefs 将章节内相对资源 URL 重写为 API 资源代理地址。
func RewriteResourceRefs(fragment, chapterHref string, bookID int64, format string, allowed map[string]bool) string {
	if len(allowed) == 0 {
		return fragment
	}
	body, err := parseFragmentWrapper(fragment)
	if err != nil {
		return fragment
	}
	base := path.Dir(chapterHref)
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			tag := strings.ToLower(n.Data)
			for i := range n.Attr {
				key := attrLower(n.Attr[i])
				if !shouldRewriteAttr(tag, key) {
					continue
				}
				if newVal, ok := rewriteResourceURL(n.Attr[i].Val, base, bookID, format, allowed); ok {
					n.Attr[i].Val = newVal
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(body)
	return renderChildren(body)
}

func shouldRewriteAttr(tag, key string) bool {
	switch tag {
	case "img", "source", "audio", "input":
		return key == "src"
	case "video":
		return key == "src" || key == "poster"
	case "image", "use":
		return key == "href" || key == "xlink:href"
	}
	return false
}

func rewriteResourceURL(rawRef, baseDir string, bookID int64, format string, allowed map[string]bool) (string, bool) {
	ref := strings.TrimSpace(rawRef)
	if ref == "" || strings.HasPrefix(ref, "#") || strings.HasPrefix(ref, "//") {
		return "", false
	}
	u, err := url.Parse(ref)
	if err != nil || u.Scheme != "" || u.Host != "" {
		return "", false
	}
	p, err := url.PathUnescape(u.Path)
	if err != nil || p == "" || strings.HasPrefix(p, "/") {
		return "", false
	}
	target := path.Clean(path.Join(baseDir, p))
	if target == ".." || strings.HasPrefix(target, "../") || strings.HasPrefix(target, "/") {
		return "", false
	}
	if !allowed[target] {
		return "", false
	}
	escaped := escapePathSegments(target)
	newURL := "/api/library/books/" + strconv.FormatInt(bookID, 10) + "/resources/" + escaped + "?format=" + url.QueryEscape(format)
	if u.RawQuery != "" {
		newURL += "&" + u.RawQuery
	}
	if u.Fragment != "" {
		newURL += "#" + u.Fragment
	}
	return newURL, true
}

func escapePathSegments(p string) string {
	parts := strings.Split(p, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}
