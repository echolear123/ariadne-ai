package codec

import (
	"context"
	"fmt"
	"strings"

	"github.com/ledongthuc/pdf"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/model"
	"ariadne/ebook-core/internal/plugin"
	"ariadne/ebook-core/internal/textnorm"
)

// decodePDF 使用纯 Go PDF 库解析文本与页面，每页映射为一个章节。
func decodePDF(ctx context.Context, src plugin.Source) (book model.Book, retErr error) {
	defer func() {
		if r := recover(); r != nil {
			book = model.Book{}
			retErr = apperr.ParseFailed("malformed PDF", map[string]any{"error": fmt.Sprint(r), "path": src.Name()})
		}
	}()
	if err := ctx.Err(); err != nil {
		return model.Book{}, apperr.IO("decode canceled", map[string]any{"error": err.Error()})
	}
	reader, err := pdf.NewReader(src, src.Size())
	if err != nil {
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "encrypt") || strings.Contains(msg, "password") {
			return model.Book{}, apperr.UnsupportedFormat("encrypted PDF is not supported", map[string]any{"path": src.Name()})
		}
		return model.Book{}, apperr.ParseFailed("failed to parse PDF: "+err.Error(), map[string]any{"path": src.Name()})
	}
	pages := reader.NumPage()
	if pages <= 0 {
		return model.Book{}, apperr.ParseFailed("PDF has no pages", map[string]any{"path": src.Name()})
	}

	infoTitle, infoAuthor := readPDFInfo(reader)
	title := strings.TrimSpace(infoTitle)
	fallback := strings.TrimSpace(textnorm.FileNameStem(src.Name()))
	if title == "" {
		title = fallback
	}
	if title == "" {
		title = "未命名"
	}

	chapters := make([]model.Chapter, 0, pages)
	for i := 1; i <= pages; i++ {
		if err := ctx.Err(); err != nil {
			return model.Book{}, apperr.IO("decode canceled", map[string]any{"error": err.Error()})
		}
		text := ""
		if t, err := pdfPageText(reader, i); err == nil {
			text = normalizePDFText(t)
		}
		chapterTitle := pdfPageTitle(text, i)
		chapters = append(chapters, model.Chapter{
			ID:    chapterID(i - 1),
			Title: chapterTitle,
			HTML:  renderParagraphs(text),
			Text:  text,
		})
	}

	book = buildGeneratedBook("PDF", title, chapters)
	if author := strings.TrimSpace(infoAuthor); author != "" {
		for _, part := range splitPDFAuthors(author) {
			book.Metadata.Authors = append(book.Metadata.Authors, model.Author{Name: part})
		}
	}
	return model.NormalizeCollections(book), nil
}

func readPDFInfo(reader *pdf.Reader) (title, author string) {
	defer func() {
		if r := recover(); r != nil {
			title, author = "", ""
		}
	}()
	info := reader.Trailer().Key("Info")
	if info.IsNull() {
		return "", ""
	}
	title = strings.TrimSpace(info.Key("Title").Text())
	author = strings.TrimSpace(info.Key("Author").Text())
	return title, author
}

func splitPDFAuthors(raw string) []string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ';' || r == '；' || r == '\n'
	})
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		if s := strings.TrimSpace(raw); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func pdfPageText(reader *pdf.Reader, pageNum int) (text string, err error) {
	defer func() {
		if r := recover(); r != nil {
			text = ""
			err = fmt.Errorf("malformed page %d: %v", pageNum, r)
		}
	}()
	page := reader.Page(pageNum)
	t, err := page.GetPlainText(nil)
	if err != nil {
		return "", err
	}
	return t, nil
}

func normalizePDFText(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.Map(func(r rune) rune {
			if r == '\n' || r == '\t' {
				return ' '
			}
			if r < 0x20 || r == 0x7f {
				return -1
			}
			return r
		}, line)
		line = strings.TrimSpace(line)
		if line != "" {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

func pdfPageTitle(text string, pageNum int) string {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			return truncateRunes(line, 40)
		}
	}
	return fmt.Sprintf("第 %d 页", pageNum)
}
