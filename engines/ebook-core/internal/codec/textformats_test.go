package codec

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"ariadne/ebook-core/internal/plugin"
)

func TestDecodeTextBytes(t *testing.T) {
	utf8Bom := append([]byte{0xEF, 0xBB, 0xBF}, []byte("中文\r\nline")...)
	if got := DecodeTextBytes(utf8Bom); got != "中文\nline" {
		t.Fatalf("UTF-8 BOM decode = %q", got)
	}
	utf16le := []byte{0xFF, 0xFE, 'A', 0x00, 'B', 0x00}
	if got := DecodeTextBytes(utf16le); got != "AB" {
		t.Fatalf("UTF-16LE decode = %q", got)
	}
	// "中文" in GBK: D6 D0 CE C4
	gbk := []byte{0xD6, 0xD0, 0xCE, 0xC4}
	if got := DecodeTextBytes(gbk); got != "中文" {
		t.Fatalf("GBK decode = %q", got)
	}
}

func TestSplitTXTChapters(t *testing.T) {
	text := "前言内容\n\n第一章 开始\n正文一\n\n第二章 继续\n正文二\n"
	drafts := SplitTXTChapters(text)
	if len(drafts) != 3 {
		t.Fatalf("len(drafts) = %d, want 3: %#v", len(drafts), drafts)
	}
	if drafts[0].Title != "前言" || drafts[1].Title != "第一章 开始" || drafts[1].Body != "正文一" {
		t.Fatalf("unexpected drafts: %#v", drafts)
	}
	single := SplitTXTChapters("没有章节标题的正文")
	if len(single) != 1 || single[0].Title != "正文" {
		t.Fatalf("single chapter = %#v", single)
	}
}

func TestParseMarkdownChapters(t *testing.T) {
	cases := []struct {
		name      string
		md        string
		fallback  string
		wantTitle string
		wantCount int
	}{
		{
			name:      "single H1 plus H2",
			md:        "# Book Title\nIntro\n## Chapter 1\nbody 1\n## Chapter 2\nbody 2",
			fallback:  "file",
			wantTitle: "Book Title",
			wantCount: 3,
		},
		{
			name:      "multiple H1",
			md:        "# Chapter 1\nbody 1\n# Chapter 2\nbody 2",
			fallback:  "file",
			wantTitle: "file",
			wantCount: 2,
		},
		{
			name:      "single H1",
			md:        "# Only Title\nbody",
			fallback:  "file",
			wantTitle: "Only Title",
			wantCount: 1,
		},
		{
			name:      "H2 only",
			md:        "## One\nbody\n## Two\nbody",
			fallback:  "file",
			wantTitle: "file",
			wantCount: 2,
		},
		{
			name:      "no headings",
			md:        "plain text",
			fallback:  "file",
			wantTitle: "file",
			wantCount: 1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			title, drafts := ParseMarkdownChapters(tc.md, tc.fallback)
			if title != tc.wantTitle {
				t.Fatalf("title = %q, want %q", title, tc.wantTitle)
			}
			if len(drafts) != tc.wantCount {
				t.Fatalf("drafts = %d, want %d: %#v", len(drafts), tc.wantCount, drafts)
			}
		})
	}
}

func TestDecodeTXTAndMD(t *testing.T) {
	txt := "第一章 开始\n你好，世界。\n第二章 继续\n第二段。\n"
	book, err := decodeTXT(context.Background(), plugin.NewBytesSource("我的书.txt", []byte(txt)))
	if err != nil {
		t.Fatalf("decodeTXT error = %v", err)
	}
	if book.Metadata.Title != "我的书" || book.SourceFormat != "TXT" {
		t.Fatalf("metadata = %#v", book.Metadata)
	}
	if len(book.Chapters) != 2 || book.Chapters[0].ID != "c0" || book.Chapters[0].CFIBase != "ariadne:c0:0" {
		t.Fatalf("chapters = %#v", book.Chapters)
	}
	if !strings.Contains(book.Chapters[0].HTML, "你好，世界。") || !strings.Contains(book.Chapters[0].Text, "第一章 开始") {
		t.Fatalf("chapter content = %#v", book.Chapters[0])
	}
	if len(book.Spine) != 2 || len(book.Manifest) != 2 || len(book.TOC) != 2 {
		t.Fatalf("generated manifest/spine/toc not populated")
	}

	md := "# 书名\n\n## 第一章\n**粗体**内容\n\n## 第二章\n- 项目\n"
	mdBook, err := decodeMD(context.Background(), plugin.NewBytesSource("book.md", []byte(md)))
	if err != nil {
		t.Fatalf("decodeMD error = %v", err)
	}
	if mdBook.Metadata.Title != "书名" || len(mdBook.Chapters) != 2 {
		t.Fatalf("md metadata/chapters = %#v / %d", mdBook.Metadata, len(mdBook.Chapters))
	}
	if !strings.Contains(mdBook.Chapters[0].HTML, "<strong>粗体</strong>") || !strings.Contains(mdBook.Chapters[0].Text, "粗体内容") {
		t.Fatalf("md chapter = %#v", mdBook.Chapters[0])
	}
	if !bytes.Contains([]byte(mdBook.Chapters[1].HTML), []byte("<li>项目</li>")) {
		t.Fatalf("md list render = %q", mdBook.Chapters[1].HTML)
	}
}
