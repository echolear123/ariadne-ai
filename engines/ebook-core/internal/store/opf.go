package store

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"

	"ariadne/ebook-core/internal/model"
	"ariadne/ebook-core/internal/textnorm"
)

type opfParsed struct {
	Metadata   model.Metadata
	AuthorSort string
	UUID       string
	CoverFile  string
}

type opfParseCreator struct {
	ID     string `xml:"id,attr"`
	Name   string `xml:",chardata"`
	Role   string `xml:"role,attr"`
	FileAs string `xml:"file-as,attr"`
}

type opfParseIdentifier struct {
	Value  string `xml:",chardata"`
	ID     string `xml:"id,attr"`
	Scheme string `xml:"scheme,attr"`
}

type opfParseMeta struct {
	Name    string `xml:"name,attr"`
	Content string `xml:"content,attr"`
}

type opfParseItem struct {
	ID        string `xml:"id,attr"`
	Href      string `xml:"href,attr"`
	MediaType string `xml:"media-type,attr"`
}

type opfParseDoc struct {
	Metadata struct {
		Titles       []string             `xml:"title"`
		Creators     []opfParseCreator    `xml:"creator"`
		Languages    []string             `xml:"language"`
		Publishers   []string             `xml:"publisher"`
		Dates        []string             `xml:"date"`
		Identifiers  []opfParseIdentifier `xml:"identifier"`
		Descriptions []string             `xml:"description"`
		Subjects     []string             `xml:"subject"`
		Metas        []opfParseMeta       `xml:"meta"`
	} `xml:"metadata"`
	Manifest struct {
		Items []opfParseItem `xml:"item"`
	} `xml:"manifest"`
	Guide struct {
		Refs []struct {
			Type string `xml:"type,attr"`
			Href string `xml:"href,attr"`
		} `xml:"reference"`
	} `xml:"guide"`
}

func escXML(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func formatMediaType(format string) string {
	switch strings.ToUpper(format) {
	case "EPUB":
		return "application/epub+zip"
	case "PDF":
		return "application/pdf"
	case "TXT":
		return "text/plain"
	case "MD":
		return "text/markdown"
	case "MOBI":
		return "application/x-mobipocket-ebook"
	case "AZW3":
		return "application/vnd.amazon.ebook"
	case "CBZ":
		return "application/vnd.comicbook+zip"
	default:
		return "application/octet-stream"
	}
}

func coverMediaType(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	default:
		return "image/jpeg"
	}
}

