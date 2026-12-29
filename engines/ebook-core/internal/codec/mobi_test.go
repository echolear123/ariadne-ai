package codec

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/plugin"
)

func TestPalmDOCDecompress(t *testing.T) {
	cases := []struct {
		name    string
		in      []byte
		want    string
		wantErr bool
	}{
		{name: "literals", in: []byte("abc\n"), want: "abc\n"},
		{name: "zero literal", in: []byte{0x00}, want: "\x00"},
		{name: "space encoding", in: []byte{0xE1}, want: " a"},
		{name: "literal run", in: []byte{0x03, 0x01, 0x02, 0x03}, want: "\x01\x02\x03"},
		{name: "backreference", in: []byte{'A', 'B', 'C', 0x80, 0x18}, want: "ABCABC"},
		{name: "overlap backreference", in: []byte{'A', 0x80, 0x0F}, want: "AAAAAAAAAAA"},
		{name: "truncated literal run", in: []byte{0x05, 'a'}, wantErr: true},
		{name: "truncated backref", in: []byte{'A', 0x80}, wantErr: true},
		{name: "invalid distance", in: []byte{'A', 0x80, 0x10}, wantErr: true},
		{name: "zero distance", in: []byte{'A', 0x80, 0x00}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := decompressPalmDOC(tc.in, 1024)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %q", string(got))
				}
				return
			}
			if err != nil {
				t.Fatalf("decompress error = %v", err)
			}
			if string(got) != tc.want {
				t.Fatalf("got %q, want %q", string(got), tc.want)
			}
		})
	}
	// 输出上限
	if _, err := decompressPalmDOC([]byte("abcdefgh"), 4); err == nil {
		t.Fatalf("expected output limit error")
	}
}

func TestTrailingEntriesSize(t *testing.T) {
	// extraFlags=0 => 0
	if n := trailingEntriesSize([]byte("abc"), 0); n != 0 {
		t.Fatalf("trailing = %d", n)
	}
	// 最后字节最高位为 1 的一条 entry（flags>>1 最低位 = 1）
	// 构造 1 个 trailing entry：长度编码放在末尾，最高位 1 => 长度 2
	data := []byte("hello\x82")
	if n := trailingEntriesSize(data, 0x02); n != 2 {
		t.Fatalf("trailing single = %d, want 2", n)
	}
	// 损坏/越界数据不应 panic 或返回负数
	if n := trailingEntriesSize([]byte{0x00}, 0x02); n < 0 || n > 1 {
		t.Fatalf("corrupt trailing = %d", n)
	}
}

func buildHuffTable(t *testing.T) []byte {
	t.Helper()
	h := make([]byte, 16+1024+256)
	copy(h[:8], []byte("HUFF\x00\x00\x00\x18"))
	binary.BigEndian.PutUint32(h[8:12], 16)
	binary.BigEndian.PutUint32(h[12:16], 16+1024)
	for i := 0; i < 256; i++ {
		m := uint32(0)
		if i >= 128 {
			m = 2
		}
		v := (m << 8) | 0x80 | 1
		binary.BigEndian.PutUint32(h[16+i*4:16+i*4+4], v)
	}
	return h
}

func buildCDICTable(t *testing.T) []byte {
	t.Helper()
	cdic := make([]byte, 16)
	copy(cdic[:8], []byte("CDIC\x00\x00\x00\x10"))
	binary.BigEndian.PutUint32(cdic[8:12], 2)
	binary.BigEndian.PutUint32(cdic[12:16], 1)
	var offs [4]byte
	binary.BigEndian.PutUint16(offs[0:2], 4)
	binary.BigEndian.PutUint16(offs[2:4], 7)
	cdic = append(cdic, offs[:]...)
	cdic = append(cdic, 0x80, 0x01, 'A')
	cdic = append(cdic, 0x80, 0x01, 'B')
	return cdic
}

