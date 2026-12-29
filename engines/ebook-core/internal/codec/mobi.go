package codec

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/model"
	"ariadne/ebook-core/internal/plugin"
	"ariadne/ebook-core/internal/textnorm"
)

type mobiImage struct {
	RecordIndex int
	RecIndex    int
	Href        string
	MediaType   string
	Ext         string
	Data        []byte
}

type mobiDocument struct {
	pdb         *palmDB
	primary     *mobiHeader
	selected    *mobiHeader
	selectedKF8 bool
	jointKF8    bool
	format      string
	textStart   int
	textRecords int
	textLength  int64
	compression uint16
	extraFlags  uint16
	huffStart   int
	huffCount   int
	meta        model.Metadata
	coverOffset int32
	hasCover    bool
	firstImage  int
}

func openMOBIDocument(ctx context.Context, src plugin.Source) (*mobiDocument, error) {
	if err := ctx.Err(); err != nil {
		return nil, apperr.IO("decode canceled", map[string]any{"error": err.Error()})
	}
	pdb, err := openPalmDB(src)
	if err != nil {
		return nil, err
	}
	raw0, err := pdb.readRecord(0)
	if err != nil {
		return nil, err
	}
	primary, err := parseMobiRecord0(raw0, pdb.name)
	if err != nil {
		return nil, err
	}
	if primary.Encryption != 0 {
		return nil, apperr.UnsupportedFormat("DRM protected MOBI/AZW3 is not supported", map[string]any{
			"encryption": primary.Encryption,
		})
	}
	primaryMeta := metadataFromHeader(primary)

	selected := primary
	metaRes := primaryMeta
	selectedKF8 := false
	jointKF8 := false
	kf8Base := 0

	// 双模文件：EXTH 121 指向 KF8 header 记录，前一条记录必须是 BOUNDARY
	if primaryMeta.KF8Header != nil {
		k8i := int(*primaryMeta.KF8Header)
		boundaryIdx := k8i - 1
		if boundaryIdx >= 0 && boundaryIdx < pdb.count() && k8i < pdb.count() {
			prefix, perr := pdb.readRecordPrefix(boundaryIdx, 8)
			if perr == nil && bytes.HasPrefix(prefix, []byte("BOUNDARY")) {
				kf8Raw, kerr := pdb.readRecord(k8i)
				if kerr == nil {
					kf8Header, herr := parseMobiRecord0(kf8Raw, pdb.name)
					if herr == nil {
						if kf8Header.Encryption != 0 {
							return nil, apperr.UnsupportedFormat("DRM protected AZW3 KF8 part is not supported", map[string]any{
								"encryption": kf8Header.Encryption,
							})
						}
						selected = kf8Header
						metaRes = metadataFromHeader(kf8Header)
						selectedKF8 = true
						jointKF8 = true
						kf8Base = k8i
					}
				}
			}
		}
	}
	if !selectedKF8 && primary.HasMOBI && primary.FileVersion == 8 {
		// 独立 KF8（AZW3）
		selectedKF8 = true
	}
	if selected.Encryption != 0 {
		return nil, apperr.UnsupportedFormat("DRM protected MOBI/AZW3 is not supported", map[string]any{
			"encryption": selected.Encryption,
		})
	}
	format := "MOBI"
	if selectedKF8 {
		format = "AZW3"
	}

	textRecords := int(selected.TextRecords)
	if textRecords <= 0 {
		return nil, apperr.ParseFailed("MOBI has no text records", map[string]any{"text_records": textRecords})
	}
	textStart := 1
	if jointKF8 {
		textStart = kf8Base + 1
	}
	if textStart < 0 || textStart+textRecords > pdb.count() {
		return nil, apperr.ParseFailed("MOBI text record range out of bounds", map[string]any{
			"text_start": textStart, "text_records": textRecords, "record_count": pdb.count(),
		})
	}
	switch selected.Compression {
	case 1, 2, 17480:
	default:
		return nil, apperr.UnsupportedFormat("unsupported MOBI compression", map[string]any{"compression": selected.Compression})
	}

	huffStart, huffCount := 0, 0
	if selected.Compression == 17480 {
		huffStart = int(selected.HuffOffset)
		if jointKF8 {
			huffStart += kf8Base
		}
		huffCount = int(selected.HuffCount)
		if huffCount <= 0 || huffStart < 0 || huffStart+huffCount > pdb.count() {
			return nil, apperr.ParseFailed("MOBI HUFF record range out of bounds", map[string]any{
				"huff_start": huffStart, "huff_count": huffCount, "record_count": pdb.count(),
			})
		}
	}

	meta := metaRes.Meta
	if strings.TrimSpace(meta.Title) == "" {
		meta.Title = strings.TrimSpace(selected.FullName)
	}
	if strings.TrimSpace(meta.Title) == "" {
		meta.Title = strings.TrimSpace(pdb.name)
	}
	if strings.TrimSpace(meta.Title) == "" {
		meta.Title = strings.TrimSpace(textnorm.FileNameStem(src.Name()))
	}
	if strings.TrimSpace(meta.Title) == "" {
		meta.Title = "未命名"
	}

	// 图片起始记录：双模文件使用 MOBI6 的 first image index（资源在旧版区），独立 KF8 用自身值
	firstImage := -1
	validIndex := func(v uint32) int {
		if v == nullIndex || v == 0 {
			return -1
		}
		idx := int(v)
		if idx > 0 && idx < pdb.count() {
			return idx
		}
		return -1
	}
	if jointKF8 {
		firstImage = validIndex(primary.FirstImage)
		if firstImage < 0 && selected.FirstImage != nullIndex {
			firstImage = validIndex(selected.FirstImage + uint32(kf8Base))
		}
	} else {
		firstImage = validIndex(selected.FirstImage)
	}

	return &mobiDocument{
		pdb:         pdb,
		primary:     primary,
		selected:    selected,
		selectedKF8: selectedKF8,
		jointKF8:    jointKF8,
		format:      format,
		textStart:   textStart,
		textRecords: textRecords,
		textLength:  int64(selected.TextLength),
		compression: selected.Compression,
		extraFlags:  selected.ExtraFlags,
		huffStart:   huffStart,
		huffCount:   huffCount,
		meta:        meta,
		coverOffset: metaRes.CoverOffset,
		hasCover:    metaRes.HasCover,
		firstImage:  firstImage,
	}, nil
}