// RenderOPF 将书目详情渲染为 OPF2 兼容 XML（用于 metadata.opf 双写）。
func RenderOPF(book model.BookDetail) []byte {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\n")
	b.WriteString(`<package xmlns="http://www.idpf.org/2007/opf" version="2.0" unique-identifier="uuid_id">` + "\n")
	b.WriteString(`  <metadata xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:opf="http://www.idpf.org/2007/opf">` + "\n")
	b.WriteString("    <dc:title>" + escXML(book.Title) + "</dc:title>\n")
	for _, a := range book.Authors {
		b.WriteString("    <dc:creator>" + escXML(a) + "</dc:creator>\n")
	}
	if book.Language != "" {
		b.WriteString("    <dc:language>" + escXML(book.Language) + "</dc:language>\n")
	}
	if book.Publisher != "" {
		b.WriteString("    <dc:publisher>" + escXML(book.Publisher) + "</dc:publisher>\n")
	}
	if book.Pubdate != "" {
		b.WriteString(`    <dc:date opf:event="publication">` + escXML(book.Pubdate) + "</dc:date>\n")
	}
	b.WriteString(`    <dc:identifier id="uuid_id" opf:scheme="uuid">` + escXML(book.UUID) + "</dc:identifier>\n")
	if book.ISBN != "" {
		b.WriteString(`    <dc:identifier opf:scheme="ISBN">` + escXML(book.ISBN) + "</dc:identifier>\n")
	}
	// 其余标识符按 type 排序输出
	keys := make([]string, 0, len(book.Identifiers))
	for k := range book.Identifiers {
		if strings.EqualFold(k, "isbn") {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		b.WriteString(`    <dc:identifier opf:scheme="` + escXML(k) + `">` + escXML(book.Identifiers[k]) + "</dc:identifier>\n")
	}
	for _, t := range book.Tags {
		b.WriteString("    <dc:subject>" + escXML(t) + "</dc:subject>\n")
	}
	if book.Comments != "" {
		b.WriteString("    <dc:description>" + escXML(book.Comments) + "</dc:description>\n")
	}
	if book.TitleSort != "" {
		b.WriteString(`    <meta name="calibre:title_sort" content="` + escXML(book.TitleSort) + `"/>` + "\n")
	}
	if book.AuthorSort != "" {
		b.WriteString(`    <meta name="calibre:author_sort" content="` + escXML(book.AuthorSort) + `"/>` + "\n")
	}
	if book.Series != nil && strings.TrimSpace(book.Series.Name) != "" {
		b.WriteString(`    <meta name="calibre:series" content="` + escXML(book.Series.Name) + `"/>` + "\n")
		b.WriteString(`    <meta name="calibre:series_index" content="` + strconv.FormatFloat(book.Series.Index, 'f', -1, 64) + `"/>` + "\n")
	}
	if book.Rating > 0 {
		b.WriteString(`    <meta name="calibre:rating" content="` + strconv.Itoa(book.Rating) + `"/>` + "\n")
	}
	if book.CoverFile != "" {
		b.WriteString(`    <meta name="cover" content="cover-image"/>` + "\n")
	}
	b.WriteString("  </metadata>\n")
	b.WriteString("  <manifest>\n")
	if book.CoverFile != "" {
		b.WriteString(fmt.Sprintf(`    <item id="cover-image" href="%s" media-type="%s"/>`+"\n", escXML(book.CoverFile), coverMediaType(book.CoverFile)))
	}
	for _, ff := range book.FormatFiles {
		id := "format-" + strings.ToLower(ff.Format)
		b.WriteString(fmt.Sprintf(`    <item id="%s" href="%s" media-type="%s"/>`+"\n", escXML(id), escXML(ff.Name), formatMediaType(ff.Format)))
	}
	b.WriteString("  </manifest>\n")
	b.WriteString("  <spine/>\n")
	if book.CoverFile != "" {
		b.WriteString("  <guide>\n")
		b.WriteString(fmt.Sprintf(`    <reference type="cover" title="Cover" href="%s"/>`+"\n", escXML(book.CoverFile)))
		b.WriteString("  </guide>\n")
	}
	b.WriteString("</package>\n")
	return []byte(b.String())
}

// ParseOPF 解析 metadata.opf（本项目双写或外部 OPF2/3 兼容文件）。
func ParseOPF(data []byte) (opfParsed, error) {
	var doc opfParseDoc
	if err := xml.Unmarshal(data, &doc); err != nil {
		return opfParsed{}, fmt.Errorf("invalid OPF XML: %w", err)
	}
	meta := model.Metadata{
		Title:       "",
		Authors:     []model.Author{},
		Tags:        textnorm.NormalizeTags(doc.Metadata.Subjects),
		Identifiers: map[string]string{},
		Custom:      map[string]any{},
	}
	if len(doc.Metadata.Titles) > 0 {
		meta.Title = strings.TrimSpace(doc.Metadata.Titles[0])
	}
	for _, c := range doc.Metadata.Creators {
		name := strings.TrimSpace(c.Name)
		if name == "" {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(c.Role), "aut") || strings.TrimSpace(c.Role) == "" {
			meta.Authors = append(meta.Authors, model.Author{Name: name, Sort: strings.TrimSpace(c.FileAs)})
		}
	}
	if len(doc.Metadata.Languages) > 0 {
		meta.Language = textnorm.NormalizeLanguage(doc.Metadata.Languages[0])
	}
	if len(doc.Metadata.Publishers) > 0 {
		meta.Publisher = strings.TrimSpace(doc.Metadata.Publishers[0])
	}
	if len(doc.Metadata.Dates) > 0 {
		if d, ok := textnorm.NormalizeDate(doc.Metadata.Dates[0]); ok {
			meta.Pubdate = d
		}
	}
	if len(doc.Metadata.Descriptions) > 0 {
		meta.Comments = strings.TrimSpace(doc.Metadata.Descriptions[0])
	}
	uuidVal := ""
	coverMetaID := ""
	seriesName := ""
	seriesIndex := 1.0
	authorSort := ""
	for _, m := range doc.Metadata.Metas {
		name := strings.ToLower(strings.TrimSpace(m.Name))
		content := strings.TrimSpace(m.Content)
		switch name {
		case "cover":
			coverMetaID = content
		case "calibre:series":
			seriesName = content
		case "calibre:series_index":
			if f, err := strconv.ParseFloat(content, 64); err == nil {
				seriesIndex = f
			}
		case "calibre:title_sort":
			meta.TitleSort = content
		case "calibre:author_sort":
			authorSort = content
		case "calibre:rating":
			if n, err := strconv.Atoi(content); err == nil && n >= 0 && n <= 5 {
				meta.Rating = n
			}
		}
	}
	for _, ident := range doc.Metadata.Identifiers {
		val := strings.TrimSpace(ident.Value)
		if val == "" {
			continue
		}
		scheme := strings.ToLower(strings.TrimSpace(ident.Scheme))
		switch {
		case strings.EqualFold(ident.ID, "uuid_id") || scheme == "uuid":
			if uuidVal == "" {
				uuidVal = val
			}
		case scheme == "isbn" || strings.HasPrefix(strings.ToLower(val), "urn:isbn:"):
			if isbn, ok := textnorm.NormalizeISBN(val); ok {
				meta.ISBN = isbn
				meta.Identifiers["isbn"] = isbn
			}
		default:
			typ := scheme
			v := val
			if strings.HasPrefix(strings.ToLower(v), "urn:") {
				rest := v[4:]
				if i := strings.Index(rest, ":"); i > 0 {
					typ = strings.ToLower(rest[:i])
					v = rest[i+1:]
				}
			}
			if typ != "" {
				if _, exists := meta.Identifiers[typ]; !exists {
					meta.Identifiers[typ] = v
				}
			}
		}
	}
	if meta.ISBN == "" {
		if isbn, ok := meta.Identifiers["isbn"]; ok {
			meta.ISBN = isbn
		}
	}
	if seriesName != "" {
		meta.Series = &model.Series{Name: seriesName, Index: seriesIndex}
	}

	// cover 定位
	itemsByID := map[string]opfParseItem{}
	for _, it := range doc.Manifest.Items {
		itemsByID[strings.TrimSpace(it.ID)] = it
	}
	coverFile := ""
	if coverMetaID != "" {
		if it, ok := itemsByID[coverMetaID]; ok {
			coverFile = path.Base(strings.TrimSpace(it.Href))
		}
	}
	if coverFile == "" {
		for _, it := range doc.Manifest.Items {
			low := strings.ToLower(it.ID + " " + it.Href)
			if strings.Contains(low, "cover") && isImagePath(it.Href) {
				coverFile = path.Base(strings.TrimSpace(it.Href))
				break
			}
		}
	}
	if coverFile == "" {
		for _, ref := range doc.Guide.Refs {
			if strings.EqualFold(strings.TrimSpace(ref.Type), "cover") && isImagePath(ref.Href) {
				coverFile = path.Base(strings.TrimSpace(ref.Href))
				break
			}
		}
	}
	return opfParsed{
		Metadata:   meta,
		AuthorSort: authorSort,
		UUID:       uuidVal,
		CoverFile:  coverFile,
	}, nil
}

func isImagePath(href string) bool {
	switch strings.ToLower(path.Ext(href)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp":
		return true
	}
	return false
}
