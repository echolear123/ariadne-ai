package store

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/model"
)

func openTestStore(t *testing.T) (*Store, string) {
	t.Helper()
	root := t.TempDir()
	s, err := Open(root)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, root
}

func writeTempFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", p, err)
	}
	return p
}

func mustPatch(t *testing.T, raw string) MetadataPatch {
	t.Helper()
	var p MetadataPatch
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatalf("unmarshal patch %s: %v", raw, err)
	}
	return p
}

func boolPtr(v bool) *bool { return &v }

func TestInitAndOpenIdempotent(t *testing.T) {
	root := filepath.Join(t.TempDir(), "lib")
	first, err := Init(root)
	if err != nil {
		t.Fatalf("Init first error = %v", err)
	}
	if !first.Created || first.SchemaVersion != 1 {
		t.Fatalf("first init = %#v", first)
	}
	second, err := Init(root)
	if err != nil {
		t.Fatalf("Init second error = %v", err)
	}
	if second.Created {
		t.Fatalf("second init should report created=false")
	}
	s, err := Open(root)
	if err != nil {
		t.Fatalf("Open error = %v", err)
	}
	defer s.Close()
	var journal string
	if err := s.meta.QueryRow("PRAGMA journal_mode").Scan(&journal); err != nil {
		t.Fatalf("read journal_mode: %v", err)
	}
	if !strings.EqualFold(journal, "wal") {
		t.Fatalf("journal_mode = %q, want wal", journal)
	}
	var version int
	if err := s.meta.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 1 {
		t.Fatalf("metadata user_version = %d, err=%v", version, err)
	}
	var ftsVersion int
	if err := s.fts.QueryRow("PRAGMA user_version").Scan(&ftsVersion); err != nil || ftsVersion != 1 {
		t.Fatalf("fts user_version = %d, err=%v", ftsVersion, err)
	}
	var libID string
	if err := s.meta.QueryRow("SELECT value FROM library_info WHERE key='library_id'").Scan(&libID); err != nil || libID == "" {
		t.Fatalf("library_id = %q err=%v", libID, err)
	}
}