func (d *mobiDocument) extractText() (string, error) {
	var huff *huffDecoder
	if d.compression == 17480 {
		records := make([][]byte, 0, d.huffCount)
		for i := 0; i < d.huffCount; i++ {
			rec, err := d.pdb.readRecord(d.huffStart + i)
			if err != nil {
				return "", err
			}
			records = append(records, rec)
		}
		if len(records) == 0 {
			return "", apperr.ParseFailed("missing HUFF records", nil)
		}
		hd, err := loadHuffRecord(records[0])
		if err != nil {
			return "", apperr.ParseFailed("invalid HUFF record: "+err.Error(), nil)
		}
		for _, cdic := range records[1:] {
			if err := hd.loadCDICRecord(cdic); err != nil {
				return "", apperr.ParseFailed("invalid CDIC record: "+err.Error(), nil)
			}
		}
		huff = hd
	}

	out := make([]byte, 0, 4096)
	for i := 0; i < d.textRecords; i++ {
		idx := d.textStart + i
		rec, err := d.pdb.readRecord(idx)
		if err != nil {
			return "", err
		}
		trail := trailingEntriesSize(rec, d.extraFlags)
		if trail > 0 && trail <= len(rec) {
			rec = rec[:len(rec)-trail]
		}
		remaining := maxMOBITextTotal - len(out)
		if remaining <= 0 {
			return "", apperr.ParseFailed("MOBI text exceeds size limit", map[string]any{"limit": maxMOBITextTotal})
		}
		var chunk []byte
		switch d.compression {
		case 1:
			chunk = rec
		case 2:
			chunk, err = decompressPalmDOC(rec, remaining)
		case 17480:
			chunk, err = huff.unpack(rec, remaining)
		}
		if err != nil {
			return "", apperr.ParseFailed("failed to decompress MOBI text record", map[string]any{
				"record": idx, "error": err.Error(),
			})
		}
		if len(out)+len(chunk) > maxMOBITextTotal {
			return "", apperr.ParseFailed("MOBI text exceeds size limit", map[string]any{"limit": maxMOBITextTotal})
		}
		out = append(out, chunk...)
	}
	if d.textLength > 0 && int64(len(out)) > d.textLength {
		out = out[:d.textLength]
	}
	text := decodeMOBIBytes(out, d.selected.Codepage)
	// 清理控制字符（保留换行/制表）
	text = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return r
		}
		if r < 0x20 || r == 0x7f || r == '\ufeff' {
			return -1
		}
		return r
	}, text)
	return text, nil
}

