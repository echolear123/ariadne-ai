package codec

import (
	"fmt"
	"html"
	"io"
	"strings"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/model"
	"ariadne/ebook-core/internal/plugin"
)

const maxInputSize = 512 << 20 // 512 MiB

// readSource 读取完整字节源并执行大小上限检查。
func readSource(src plugin.Source) ([]byte, error) {
	if src.Size() > maxInputSize {
		return nil, apperr.Invalid("file exceeds 512 MiB limit", map[string]any{
			"size":  src.Size(),
			"limit": int64(maxInputSize),
		})
	}
	data, err := io.ReadAll(io.NewSectionReader(src, 0, src.Size()))
	if err != nil {
		return nil, apperr.IO("failed to read source", map[string]any{"error": err.Error()})
	}
	return data, nil
}

// buildGeneratedBook 为 TXT/MD/PDF 等非容器格式构建统一的 OEBBook 外壳。
func buildGeneratedBook(format, title string, chapters []model.Chapter) model.Book {
	if chapters == nil {
		chapters = []model.Chapter{}
	}
	manifest := make([]model.ManifestItem, 0, len(chapters))
	spine := make([]model.SpineItem, 0, len(chapters))
	toc := make([]model.TOCNode, 0, len(chapters))
	outChapters := make([]model.Chapter, len(chapters))
	for i, ch := range chapters {
		if ch.ID == "" {
			ch.ID = fmt.Sprintf("c%d", i)
		}
		if ch.Href == "" {
			ch.Href = "chapters/" + ch.ID + ".xhtml"
		}
		if ch.CFIBase == "" {
			ch.CFIBase = "ariadne:" + ch.ID + ":0"
		}
		outChapters[i] = ch
		manifest = append(manifest, model.ManifestItem{
			ID:         ch.ID,
			Href:       ch.Href,
			MediaType:  "application/xhtml+xml",
			Properties: []string{},
		})
		spine = append(spine, model.SpineItem{IDRef: ch.ID, Linear: true})
		toc = append(toc, model.TOCNode{ID: ch.ID, Title: ch.Title, Href: ch.Href, Children: []model.TOCNode{}})
	}
	book := model.Book{
		Metadata: model.Metadata{
			Title:       title,
			Authors:     []model.Author{},
			Tags:        []string{},
			Identifiers: map[string]string{},
			Custom:      map[string]any{},
			Series:      nil,
			Rating:      0,
		},
		Manifest:     manifest,
		Spine:        spine,
		TOC:          toc,
		Guide:        []model.GuideRef{},
		Resources:    []model.Resource{},
		SourceFormat: format,
		Cover:        nil,
		Chapters:     outChapters,
	}
	return model.NormalizeCollections(book)
}

// renderTitleHeading 生成章节标题 HTML。
func renderTitleHeading(title string) string {
	if strings.TrimSpace(title) == "" {
		return ""
	}
	return "<h2>" + html.EscapeString(title) + "</h2>\n"
}

// renderParagraphs 将纯文本按行渲染为 <p> 段落（空行忽略）。
func renderParagraphs(text string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	var b strings.Builder
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		b.WriteString("<p>")
		b.WriteString(html.EscapeString(line))
		b.WriteString("</p>\n")
	}
	return b.String()
}

// plainTextFromBody 将纯文本按行清洗为段落文本。
func plainTextFromBody(text string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}
