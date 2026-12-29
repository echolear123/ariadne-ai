package codec

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
)

var tinyPNG = mustDecodeBase64("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=")

func mustDecodeBase64(s string) []byte {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

type zipEntry struct {
	name string
	data []byte
}

func buildZipBytes(t *testing.T, entries []zipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		w, err := zw.Create(e.name)
		if err != nil {
			t.Fatalf("zip create %s: %v", e.name, err)
		}
		if _, err := w.Write(e.data); err != nil {
			t.Fatalf("zip write %s: %v", e.name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func buildEPUBFixture(t *testing.T, withNav bool) []byte {
	t.Helper()
	container := `<?xml version="1.0" encoding="UTF-8"?>
<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
  <rootfiles>
    <rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/>
  </rootfiles>
</container>`

	manifest := `    <item id="ch1" href="text/ch1.xhtml" media-type="application/xhtml+xml"/>
    <item id="ch2" href="text/ch2.xhtml" media-type="application/xhtml+xml"/>
    <item id="pic" href="images/pic.png" media-type="image/png"/>
    <item id="cover-img" href="images/cover.png" media-type="image/png"/>`
	spine := `    <itemref idref="ch1"/>
    <itemref idref="ch2"/>`
	if withNav {
		manifest += "\n    <item id=\"nav\" href=\"nav.xhtml\" media-type=\"application/xhtml+xml\" properties=\"nav\"/>"
	} else {
		manifest += "\n    <item id=\"ncx\" href=\"toc.ncx\" media-type=\"application/x-dtbncx+xml\"/>"
		spine = strings.Replace(spine, "<spine>", `<spine toc="ncx">`, 1)
	}
	opf := `<?xml version="1.0" encoding="UTF-8"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="book-id">
  <metadata xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:opf="http://www.idpf.org/2007/opf">
    <dc:title>测试之书</dc:title>
    <dc:creator id="creator1" opf:file-as="Author, A">Author A</dc:creator>
    <dc:language>zh-CN</dc:language>
    <dc:publisher>示例出版社</dc:publisher>
    <dc:date>2024-01-02</dc:date>
    <dc:identifier id="book-id" opf:scheme="uuid">urn:uuid:12345678-1234-1234-1234-123456789abc</dc:identifier>
    <dc:identifier opf:scheme="ISBN">978-0-306-40615-7</dc:identifier>
    <dc:subject>科幻</dc:subject>
    <dc:subject>小说</dc:subject>
    <dc:description>&lt;p&gt;一段&lt;b&gt;简介&lt;/b&gt;&lt;/p&gt;</dc:description>
    <meta name="calibre:series" content="基地"/>
    <meta name="calibre:series_index" content="2"/>
    <meta name="cover" content="cover-img"/>
    <meta name="rating" content="8"/>
  </metadata>
  <manifest>
` + manifest + `
  </manifest>
  <spine>
` + spine + `
  </spine>
  <guide>
    <reference type="cover" title="Cover" href="text/ch1.xhtml"/>
  </guide>
</package>`

	entries := []zipEntry{
		{name: "mimetype", data: []byte("application/epub+zip")},
		{name: "META-INF/container.xml", data: []byte(container)},
		{name: "OEBPS/content.opf", data: []byte(opf)},
		{name: "OEBPS/text/ch1.xhtml", data: []byte(`<?xml version="1.0" encoding="UTF-8"?>
<html xmlns="http://www.w3.org/1999/xhtml"><head><title>一</title><style>.x{}</style></head>
<body><h1>第一章 开始</h1><p>你好，<b>世界</b>。</p><img src="../images/pic.png" alt="p"/><script>alert(1)</script><p onclick="x()">安全段落</p></body></html>`)},
		{name: "OEBPS/text/ch2.xhtml", data: []byte(`<html xmlns="http://www.w3.org/1999/xhtml"><body><h1>第二章 继续</h1><p>第二页正文。</p></body></html>`)},
		{name: "OEBPS/images/pic.png", data: tinyPNG},
		{name: "OEBPS/images/cover.png", data: tinyPNG},
	}
	if withNav {
		entries = append(entries, zipEntry{name: "OEBPS/nav.xhtml", data: []byte(`<?xml version="1.0" encoding="UTF-8"?>
<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops">
<body><nav epub:type="landmarks"><ol><li><a href="text/ch1.xhtml">地标</a></li></ol></nav>
<nav epub:type="toc"><ol>
  <li><a href="text/ch1.xhtml">第一章 开始</a></li>
  <li><a href="text/ch2.xhtml#top">第二章 继续</a>
    <ol><li><a href="text/ch2.xhtml#sub">第二节</a></li></ol>
  </li>
</ol></nav></body></html>`)})
	} else {
		entries = append(entries, zipEntry{name: "OEBPS/toc.ncx", data: []byte(`<?xml version="1.0" encoding="UTF-8"?>
<ncx xmlns="http://www.daisy.org/z3986/2005/ncx/" version="2005-1">
  <navMap>
    <navPoint id="np1"><navLabel><text>第一章 NCX</text></navLabel><content src="text/ch1.xhtml"/>
      <navPoint id="np1-1"><navLabel><text>第一节</text></navLabel><content src="text/ch1.xhtml#s1"/></navPoint>
    </navPoint>
    <navPoint id="np2"><navLabel><text>第二章 NCX</text></navLabel><content src="text/ch2.xhtml"/></navPoint>
  </navMap>
</ncx>`)})
	}
	return buildZipBytes(t, entries)
}

func buildEncryptedEPUB(t *testing.T) []byte {
	t.Helper()
	entries := []zipEntry{
		{name: "META-INF/container.xml", data: []byte(`<container><rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`)},
		{name: "META-INF/encryption.xml", data: []byte(`<encryption xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><EncryptedData><CipherData/><EncryptionMethod Algorithm="http://www.w3.org/2001/04/xmlenc#aes128-cbc"/><EncryptedLocation>OEBPS/text/ch1.xhtml</EncryptedLocation></EncryptedData></encryption>`)},
		{name: "OEBPS/content.opf", data: []byte(`<package version="2.0"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>Encrypted</dc:title></metadata><manifest/><spine/></package>`)},
	}
	return buildZipBytes(t, entries)
}

func escapePDFLiteral(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `(`, `\(`)
	s = strings.ReplaceAll(s, `)`, `\)`)
	return s
}

// buildTestPDF 生成包含 ASCII 文本页的合法最小 PDF。
func buildTestPDF(t *testing.T, pages []string, info map[string]string) []byte {
	t.Helper()
	pageCount := len(pages)
	if pageCount == 0 {
		t.Fatal("need at least one page")
	}
	// object 1 catalog, 2 pages, 3 font, then pairs of page/content
	kids := make([]string, 0, pageCount)
	for i := 0; i < pageCount; i++ {
		kids = append(kids, fmt.Sprintf("%d 0 R", 4+2*i))
	}
	objects := []string{
		`<< /Type /Catalog /Pages 2 0 R >>`,
		fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), pageCount),
		`<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>`,
	}
	for i, text := range pages {
		pageObjID := 4 + 2*i
		contentID := 5 + 2*i
		objects = append(objects,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 3 0 R >> >> /Contents %d 0 R >>", contentID),
			fmt.Sprintf("<< /Length %d >>\nstream\nBT /F1 24 Tf 72 720 Td (%s) Tj ET\nendstream", len(fmt.Sprintf("BT /F1 24 Tf 72 720 Td (%s) Tj ET\n", escapePDFLiteral(text))), escapePDFLiteral(text)),
		)
		_ = pageObjID
	}
	infoID := 0
	if len(info) > 0 {
		parts := make([]string, 0, len(info))
		for _, k := range []string{"Title", "Author"} {
			if v := info[k]; v != "" {
				parts = append(parts, fmt.Sprintf("/%s (%s)", k, escapePDFLiteral(v)))
			}
		}
		if len(parts) > 0 {
			objects = append(objects, "<< "+strings.Join(parts, " ")+" >>")
			infoID = len(objects)
		}
	}

	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objects)+1)
	for i, body := range objects {
		offsets[i+1] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n", len(objects)+1)
	buf.WriteString("0000000000 65535 f \n")
	for i := 1; i <= len(objects); i++ {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offsets[i])
	}
	trailer := fmt.Sprintf("<< /Size %d /Root 1 0 R", len(objects)+1)
	if infoID > 0 {
		trailer += fmt.Sprintf(" /Info %d 0 R", infoID)
	}
	trailer += " >>"
	fmt.Fprintf(&buf, "trailer\n%s\nstartxref\n%d\n%%%%EOF\n", trailer, xref)
	return buf.Bytes()
}

