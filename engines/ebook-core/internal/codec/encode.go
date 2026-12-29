package codec

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html"
	"path"
	"sort"
	"strings"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/cover"
	"ariadne/ebook-core/internal/model"
	"ariadne/ebook-core/internal/plugin"
	"ariadne/ebook-core/internal/textnorm"
)

func xmlEscape(s string) string {
	return html.EscapeString(s)
}

// deterministicUUID 由书籍内容派生稳定的 UUID（纯函数，编码可复现）。
func deterministicUUID(seed string) string {
	sum := sha256.Sum256([]byte(seed))
	b := sum[:16]
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

func safeRelativeHref(href string) (string, bool) {
	href = strings.TrimSpace(strings.ReplaceAll(href, "\\", "/"))
	if href == "" || strings.HasPrefix(href, "/") {
		return "", false
	}
	clean := path.Clean(href)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains(clean, "\x00") {
		return "", false
	}
	return clean, true
}

func ensureChaptersForEncode(book model.Book) []model.Chapter {
	if len(book.Chapters) > 0 {
		out := make([]model.Chapter, len(book.Chapters))
		copy(out, book.Chapters)
		return out
	}
	title := strings.TrimSpace(book.Metadata.Title)
	if title == "" {
		title = "未命名"
	}
	plain := strings.TrimSpace(book.Metadata.Comments)
	htmlContent := "<h1>" + html.EscapeString(title) + "</h1>"
	if plain != "" {
		htmlContent += renderParagraphs(plain)
	}
	return []model.Chapter{{
		ID:      "c0",
		Title:   title,
		Href:    "chapters/c0.xhtml",
		CFIBase: "ariadne:c0:0",
		HTML:    htmlContent,
		Text:    title + "\n" + plain,
	}}
}

// encodeEPUB 将 OEBBook 编码为 EPUB 3（纯函数，返回字节）。
func encodeEPUB(ctx context.Context, book model.Book, opts plugin.EncodeOptions) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, apperr.IO("encode canceled", map[string]any{"error": err.Error()})
	}
	book = model.NormalizeCollections(book)
	meta := book.Metadata
	title := strings.TrimSpace(meta.Title)
	if title == "" {
		title = "未命名"
	}
	lang := textnorm.NormalizeLanguage(meta.Language)
	if lang == "" {
		lang = "und"
	}

	chapters := ensureChaptersForEncode(book)
	usedHrefs := map[string]bool{"nav.xhtml": true}
	type encodedChapter struct {
		manifestID string
		href       string
		title      string
		html       string
	}
	encChapters := make([]encodedChapter, 0, len(chapters))
	for i, ch := range chapters {
		href, ok := safeRelativeHref(ch.Href)
		if !ok || usedHrefs[href] {
			href = fmt.Sprintf("chapters/c%d.xhtml", i)
		}
		for usedHrefs[href] {
			href = fmt.Sprintf("chapters/c%d_%d.xhtml", i, len(usedHrefs))
		}
		usedHrefs[href] = true
		chTitle := strings.TrimSpace(ch.Title)
		if chTitle == "" {
			chTitle = fmt.Sprintf("第 %d 章", i+1)
		}
		content := ch.HTML
		if strings.TrimSpace(content) == "" {
			content = renderParagraphs(ch.Text)
		}
		content = SanitizeHTMLFragment(content)
		encChapters = append(encChapters, encodedChapter{
			manifestID: fmt.Sprintf("ch%d", i),
			href:       href,
			title:      chTitle,
			html:       content,
		})
	}

	// 资源（跳过非法路径与超大路径）
	type resourceEntry struct {
		href      string
		mediaType string
		data      []byte
		isCover   bool
	}
	resources := make([]resourceEntry, 0)
	resourceHrefs := map[string]bool{}
	for href, payload := range book.ResourceData {
		clean, ok := safeRelativeHref(href)
		if !ok || len(payload.Data) == 0 || usedHrefs[clean] || resourceHrefs[clean] {
			continue
		}
		mt := payload.MediaType
		if mt == "" {
			mt = guessMediaType(clean)
		}
		resourceHrefs[clean] = true
		resources = append(resources, resourceEntry{href: clean, mediaType: mt, data: payload.Data})
	}
	coverHref := ""
	if len(book.CoverData) > 0 {
		declared := ""
		if book.Cover != nil {
			declared = book.Cover.MediaType
		}
		mt := cover.DetectMediaType(book.CoverData, declared)
		ext := cover.ExtForMediaType(mt)
		coverHref = "images/cover." + ext
		if resourceHrefs[coverHref] || usedHrefs[coverHref] {
			coverHref = "images/ariadne-cover." + ext
		}
		resourceHrefs[coverHref] = true
		resources = append(resources, resourceEntry{href: coverHref, mediaType: mt, data: book.CoverData, isCover: true})
	}
	sort.SliceStable(resources, func(i, j int) bool {
		if resources[i].isCover != resources[j].isCover {
			return resources[i].isCover
		}
		return resources[i].href < resources[j].href
	})

	// content.opf
	var opf strings.Builder
	opf.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\n")
	opf.WriteString(`<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="book-id">` + "\n")
	opf.WriteString(`  <metadata xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:opf="http://www.idpf.org/2007/opf">` + "\n")
	opf.WriteString("    <dc:title>" + xmlEscape(title) + "</dc:title>\n")
	for _, a := range meta.Authors {
		if strings.TrimSpace(a.Name) == "" {
			continue
		}
		if strings.TrimSpace(a.Sort) != "" {
			opf.WriteString(`    <dc:creator opf:file-as="` + xmlEscape(a.Sort) + `">` + xmlEscape(a.Name) + "</dc:creator>\n")
		} else {
			opf.WriteString("    <dc:creator>" + xmlEscape(a.Name) + "</dc:creator>\n")
		}
	}
	opf.WriteString("    <dc:language>" + xmlEscape(lang) + "</dc:language>\n")
	if p := strings.TrimSpace(meta.Publisher); p != "" {
		opf.WriteString("    <dc:publisher>" + xmlEscape(p) + "</dc:publisher>\n")
	}
	if d := strings.TrimSpace(meta.Pubdate); d != "" {
		opf.WriteString("    <dc:date>" + xmlEscape(d) + "</dc:date>\n")
	}
	if c := strings.TrimSpace(meta.Comments); c != "" {
		opf.WriteString("    <dc:description>" + xmlEscape(c) + "</dc:description>\n")
	}
	for _, tag := range meta.Tags {
		if strings.TrimSpace(tag) != "" {
			opf.WriteString("    <dc:subject>" + xmlEscape(tag) + "</dc:subject>\n")
		}
	}
	seed := title + "|" + strings.Join(authorNames(meta.Authors), ",") + "|" + meta.ISBN
	opf.WriteString(`    <dc:identifier id="book-id" opf:scheme="uuid">urn:uuid:` + deterministicUUID(seed) + "</dc:identifier>\n")
	if strings.TrimSpace(meta.ISBN) != "" {
		opf.WriteString(`    <dc:identifier opf:scheme="ISBN">` + xmlEscape(meta.ISBN) + "</dc:identifier>\n")
	}
	idKeys := make([]string, 0, len(meta.Identifiers))
	for k := range meta.Identifiers {
		if strings.EqualFold(k, "isbn") {
			continue
		}
		idKeys = append(idKeys, k)
	}
	sort.Strings(idKeys)
	for _, k := range idKeys {
		opf.WriteString(`    <dc:identifier opf:scheme="` + xmlEscape(k) + `">` + xmlEscape(meta.Identifiers[k]) + "</dc:identifier>\n")
	}
	if meta.Series != nil && strings.TrimSpace(meta.Series.Name) != "" {
		opf.WriteString(`    <meta name="calibre:series" content="` + xmlEscape(meta.Series.Name) + `"/>` + "\n")
		opf.WriteString(fmt.Sprintf(`    <meta name="calibre:series_index" content="%g"/>`+"\n", meta.Series.Index))
	}
	if meta.Rating > 0 {
		opf.WriteString(fmt.Sprintf(`    <meta name="calibre:rating" content="%d"/>`+"\n", meta.Rating))
	}
	if coverHref != "" {
		opf.WriteString(`    <meta name="cover" content="cover-image"/>` + "\n")
	}
	opf.WriteString("  </metadata>\n  <manifest>\n")
	opf.WriteString(`    <item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>` + "\n")
	for _, ch := range encChapters {
		opf.WriteString(fmt.Sprintf(`    <item id="%s" href="%s" media-type="application/xhtml+xml"/>`+"\n", ch.manifestID, xmlEscape(ch.href)))
	}
	for i, res := range resources {
		id := fmt.Sprintf("res%d", i)
		props := ""
		if res.isCover {
			id = "cover-image"
			props = ` properties="cover-image"`
		}
		opf.WriteString(fmt.Sprintf(`    <item id="%s" href="%s" media-type="%s"%s/>`+"\n", id, xmlEscape(res.href), xmlEscape(res.mediaType), props))
	}
	opf.WriteString("  </manifest>\n  <spine>\n")
	for _, ch := range encChapters {
		opf.WriteString(fmt.Sprintf(`    <itemref idref="%s"/>`+"\n", ch.manifestID))
	}
	opf.WriteString("  </spine>\n")
	if coverHref != "" {
		opf.WriteString("  <guide>\n")
		opf.WriteString(fmt.Sprintf(`    <reference type="cover" title="Cover" href="%s"/>`+"\n", xmlEscape(coverHref)))
		opf.WriteString("  </guide>\n")
	}
	opf.WriteString("</package>\n")

	// nav.xhtml
	var nav strings.Builder
	nav.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\n")
	nav.WriteString(`<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops" xml:lang="` + xmlEscape(lang) + `">` + "\n")
	nav.WriteString(`<head><meta charset="utf-8"/><title>目录</title></head>` + "\n<body>\n")
	nav.WriteString(`<nav epub:type="toc" id="toc"><h1>目录</h1><ol>` + "\n")
	for _, ch := range encChapters {
		nav.WriteString(`<li><a href="` + xmlEscape(ch.href) + `">` + xmlEscape(ch.title) + `</a></li>` + "\n")
	}
	nav.WriteString("</ol></nav>\n</body>\n</html>\n")

	containerXML := `<?xml version="1.0" encoding="utf-8"?>` + "\n" +
		`<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">` + "\n" +
		`  <rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles>` + "\n</container>\n"

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	writeEntry := func(name string, data []byte, store bool) error {
		hdr := &zip.FileHeader{Name: name}
		if store {
			hdr.Method = zip.Store
		} else {
			hdr.Method = zip.Deflate
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	}
	if err := writeEntry("mimetype", []byte("application/epub+zip"), true); err != nil {
		return nil, apperr.IO("failed to build EPUB", map[string]any{"error": err.Error()})
	}
	if err := writeEntry("META-INF/container.xml", []byte(containerXML), false); err != nil {
		return nil, apperr.IO("failed to build EPUB", map[string]any{"error": err.Error()})
	}
	if err := writeEntry("OEBPS/content.opf", []byte(opf.String()), false); err != nil {
		return nil, apperr.IO("failed to build EPUB", map[string]any{"error": err.Error()})
	}
	if err := writeEntry("OEBPS/nav.xhtml", []byte(nav.String()), false); err != nil {
		return nil, apperr.IO("failed to build EPUB", map[string]any{"error": err.Error()})
	}
	for _, ch := range encChapters {
		doc := `<?xml version="1.0" encoding="utf-8"?>` + "\n" +
			`<html xmlns="http://www.w3.org/1999/xhtml" xml:lang="` + xmlEscape(lang) + `">` + "\n" +
			`<head><meta charset="utf-8"/><title>` + xmlEscape(ch.title) + `</title></head>` + "\n" +
			`<body>` + "\n" + ch.html + "\n</body>\n</html>\n"
		if err := writeEntry("OEBPS/"+ch.href, []byte(doc), false); err != nil {
			return nil, apperr.IO("failed to build EPUB", map[string]any{"error": err.Error()})
		}
	}
	for _, res := range resources {
		if err := writeEntry("OEBPS/"+res.href, res.data, false); err != nil {
			return nil, apperr.IO("failed to build EPUB", map[string]any{"error": err.Error()})
		}
	}
	if err := zw.Close(); err != nil {
		return nil, apperr.IO("failed to finalize EPUB", map[string]any{"error": err.Error()})
	}
	return buf.Bytes(), nil
}