func detectMOBIImageType(prefix []byte) (ext, mediaType string, ok bool) {
	switch {
	case len(prefix) >= 3 && prefix[0] == 0xFF && prefix[1] == 0xD8 && prefix[2] == 0xFF:
		return "jpg", "image/jpeg", true
	case len(prefix) >= 8 && bytes.HasPrefix(prefix, []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}):
		return "png", "image/png", true
	case len(prefix) >= 6 && (bytes.HasPrefix(prefix, []byte("GIF87a")) || bytes.HasPrefix(prefix, []byte("GIF89a"))):
		return "gif", "image/gif", true
	case len(prefix) >= 2 && bytes.HasPrefix(prefix, []byte("BM")):
		return "bmp", "image/bmp", true
	case len(prefix) >= 12 && bytes.HasPrefix(prefix, []byte("RIFF")) && string(prefix[8:12]) == "WEBP":
		return "webp", "image/webp", true
	}
	return "", "", false
}

func (d *mobiDocument) loadImages() (map[int]mobiImage, []model.Resource, map[string]model.ResourcePayload) {
	images := map[int]mobiImage{}
	resources := make([]model.Resource, 0)
	payloads := map[string]model.ResourcePayload{}
	if d.firstImage < 0 || d.firstImage >= d.pdb.count() {
		return images, resources, payloads
	}
	total := 0
	for recIdx := d.firstImage; recIdx < d.pdb.count(); recIdx++ {
		prefix, err := d.pdb.readRecordPrefix(recIdx, 16)
		if err != nil || len(prefix) == 0 {
			continue
		}
		ext, mediaType, ok := detectMOBIImageType(prefix)
		if !ok {
			continue
		}
		length, lerr := d.pdb.recordLen(recIdx)
		if lerr != nil || length <= 0 || length > maxMOBIRecordBytes {
			continue
		}
		if total+int(length) > maxMOBIResourcesTotal {
			break
		}
		data, rerr := d.pdb.readRecord(recIdx)
		if rerr != nil {
			continue
		}
		recIndex := recIdx - d.firstImage + 1
		href := fmt.Sprintf("images/image_%05d.%s", recIndex, ext)
		img := mobiImage{
			RecordIndex: recIdx, RecIndex: recIndex, Href: href,
			MediaType: mediaType, Ext: ext, Data: data,
		}
		images[recIndex] = img
		total += len(data)
		sum := sha256.Sum256(data)
		resources = append(resources, model.Resource{
			Href: href, MediaType: mediaType, Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:]),
		})
		payloads[href] = model.ResourcePayload{Data: data, MediaType: mediaType}
	}
	return images, resources, payloads
}

var (
	mobiPageBreakRe  = regexp.MustCompile(`(?i)<mbp:pagebreak\b[^>]*>`)
	mobiImageTagRe   = regexp.MustCompile(`(?is)<img\b[^>]*\brecindex\s*=\s*["']?(\d+)["']?[^>]*>`)
	mobiNamespaceRe  = regexp.MustCompile(`(?i)</?mbp:[^>]*>`)
	mobiHeadingTagRe = regexp.MustCompile(`(?i)<h[12][^>]*>`)
)

const mobiPageBreakSentinel = "\x00ARIADNE_PAGEBREAK\x00"