// buildCJKPDF 生成使用 Type0 + Identity-H + ToUnicode CMap 的中文 PDF。
func buildCJKPDF(t *testing.T) []byte {
	t.Helper()
	content := "BT /F1 24 Tf 72 720 Td <00010002> Tj ET\n"
	cmap := `/CIDInit /ProcSet findresource begin
12 dict begin
begincmap
/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def
/CMapName /Adobe-Identity-UCS def
/CMapType 2 def
1 begincodespacerange
<0000> <FFFF>
endcodespacerange
2 beginbfchar
<0001> <4F60>
<0002> <597D>
endbfchar
endcmap
CMapName currentdict /CMap defineresource pop
end
end
`
	objects := []string{
		`<< /Type /Catalog /Pages 2 0 R >>`,
		`<< /Type /Pages /Kids [7 0 R] /Count 1 >>`,
		`<< /Type /Font /Subtype /Type0 /BaseFont /SimSun /Encoding /Identity-H /DescendantFonts [4 0 R] /ToUnicode 5 0 R >>`,
		`<< /Type /Font /Subtype /CIDFontType2 /BaseFont /SimSun /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /FontDescriptor 6 0 R >>`,
		fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(cmap), cmap),
		`<< /Type /FontDescriptor /FontName /SimSun /Flags 4 /FontBBox [0 0 1000 1000] /ItalicAngle 0 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 >>`,
		`<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 3 0 R >> >> /Contents 8 0 R >>`,
		fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(content), content),
	}
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objects)+1)
	for i, body := range objects {
		offsets[i+1] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n", len(objects)+1)
	buf.WriteString("0000000000 65535 f \n")
	for i := 1; i <= len(objects); i++ {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offsets[i])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return buf.Bytes()
}