func authorNames(authors []model.Author) []string {
	out := make([]string, 0, len(authors))
	for _, a := range authors {
		if s := strings.TrimSpace(a.Name); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func chapterBodyText(ch model.Chapter) string {
	text := strings.TrimSpace(ch.Text)
	if text == "" && strings.TrimSpace(ch.HTML) != "" {
		text = TextFromHTMLFragment(ch.HTML)
	}
	if text == "" {
		return ""
	}
	// 章节正文若以章节标题开头，避免 Markdown 输出重复标题
	lines := strings.Split(text, "\n")
	if len(lines) > 0 && strings.TrimSpace(lines[0]) == strings.TrimSpace(ch.Title) {
		lines = lines[1:]
	}
	nonEmpty := make([]string, 0, len(lines))
	for _, line := range lines {
		if s := strings.TrimSpace(line); s != "" {
			nonEmpty = append(nonEmpty, s)
		}
	}
	return strings.Join(nonEmpty, "\n\n")
}

// encodeMD 将 OEBBook 编码为 Markdown（纯函数）。
func encodeMD(ctx context.Context, book model.Book, opts plugin.EncodeOptions) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, apperr.IO("encode canceled", map[string]any{"error": err.Error()})
	}
	book = model.NormalizeCollections(book)
	title := strings.TrimSpace(book.Metadata.Title)
	if title == "" {
		title = "未命名"
	}
	var b strings.Builder
	b.WriteString("# " + title + "\n\n")
	chapters := ensureChaptersForEncode(book)
	for _, ch := range chapters {
		chTitle := strings.TrimSpace(ch.Title)
		if chTitle == "" {
			chTitle = title
		}
		if chTitle == title && len(chapters) == 1 {
			// 单章且标题与书名相同：正文直接跟在书名后
			if body := chapterBodyText(ch); body != "" {
				b.WriteString(body + "\n\n")
			}
			continue
		}
		b.WriteString("## " + chTitle + "\n\n")
		if body := chapterBodyText(ch); body != "" {
			b.WriteString(body + "\n\n")
		}
	}
	return []byte(strings.TrimSpace(b.String()) + "\n"), nil
}

// encodeTXT 将 OEBBook 编码为纯文本（纯函数）。
func encodeTXT(ctx context.Context, book model.Book, opts plugin.EncodeOptions) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, apperr.IO("encode canceled", map[string]any{"error": err.Error()})
	}
	book = model.NormalizeCollections(book)
	title := strings.TrimSpace(book.Metadata.Title)
	if title == "" {
		title = "未命名"
	}
	var b strings.Builder
	b.WriteString(title + "\n")
	if authors := authorNames(book.Metadata.Authors); len(authors) > 0 {
		b.WriteString(strings.Join(authors, ", ") + "\n")
	}
	b.WriteString("\n")
	chapters := ensureChaptersForEncode(book)
	for i, ch := range chapters {
		if i > 0 {
			b.WriteString("\n\n")
		}
		if chTitle := strings.TrimSpace(ch.Title); chTitle != "" && chTitle != title {
			b.WriteString(chTitle + "\n\n")
		}
		body := strings.TrimSpace(ch.Text)
		if body == "" {
			body = TextFromHTMLFragment(ch.HTML)
		}
		if body != "" {
			b.WriteString(body + "\n")
		}
	}
	return []byte(strings.TrimSpace(b.String()) + "\n"), nil
}