func TestHuffCDICDecoder(t *testing.T) {
	huff := buildHuffTable(t)
	cdic := buildCDICTable(t)
	d, err := loadHuffRecord(huff)
	if err != nil {
		t.Fatalf("loadHuffRecord error = %v", err)
	}
	if err := d.loadCDICRecord(cdic); err != nil {
		t.Fatalf("loadCDICRecord error = %v", err)
	}
	if len(d.dictionary) != 2 {
		t.Fatalf("dictionary size = %d", len(d.dictionary))
	}
	out, err := d.unpack([]byte{0x40}, 1024)
	if err != nil {
		t.Fatalf("unpack error = %v", err)
	}
	_ = out
	// 0x40 = 0 1 000000：0 -> A, 1 -> B, 其余 6 个 0 -> A
	if string(out) != "ABAAAAAA" {
		t.Fatalf("unpack = %q, want ABAAAAAA", string(out))
	}
	if _, err := d.unpack([]byte{0x40}, 2); err == nil {
		t.Fatalf("expected output limit error")
	}

	// 损坏表不得 panic
	bad := append([]byte(nil), huff...)
	binary.BigEndian.PutUint32(bad[16:20], 0) // codelen = 0
	if _, err := loadHuffRecord(bad); err == nil {
		t.Fatalf("invalid HUFF should fail")
	}
	badCDIC := append([]byte(nil), cdic...)
	binary.BigEndian.PutUint16(badCDIC[16:18], 60000)
	d2, err := loadHuffRecord(huff)
	if err != nil {
		t.Fatal(err)
	}
	if err := d2.loadCDICRecord(badCDIC); err == nil {
		t.Fatalf("out-of-range CDIC should fail")
	}
}

type exthFixtureEntry struct {
	typ  uint32
	data []byte
}

func u32Bytes(v uint32) []byte {
	b := make([]byte, 4)
	binary.BigEndian.PutUint32(b, v)
	return b
}

func buildEXTHFixture(entries []exthFixtureEntry) []byte {
	if len(entries) == 0 {
		return nil
	}
	body := make([]byte, 0)
	for _, e := range entries {
		var hdr [8]byte
		binary.BigEndian.PutUint32(hdr[0:4], e.typ)
		binary.BigEndian.PutUint32(hdr[4:8], uint32(8+len(e.data)))
		body = append(body, hdr[:]...)
		body = append(body, e.data...)
	}
	out := make([]byte, 12)
	copy(out[:4], "EXTH")
	binary.BigEndian.PutUint32(out[4:8], uint32(12+len(body)))
	binary.BigEndian.PutUint32(out[8:12], uint32(len(entries)))
	out = append(out, body...)
	return out
}

type mobiHeaderFixture struct {
	compression uint16
	encryption  uint16
	fileVersion uint32
	codepage    uint32
	locale      uint32
	textLength  uint32
	textRecords uint16
	firstImage  uint32
	huffOffset  uint32
	huffCount   uint32
	extraFlags  uint16
	fullName    string
	exth        []exthFixtureEntry
}

const testMobiHeaderLen = 232

func buildMOBIRecord0(t *testing.T, o mobiHeaderFixture) []byte {
	t.Helper()
	if o.codepage == 0 {
		o.codepage = 65001
	}
	if o.fileVersion == 0 {
		o.fileVersion = 6
	}
	if o.locale == 0 {
		o.locale = 9
	}
	raw := make([]byte, 16+testMobiHeaderLen)
	binary.BigEndian.PutUint16(raw[0:2], o.compression)
	binary.BigEndian.PutUint32(raw[4:8], o.textLength)
	binary.BigEndian.PutUint16(raw[8:10], o.textRecords)
	binary.BigEndian.PutUint16(raw[10:12], 4096)
	binary.BigEndian.PutUint16(raw[12:14], o.encryption)
	copy(raw[16:20], "MOBI")
	binary.BigEndian.PutUint32(raw[20:24], testMobiHeaderLen)
	binary.BigEndian.PutUint32(raw[24:28], 2)
	binary.BigEndian.PutUint32(raw[28:32], o.codepage)
	binary.BigEndian.PutUint32(raw[32:36], 1)
	binary.BigEndian.PutUint32(raw[36:40], o.fileVersion)
	binary.BigEndian.PutUint32(raw[0x5C:0x60], o.locale)
	binary.BigEndian.PutUint32(raw[0x6C:0x70], o.firstImage)
	binary.BigEndian.PutUint32(raw[0x70:0x74], o.huffOffset)
	binary.BigEndian.PutUint32(raw[0x74:0x78], o.huffCount)
	binary.BigEndian.PutUint16(raw[0xF2:0xF4], o.extraFlags)
	if exth := buildEXTHFixture(o.exth); len(exth) > 0 {
		binary.BigEndian.PutUint32(raw[0x80:0x84], 0x40)
		raw = append(raw, exth...)
	}
	if o.fullName != "" {
		off := len(raw)
		raw = append(raw, []byte(o.fullName)...)
		binary.BigEndian.PutUint32(raw[0x54:0x58], uint32(off))
		binary.BigEndian.PutUint32(raw[0x58:0x5C], uint32(len([]byte(o.fullName))))
	}
	return raw
}