func TestImportTXTListGetManifestChapter(t *testing.T) {
	s, root := openTestStore(t)
	dir := t.TempDir()
	txt := writeTempFile(t, dir, "三体.txt", "第一章 地球往事\n你好，世界。\n第二章 黑暗森林\n第二段内容。\n")

	res, err := s.Import(context.Background(), ImportOptions{Path: txt})
	if err != nil {
		t.Fatalf("Import error = %v", err)
	}
	if res.Status != "imported" || res.BookID != 1 || res.DuplicateOf != nil {
		t.Fatalf("import result = %#v", res)
	}
	book := res.Book
	if book.Title != "三体" || len(book.Authors) != 0 || len(book.Formats) != 1 || book.Formats[0] != "TXT" {
		t.Fatalf("book = %#v", book)
	}
	if book.Path != "unknown/三体 (1)" {
		t.Fatalf("path = %q", book.Path)
	}
	bookDir := filepath.Join(root, "books", "unknown", "三体 (1)")
	for _, name := range []string{"三体.txt", "metadata.opf"} {
		if _, err := os.Stat(filepath.Join(bookDir, name)); err != nil {
			t.Fatalf("expected file %s: %v", name, err)
		}
	}
	// FTS 写入
	var searchable string
	if err := s.fts.QueryRow("SELECT searchable_text FROM books_text WHERE book = ? AND format = 'TXT'", book.ID).Scan(&searchable); err != nil {
		t.Fatalf("read books_text: %v", err)
	}
	if !strings.Contains(searchable, "你好，世界。") {
		t.Fatalf("searchable_text = %q", searchable)
	}
	var hits int
	if err := s.fts.QueryRow("SELECT COUNT(*) FROM books_fts WHERE books_fts MATCH ?", "你好，世界").Scan(&hits); err != nil {
		t.Fatalf("FTS trigram MATCH error = %v", err)
	}
	if hits == 0 {
		t.Fatalf("expected FTS trigram match for 你好，世界")
	}

	list, err := s.List(ListOptions{})
	if err != nil {
		t.Fatalf("List error = %v", err)
	}
	if list.Total != 1 || len(list.Items) != 1 || list.Items[0].ID != book.ID {
		t.Fatalf("list = %#v", list)
	}
	got, err := s.GetBook(book.ID)
	if err != nil || got.Title != "三体" {
		t.Fatalf("GetBook = (%#v, %v)", got, err)
	}

	manifest, err := s.Manifest(context.Background(), book.ID, "")
	if err != nil {
		t.Fatalf("Manifest error = %v", err)
	}
	if manifest.Format != "TXT" || len(manifest.Chapters) != 2 {
		t.Fatalf("manifest = %#v", manifest)
	}
	if manifest.Chapters[0].ID != "c0" || manifest.Chapters[0].Title != "第一章 地球往事" {
		t.Fatalf("first chapter = %#v", manifest.Chapters[0])
	}
	doc, err := s.Chapter(context.Background(), book.ID, "", "c1")
	if err != nil {
		t.Fatalf("Chapter error = %v", err)
	}
	if doc.ChapterID != "c1" || doc.PrevChapterID == nil || *doc.PrevChapterID != "c0" || doc.NextChapterID != nil {
		t.Fatalf("chapter doc = %#v", doc)
	}
	if !strings.Contains(doc.Content, "第二章 黑暗森林") || doc.CharCount == 0 {
		t.Fatalf("chapter content = %q char_count=%d", doc.Content, doc.CharCount)
	}
	if _, err := s.Chapter(context.Background(), book.ID, "", "missing"); apperr.From(err).Code != "E_NOT_FOUND" {
		t.Fatalf("missing chapter error = %v", err)
	}

	// 重复导入（SHA-256 命中）
	dupRes, err := s.Import(context.Background(), ImportOptions{Path: txt})
	if err != nil {
		t.Fatalf("duplicate import error = %v", err)
	}
	if dupRes.Status != "duplicate" || dupRes.BookID != book.ID || dupRes.DuplicateOf == nil || *dupRes.DuplicateOf != book.ID {
		t.Fatalf("duplicate result = %#v", dupRes)
	}
}

