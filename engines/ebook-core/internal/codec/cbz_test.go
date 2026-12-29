package codec

import (
	"bytes"
	"context"
	"testing"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/plugin"
)

func TestNaturalLess(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"page1.png", "page2.png", true},
		{"page2.png", "page10.png", true},
		{"page02.png", "page10.png", true},
		{"page10.png", "page2.png", false},
		{"a.jpg", "B.jpg", true},
	}
	for _, tc := range cases {
		if got := naturalLess(tc.a, tc.b); got != tc.want {
			t.Errorf("naturalLess(%q,%q)=%v want %v", tc.a, tc.b, got, tc.want)
		}
	}
}

func buildCBZFixture(t *testing.T) []byte {
	t.Helper()
	comic := `<?xml version="1.0" encoding="utf-8"?>
<ComicInfo>
  <Title>漫画测试</Title>
  <Series>测试系列</Series>
  <Number>2</Number>
  <Writer>作者甲, 作者乙</Writer>
  <Publisher>漫画社</Publisher>
  <Summary>&lt;p&gt;一段简介&lt;/p&gt;</Summary>
  <Genre>冒险, 科幻</Genre>
  <LanguageISO>zh-CN</LanguageISO>
  <Year>2024</Year><Month>3</Month><Day>5</Day>
</ComicInfo>`
	entries := []zipEntry{
		{name: "ComicInfo.xml", data: []byte(comic)},
		{name: "page10.jpg", data: []byte("JPEG10")},
		{name: "page2.png", data: []byte("PNG2")},
		{name: "page1.png", data: []byte("PNG1")},
		{name: "notes.txt", data: []byte("ignored")},
	}
	return buildZipBytes(t, entries)
}

func TestDecodeCBZ(t *testing.T) {
	data := buildCBZFixture(t)
	book, err := decodeCBZ(context.Background(), plugin.NewBytesSource("comic.cbz", data))
	if err != nil {
		t.Fatalf("decodeCBZ error = %v", err)
	}
	meta := book.Metadata
	if meta.Title != "漫画测试" || len(meta.Authors) != 2 || meta.Publisher != "漫画社" {
		t.Fatalf("metadata = %#v", meta)
	}
	if meta.Series == nil || meta.Series.Name != "测试系列" || meta.Series.Index != 2 {
		t.Fatalf("series = %#v", meta.Series)
	}
	if meta.Comments != "一段简介" || meta.Language != "zh" || meta.Pubdate != "2024-03-05T00:00:00Z" {
		t.Fatalf("metadata2 = %#v", meta)
	}
	if len(meta.Tags) != 2 || meta.Tags[0] != "冒险" {
		t.Fatalf("tags = %#v", meta.Tags)
	}
	if len(book.Chapters) != 3 {
		t.Fatalf("chapters = %d", len(book.Chapters))
	}
	if book.Chapters[0].ID != "c0" || book.Chapters[1].ID != "c1" || book.Chapters[2].ID != "c2" {
		t.Fatalf("chapter ids = %#v", book.Chapters)
	}
	if len(book.Resources) != 3 || book.Resources[0].Href != "images/page_0001.png" ||
		book.Resources[1].Href != "images/page_0002.png" || book.Resources[2].Href != "images/page_0003.jpg" {
		t.Fatalf("resources = %#v", book.Resources)
	}
	if !bytes.Equal(book.CoverData, []byte("PNG1")) || book.Cover == nil || book.Cover.MediaType != "image/png" {
		t.Fatalf("cover = %#v data=%q", book.Cover, book.CoverData)
	}
	if book.Chapters[0].HTML != `<div class="cbz-page"><img src="../images/page_0001.png" alt="page 1"/></div>` {
		t.Fatalf("chapter html = %q", book.Chapters[0].HTML)
	}
	// 资源解包
	codec, ok := plugin.LookupFormat("CBZ")
	if !ok || codec.ExtractResource == nil {
		t.Fatalf("CBZ resource extractor not registered")
	}
	res, err := codec.ExtractResource(context.Background(), plugin.NewBytesSource("comic.cbz", data), "images/page_0003.jpg")
	if err != nil || string(res.Data) != "JPEG10" || res.MediaType != "image/jpeg" {
		t.Fatalf("extract = (%#v, %v)", res, err)
	}
	if _, err := codec.ExtractResource(context.Background(), plugin.NewBytesSource("comic.cbz", data), "images/missing.png"); apperr.From(err).Code != "E_NOT_FOUND" {
		t.Fatalf("missing extract error = %v", err)
	}
}

func TestDecodeCBZErrors(t *testing.T) {
	if _, err := decodeCBZ(context.Background(), plugin.NewBytesSource("bad.cbz", []byte("not zip"))); apperr.From(err).Code != "E_PARSE_FAILED" {
		t.Fatalf("bad zip error = %v", err)
	}
	empty := buildZipBytes(t, []zipEntry{{name: "readme.txt", data: []byte("x")}})
	if _, err := decodeCBZ(context.Background(), plugin.NewBytesSource("empty.cbz", empty)); apperr.From(err).Code != "E_PARSE_FAILED" {
		t.Fatalf("empty cbz error = %v", err)
	}
}