func encodePalmDOCLiteral(data []byte) []byte {
	out := make([]byte, 0, len(data))
	for i := 0; i < len(data); {
		b := data[i]
		unsafe := b == 0 || (b > 0 && b < 9) || b >= 0x80
		if unsafe {
			n := 0
			for i+n < len(data) && n < 8 {
				c := data[i+n]
				if !(c == 0 || (c > 0 && c < 9) || c >= 0x80) {
					break
				}
				n++
			}
			out = append(out, byte(n))
			out = append(out, data[i:i+n]...)
			i += n
			continue
		}
		out = append(out, b)
		i++
	}
	return out
}

func buildTextRecords(text string, compression uint16) [][]byte {
	raw := []byte(text)
	const chunkSize = 4096
	records := make([][]byte, 0)
	for start := 0; start < len(raw); start += chunkSize {
		end := start + chunkSize
		if end > len(raw) {
			end = len(raw)
		}
		chunk := raw[start:end]
		if compression == 2 {
			chunk = encodePalmDOCLiteral(chunk)
		}
		records = append(records, chunk)
	}
	if len(records) == 0 {
		records = append(records, []byte{})
	}
	return records
}

func buildPalmDBBytes(name string, records [][]byte) []byte {
	header := make([]byte, 78)
	copy(header[:31], []byte(name))
	copy(header[60:68], "BOOKMOBI")
	binary.BigEndian.PutUint16(header[76:78], uint16(len(records)))
	tableLen := 78 + 8*len(records)
	offsets := make([]uint32, len(records))
	cur := tableLen
	for i, rec := range records {
		offsets[i] = uint32(cur)
		cur += len(rec)
	}
	out := make([]byte, 0, cur)
	out = append(out, header...)
	for _, off := range offsets {
		ent := make([]byte, 8)
		binary.BigEndian.PutUint32(ent[0:4], off)
		out = append(out, ent...)
	}
	for _, rec := range records {
		out = append(out, rec...)
	}
	return out
}

func baseMobiEXTH(title string) []exthFixtureEntry {
	return []exthFixtureEntry{
		{typ: 100, data: []byte("刘慈欣")},
		{typ: 101, data: []byte("示例出版社")},
		{typ: 103, data: []byte("<p>一段 MOBI 简介</p>")},
		{typ: 104, data: []byte("978-0-306-40615-7")},
		{typ: 105, data: []byte("科幻;小说")},
		{typ: 106, data: []byte("2024-01-02")},
		{typ: 113, data: []byte("B001")},
		{typ: 503, data: []byte(title)},
		{typ: 524, data: []byte("zh")},
	}
}

func buildMOBI6Fixture(t *testing.T, text string, compression uint16, encryption uint16) []byte {
	t.Helper()
	textRecords := buildTextRecords(text, compression)
	exth := baseMobiEXTH("MOBI 测试")
	exth = append(exth, exthFixtureEntry{typ: 201, data: u32Bytes(0)})
	firstImage := uint32(1 + len(textRecords))
	rec0 := buildMOBIRecord0(t, mobiHeaderFixture{
		compression: compression,
		encryption:  encryption,
		fileVersion: 6,
		textLength:  uint32(len([]byte(text))),
		textRecords: uint16(len(textRecords)),
		firstImage:  firstImage,
		fullName:    "MOBI 测试",
		exth:        exth,
	})
	records := make([][]byte, 0, 1+len(textRecords)+1)
	records = append(records, rec0)
	records = append(records, textRecords...)
	records = append(records, tinyPNG)
	return buildPalmDBBytes("mobi6-test", records)
}