func TestImportMergeConflictReplaceAndNewBook(t *testing.T) {
	s, _ := openTestStore(t)
	dir := t.TempDir()
	a := writeTempFile(t, dir, "a.txt", "alpha content")
	m := writeTempFile(t, dir, "b.md", "# Other\n\ncontent")
	patch := `{"title":"Shared Book","authors":["Author A"]}`

	first, err := s.Import(context.Background(), ImportOptions{Path: a, Metadata: mustPatch(t, patch)})
	if err != nil {
		t.Fatalf("first import error = %v", err)
	}
	if first.Status != "imported" || first.Book.Title != "Shared Book" {
		t.Fatalf("first = %#v", first)
	}
	merged, err := s.Import(context.Background(), ImportOptions{Path: m, Metadata: mustPatch(t, patch)})
	if err != nil {
		t.Fatalf("merge import error = %v", err)
	}
	if merged.Status != "merged" || merged.BookID != first.BookID {
		t.Fatalf("merged = %#v", merged)
	}
	if len(merged.Formats) != 2 || merged.Formats[0] != "TXT" || merged.Formats[1] != "MD" {
		t.Fatalf("merged formats = %#v", merged.Formats)
	}

	conflictFile := writeTempFile(t, dir, "a2.txt", "beta content different")
	_, err = s.Import(context.Background(), ImportOptions{Path: conflictFile, Metadata: mustPatch(t, patch)})
	if err == nil || apperr.From(err).Code != "E_CONFLICT" {
		t.Fatalf("conflict error = %v", err)
	}
	if apperr.From(err).Details["existing_book_id"] != first.BookID {
		t.Fatalf("conflict details = %#v", apperr.From(err).Details)
	}

	replaced, err := s.Import(context.Background(), ImportOptions{
		Path: conflictFile, Metadata: mustPatch(t, patch), OnConflict: "replace_format",
	})
	if err != nil {
		t.Fatalf("replace_format error = %v", err)
	}
	if replaced.Status != "merged" || replaced.BookID != first.BookID {
		t.Fatalf("replaced = %#v", replaced)
	}
	// 校验格式哈希已更新
	var sha string
	if err := s.meta.QueryRow("SELECT sha256 FROM formats WHERE book = ? AND format = 'TXT'", first.BookID).Scan(&sha); err != nil {
		t.Fatalf("read sha: %v", err)
	}
	expectedHash, _, _ := sha256File(conflictFile)
	if sha != expectedHash {
		t.Fatalf("sha = %s, want %s", sha, expectedHash)
	}
	// 原 MD 仍保留
	if _, err := s.GetBook(first.BookID); err != nil {
		t.Fatalf("get after replace: %v", err)
	}

	newSource := writeTempFile(t, dir, "a3.txt", "gamma content for new book")
	newBook, err := s.Import(context.Background(), ImportOptions{
		Path: newSource, Metadata: mustPatch(t, patch), OnConflict: "new_book",
	})
	if err != nil {
		t.Fatalf("new_book error = %v", err)
	}
	if newBook.Status != "imported" || newBook.BookID == first.BookID {
		t.Fatalf("newBook = %#v", newBook)
	}
	list, _ := s.List(ListOptions{})
	if list.Total != 2 {
		t.Fatalf("total = %d, want 2", list.Total)
	}
	// dedupe=none 即使 sha 相同也新建
	none, err := s.Import(context.Background(), ImportOptions{Path: newSource, Metadata: mustPatch(t, patch), Dedupe: "none"})
	if err != nil || none.Status != "imported" {
		t.Fatalf("dedupe none result = (%#v, %v)", none, err)
	}
}

