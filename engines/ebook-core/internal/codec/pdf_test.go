package codec

import (
	"context"
	"strings"
	"testing"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/plugin"
)

func TestDecodePDFAscii(t *testing.T) {
	data := buildTestPDF(t, []string{"Hello Page One", "Hello Page Two"}, map[string]string{
		"Title":  "Sample Book",
		"Author": "Author A; Author B",
	})
	book, err := decodePDF(context.Background(), plugin.NewBytesSource("fallback.pdf", data))
	if err != nil {
		t.Fatalf("decodePDF error = %v", err)
	}
	if book.Metadata.Title != "Sample Book" {
		t.Fatalf("title = %q", book.Metadata.Title)
	}
	if len(book.Metadata.Authors) != 2 || book.Metadata.Authors[0].Name != "Author A" {
		t.Fatalf("authors = %#v", book.Metadata.Authors)
	}
	if len(book.Chapters) != 2 {
		t.Fatalf("chapters = %d, want 2", len(book.Chapters))
	}
	if book.Chapters[0].ID != "c0" || book.Chapters[0].CFIBase != "ariadne:c0:0" {
		t.Fatalf("chapter[0] = %#v", book.Chapters[0])
	}
	if !strings.Contains(book.Chapters[0].Text, "Hello Page One") {
		t.Fatalf("chapter[0] text = %q", book.Chapters[0].Text)
	}
	if !strings.Contains(book.Chapters[0].HTML, "<p>Hello Page One</p>") {
		t.Fatalf("chapter[0] html = %q", book.Chapters[0].HTML)
	}
	if book.Chapters[1].Title != "Hello Page Two" {
		t.Fatalf("chapter[1] title = %q", book.Chapters[1].Title)
	}
}

func TestDecodePDFCJK(t *testing.T) {
	data := buildCJKPDF(t)
	book, err := decodePDF(context.Background(), plugin.NewBytesSource("中文.pdf", data))
	if err != nil {
		t.Fatalf("decodePDF error = %v", err)
	}
	if len(book.Chapters) != 1 {
		t.Fatalf("chapters = %d", len(book.Chapters))
	}
	if !strings.Contains(book.Chapters[0].Text, "你好") {
		t.Fatalf("CJK text = %q", book.Chapters[0].Text)
	}
}

func TestDecodePDFInvalid(t *testing.T) {
	_, err := decodePDF(context.Background(), plugin.NewBytesSource("bad.pdf", []byte("%PDF-1.4 garbage")))
	if err == nil {
		t.Fatal("expected error for malformed PDF")
	}
	code := apperr.From(err).Code
	if code != "E_PARSE_FAILED" && code != "E_UNSUPPORTED_FORMAT" {
		t.Fatalf("unexpected error code = %s (%v)", code, err)
	}
}