func TestDecodeMOBI6(t *testing.T) {
	html := `<html><body><h1>第一章 开始</h1><p>你好，MOBI 世界。</p><img recindex="00001"><mbp:pagebreak/><h1>第二章 继续</h1><p>第二页内容。</p></body></html>`
	data := buildMOBI6Fixture(t, html, 2, 0)
	book, err := decodeMOBI(t.Context(), plugin.NewBytesSource("mobi6.mobi", data))
	if err != nil {
		t.Fatalf("decodeMOBI error = %v", err)
	}
	if book.SourceFormat != "MOBI" || book.Metadata.Title != "MOBI 测试" {
		t.Fatalf("book metadata = %#v", book.Metadata)
	}
	meta := book.Metadata
	if len(meta.Authors) != 1 || meta.Authors[0].Name != "刘慈欣" || meta.Publisher != "示例出版社" {
		t.Fatalf("meta = %#v", meta)
	}
	if meta.ISBN != "9780306406157" || meta.Language != "zh" || meta.Pubdate != "2024-01-02T00:00:00Z" {
		t.Fatalf("meta2 = %#v", meta)
	}
	if len(meta.Tags) != 2 || meta.Tags[0] != "科幻" || meta.Tags[1] != "小说" {
		t.Fatalf("tags = %#v", meta.Tags)
	}
	if meta.Comments != "一段 MOBI 简介" || meta.Identifiers["mobi-asin"] != "B001" {
		t.Fatalf("meta3 = %#v", meta)
	}
	if len(book.Chapters) != 2 || book.Chapters[0].Title != "第一章 开始" || book.Chapters[1].Title != "第二章 继续" {
		t.Fatalf("chapters = %#v", book.Chapters)
	}
	if !strings.Contains(book.Chapters[0].HTML, `src="../images/image_00001.png"`) {
		t.Fatalf("image tag not rewritten: %q", book.Chapters[0].HTML)
	}
	if !strings.Contains(book.Chapters[0].Text, "你好，MOBI 世界。") {
		t.Fatalf("chapter text = %q", book.Chapters[0].Text)
	}
	if len(book.Resources) != 1 || book.Resources[0].Href != "images/image_00001.png" || book.Resources[0].MediaType != "image/png" {
		t.Fatalf("resources = %#v", book.Resources)
	}
	if !bytes.Equal(book.CoverData, tinyPNG) || book.Cover == nil || book.Cover.Href != "images/image_00001.png" {
		t.Fatalf("cover = %#v", book.Cover)
	}
	codec, _ := plugin.LookupFormat("MOBI")
	res, err := codec.ExtractResource(t.Context(), plugin.NewBytesSource("mobi6.mobi", data), "images/image_00001.png")
	if err != nil || !bytes.Equal(res.Data, tinyPNG) || res.MediaType != "image/png" {
		t.Fatalf("extract = (%#v, %v)", res, err)
	}
	if _, err := codec.ExtractResource(t.Context(), plugin.NewBytesSource("mobi6.mobi", data), "images/missing.png"); apperr.From(err).Code != "E_NOT_FOUND" {
		t.Fatalf("missing extract error = %v", err)
	}
}

func TestDecodeMOBIUncompressedAndDRM(t *testing.T) {
	html := `<html><body><h1>无压缩</h1><p>Hello uncompressed MOBI.</p></body></html>`
	data := buildMOBI6Fixture(t, html, 1, 0)
	book, err := decodeMOBI(t.Context(), plugin.NewBytesSource("plain.mobi", data))
	if err != nil || !strings.Contains(book.Chapters[0].Text, "Hello uncompressed MOBI.") {
		t.Fatalf("uncompressed decode = (%#v, %v)", book, err)
	}
	drm := buildMOBI6Fixture(t, html, 1, 2)
	_, err = decodeMOBI(t.Context(), plugin.NewBytesSource("drm.mobi", drm))
	if err == nil || apperr.From(err).Code != "E_UNSUPPORTED_FORMAT" {
		t.Fatalf("DRM error = %v", err)
	}
}