func TestUpdateMetadataAndDelete(t *testing.T) {
	s, root := openTestStore(t)
	dir := t.TempDir()
	txt := writeTempFile(t, dir, "Original Book.txt", "第一章 开始\n正文内容")
	res, err := s.Import(context.Background(), ImportOptions{Path: txt})
	if err != nil {
		t.Fatalf("Import error = %v", err)
	}
	id := res.BookID
	oldDir := filepath.Join(root, "books", "unknown", "Original Book (1)")
	if _, err := os.Stat(oldDir); err != nil {
		t.Fatalf("old dir missing: %v", err)
	}

	upd, err := s.UpdateMetadata(context.Background(), UpdateOptions{
		BookID: id,
		Patch: mustPatch(t, `{
			"title":"New Title","authors":["Author A"],"tags":["科幻","SciFi"],
			"series":{"name":"基地","index":2},"publisher":"出版社","pubdate":"2024-01-02",
			"language":"zh-CN","isbn":"978-0-306-40615-7","rating":4,
			"identifiers":{"google":"g1"},"comments":"一段简介"
		}`),
	})
	if err != nil {
		t.Fatalf("UpdateMetadata error = %v", err)
	}
	if !upd.Reshelved {
		t.Fatalf("expected reshelved=true")
	}
	book := upd.Book
	if book.Path != "Author A/new title (1)" || book.Title != "New Title" || book.TitleSort != "new title" {
		t.Fatalf("updated book = %#v", book)
	}
	if book.AuthorSort != "Author A" || len(book.Tags) != 2 || book.Series == nil || book.Series.Index != 2 {
		t.Fatalf("updated metadata = %#v", book)
	}
	if book.Pubdate != "2024-01-02T00:00:00Z" || book.Language != "zh" || book.ISBN != "9780306406157" || book.Rating != 4 {
		t.Fatalf("updated fields = %#v", book)
	}
	if book.Identifiers["google"] != "g1" || book.Identifiers["isbn"] != "9780306406157" {
		t.Fatalf("identifiers = %#v", book.Identifiers)
	}
	if len(book.FormatFiles) != 1 || book.FormatFiles[0].Name != "new title.txt" {
		t.Fatalf("format files = %#v", book.FormatFiles)
	}
	if _, err := os.Stat(oldDir); !os.IsNotExist(err) {
		t.Fatalf("old dir should be removed")
	}
	newDir := filepath.Join(root, "books", "Author A", "new title (1)")
	if _, err := os.Stat(filepath.Join(newDir, "new title.txt")); err != nil {
		t.Fatalf("renamed file missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(newDir, "metadata.opf")); err != nil {
		t.Fatalf("metadata.opf missing: %v", err)
	}
	changedSet := map[string]bool{}
	for _, f := range upd.ChangedFields {
		changedSet[f] = true
	}
	for _, want := range []string{"title", "title_sort", "authors", "author_sort", "tags", "series", "isbn", "rating", "identifiers"} {
		if !changedSet[want] {
			t.Fatalf("changed_fields missing %q: %#v", want, upd.ChangedFields)
		}
	}

	// reshelve=false 时目录与文件名保持稳定
	upd2, err := s.UpdateMetadata(context.Background(), UpdateOptions{
		BookID:   id,
		Reshelve: boolPtr(false),
		Patch:    mustPatch(t, `{"title":"Another Title"}`),
	})
	if err != nil {
		t.Fatalf("UpdateMetadata reshelve=false error = %v", err)
	}
	if upd2.Reshelved || upd2.Book.Path != "Author A/new title (1)" || upd2.Book.Title != "Another Title" {
		t.Fatalf("upd2 = %#v", upd2)
	}
	if upd2.Book.FormatFiles[0].Name != "new title.txt" {
		t.Fatalf("format name should stay stable: %#v", upd2.Book.FormatFiles)
	}

	// 非法输入
	for _, raw := range []string{
		`{"isbn":"123"}`,
		`{"custom":{"#x":"y"}}`,
		`{"unknown":"x"}`,
		`{"rating":6}`,
		`{"pubdate":"not-a-date"}`,
	} {
		_, uerr := s.UpdateMetadata(context.Background(), UpdateOptions{BookID: id, Patch: mustPatch(t, raw)})
		if uerr == nil || apperr.From(uerr).Code != "E_INVALID_INPUT" {
			t.Fatalf("patch %s error = %v, want E_INVALID_INPUT", raw, uerr)
		}
	}

	// OPF 已更新
	opfBytes, err := os.ReadFile(filepath.Join(newDir, "metadata.opf"))
	if err != nil {
		t.Fatalf("read opf: %v", err)
	}
	if !strings.Contains(string(opfBytes), "Another Title") {
		t.Fatalf("OPF not updated: %s", string(opfBytes))
	}

	// 删除
	del, warnings, err := s.Delete(id, true)
	if err != nil {
		t.Fatalf("Delete error = %v", err)
	}
	if !del.Deleted || len(warnings) != 0 {
		t.Fatalf("delete = %#v warnings=%#v", del, warnings)
	}
	if _, err := s.GetBook(id); apperr.From(err).Code != "E_NOT_FOUND" {
		t.Fatalf("get after delete = %v", err)
	}
	if _, err := os.Stat(newDir); !os.IsNotExist(err) {
		t.Fatalf("book dir should be deleted")
	}
	var ftsRows int
	_ = s.fts.QueryRow("SELECT COUNT(*) FROM books_text WHERE book = ?", id).Scan(&ftsRows)
	if ftsRows != 0 {
		t.Fatalf("fts rows after delete = %d", ftsRows)
	}
	if _, _, err := s.Delete(id, true); apperr.From(err).Code != "E_NOT_FOUND" {
		t.Fatalf("delete missing = %v", err)
	}
}

func makeCoverPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: 90, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png encode: %v", err)
	}
	return buf.Bytes()
}

