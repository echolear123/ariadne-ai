package codec

import (
	"context"
	"regexp"
	"strings"
	"unicode/utf8"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/model"
	"ariadne/ebook-core/internal/plugin"
	"ariadne/ebook-core/internal/textnorm"
)

const txtHeadingMaxRunes = 60

var txtHeadingRe = regexp.MustCompile(`^\s*(?:第[零〇一二三四五六七八九十百千万两0-9]+[章节回卷部篇](?:[\s:：、.．\-].*)?|(?:Chapter|CHAPTER)\s+(?:[0-9]+|[IVXLCDM]+)(?:[\s:：.\-].*)?|[0-9]{1,3}[、.．]\s*\S.*)\s*$`)

// ChapterDraft 是文本切章后的原始章节。
type ChapterDraft struct {
	Title string
	Body  string
}

func isTXTHeading(line string) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || utf8.RuneCountInString(trimmed) > txtHeadingMaxRunes {
		return false
	}
	return txtHeadingRe.MatchString(trimmed)
}

// SplitTXTChapters 按章节标题正则将纯文本分章（无标题时返回单章）。
func SplitTXTChapters(text string) []ChapterDraft {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")

	headIdx := make([]int, 0)
	for i, line := range lines {
		if isTXTHeading(line) {
			headIdx = append(headIdx, i)
		}
	}
	if len(headIdx) == 0 {
		return []ChapterDraft{{Title: "正文", Body: strings.TrimSpace(text)}}
	}

	drafts := make([]ChapterDraft, 0, len(headIdx)+1)
	if headIdx[0] > 0 {
		preamble := strings.TrimSpace(strings.Join(lines[:headIdx[0]], "\n"))
		if preamble != "" {
			drafts = append(drafts, ChapterDraft{Title: "前言", Body: preamble})
		}
	}
	for i, start := range headIdx {
		end := len(lines)
		if i+1 < len(headIdx) {
			end = headIdx[i+1]
		}
		title := strings.TrimSpace(lines[start])
		body := ""
		if start+1 < end {
			body = strings.TrimSpace(strings.Join(lines[start+1:end], "\n"))
		}
		drafts = append(drafts, ChapterDraft{Title: title, Body: body})
	}
	return drafts
}

// decodeTXT 是 TXT 格式解码器。
func decodeTXT(ctx context.Context, src plugin.Source) (model.Book, error) {
	if err := ctx.Err(); err != nil {
		return model.Book{}, apperr.IO("decode canceled", map[string]any{"error": err.Error()})
	}
	data, err := readSource(src)
	if err != nil {
		return model.Book{}, err
	}
	text := DecodeTextBytes(data)
	drafts := SplitTXTChapters(text)
	title := strings.TrimSpace(textnorm.FileNameStem(src.Name()))
	if title == "" {
		title = "未命名"
	}
	chapters := make([]model.Chapter, 0, len(drafts))
	for i, d := range drafts {
		bodyText := plainTextFromBody(d.Body)
		htmlContent := renderTitleHeading(d.Title) + renderParagraphs(d.Body)
		plain := strings.TrimSpace(d.Title)
		if bodyText != "" {
			plain += "\n" + bodyText
		}
		chapters = append(chapters, model.Chapter{
			ID:    chapterID(i),
			Title: d.Title,
			HTML:  htmlContent,
			Text:  strings.TrimSpace(plain),
		})
	}
	return buildGeneratedBook("TXT", title, chapters), nil
}

func chapterID(i int) string {
	return "c" + itoa(i)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
