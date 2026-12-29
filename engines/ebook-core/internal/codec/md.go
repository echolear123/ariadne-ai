package codec

import (
	"context"
	"strings"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/model"
	"ariadne/ebook-core/internal/plugin"
	"ariadne/ebook-core/internal/textnorm"
)

type mdHeading struct {
	line  int
	level int
	text  string
}

func scanMarkdownHeadings(lines []string) []mdHeading {
	headings := make([]mdHeading, 0)
	inFence := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		if level, text, ok := parseATXHeading(trimmed); ok {
			headings = append(headings, mdHeading{line: i, level: level, text: text})
		}
	}
	return headings
}

func headingAtLevel(headings []mdHeading, level int) []mdHeading {
	out := make([]mdHeading, 0)
	for _, h := range headings {
		if h.level == level {
			out = append(out, h)
		}
	}
	return out
}

// ParseMarkdownChapters 将 Markdown 拆分为书名与章节草稿。
// 规则：两个以上 H1 按 H1 分章；单 H1 + H2 用 H1 作书名并按 H2 分章；
// 单 H1 无 H2 为单章；无 H1 但有 H2 按 H2 分章；否则单章用文件名作标题。
func ParseMarkdownChapters(md, fallbackTitle string) (string, []ChapterDraft) {
	md = strings.ReplaceAll(md, "\r\n", "\n")
	md = strings.ReplaceAll(md, "\r", "\n")
	lines := strings.Split(md, "\n")
	headings := scanMarkdownHeadings(lines)
	h1s := headingAtLevel(headings, 1)
	h2s := headingAtLevel(headings, 2)

	makeChapter := func(title string, startLine, endLine int) ChapterDraft {
		if startLine < 0 {
			startLine = 0
		}
		if endLine > len(lines) {
			endLine = len(lines)
		}
		if startLine > endLine {
			startLine = endLine
		}
		body := ""
		if startLine < endLine {
			body = strings.TrimSpace(strings.Join(lines[startLine:endLine], "\n"))
		}
		return ChapterDraft{Title: title, Body: body}
	}

	splitByLevel := func(level int, skipTitleLine int) []ChapterDraft {
		starts := headingAtLevel(headings, level)
		drafts := make([]ChapterDraft, 0, len(starts)+1)
		if len(starts) == 0 {
			return []ChapterDraft{{Title: fallbackTitle, Body: strings.TrimSpace(md)}}
		}
		// H1 书名后、首个分章标题前的非空内容作为前言
		firstLine := starts[0].line
		if skipTitleLine >= 0 {
			preStart := skipTitleLine + 1
			if firstLine > preStart {
				preamble := strings.TrimSpace(strings.Join(lines[preStart:firstLine], "\n"))
				if preamble != "" {
					drafts = append(drafts, ChapterDraft{Title: "前言", Body: preamble})
				}
			}
		} else if firstLine > 0 {
			preamble := strings.TrimSpace(strings.Join(lines[:firstLine], "\n"))
			if preamble != "" {
				drafts = append(drafts, ChapterDraft{Title: "前言", Body: preamble})
			}
		}
		for i, h := range starts {
			end := len(lines)
			if i+1 < len(starts) {
				end = starts[i+1].line
			}
			drafts = append(drafts, makeChapter(h.text, h.line+1, end))
		}
		return drafts
	}

	switch {
	case len(h1s) >= 2:
		return fallbackTitle, splitByLevel(1, -1)
	case len(h1s) == 1 && len(h2s) >= 1:
		return h1s[0].text, splitByLevel(2, h1s[0].line)
	case len(h1s) == 1:
		h := h1s[0]
		body := strings.TrimSpace(strings.Join(lines[h.line+1:], "\n"))
		return h.text, []ChapterDraft{{Title: h.text, Body: body}}
	case len(h2s) >= 1:
		return fallbackTitle, splitByLevel(2, -1)
	default:
		return fallbackTitle, []ChapterDraft{{Title: fallbackTitle, Body: strings.TrimSpace(md)}}
	}
}

// decodeMD 是 Markdown 格式解码器。
func decodeMD(ctx context.Context, src plugin.Source) (model.Book, error) {
	if err := ctx.Err(); err != nil {
		return model.Book{}, apperr.IO("decode canceled", map[string]any{"error": err.Error()})
	}
	data, err := readSource(src)
	if err != nil {
		return model.Book{}, err
	}
	text := DecodeTextBytes(data)
	fallback := strings.TrimSpace(textnorm.FileNameStem(src.Name()))
	if fallback == "" {
		fallback = "未命名"
	}
	title, drafts := ParseMarkdownChapters(text, fallback)
	if strings.TrimSpace(title) == "" {
		title = fallback
	}
	chapters := make([]model.Chapter, 0, len(drafts))
	for i, d := range drafts {
		htmlContent := renderTitleHeading(d.Title) + RenderMarkdown(d.Body)
		plain := strings.TrimSpace(d.Title)
		bodyText := textFromHTML(RenderMarkdown(d.Body))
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
	return buildGeneratedBook("MD", title, chapters), nil
}

// textFromHTML 提取渲染后 Markdown 的纯文本。
func textFromHTML(fragment string) string {
	return TextFromHTMLFragment(fragment)
}
