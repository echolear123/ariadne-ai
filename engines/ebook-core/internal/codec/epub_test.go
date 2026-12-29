package codec

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/plugin"
)

func TestDecodeEPUBWithNav(t *testing.T) {
	data := buildEPUBFixture(t, true)
	book, err := decodeEPUB(context.Background(), plugin.NewBytesSource("book.epub", data))
	if err != nil {
		t.Fatalf("decodeEPUB error = %v", err)
	}
	meta := book.Metadata
	if meta.Title != "测试之书" || meta.Publisher != "示例出版社" || meta.Language != "zh" {
		t.Fatalf("metadata = %#v", meta)
	}
	if meta.Pubdate != "2024-01-02T00:00:00Z" {
		t.Fatalf("pubdate = %q", meta.Pubdate)
	}
	if meta.ISBN != "9780306406157" || meta.Identifiers["isbn"] != "9780306406157" {
		t.Fatalf("isbn = %q identifiers=%#v", meta.ISBN, meta.Identifiers)
	}
	if len(meta.Authors) != 1 || meta.Authors[0].Name != "Author A" || meta.Authors[0].Sort != "Author, A" {
		t.Fatalf("authors = %#v", meta.Authors)
	}
	if meta.Series == nil || meta.Series.Name != "基地" || meta.Series.Index != 2 {
		t.Fatalf("series = %#v", meta.Series)
	}
	if meta.Rating != 4 {
		t.Fatalf("rating = %d, want 4", meta.Rating)
	}
	if meta.Comments != "一段简介" {
		t.Fatalf("comments = %q", meta.Comments)
	}
	if len(meta.Tags) != 2 || meta.Tags[0] != "科幻" {
		t.Fatalf("tags = %#v", meta.Tags)
	}

	if book.Cover == nil || book.Cover.Href != "images/cover.png" || book.Cover.MediaType != "image/png" {
		t.Fatalf("cover = %#v", book.Cover)
	}
	if !bytes.Equal(book.CoverData, tinyPNG) {
		t.Fatalf("cover data mismatch")
	}

	if len(book.Chapters) != 2 {
		t.Fatalf("chapters = %d", len(book.Chapters))
	}
	ch := book.Chapters[0]
	if ch.ID != "ch1" || ch.Href != "text/ch1.xhtml" || ch.Title != "第一章 开始" {
		t.Fatalf("chapter[0] = %#v", ch)
	}
	if ch.CFIBase != "epubcfi(/6/4[ch1]!/4)" {
		t.Fatalf("cfi_base = %q", ch.CFIBase)
	}
	if strings.Contains(ch.HTML, "script") || strings.Contains(ch.HTML, "onclick") || strings.Contains(ch.HTML, "alert") {
		t.Fatalf("chapter HTML not sanitized: %q", ch.HTML)
	}
	if !strings.Contains(ch.HTML, `<img src="../images/pic.png" alt="p"/>`) {
		t.Fatalf("chapter HTML lost img: %q", ch.HTML)
	}
	if !strings.Contains(ch.Text, "你好，世界。") || !strings.Contains(ch.Text, "安全段落") {
		t.Fatalf("chapter text = %q", ch.Text)
	}
	if book.Chapters[1].ID != "ch2" || book.Chapters[1].Title != "第二章 继续" {
		t.Fatalf("chapter[1] = %#v", book.Chapters[1])
	}

	if len(book.TOC) != 2 {
		t.Fatalf("toc = %#v", book.TOC)
	}
	if book.TOC[0].Title != "第一章 开始" || book.TOC[0].Href != "text/ch1.xhtml" {
		t.Fatalf("toc[0] = %#v", book.TOC[0])
	}
	if len(book.TOC[1].Children) != 1 || book.TOC[1].Children[0].Title != "第二节" {
		t.Fatalf("toc[1] = %#v", book.TOC[1])
	}

	foundPic := false
	for _, r := range book.Resources {
		if r.Href == "images/pic.png" {
			foundPic = true
			if r.Size != int64(len(tinyPNG)) || len(r.SHA256) != 64 {
				t.Fatalf("resource = %#v", r)
			}
		}
	}
	if !foundPic {
		t.Fatalf("resources missing images/pic.png: %#v", book.Resources)
	}

	// OEBBook JSON 不包含内部字段
	if strings.Contains(marshalBook(t, book), "chapters") {
		t.Fatalf("OEBBook JSON must not contain internal chapters field")
	}

	// 资源解包
	codec, _ := plugin.LookupFormat("EPUB")
	if codec.ExtractResource == nil {
		t.Fatalf("EPUB extractor not registered")
	}
	res, err := codec.ExtractResource(context.Background(), plugin.NewBytesSource("book.epub", data), "images/pic.png")
	if err != nil || !bytes.Equal(res.Data, tinyPNG) || res.MediaType != "image/png" {
		t.Fatalf("ExtractResource = (%#v, %v)", res, err)
	}
	if _, err := codec.ExtractResource(context.Background(), plugin.NewBytesSource("book.epub", data), "../OEBPS/content.opf"); err == nil {
		t.Fatalf("ExtractResource must reject traversal")
	}
}

func TestDecodeEPUBWithNCX(t *testing.T) {
	data := buildEPUBFixture(t, false)
	book, err := decodeEPUB(context.Background(), plugin.NewBytesSource("book.epub", data))
	if err != nil {
		t.Fatalf("decodeEPUB error = %v", err)
	}
	if len(book.TOC) != 2 || book.TOC[0].Title != "第一章 NCX" {
		t.Fatalf("NCX toc = %#v", book.TOC)
	}
	if len(book.TOC[0].Children) != 1 || book.TOC[0].Children[0].Title != "第一节" {
		t.Fatalf("NCX nested = %#v", book.TOC[0])
	}
	if book.Chapters[0].Title != "第一章 NCX" {
		t.Fatalf("chapter title from NCX = %q", book.Chapters[0].Title)
	}
}

func TestDecodeEPUBErrors(t *testing.T) {
	if _, err := decodeEPUB(context.Background(), plugin.NewBytesSource("bad.epub", []byte("not a zip"))); err == nil {
		t.Fatal("expected parse error for invalid zip")
	} else if apperr.From(err).Code != "E_PARSE_FAILED" {
		t.Fatalf("error code = %s", apperr.From(err).Code)
	}

	_, err := decodeEPUB(context.Background(), plugin.NewBytesSource("enc.epub", buildEncryptedEPUB(t)))
	if err == nil || apperr.From(err).Code != "E_UNSUPPORTED_FORMAT" {
		t.Fatalf("encrypted EPUB error = %v", err)
	}
}

func marshalBook(t *testing.T, book interface{}) string {
	t.Helper()
	var buf bytes.Buffer
	b := MustJSON(t, book)
	buf.WriteString(b)
	return buf.String()
}
