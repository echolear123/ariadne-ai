package codec

import (
	"context"
	"strings"
	"testing"

	"ariadne/ebook-core/internal/model"
	"ariadne/ebook-core/internal/plugin"
)

func encodeBook(t *testing.T, book model.Book, to string) []byte {
	t.Helper()
	codec, ok := plugin.LookupFormat(to)
	if !ok || codec.Encode == nil {
		t.Fatalf("encoder for %s not registered", to)
	}
	raw, err := codec.Encode(context.Background(), book, plugin.EncodeOptions{Format: to})
	if err != nil {
		t.Fatalf("encode %s error = %v", to, err)
	}
	return raw
}

func decodeBytes(t *testing.T, format, name string, data []byte) model.Book {
	t.Helper()
	codec, ok := plugin.LookupFormat(format)
	if !ok {
		t.Fatalf("no codec for %s", format)
	}
	book, err := codec.Decode(context.Background(), plugin.NewBytesSource(name, data))
	if err != nil {
		t.Fatalf("decode %s error = %v", format, err)
	}
	return book
}

func TestConvertTXTToEPUBAndBackToMDTXT(t *testing.T) {
	txt := "第一章 起点\n你好，世界。\n第二章 终点\n结束。\n"
	book, err := decodeTXT(context.Background(), plugin.NewBytesSource("三体.txt", []byte(txt)))
	if err != nil {
		t.Fatal(err)
	}
	book.Metadata.Title = "三体"
	book.Metadata.Authors = []model.Author{{Name: "刘慈欣", Sort: "刘慈欣"}, {Name: "Author B"}}
	book.Metadata.ISBN = "9780306406157"
	book.Metadata.Language = "zh"
	book.Metadata.Tags = []string{"科幻"}
	book.Metadata.Series = &model.Series{Name: "三体", Index: 1}
	book.Metadata.Rating = 5

	epubBytes := encodeBook(t, book, "EPUB")
	again := encodeBook(t, book, "EPUB")
	if string(epubBytes) != string(again) {
		t.Fatalf("EPUB encode must be deterministic")
	}
	decoded, err := decodeEPUB(context.Background(), plugin.NewBytesSource("converted.epub", epubBytes))
	if err != nil {
		t.Fatalf("decode generated EPUB error = %v", err)
	}
	if decoded.Metadata.Title != "三体" || len(decoded.Chapters) != 2 {
		t.Fatalf("decoded = title %q chapters %d", decoded.Metadata.Title, len(decoded.Chapters))
	}
	if decoded.Metadata.ISBN != "9780306406157" || len(decoded.Metadata.Authors) != 2 || decoded.Metadata.Series == nil || decoded.Metadata.Rating != 5 {
		t.Fatalf("decoded metadata = %#v", decoded.Metadata)
	}
	if !strings.Contains(decoded.Chapters[0].Text, "你好，世界。") {
		t.Fatalf("decoded chapter text = %q", decoded.Chapters[0].Text)
	}

	mdBytes := encodeBook(t, decoded, "MD")
	mdBook, err := decodeMD(context.Background(), plugin.NewBytesSource("converted.md", mdBytes))
	if err != nil {
		t.Fatalf("decode converted MD error = %v", err)
	}
	if mdBook.Metadata.Title != "三体" || len(mdBook.Chapters) != 2 {
		t.Fatalf("MD roundtrip = title %q chapters %d\n%s", mdBook.Metadata.Title, len(mdBook.Chapters), string(mdBytes))
	}
	if !strings.Contains(mdBook.Chapters[0].Text, "你好，世界。") {
		t.Fatalf("MD roundtrip chapter = %q", mdBook.Chapters[0].Text)
	}

	txtBytes := encodeBook(t, decoded, "TXT")
	text := string(txtBytes)
	if !strings.Contains(text, "三体") || !strings.Contains(text, "你好，世界。") || !strings.Contains(text, "结束。") {
		t.Fatalf("TXT output = %q", text)
	}
}

func TestConvertPDFToEPUB(t *testing.T) {
	pdfBytes := buildTestPDF(t, []string{"Hello Page One", "Second Page"}, nil)
	book, err := decodePDF(context.Background(), plugin.NewBytesSource("sample.pdf", pdfBytes))
	if err != nil {
		t.Fatal(err)
	}
	epubBytes := encodeBook(t, book, "EPUB")
	decoded := decodeBytes(t, "EPUB", "from-pdf.epub", epubBytes)
	if len(decoded.Chapters) != 2 || !strings.Contains(decoded.Chapters[0].Text, "Hello Page One") {
		t.Fatalf("pdf->epub chapters = %#v", decoded.Chapters)
	}
	if !strings.Contains(decoded.Chapters[1].Text, "Second Page") {
		t.Fatalf("pdf->epub page 2 = %q", decoded.Chapters[1].Text)
	}
}

func TestEncodeEPUBWithCoverAndResources(t *testing.T) {
	book := model.Book{
		Metadata: model.Metadata{
			Title:       "带图的书",
			Authors:     []model.Author{{Name: "作者"}},
			Language:    "zh",
			Tags:        []string{},
			Identifiers: map[string]string{},
			Custom:      map[string]any{},
		},
		Chapters: []model.Chapter{{
			ID: "c0", Title: "第一章", Href: "chapters/c0.xhtml",
			HTML: `<p>图片：</p><img src="../images/pic.png"/>`,
			Text: "图片：",
		}},
		CoverData: tinyPNG,
		Cover:     &model.Cover{Href: "cover.png", MediaType: "image/png"},
		ResourceData: map[string]model.ResourcePayload{
			"images/pic.png": {Data: tinyPNG, MediaType: "image/png"},
			"../evil.txt":    {Data: []byte("bad")},
		},
		SourceFormat: "TEST",
	}
	epubBytes := encodeBook(t, book, "EPUB")
	decoded, err := decodeEPUB(context.Background(), plugin.NewBytesSource("with-cover.epub", epubBytes))
	if err != nil {
		t.Fatalf("decode error = %v", err)
	}
	if decoded.Cover == nil || decoded.Cover.MediaType != "image/png" {
		t.Fatalf("cover = %#v", decoded.Cover)
	}
	if !strings.Contains(decoded.Chapters[0].HTML, "../images/pic.png") {
		t.Fatalf("chapter html = %q", decoded.Chapters[0].HTML)
	}
	codec, _ := plugin.LookupFormat("EPUB")
	res, err := codec.ExtractResource(context.Background(), plugin.NewBytesSource("with-cover.epub", epubBytes), "images/pic.png")
	if err != nil || string(res.Data) != string(tinyPNG) {
		t.Fatalf("extract resource = (%#v, %v)", res, err)
	}
	foundPic := false
	for _, r := range decoded.Resources {
		if r.Href == "images/pic.png" {
			foundPic = true
		}
		if r.Href == "../evil.txt" {
			t.Fatalf("unsafe resource href must not be embedded")
		}
	}
	if !foundPic {
		t.Fatalf("resources = %#v", decoded.Resources)
	}
}
