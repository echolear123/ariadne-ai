package codec

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"path"
	"sort"
	"strconv"
	"strings"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/model"
	"ariadne/ebook-core/internal/plugin"
	"ariadne/ebook-core/internal/textnorm"
)

const (
	cbzMaxImageBytes = 32 << 20  // 单页 32 MiB
	cbzMaxTotalBytes = 128 << 20 // 整本资源 128 MiB
)

type cbzPage struct {
	ZipName   string
	Href      string
	MediaType string
	Ext       string
}

func cbzMediaType(ext string) (string, bool) {
	switch strings.ToLower(ext) {
	case ".jpg", ".jpeg":
		return "image/jpeg", true
	case ".png":
		return "image/png", true
	case ".gif":
		return "image/gif", true
	case ".webp":
		return "image/webp", true
	case ".bmp":
		return "image/bmp", true
	default:
		return "", false
	}
}

func isDigitByte(c byte) bool { return c >= '0' && c <= '9' }

// naturalLess 按数字感知方式比较文件名（page2 < page10）。
func naturalLess(a, b string) bool {
	la, lb := strings.ToLower(a), strings.ToLower(b)
	i, j := 0, 0
	for i < len(la) && j < len(lb) {
		if isDigitByte(la[i]) && isDigitByte(lb[j]) {
			si, sj := i, j
			for i < len(la) && isDigitByte(la[i]) {
				i++
			}
			for j < len(lb) && isDigitByte(lb[j]) {
				j++
			}
			na := strings.TrimLeft(la[si:i], "0")
			nb := strings.TrimLeft(lb[sj:j], "0")
			if len(na) != len(nb) {
				return len(na) < len(nb)
			}
			if na != nb {
				return na < nb
			}
			continue
		}
		ra, rb := rune(la[i]), rune(lb[j])
		if ra != rb {
			return ra < rb
		}
		i++
		j++
	}
	if i != len(la) || j != len(lb) {
		return len(la)-i < len(lb)-j
	}
	return a < b
}

func scanCBZ(src plugin.Source) ([]cbzPage, *zip.Reader, error) {
	zr, err := zip.NewReader(src, src.Size())
	if err != nil {
		return nil, nil, apperr.ParseFailed("invalid CBZ archive: "+err.Error(), map[string]any{"path": src.Name()})
	}
	type candidate struct {
		name string
		ext  string
		mt   string
	}
	cands := make([]candidate, 0)
	var totalUncompressed uint64
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		name := strings.TrimPrefix(strings.ReplaceAll(f.Name, "\\", "/"), "/")
		if name == "" {
			continue
		}
		if strings.HasPrefix(name, "__MACOSX/") || strings.HasPrefix(path.Base(name), ".") {
			continue
		}
		ext := strings.ToLower(path.Ext(name))
		mt, ok := cbzMediaType(ext)
		if !ok {
			continue
		}
		if f.UncompressedSize64 > cbzMaxImageBytes {
			return nil, nil, apperr.ParseFailed("CBZ page exceeds size limit", map[string]any{
				"entry": name, "size": f.UncompressedSize64, "limit": cbzMaxImageBytes,
			})
		}
		totalUncompressed += f.UncompressedSize64
		if totalUncompressed > cbzMaxTotalBytes {
			return nil, nil, apperr.ParseFailed("CBZ images exceed total size limit", map[string]any{
				"limit": cbzMaxTotalBytes,
			})
		}
		cands = append(cands, candidate{name: name, ext: strings.TrimPrefix(ext, "."), mt: mt})
	}
	if len(cands) == 0 {
		return nil, nil, apperr.ParseFailed("CBZ contains no images", map[string]any{"path": src.Name()})
	}
	sort.SliceStable(cands, func(i, j int) bool {
		return naturalLess(cands[i].name, cands[j].name)
	})
	pages := make([]cbzPage, 0, len(cands))
	for i, c := range cands {
		ext := c.ext
		if ext == "jpeg" {
			ext = "jpg"
		}
		pages = append(pages, cbzPage{
			ZipName:   c.name,
			Href:      fmt.Sprintf("images/page_%04d.%s", i+1, ext),
			MediaType: c.mt,
			Ext:       ext,
		})
	}
	return pages, zr, nil
}

func readZipEntryLimited(f *zip.File, limit int64) ([]byte, error) {
	if int64(f.UncompressedSize64) > limit {
		return nil, apperr.ParseFailed("archive entry exceeds size limit", map[string]any{"entry": f.Name, "limit": limit})
	}
	rc, err := f.Open()
	if err != nil {
		return nil, apperr.ParseFailed("failed to open archive entry", map[string]any{"entry": f.Name, "error": err.Error()})
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil {
		return nil, apperr.ParseFailed("failed to read archive entry", map[string]any{"entry": f.Name, "error": err.Error()})
	}
	if int64(len(data)) > limit {
		return nil, apperr.ParseFailed("archive entry exceeds size limit", map[string]any{"entry": f.Name, "limit": limit})
	}
	return data, nil
}

type comicInfoXML struct {
	Title       string `xml:"Title"`
	Series      string `xml:"Series"`
	Number      string `xml:"Number"`
	Writer      string `xml:"Writer"`
	Publisher   string `xml:"Publisher"`
	Summary     string `xml:"Summary"`
	Genre       string `xml:"Genre"`
	LanguageISO string `xml:"LanguageISO"`
	Year        int    `xml:"Year"`
	Month       int    `xml:"Month"`
	Day         int    `xml:"Day"`
}

func parseComicInfo(data []byte) comicInfoXML {
	var info comicInfoXML
	dec := xml.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&info); err != nil {
		return comicInfoXML{}
	}
	return info
}