func TestDecodeMOBIHUFFPath(t *testing.T) {
	huff := buildHuffTable(t)
	cdic := buildCDICTable(t)
	rec0 := buildMOBIRecord0(t, mobiHeaderFixture{
		compression: 17480,
		fileVersion: 6,
		textLength:  8,
		textRecords: 1,
		firstImage:  nullIndex,
		huffOffset:  2,
		huffCount:   2,
		fullName:    "HUFF Book",
		exth:        []exthFixtureEntry{{typ: 503, data: []byte("HUFF Book")}, {typ: 524, data: []byte("en")}},
	})
	records := [][]byte{rec0, {0x40}, huff, cdic}
	data := buildPalmDBBytes("huff-test", records)
	book, err := decodeMOBI(t.Context(), plugin.NewBytesSource("huff.mobi", data))
	if err != nil {
		t.Fatalf("HUFF decode error = %v", err)
	}
	if book.Metadata.Title != "HUFF Book" || len(book.Chapters) != 1 {
		t.Fatalf("huff book = %#v", book.Metadata)
	}
	if !strings.Contains(book.Chapters[0].Text, "AB") {
		t.Fatalf("huff text = %q", book.Chapters[0].Text)
	}
}

func TestDecodeAZW3JointKF8Boundary(t *testing.T) {
	oldHTML := `<html><body><h1>旧版</h1><p>MOBI6 OLD TEXT</p></body></html>`
	newHTML := `<html><body><h1>KF8 新章</h1><p>KF8 NEW TEXT</p><mbp:pagebreak/><h1>第二章</h1><p>更多内容</p></body></html>`
	oldRecords := buildTextRecords(oldHTML, 2)
	newRecords := buildTextRecords(newHTML, 2)
	// 记录布局: 0=mobi6 rec0, 1..T6=old text, T6+1=image, T6+2=boundary, T6+3=kf8 rec0, 随后 kf8 text
	imageIndex := 1 + len(oldRecords)
	boundaryIndex := imageIndex + 1
	k8i := boundaryIndex + 1
	kf8Rec0 := buildMOBIRecord0(t, mobiHeaderFixture{
		compression: 2,
		fileVersion: 8,
		textLength:  uint32(len([]byte(newHTML))),
		textRecords: uint16(len(newRecords)),
		firstImage:  0,
		fullName:    "KF8 新版",
		exth: []exthFixtureEntry{
			{typ: 100, data: []byte("KF8 作者")},
			{typ: 201, data: u32Bytes(0)},
			{typ: 503, data: []byte("KF8 新版")},
			{typ: 524, data: []byte("zh")},
		},
	})
	mobi6EXTH := baseMobiEXTH("MOBI6 旧版")
	mobi6EXTH = append(mobi6EXTH,
		exthFixtureEntry{typ: 121, data: u32Bytes(uint32(k8i))},
		exthFixtureEntry{typ: 201, data: u32Bytes(0)},
	)
	mobi6Rec0 := buildMOBIRecord0(t, mobiHeaderFixture{
		compression: 2,
		fileVersion: 6,
		textLength:  uint32(len([]byte(oldHTML))),
		textRecords: uint16(len(oldRecords)),
		firstImage:  uint32(imageIndex),
		fullName:    "MOBI6 旧版",
		exth:        mobi6EXTH,
	})
	records := make([][]byte, 0)
	records = append(records, mobi6Rec0)
	records = append(records, oldRecords...)
	records = append(records, tinyPNG)            // imageIndex
	records = append(records, []byte("BOUNDARY")) // boundaryIndex
	records = append(records, kf8Rec0)            // k8i
	records = append(records, newRecords...)
	data := buildPalmDBBytes("joint.azw3", records)
	// 校验布局索引与 header 一致
	if len(records) != k8i+1+len(newRecords) {
		t.Fatalf("bad fixture layout")
	}
	book, err := decodeMOBI(t.Context(), plugin.NewBytesSource("joint.azw3", data))
	if err != nil {
		t.Fatalf("joint decode error = %v", err)
	}
	if book.SourceFormat != "AZW3" {
		t.Fatalf("format = %q, want AZW3", book.SourceFormat)
	}
	if book.Metadata.Title != "KF8 新版" || len(book.Metadata.Authors) != 1 || book.Metadata.Authors[0].Name != "KF8 作者" {
		t.Fatalf("metadata = %#v", book.Metadata)
	}
	allText := ""
	for _, ch := range book.Chapters {
		allText += ch.Text + "\n"
	}
	if !strings.Contains(allText, "KF8 NEW TEXT") || strings.Contains(allText, "MOBI6 OLD TEXT") {
		t.Fatalf("chapter text = %q", allText)
	}
	if len(book.Chapters) != 2 {
		t.Fatalf("chapters = %d", len(book.Chapters))
	}
	if !bytes.Equal(book.CoverData, tinyPNG) {
		t.Fatalf("cover from joint image base not found")
	}

	// 边界记录不合法时回退 MOBI6
	badRecords := append([][]byte(nil), records...)
	badRecords[boundaryIndex] = []byte("NOTBOUNDARY")
	badData := buildPalmDBBytes("joint-bad.azw3", badRecords)
	fallback, err := decodeMOBI(t.Context(), plugin.NewBytesSource("joint-bad.azw3", badData))
	if err != nil {
		t.Fatalf("fallback decode error = %v", err)
	}
	if fallback.SourceFormat != "MOBI" || fallback.Metadata.Title != "MOBI6 旧版" {
		t.Fatalf("fallback book = format %q title %q", fallback.SourceFormat, fallback.Metadata.Title)
	}
	if !strings.Contains(fallback.Chapters[0].Text, "MOBI6 OLD TEXT") {
		t.Fatalf("fallback chapter = %q", fallback.Chapters[0].Text)
	}
}