func buildStoreEPUB(t *testing.T, title, author string, cover, pic []byte) []byte {
	t.Helper()
	container := `<?xml version="1.0"?><container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`
	opf := `<?xml version="1.0" encoding="UTF-8"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="uid">
  <metadata xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:opf="http://www.idpf.org/2007/opf">
    <dc:title>` + title + `</dc:title>
    <dc:creator opf:file-as="Author, A">` + author + `</dc:creator>
    <dc:language>zh</dc:language>
    <dc:identifier id="uid" opf:scheme="uuid">urn:uuid:11111111-2222-3333-4444-555555555555</dc:identifier>
    <dc:subject>测试</dc:subject>
    <meta name="calibre:series" content="系列"/>
    <meta name="calibre:series_index" content="2"/>
    <meta name="cover" content="cover-img"/>
  </metadata>
  <manifest>
    <item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>
    <item id="ch1" href="text/ch1.xhtml" media-type="application/xhtml+xml"/>
    <item id="pic" href="images/pic.png" media-type="image/png"/>
    <item id="cover-img" href="images/cover.png" media-type="image/png"/>
  </manifest>
  <spine><itemref idref="ch1"/></spine>
</package>`
	nav := `<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops"><body><nav epub:type="toc"><ol><li><a href="text/ch1.xhtml">第一章 封面图</a></li></ol></nav></body></html>`
	ch := `<html xmlns="http://www.w3.org/1999/xhtml"><body><h1>第一章 封面图</h1><p>你好，EPUB。</p><img src="../images/pic.png"/></body></html>`
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	write := func(name string, data []byte) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create: %v", err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatalf("zip write: %v", err)
		}
	}
	write("mimetype", []byte("application/epub+zip"))
	write("META-INF/container.xml", []byte(container))
	write("OEBPS/content.opf", []byte(opf))
	write("OEBPS/nav.xhtml", []byte(nav))
	write("OEBPS/text/ch1.xhtml", []byte(ch))
	write("OEBPS/images/pic.png", pic)
	write("OEBPS/images/cover.png", cover)
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func TestEPUBImportCoverReaderAndResources(t *testing.T) {
	s, root := openTestStore(t)
	dir := t.TempDir()
	cover := makeCoverPNG(t, 400, 200)
	pic := []byte{0x89, 'P', 'N', 'G', 1, 2, 3, 4}
	epubPath := filepath.Join(dir, "sample.epub")
	if err := os.WriteFile(epubPath, buildStoreEPUB(t, "EPUB Sample", "Author A", cover, pic), 0o644); err != nil {
		t.Fatalf("write epub: %v", err)
	}
	res, err := s.Import(context.Background(), ImportOptions{Path: epubPath})
	if err != nil {
		t.Fatalf("Import EPUB error = %v", err)
	}
	book := res.Book
	if book.Title != "EPUB Sample" || book.AuthorSort != "Author, A" || book.Series == nil || book.Series.Name != "系列" {
		t.Fatalf("book = %#v", book)
	}
	if !book.HasCover || book.CoverFile != "cover.png" {
		t.Fatalf("cover = %q has_cover=%v", book.CoverFile, book.HasCover)
	}
	bookDir, _ := s.bookDir(book.Path)
	if _, err := os.Stat(filepath.Join(bookDir, "cover.png")); err != nil {
		t.Fatalf("cover file missing: %v", err)
	}
	thumbData, err := os.ReadFile(filepath.Join(bookDir, "thumb.jpg"))
	if err != nil {
		t.Fatalf("thumb missing: %v", err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(thumbData))
	if err != nil || cfg.Width != 320 || cfg.Height != 160 {
		t.Fatalf("thumb config = %#v err=%v", cfg, err)
	}

	manifest, err := s.Manifest(context.Background(), book.ID, "EPUB")
	if err != nil {
		t.Fatalf("Manifest error = %v", err)
	}
	if len(manifest.Chapters) != 1 || manifest.Chapters[0].ID != "ch1" || manifest.Chapters[0].CFIBase != "epubcfi(/6/4[ch1]!/4)" {
		t.Fatalf("manifest chapters = %#v", manifest.Chapters)
	}
	doc, err := s.Chapter(context.Background(), book.ID, "EPUB", "ch1")
	if err != nil {
		t.Fatalf("Chapter error = %v", err)
	}
	wantSrc := "/api/library/books/1/resources/images/pic.png?format=EPUB"
	if !strings.Contains(doc.Content, wantSrc) {
		t.Fatalf("chapter content resource not rewritten: %q", doc.Content)
	}
	if !strings.Contains(doc.Text, "你好，EPUB。") {
		t.Fatalf("chapter text = %q", doc.Text)
	}

	extracted, err := s.ExtractResource(context.Background(), ExtractResourceOptions{
		BookID: book.ID, Format: "EPUB", Href: "images/pic.png",
	})
	if err != nil {
		t.Fatalf("ExtractResource base64 error = %v", err)
	}
	data, derr := base64.StdEncoding.DecodeString(extracted.ContentBase64)
	if derr != nil || !bytes.Equal(data, pic) || extracted.MediaType != "image/png" || extracted.Size != len(pic) {
		t.Fatalf("extracted = %#v data=%x", extracted, data)
	}
	outPath := filepath.Join(t.TempDir(), "pic.bin")
	extractedFile, err := s.ExtractResource(context.Background(), ExtractResourceOptions{
		BookID: book.ID, Format: "EPUB", Href: "images/pic.png", Mode: "file", OutputPath: outPath,
	})
	if err != nil {
		t.Fatalf("ExtractResource file error = %v", err)
	}
	written, _ := os.ReadFile(outPath)
	if !bytes.Equal(written, pic) || extractedFile.OutputPath != outPath {
		t.Fatalf("file extraction = %#v data=%x", extractedFile, written)
	}
	if _, err := s.ExtractResource(context.Background(), ExtractResourceOptions{
		BookID: book.ID, Href: "../content.opf",
	}); apperr.From(err).Code != "E_NOT_FOUND" {
		t.Fatalf("traversal should be E_NOT_FOUND, got %v", err)
	}
	if _, err := s.ExtractResource(context.Background(), ExtractResourceOptions{
		BookID: book.ID, Href: "images/pic.png", Mode: "file",
	}); apperr.From(err).Code != "E_INVALID_INPUT" {
		t.Fatalf("missing output_path should be E_INVALID_INPUT, got %v", err)
	}

	verify, err := s.Verify(VerifyOptions{CheckHashes: true, CheckFTS: true})
	if err != nil {
		t.Fatalf("Verify error = %v", err)
	}
	if !verify.OK || len(verify.Issues) != 0 || verify.CheckedBooks != 1 || verify.CheckedFormats != 1 {
		t.Fatalf("verify = %#v", verify)
	}
	_ = root
}

func TestVerifyDetectsIssuesAndReindex(t *testing.T) {
	s, root := openTestStore(t)
	dir := t.TempDir()
	txt := writeTempFile(t, dir, "Check.txt", "第一章 正文\n内容内容内容")
	res, err := s.Import(context.Background(), ImportOptions{Path: txt})
	if err != nil {
		t.Fatalf("Import error = %v", err)
	}
	bookDir := filepath.Join(root, "books", res.Book.Path)
	formatPath := filepath.Join(bookDir, res.Book.FormatFiles[0].Name)
	if err := os.WriteFile(formatPath, []byte("tampered content"), 0o644); err != nil {
		t.Fatalf("tamper: %v", err)
	}
	// 孤儿文件
	stray := filepath.Join(root, "books", "stray.txt")
	if err := os.WriteFile(stray, []byte("x"), 0o644); err != nil {
		t.Fatalf("write stray: %v", err)
	}
	verify, err := s.Verify(VerifyOptions{CheckHashes: true, CheckFTS: true})
	if err != nil {
		t.Fatalf("Verify error = %v", err)
	}
	if verify.OK {
		t.Fatalf("verify should report errors: %#v", verify)
	}
	codes := map[string]int{}
	for _, issue := range verify.Issues {
		codes[issue.Code]++
	}
	if codes["HASH_MISMATCH"] == 0 || codes["SIZE_MISMATCH"] == 0 || codes["ORPHAN_FILE"] == 0 {
		t.Fatalf("expected HASH_MISMATCH/SIZE_MISMATCH/ORPHAN_FILE, got %#v", verify.Issues)
	}

	// 缺文件时 reindex 记录失败且命令不失败
	if err := os.Remove(formatPath); err != nil {
		t.Fatalf("remove format: %v", err)
	}
	reindex, err := s.ReindexFTS(context.Background(), ReindexOptions{BookIDs: []int64{res.BookID}, Force: true})
	if err != nil {
		t.Fatalf("ReindexFTS error = %v", err)
	}
	if len(reindex.Failed) != 1 || reindex.Failed[0].Code == "" {
		t.Fatalf("reindex = %#v", reindex)
	}
	var errMsg string
	if err := s.fts.QueryRow("SELECT err_msg FROM books_text WHERE book = ?", res.BookID).Scan(&errMsg); err != nil || errMsg == "" {
		t.Fatalf("fts err_msg = %q err=%v", errMsg, err)
	}
}

func TestRebuildFromOPF(t *testing.T) {
	s, root := openTestStore(t)
	dir := t.TempDir()
	txt := writeTempFile(t, dir, "Rebuild Me.txt", "第一章 重建\n这里是正文。")
	txtRes, err := s.Import(context.Background(), ImportOptions{
		Path: txt, Metadata: mustPatch(t, `{"title":"Rebuild Me","authors":["Author B"],"tags":["tag1"],"series":{"name":"S","index":1.5},"isbn":"978-0-306-40615-7"}`),
	})
	if err != nil {
		t.Fatalf("import txt: %v", err)
	}
	cover := makeCoverPNG(t, 300, 150)
	pic := []byte{1, 2, 3, 4}
	epubPath := filepath.Join(dir, "epub.epub")
	if err := os.WriteFile(epubPath, buildStoreEPUB(t, "EPUB Rebuild", "Author A", cover, pic), 0o644); err != nil {
		t.Fatalf("write epub: %v", err)
	}
	epubRes, err := s.Import(context.Background(), ImportOptions{Path: epubPath})
	if err != nil {
		t.Fatalf("import epub: %v", err)
	}
	stray := filepath.Join(root, "books", "stray.bin")
	if err := os.WriteFile(stray, []byte("orphan"), 0o644); err != nil {
		t.Fatalf("write stray: %v", err)
	}

	reb, err := s.Rebuild(context.Background(), RebuildOptions{FromOPF: true})
	if err != nil {
		t.Fatalf("Rebuild error = %v", err)
	}
	if reb.BooksFound != 2 || reb.BooksRestored != 2 || reb.FormatsIndexed != 2 {
		t.Fatalf("rebuild result = %#v", reb)
	}
	if len(reb.Untracked) != 1 || reb.Untracked[0] != "stray.bin" {
		t.Fatalf("untracked = %#v", reb.Untracked)
	}
	gotTxt, err := s.GetBook(txtRes.BookID)
	if err != nil {
		t.Fatalf("get rebuilt txt: %v", err)
	}
	if gotTxt.Title != "Rebuild Me" || gotTxt.AuthorSort != "Author B" || len(gotTxt.Tags) != 1 || gotTxt.Series == nil || gotTxt.Series.Index != 1.5 || gotTxt.ISBN != "9780306406157" {
		t.Fatalf("rebuilt txt = %#v", gotTxt)
	}
	gotEpub, err := s.GetBook(epubRes.BookID)
	if err != nil {
		t.Fatalf("get rebuilt epub: %v", err)
	}
	if gotEpub.Title != "EPUB Rebuild" || gotEpub.AuthorSort != "Author, A" || !gotEpub.HasCover || gotEpub.CoverFile != "cover.png" {
		t.Fatalf("rebuilt epub = %#v", gotEpub)
	}
	list, err := s.List(ListOptions{})
	if err != nil || list.Total != 2 {
		t.Fatalf("list after rebuild = (%#v, %v)", list, err)
	}
	var textRows int
	if err := s.fts.QueryRow("SELECT COUNT(*) FROM books_text").Scan(&textRows); err != nil || textRows != 2 {
		t.Fatalf("books_text rows = %d err=%v", textRows, err)
	}
	// 重建后仍可读取章节
	doc, err := s.Chapter(context.Background(), txtRes.BookID, "", "c0")
	if err != nil || !strings.Contains(doc.Content, "这里是正文") {
		t.Fatalf("chapter after rebuild = (%#v, %v)", doc, err)
	}
}

func TestOPFRoundTrip(t *testing.T) {
	detail := stubDetailForOPF()
	raw := RenderOPF(detail)
	parsed, err := ParseOPF(raw)
	if err != nil {
		t.Fatalf("ParseOPF error = %v\n%s", err, string(raw))
	}
	if parsed.Metadata.Title != detail.Title || len(parsed.Metadata.Authors) != 1 || parsed.Metadata.Authors[0].Name != "Author A" {
		t.Fatalf("parsed metadata = %#v", parsed.Metadata)
	}
	if parsed.Metadata.ISBN != "9780306406157" || parsed.Metadata.Identifiers["google"] != "g1" {
		t.Fatalf("parsed identifiers = %#v isbn=%q", parsed.Metadata.Identifiers, parsed.Metadata.ISBN)
	}
	if parsed.UUID != detail.UUID || parsed.CoverFile != "cover.jpg" {
		t.Fatalf("parsed uuid/cover = (%q,%q)", parsed.UUID, parsed.CoverFile)
	}
	if parsed.Metadata.Series == nil || parsed.Metadata.Series.Name != "基地" || parsed.Metadata.Series.Index != 2 {
		t.Fatalf("parsed series = %#v", parsed.Metadata.Series)
	}
	if parsed.AuthorSort != detail.AuthorSort {
		t.Fatalf("parsed author_sort = %q", parsed.AuthorSort)
	}
}

func stubDetailForOPF() model.BookDetail {
	return model.BookDetail{
		BookSummary: model.BookSummary{
			ID: 7, Title: "测试 & <书名>", TitleSort: "测试 & <书名>", Authors: []string{"Author A"},
			AuthorSort: "Author A", Tags: []string{"科幻", "小说"}, Series: &model.Series{Name: "基地", Index: 2},
			Publisher: "出版社", Pubdate: "2024-01-02T00:00:00Z", Language: "zh", ISBN: "9780306406157",
			Rating: 4, Formats: []string{"EPUB"}, Path: "Author A/测试 & <书名> (7)",
			Timestamp: "2026-12-29T00:00:00Z", LastModified: "2026-12-29T00:00:00Z",
			UUID: "22222222-3333-4444-5555-666666666666",
		},
		Identifiers: map[string]string{"isbn": "9780306406157", "google": "g1"},
		Comments:    "简介 <b>x</b>",
		FormatFiles: []model.FormatFile{{Format: "EPUB", Name: "书.epub", Size: 10, SHA256: "abc", AddedAt: "2026-12-29T00:00:00Z"}},
		CoverFile:   "cover.jpg",
	}
}