func splitComicList(s string) []string {
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == '，' || r == '；' })
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if v := strings.TrimSpace(p); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func decodeCBZ(ctx context.Context, src plugin.Source) (model.Book, error) {
	if err := ctx.Err(); err != nil {
		return model.Book{}, apperr.IO("decode canceled", map[string]any{"error": err.Error()})
	}
	pages, zr, err := scanCBZ(src)
	if err != nil {
		return model.Book{}, err
	}
	title := strings.TrimSpace(textnorm.FileNameStem(src.Name()))
	if title == "" {
		title = "未命名"
	}
	meta := model.Metadata{
		Title:       title,
		Authors:     []model.Author{},
		Tags:        []string{},
		Identifiers: map[string]string{},
		Custom:      map[string]any{},
	}
	// 可选 ComicInfo.xml
	for _, f := range zr.File {
		if strings.EqualFold(path.Base(strings.ReplaceAll(f.Name, "\\", "/")), "comicinfo.xml") {
			if data, rerr := readZipEntryLimited(f, 1<<20); rerr == nil {
				info := parseComicInfo(data)
				if t := strings.TrimSpace(info.Title); t != "" {
					meta.Title = t
				}
				for _, w := range splitComicList(info.Writer) {
					meta.Authors = append(meta.Authors, model.Author{Name: w})
				}
				if s := strings.TrimSpace(info.Series); s != "" {
					idx := 1.0
					if n, perr := strconv.ParseFloat(strings.TrimSpace(info.Number), 64); perr == nil && n > 0 {
						idx = n
					}
					meta.Series = &model.Series{Name: s, Index: idx}
				}
				meta.Publisher = strings.TrimSpace(info.Publisher)
				if summary := strings.TrimSpace(info.Summary); summary != "" {
					if strings.ContainsAny(summary, "<>") {
						meta.Comments = TextFromHTMLFragment(summary)
					} else {
						meta.Comments = summary
					}
				}
				meta.Tags = textnorm.NormalizeTags(splitComicList(info.Genre))
				meta.Language = textnorm.NormalizeLanguage(info.LanguageISO)
				if info.Year > 0 {
					month, day := info.Month, info.Day
					if month < 1 || month > 12 {
						month = 1
					}
					if day < 1 || day > 31 {
						day = 1
					}
					date := fmt.Sprintf("%04d-%02d-%02d", info.Year, month, day)
					if iso, ok := textnorm.NormalizeDate(date); ok {
						meta.Pubdate = iso
					}
				}
			}
			break
		}
	}

	byZipName := make(map[string]*zip.File, len(pages))
	for _, f := range zr.File {
		byZipName[strings.TrimPrefix(strings.ReplaceAll(f.Name, "\\", "/"), "/")] = f
	}
	resources := make([]model.Resource, 0, len(pages))
	resourceData := make(map[string]model.ResourcePayload, len(pages))
	chapters := make([]model.Chapter, 0, len(pages))
	var coverData []byte
	for i, page := range pages {
		f, ok := byZipName[page.ZipName]
		if !ok {
			return model.Book{}, apperr.ParseFailed("CBZ page missing during read", map[string]any{"entry": page.ZipName})
		}
		data, rerr := readZipEntryLimited(f, cbzMaxImageBytes)
		if rerr != nil {
			return model.Book{}, rerr
		}
		sum := sha256.Sum256(data)
		resources = append(resources, model.Resource{
			Href: page.Href, MediaType: page.MediaType, Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:]),
		})
		resourceData[page.Href] = model.ResourcePayload{Data: data, MediaType: page.MediaType}
		if i == 0 {
			coverData = data
		}
		chapters = append(chapters, model.Chapter{
			ID:    chapterID(i),
			Title: fmt.Sprintf("第 %d 页", i+1),
			HTML:  fmt.Sprintf(`<div class="cbz-page"><img src="../%s" alt="page %d"/></div>`, page.Href, i+1),
			Text:  "",
		})
	}
	book := buildGeneratedBook("CBZ", meta.Title, chapters)
	book.Metadata = meta
	book.Resources = resources
	book.ResourceData = resourceData
	if len(coverData) > 0 {
		book.Cover = &model.Cover{Href: pages[0].Href, MediaType: pages[0].MediaType}
		book.CoverData = coverData
	}
	return model.NormalizeCollections(book), nil
}

func extractCBZResource(ctx context.Context, src plugin.Source, href string) (plugin.ExtractedResource, error) {
	if err := ctx.Err(); err != nil {
		return plugin.ExtractedResource{}, apperr.IO("extract canceled", map[string]any{"error": err.Error()})
	}
	pages, zr, err := scanCBZ(src)
	if err != nil {
		return plugin.ExtractedResource{}, err
	}
	var target *cbzPage
	for i := range pages {
		if pages[i].Href == href {
			target = &pages[i]
			break
		}
	}
	if target == nil {
		return plugin.ExtractedResource{}, apperr.NotFound("resource not found", map[string]any{"href": href})
	}
	for _, f := range zr.File {
		name := strings.TrimPrefix(strings.ReplaceAll(f.Name, "\\", "/"), "/")
		if name == target.ZipName {
			data, rerr := readZipEntryLimited(f, cbzMaxImageBytes)
			if rerr != nil {
				return plugin.ExtractedResource{}, rerr
			}
			return plugin.ExtractedResource{Data: data, MediaType: target.MediaType}, nil
		}
	}
	return plugin.ExtractedResource{}, apperr.NotFound("resource not found", map[string]any{"href": href})
}