func TestDecodeAlexStandaloneAZW3(t *testing.T) {
	html := `<html><body><h1>独立 KF8</h1><p>Standalone AZW3 content.</p></body></html>`
	textRecords := buildTextRecords(html, 2)
	rec0 := buildMOBIRecord0(t, mobiHeaderFixture{
		compression: 2,
		fileVersion: 8,
		textLength:  uint32(len([]byte(html))),
		textRecords: uint16(len(textRecords)),
		firstImage:  nullIndex,
		fullName:    "独立 KF8 书",
		exth: []exthFixtureEntry{
			{typ: 100, data: []byte("Author K")},
			{typ: 503, data: []byte("独立 KF8 书")},
			{typ: 524, data: []byte("en")},
		},
	})
	records := append([][]byte{rec0}, textRecords...)
	data := buildPalmDBBytes("standalone.azw3", records)
	book, err := decodeMOBI(t.Context(), plugin.NewBytesSource("standalone.azw3", data))
	if err != nil {
		t.Fatalf("standalone decode error = %v", err)
	}
	if book.SourceFormat != "AZW3" || !strings.Contains(book.Chapters[0].Text, "Standalone AZW3 content.") {
		t.Fatalf("standalone book = %#v", book.Chapters)
	}
}

func TestDecodeMOBIMalformedFiles(t *testing.T) {
	valid := buildMOBI6Fixture(t, `<html><body><p>ok</p></body></html>`, 1, 0)
	cases := []struct {
		name string
		data []byte
		code string
	}{
		{name: "garbage", data: []byte("garbage"), code: "E_PARSE_FAILED"},
		{name: "truncated palm header", data: valid[:40], code: "E_PARSE_FAILED"},
		{name: "topaz unsupported", data: []byte("TPZ0" + strings.Repeat("\x00", 100)), code: "E_UNSUPPORTED_FORMAT"},
		{name: "truncated record0", data: buildPalmDBBytes("trunc", [][]byte{[]byte("short")}), code: "E_PARSE_FAILED"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := decodeMOBI(t.Context(), plugin.NewBytesSource(tc.name, tc.data))
			if err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
			if got := apperr.From(err).Code; got != tc.code {
				t.Fatalf("error code = %s, want %s (%v)", got, tc.code, err)
			}
		})
	}

	// 记录偏移越界
	badOffset := append([]byte(nil), valid...)
	// 第一条记录偏移（table at 78）
	binary.BigEndian.PutUint32(badOffset[78:82], uint32(len(valid)+100))
	if _, err := decodeMOBI(t.Context(), plugin.NewBytesSource("bad-offset", badOffset)); apperr.From(err).Code != "E_PARSE_FAILED" {
		t.Fatalf("bad offset error = %v", err)
	}
	// 记录偏移非单调
	nonMono := append([]byte(nil), valid...)
	// record0 offset unchanged, record1 offset set below record0
	rec0Off := binary.BigEndian.Uint32(nonMono[78:82])
	binary.BigEndian.PutUint32(nonMono[86:90], rec0Off-1)
	if _, err := decodeMOBI(t.Context(), plugin.NewBytesSource("nonmono", nonMono)); apperr.From(err).Code != "E_PARSE_FAILED" {
		t.Fatalf("non-monotonic offsets error = %v", err)
	}
	// 文本记录数超出容器
	over := append([]byte(nil), valid...)
	// 重建一个 textRecords 超界的文件更容易：直接构造 record0
	rec0 := buildMOBIRecord0(t, mobiHeaderFixture{
		compression: 1,
		fileVersion: 6,
		textLength:  10,
		textRecords: 5,
		firstImage:  nullIndex,
		fullName:    "Overflow",
	})
	overflow := buildPalmDBBytes("overflow", [][]byte{rec0, []byte("only one")})
	_ = over
	if _, err := decodeMOBI(t.Context(), plugin.NewBytesSource("overflow.mobi", overflow)); apperr.From(err).Code != "E_PARSE_FAILED" {
		t.Fatalf("overflow text records error = %v", err)
	}
	// 未知压缩算法
	unknown := buildMOBIRecord0(t, mobiHeaderFixture{
		compression: 777,
		fileVersion: 6,
		textLength:  4,
		textRecords: 1,
		firstImage:  nullIndex,
		fullName:    "UnknownCompression",
	})
	unknownData := buildPalmDBBytes("unknown.mobi", [][]byte{unknown, []byte("data")})
	if _, err := decodeMOBI(t.Context(), plugin.NewBytesSource("unknown.mobi", unknownData)); apperr.From(err).Code != "E_UNSUPPORTED_FORMAT" {
		t.Fatalf("unknown compression error = %v", err)
	}
}

func TestDecodeMOBIMalformedNeverPanics(t *testing.T) {
	valid := buildMOBI6Fixture(t, `<html><body><h1>标题</h1><p>正文内容</p></body></html>`, 2, 0)
	checkNoPanic := func(data []byte) {
		t.Helper()
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("decodeMOBI panicked: %v", r)
			}
		}()
		_, _ = decodeMOBI(t.Context(), plugin.NewBytesSource("mutated.mobi", data))
	}
	// 截断不同位置
	cuts := []int{0, 1, 16, 77, 78, 90, 120, 200, 400, len(valid) / 2, len(valid) - 10}
	for _, n := range cuts {
		if n >= 0 && n <= len(valid) {
			checkNoPanic(append([]byte(nil), valid[:n]...))
		}
	}
	// 随机位翻转（固定种子，确定性）
	mut := append([]byte(nil), valid...)
	positions := []int{60, 76, 77, 78, 79, 82, 100, 140, 160, 200, 260, 300}
	for i, pos := range positions {
		if pos >= len(mut) {
			continue
		}
		orig := mut[pos]
		mut[pos] = orig ^ byte(0xFF>>uint(i%8))
		checkNoPanic(append([]byte(nil), mut...))
		mut[pos] = orig
	}
}