func preprocessMOBIHTML(raw string, images map[int]mobiImage) []string {
	cleaned := strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return r
		}
		if r < 0x20 || r == 0x7f || r == '\ufeff' {
			return -1
		}
		return r
	}, raw)
	cleaned = mobiImageTagRe.ReplaceAllStringFunc(cleaned, func(tag string) string {
		m := mobiImageTagRe.FindStringSubmatch(tag)
		if len(m) != 2 {
			return ""
		}
		recIdx, err := strconv.Atoi(m[1])
		if err != nil {
			return ""
		}
		img, ok := images[recIdx]
		if !ok {
			return ""
		}
		return `<img src="../` + img.Href + `" alt=""/>`
	})
	cleaned = mobiPageBreakRe.ReplaceAllString(cleaned, mobiPageBreakSentinel)
	cleaned = mobiNamespaceRe.ReplaceAllString(cleaned, "")
	parts := strings.Split(cleaned, mobiPageBreakSentinel)
	if len(parts) == 1 {
		// 无 pagebreak 时尝试按 h1/h2 标题切分
		locs := mobiHeadingTagRe.FindAllStringIndex(cleaned, -1)
		if len(locs) > 1 {
			split := make([]string, 0, len(locs))
			if locs[0][0] > 0 {
				prefix := strings.TrimSpace(cleaned[:locs[0][0]])
				if prefix != "" {
					split = append(split, prefix)
				}
			}
			for i, loc := range locs {
				end := len(cleaned)
				if i+1 < len(locs) {
					end = locs[i+1][0]
				}
				split = append(split, cleaned[loc[0]:end])
			}
			parts = split
		}
	}
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if strings.Contains(part, "<") {
			start := strings.Index(part, "<")
			end := strings.LastIndex(part, ">")
			if start >= 0 && end > start {
				part = part[start : end+1]
			}
		}
		out = append(out, part)
	}
	return out
}

func buildMOBIChapters(rawText string, images map[int]mobiImage, bookTitle string) []model.Chapter {
	parts := preprocessMOBIHTML(rawText, images)
	chapters := make([]model.Chapter, 0, len(parts))
	for i, part := range parts {
		doc := []byte("<html><body>" + part + "</body></html>")
		extracted := ExtractXHTMLBody(doc)
		if strings.TrimSpace(extracted.HTML) == "" && strings.TrimSpace(extracted.Text) == "" {
			continue
		}
		title := strings.TrimSpace(extracted.Heading)
		if title == "" {
			title = fmt.Sprintf("第 %d 章", len(chapters)+1)
		}
		chapters = append(chapters, model.Chapter{
			ID:    chapterID(i),
			Title: truncateRunes(title, 120),
			HTML:  extracted.HTML,
			Text:  extracted.Text,
		})
	}
	if len(chapters) == 0 {
		fallback := bookTitle
		if strings.TrimSpace(fallback) == "" {
			fallback = "正文"
		}
		chapters = append(chapters, model.Chapter{ID: "c0", Title: fallback, HTML: "", Text: ""})
	}
	return chapters
}

func decodeMOBI(ctx context.Context, src plugin.Source) (model.Book, error) {
	doc, err := openMOBIDocument(ctx, src)
	if err != nil {
		return model.Book{}, err
	}
	text, err := doc.extractText()
	if err != nil {
		return model.Book{}, err
	}
	images, resources, payloads := doc.loadImages()
	chapters := buildMOBIChapters(text, images, doc.meta.Title)
	book := buildGeneratedBook(doc.format, doc.meta.Title, chapters)
	book.Metadata = doc.meta
	book.Resources = resources
	book.ResourceData = payloads
	if doc.hasCover && doc.coverOffset >= 0 {
		if img, ok := images[int(doc.coverOffset)+1]; ok {
			book.Cover = &model.Cover{Href: img.Href, MediaType: img.MediaType}
			book.CoverData = img.Data
		}
	}
	return model.NormalizeCollections(book), nil
}

func extractMOBIResource(ctx context.Context, src plugin.Source, href string) (plugin.ExtractedResource, error) {
	doc, err := openMOBIDocument(ctx, src)
	if err != nil {
		return plugin.ExtractedResource{}, err
	}
	_, _, payloads := doc.loadImages()
	payload, ok := payloads[href]
	if !ok {
		return plugin.ExtractedResource{}, apperr.NotFound("resource not found", map[string]any{"href": href})
	}
	mt := payload.MediaType
	if mt == "" {
		mt = guessMediaType(href)
	}
	return plugin.ExtractedResource{Data: payload.Data, MediaType: mt}, nil
}
