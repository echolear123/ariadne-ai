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
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/model"
	"ariadne/ebook-core/internal/plugin"
	"ariadne/ebook-core/internal/textnorm"
)

type epubContainer struct {
	Rootfiles []struct {
		FullPath  string `xml:"full-path,attr"`
		MediaType string `xml:"media-type,attr"`
	} `xml:"rootfiles>rootfile"`
}

type opfCreator struct {
	ID     string `xml:"id,attr"`
	Name   string `xml:",chardata"`
	Role   string `xml:"role,attr"`
	FileAs string `xml:"file-as,attr"`
}

type opfIdentifier struct {
	Value  string `xml:",chardata"`
	ID     string `xml:"id,attr"`
	Scheme string `xml:"scheme,attr"`
}

type opfMeta struct {
	ID       string `xml:"id,attr"`
	Name     string `xml:"name,attr"`
	Content  string `xml:"content,attr"`
	Property string `xml:"property,attr"`
	Refines  string `xml:"refines,attr"`
	Value    string `xml:",chardata"`
}

type opfMetadata struct {
	Titles       []string        `xml:"title"`
	Creators     []opfCreator    `xml:"creator"`
	Languages    []string        `xml:"language"`
	Publishers   []string        `xml:"publisher"`
	Dates        []string        `xml:"date"`
	Identifiers  []opfIdentifier `xml:"identifier"`
	Descriptions []string        `xml:"description"`
	Subjects     []string        `xml:"subject"`
	Metas        []opfMeta       `xml:"meta"`
}

type opfItem struct {
	ID         string `xml:"id,attr"`
	Href       string `xml:"href,attr"`
	MediaType  string `xml:"media-type,attr"`
	Properties string `xml:"properties,attr"`
}

type opfItemRef struct {
	IDRef  string `xml:"idref,attr"`
	Linear string `xml:"linear,attr"`
}

type opfGuideRef struct {
	Type  string `xml:"type,attr"`
	Title string `xml:"title,attr"`
	Href  string `xml:"href,attr"`
}

type opfDocument struct {
	Metadata opfMetadata `xml:"metadata"`
	Manifest struct {
		Items []opfItem `xml:"item"`
	} `xml:"manifest"`
	Spine struct {
		Toc   string       `xml:"toc,attr"`
		Items []opfItemRef `xml:"itemref"`
	} `xml:"spine"`
	Guide struct {
		Refs []opfGuideRef `xml:"reference"`
	} `xml:"guide"`
}

type ncxDocument struct {
	NavMap struct {
		Points []ncxPoint `xml:"navPoint"`
	} `xml:"navMap"`
}

type ncxPoint struct {
	ID    string `xml:"id,attr"`
	Label struct {
		Text string `xml:"text"`
	} `xml:"navLabel"`
	Content struct {
		Src string `xml:"src,attr"`
	} `xml:"content"`
	Children []ncxPoint `xml:"navPoint"`
}

type epubManifestEntry struct {
	ID         string
	ZipPath    string
	Href       string
	MediaType  string
	Properties []string
}

type epubArchive struct {
	entries map[string]*zip.File
}

func openEPUBArchive(src plugin.Source) (*epubArchive, error) {
	zr, err := zip.NewReader(src, src.Size())
	if err != nil {
		return nil, apperr.ParseFailed("invalid EPUB container: "+err.Error(), map[string]any{"path": src.Name()})
	}
	entries := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		name := strings.TrimPrefix(strings.ReplaceAll(f.Name, "\\", "/"), "/")
		if name == "" || strings.HasSuffix(name, "/") {
			continue
		}
		clean := path.Clean(name)
		if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
			continue
		}
		if _, exists := entries[clean]; !exists {
			entries[clean] = f
		}
	}
	return &epubArchive{entries: entries}, nil
}

func (a *epubArchive) read(name string) ([]byte, error) {
	f, ok := a.entries[name]
	if !ok {
		return nil, apperr.ParseFailed("EPUB entry not found", map[string]any{"entry": name})
	}
	rc, err := f.Open()
	if err != nil {
		return nil, apperr.ParseFailed("failed to open EPUB entry", map[string]any{"entry": name, "error": err.Error()})
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		return nil, apperr.ParseFailed("failed to read EPUB entry", map[string]any{"entry": name, "error": err.Error()})
	}
	return data, nil
}

func (a *epubArchive) readText(name string) (string, bool) {
	f, ok := a.entries[name]
	if !ok {
		return "", false
	}
	rc, err := f.Open()
	if err != nil {
		return "", false
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		return "", false
	}
	return string(data), true
}

func unmarshalXML(data []byte, v any) error {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.CharsetReader = charset.NewReaderLabel
	return dec.Decode(v)
}

// resolveZipHref 解析相对 href 为 zip 内规范路径，并返回 fragment/query。
func resolveZipHref(baseDir, href string) (zipPath, fragment, rawQuery string, ok bool) {
	raw := strings.TrimSpace(href)
	if raw == "" {
		return "", "", "", false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "" || u.Host != "" {
		return "", "", "", false
	}
	p, err := url.PathUnescape(u.Path)
	if err != nil {
		p = u.Path
	}
	joined := path.Clean(path.Join(baseDir, p))
	if joined == "." {
		return baseDir, u.Fragment, u.RawQuery, baseDir != ""
	}
	if joined == ".." || strings.HasPrefix(joined, "../") || strings.HasPrefix(joined, "/") {
		return "", "", "", false
	}
	return joined, u.Fragment, u.RawQuery, true
}

func opfRel(zipPath, opfDir string) (string, bool) {
	if zipPath == "" {
		return "", false
	}
	if opfDir == "" {
		return zipPath, true
	}
	prefix := strings.TrimSuffix(opfDir, "/") + "/"
	if !strings.HasPrefix(zipPath, prefix) {
		return "", false
	}
	return strings.TrimPrefix(zipPath, prefix), true
}

func firstNonEmpty(values []string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func hasProperty(props []string, want string) bool {
	for _, p := range props {
		if p == want {
			return true
		}
	}
	return false
}

// normalizeIdentifier 解析 dc:identifier 的 scheme/urn 前缀。
func normalizeIdentifier(scheme, value string) (typ, val string) {
	v := strings.TrimSpace(value)
	lower := strings.ToLower(v)
	sch := strings.ToLower(strings.TrimSpace(scheme))
	if sch == "isbn" || strings.HasPrefix(lower, "urn:isbn:") || strings.HasPrefix(lower, "isbn:") {
		if isbn, ok := textnorm.NormalizeISBN(v); ok {
			return "isbn", isbn
		}
		return "isbn", v
	}
	if strings.HasPrefix(lower, "urn:") {
		rest := v[4:]
		if i := strings.Index(rest, ":"); i > 0 {
			return strings.ToLower(rest[:i]), strings.TrimSpace(rest[i+1:])
		}
	}
	if sch != "" {
		return sch, v
	}
	if isbn, ok := textnorm.NormalizeISBN(v); ok {
		return "isbn", isbn
	}
	return "", ""
}

// decodeEPUB 解析 EPUB 2/3 为 OEBBook。
func decodeEPUB(ctx context.Context, src plugin.Source) (model.Book, error) {
	if err := ctx.Err(); err != nil {
		return model.Book{}, apperr.IO("decode canceled", map[string]any{"error": err.Error()})
	}
	archive, err := openEPUBArchive(src)
	if err != nil {
		return model.Book{}, err
	}
	if enc, ok := archive.readText("META-INF/encryption.xml"); ok {
		low := strings.ToLower(enc)
		if strings.Contains(low, "encrypteddata") && (strings.Contains(low, "xhtml") || strings.Contains(low, "text/html") || strings.Contains(low, ".opf")) {
			return model.Book{}, apperr.UnsupportedFormat("encrypted EPUB is not supported", map[string]any{"path": src.Name()})
		}
	}

	containerBytes, err := archive.read("META-INF/container.xml")
	if err != nil {
		return model.Book{}, err
	}
	var container epubContainer
	if err := unmarshalXML(containerBytes, &container); err != nil {
		return model.Book{}, apperr.ParseFailed("invalid META-INF/container.xml", map[string]any{"error": err.Error()})
	}
	opfPath := ""
	for _, rf := range container.Rootfiles {
		p := strings.TrimPrefix(path.Clean(strings.ReplaceAll(rf.FullPath, "\\", "/")), "/")
		if p != "" && p != "." {
			if opfPath == "" || strings.EqualFold(rf.MediaType, "application/oebps-package+xml") {
				opfPath = p
			}
			if strings.EqualFold(rf.MediaType, "application/oebps-package+xml") {
				break
			}
		}
	}
	if opfPath == "" {
		return model.Book{}, apperr.ParseFailed("EPUB container has no rootfile", nil)
	}
	opfBytes, err := archive.read(opfPath)
	if err != nil {
		return model.Book{}, err
	}
	var opf opfDocument
	if err := unmarshalXML(opfBytes, &opf); err != nil {
		return model.Book{}, apperr.ParseFailed("invalid OPF document", map[string]any{"error": err.Error(), "opf": opfPath})
	}
	opfDir := path.Dir(opfPath)
	if opfDir == "." {
		opfDir = ""
	}

	// manifest
	entries := make([]epubManifestEntry, 0, len(opf.Manifest.Items))
	byID := map[string]epubManifestEntry{}
	byZip := map[string]epubManifestEntry{}
	for _, item := range opf.Manifest.Items {
		id := strings.TrimSpace(item.ID)
		if id == "" {
			continue
		}
		zipPath, _, _, ok := resolveZipHref(opfDir, item.Href)
		if !ok {
			continue
		}
		rel, ok := opfRel(zipPath, opfDir)
		if !ok {
			continue
		}
		mt := strings.TrimSpace(item.MediaType)
		if mt == "" {
			mt = guessMediaType(rel)
		}
		entry := epubManifestEntry{
			ID:         id,
			ZipPath:    zipPath,
			Href:       rel,
			MediaType:  mt,
			Properties: strings.Fields(item.Properties),
		}
		entries = append(entries, entry)
		byID[id] = entry
		byZip[zipPath] = entry
	}

	// metadata
	meta := model.Metadata{
		Title:       firstNonEmpty(opf.Metadata.Titles),
		Authors:     []model.Author{},
		Tags:        textnorm.NormalizeTags(opf.Metadata.Subjects),
		Identifiers: map[string]string{},
		Custom:      map[string]any{},
		Series:      nil,
		Rating:      0,
	}
	if title := strings.TrimSpace(meta.Title); title == "" {
		meta.Title = strings.TrimSpace(textnorm.FileNameStem(src.Name()))
	}
	if meta.Title == "" {
		meta.Title = "未命名"
	}
	meta.Publisher = firstNonEmpty(opf.Metadata.Publishers)
	if len(opf.Metadata.Languages) > 0 {
		meta.Language = textnorm.NormalizeLanguage(firstNonEmpty(opf.Metadata.Languages))
	}
	if d := firstNonEmpty(opf.Metadata.Dates); d != "" {
		if iso, ok := textnorm.NormalizeDate(d); ok {
			meta.Pubdate = iso
		}
	}
	if desc := firstNonEmpty(opf.Metadata.Descriptions); desc != "" {
		if strings.ContainsAny(desc, "<>") {
			meta.Comments = TextFromHTMLFragment(desc)
		} else {
			meta.Comments = desc
		}
	}

	// OPF3 refines: id -> property -> value
	refines := map[string]map[string]string{}
	for _, m := range opf.Metadata.Metas {
		if strings.TrimSpace(m.Refines) == "" {
			continue
		}
		id := strings.TrimPrefix(strings.TrimSpace(m.Refines), "#")
		prop := strings.TrimSpace(m.Property)
		if id == "" || prop == "" {
			continue
		}
		if refines[id] == nil {
			refines[id] = map[string]string{}
		}
		refines[id][prop] = strings.TrimSpace(m.Value)
	}
	for _, c := range opf.Metadata.Creators {
		name := strings.TrimSpace(c.Name)
		if name == "" {
			continue
		}
		role := strings.ToLower(strings.TrimSpace(c.Role))
		fileAs := strings.TrimSpace(c.FileAs)
		if r := refines[strings.TrimSpace(c.ID)]; r != nil {
			if v := strings.ToLower(r["role"]); v != "" {
				role = v
			}
			if v := r["file-as"]; v != "" {
				fileAs = v
			}
		}
		if role != "" && role != "aut" {
			continue
		}
		meta.Authors = append(meta.Authors, model.Author{Name: name, Sort: fileAs})
	}
	for _, ident := range opf.Metadata.Identifiers {
		typ, val := normalizeIdentifier(ident.Scheme, ident.Value)
		if typ == "" || val == "" {
			continue
		}
		if typ == "isbn" {
			if _, exists := meta.Identifiers["isbn"]; !exists {
				meta.Identifiers["isbn"] = val
				if isbn, ok := textnorm.NormalizeISBN(val); ok {
					meta.ISBN = isbn
					meta.Identifiers["isbn"] = isbn
				}
			}
			continue
		}
		if _, exists := meta.Identifiers[typ]; !exists {
			meta.Identifiers[typ] = val
		}
	}
	var seriesName string
	var seriesIndex float64 = 1.0
	coverMetaID := ""
	for _, m := range opf.Metadata.Metas {
		name := strings.ToLower(strings.TrimSpace(m.Name))
		content := strings.TrimSpace(m.Content)
		switch name {
		case "cover":
			if content != "" {
				coverMetaID = content
			}
		case "calibre:series":
			if seriesName == "" {
				seriesName = content
			}
		case "calibre:series_index":
			if f, err := strconv.ParseFloat(content, 64); err == nil {
				seriesIndex = f
			}
		case "calibre:title_sort":
			if meta.TitleSort == "" {
				meta.TitleSort = content
			}
		case "rating", "calibre:rating":
			if n, err := strconv.Atoi(content); err == nil {
				if n > 5 && n <= 10 {
					n = n / 2
				}
				if n >= 0 && n <= 5 {
					meta.Rating = n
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

	// guide
	guide := make([]model.GuideRef, 0, len(opf.Guide.Refs))
	for _, ref := range opf.Guide.Refs {
		zipPath, frag, _, ok := resolveZipHref(opfDir, ref.Href)
		if !ok {
			continue
		}
		rel, ok := opfRel(zipPath, opfDir)
		if !ok {
			continue
		}
		if frag != "" {
			rel += "#" + frag
		}
		guide = append(guide, model.GuideRef{Type: strings.TrimSpace(ref.Type), Title: strings.TrimSpace(ref.Title), Href: rel})
	}

	// resources（实际存在的 manifest 项）
	resources := make([]model.Resource, 0, len(entries))
	seenHref := map[string]bool{}
	for _, entry := range entries {
		if seenHref[entry.Href] {
			continue
		}
		f, ok := archive.entries[entry.ZipPath]
		if !ok {
			continue
		}
		size, sum, err := zipEntrySizeHash(f)
		if err != nil {
			continue
		}
		seenHref[entry.Href] = true
		resources = append(resources, model.Resource{
			Href:      entry.Href,
			MediaType: entry.MediaType,
			Size:      size,
			SHA256:    sum,
		})
	}

	// cover
	coverEntry, coverFound := findEPUBCover(archive, entries, byID, byZip, guide, coverMetaID, opfDir)
	var cover *model.Cover
	var coverData []byte
	if coverFound {
		if data, err := archive.read(coverEntry.ZipPath); err == nil && len(data) > 0 {
			mt := strings.TrimSpace(coverEntry.MediaType)
			if mt == "" || !strings.HasPrefix(mt, "image/") {
				mt = http.DetectContentType(data)
			}
			cover = &model.Cover{Href: coverEntry.Href, MediaType: mt}
			coverData = data
		}
	}

	// spine + chapters
	spine := make([]model.SpineItem, 0, len(opf.Spine.Items))
	chapterHrefs := make([]string, 0, len(opf.Spine.Items))
	chapterIDs := make([]string, 0, len(opf.Spine.Items))
	type extractedChapter struct {
		extract BodyExtraction
	}
	extracted := make([]extractedChapter, 0, len(opf.Spine.Items))
	usedIDs := map[string]int{}
	for _, ref := range opf.Spine.Items {
		entry, ok := byID[strings.TrimSpace(ref.IDRef)]
		if !ok {
			continue
		}
		mt := strings.ToLower(entry.MediaType)
		if mt != "" && !strings.Contains(mt, "html") && !strings.Contains(mt, "xml") {
			continue
		}
		data, err := archive.read(entry.ZipPath)
		if err != nil {
			return model.Book{}, err
		}
		ext := ExtractXHTMLBody(data)
		linear := !strings.EqualFold(strings.TrimSpace(ref.Linear), "no")
		chID := entry.ID
		if chID == "" {
			chID = fmt.Sprintf("c%d", len(chapterIDs))
		}
		if n := usedIDs[chID]; n > 0 {
			chID = fmt.Sprintf("%s_%d", chID, n)
		}
		usedIDs[chID]++
		spine = append(spine, model.SpineItem{IDRef: chID, Linear: linear})
		chapterIDs = append(chapterIDs, chID)
		chapterHrefs = append(chapterHrefs, entry.Href)
		extracted = append(extracted, extractedChapter{extract: ext})
	}

	// TOC
	toc := parseEPUBTOC(archive, entries, byID, opf.Spine.Toc, opfDir)
	tocTitles := map[string]string{}
	var collectTitles func([]model.TOCNode)
	collectTitles = func(nodes []model.TOCNode) {
		for _, n := range nodes {
			if h := strings.TrimSpace(n.Href); h != "" {
				p := strings.SplitN(h, "#", 2)[0]
				if p != "" && tocTitles[p] == "" {
					tocTitles[p] = strings.TrimSpace(n.Title)
				}
			}
			collectTitles(n.Children)
		}
	}
	collectTitles(toc)

	chapters := make([]model.Chapter, 0, len(extracted))
	for i, ex := range extracted {
		title := tocTitles[chapterHrefs[i]]
		if title == "" {
			title = strings.TrimSpace(ex.extract.Heading)
		}
		if title == "" {
			title = fmt.Sprintf("第 %d 章", i+1)
		}
		chapters = append(chapters, model.Chapter{
			ID:      chapterIDs[i],
			Title:   truncateRunes(title, 120),
			Href:    chapterHrefs[i],
			CFIBase: fmt.Sprintf("epubcfi(/6/%d[%s]!/4)", 4+2*i, chapterIDs[i]),
			HTML:    ex.extract.HTML,
			Text:    ex.extract.Text,
		})
	}
	if len(toc) == 0 {
		toc = make([]model.TOCNode, 0, len(chapters))
		for _, ch := range chapters {
			toc = append(toc, model.TOCNode{ID: ch.ID, Title: ch.Title, Href: ch.Href, Children: []model.TOCNode{}})
		}
	}

	manifest := make([]model.ManifestItem, 0, len(entries))
	for _, e := range entries {
		manifest = append(manifest, model.ManifestItem{
			ID:         e.ID,
			Href:       e.Href,
			MediaType:  e.MediaType,
			Properties: e.Properties,
		})
	}

	book := model.Book{
		Metadata:     meta,
		Manifest:     manifest,
		Spine:        spine,
		TOC:          toc,
		Guide:        guide,
		Resources:    resources,
		SourceFormat: "EPUB",
		Cover:        cover,
		Chapters:     chapters,
		CoverData:    coverData,
	}
	return model.NormalizeCollections(book), nil
}

func truncateRunes(s string, max int) string {
	rs := []rune(s)
	if len(rs) <= max {
		return s
	}
	return string(rs[:max])
}

func zipEntrySizeHash(f *zip.File) (int64, string, error) {
	rc, err := f.Open()
	if err != nil {
		return 0, "", err
	}
	defer rc.Close()
	h := sha256.New()
	n, err := io.Copy(h, rc)
	if err != nil {
		return 0, "", err
	}
	return n, hex.EncodeToString(h.Sum(nil)), nil
}

func findEPUBCover(archive *epubArchive, entries []epubManifestEntry, byID, byZip map[string]epubManifestEntry, guide []model.GuideRef, coverMetaID, opfDir string) (epubManifestEntry, bool) {
	isImage := func(e epubManifestEntry) bool {
		mt := strings.ToLower(e.MediaType)
		if strings.HasPrefix(mt, "image/") {
			return true
		}
		switch strings.ToLower(path.Ext(e.Href)) {
		case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".bmp", ".svg":
			return true
		}
		return false
	}
	readCOVERFromXHTML := func(entry epubManifestEntry) (epubManifestEntry, bool) {
		data, err := archive.read(entry.ZipPath)
		if err != nil {
			return epubManifestEntry{}, false
		}
		doc, err := html.Parse(bytes.NewReader(data))
		if err != nil {
			return epubManifestEntry{}, false
		}
		imgSrc := ""
		var walk func(*html.Node)
		walk = func(n *html.Node) {
			if imgSrc != "" || n.Type != html.ElementNode {
				if n.Type == html.ElementNode {
					for c := n.FirstChild; c != nil; c = c.NextSibling {
						walk(c)
					}
				}
				return
			}
			if strings.EqualFold(n.Data, "img") {
				for _, a := range n.Attr {
					if strings.EqualFold(a.Key, "src") && strings.TrimSpace(a.Val) != "" {
						imgSrc = strings.TrimSpace(a.Val)
						return
					}
				}
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
		}
		walk(doc)
		if imgSrc == "" {
			return epubManifestEntry{}, false
		}
		baseDir := path.Dir(entry.ZipPath)
		if baseDir == "." {
			baseDir = ""
		}
		zipPath, _, _, ok := resolveZipHref(baseDir, imgSrc)
		if !ok {
			return epubManifestEntry{}, false
		}
		if e, ok := byZip[zipPath]; ok && isImage(e) {
			return e, true
		}
		return epubManifestEntry{}, false
	}

	// 1) meta name="cover" content=id
	if coverMetaID != "" {
		if e, ok := byID[coverMetaID]; ok {
			if isImage(e) {
				if _, exists := archive.entries[e.ZipPath]; exists {
					return e, true
				}
			} else if x, ok := readCOVERFromXHTML(e); ok {
				return x, true
			}
		}
	}
	// 2) manifest properties cover-image
	for _, e := range entries {
		if hasProperty(e.Properties, "cover-image") && isImage(e) {
			if _, exists := archive.entries[e.ZipPath]; exists {
				return e, true
			}
		}
	}
	// 3) guide cover
	for _, g := range guide {
		if !strings.EqualFold(strings.TrimSpace(g.Type), "cover") {
			continue
		}
		hrefPath := strings.SplitN(g.Href, "#", 2)[0]
		zipPath, _, _, ok := resolveZipHref(opfDir, hrefPath)
		if !ok {
			continue
		}
		if e, ok := byZip[zipPath]; ok {
			if isImage(e) {
				return e, true
			}
			if x, ok := readCOVERFromXHTML(e); ok {
				return x, true
			}
		}
	}
	// 4) 文件名/ID 含 cover 的图片
	for _, e := range entries {
		if !isImage(e) {
			continue
		}
		low := strings.ToLower(e.ID + " " + e.Href)
		if strings.Contains(low, "cover") {
			if _, exists := archive.entries[e.ZipPath]; exists {
				return e, true
			}
		}
	}
	return epubManifestEntry{}, false
}

func parseEPUBTOC(archive *epubArchive, entries []epubManifestEntry, byID map[string]epubManifestEntry, spineTocID, opfDir string) []model.TOCNode {
	// EPUB3 nav
	var navEntry *epubManifestEntry
	for i := range entries {
		if hasProperty(entries[i].Properties, "nav") {
			e := entries[i]
			navEntry = &e
			break
		}
	}
	if navEntry != nil {
		if data, err := archive.read(navEntry.ZipPath); err == nil {
			baseDir := path.Dir(navEntry.ZipPath)
			if baseDir == "." {
				baseDir = ""
			}
			if nodes := parseNavHTML(data, baseDir, opfDir); len(nodes) > 0 {
				return nodes
			}
		}
	}
	// EPUB2 NCX
	var ncxEntry *epubManifestEntry
	if id := strings.TrimSpace(spineTocID); id != "" {
		if e, ok := byID[id]; ok {
			ncxEntry = &e
		}
	}
	if ncxEntry == nil {
		for i := range entries {
			if strings.EqualFold(strings.TrimSpace(entries[i].MediaType), "application/x-dtbncx+xml") {
				e := entries[i]
				ncxEntry = &e
				break
			}
		}
	}
	if ncxEntry != nil {
		if data, err := archive.read(ncxEntry.ZipPath); err == nil {
			var ncx ncxDocument
			if err := unmarshalXML(data, &ncx); err == nil {
				baseDir := path.Dir(ncxEntry.ZipPath)
				if baseDir == "." {
					baseDir = ""
				}
				nodes := make([]model.TOCNode, 0, len(ncx.NavMap.Points))
				for _, pt := range ncx.NavMap.Points {
					if node, ok := convertNCXPoint(pt, baseDir, opfDir); ok {
						nodes = append(nodes, node)
					}
				}
				if len(nodes) > 0 {
					return nodes
				}
			}
		}
	}
	return []model.TOCNode{}
}

func convertNCXPoint(pt ncxPoint, baseDir, opfDir string) (model.TOCNode, bool) {
	href := ""
	if zipPath, frag, _, ok := resolveZipHref(baseDir, pt.Content.Src); ok {
		if rel, ok := opfRel(zipPath, opfDir); ok {
			href = rel
			if frag != "" {
				href += "#" + frag
			}
		}
	}
	title := strings.TrimSpace(pt.Label.Text)
	if title == "" && href == "" {
		return model.TOCNode{}, false
	}
	children := make([]model.TOCNode, 0, len(pt.Children))
	for _, c := range pt.Children {
		if child, ok := convertNCXPoint(c, baseDir, opfDir); ok {
			children = append(children, child)
		}
	}
	return model.TOCNode{ID: strings.TrimSpace(pt.ID), Title: title, Href: href, Children: children}, true
}

func parseNavHTML(data []byte, baseDir, opfDir string) []model.TOCNode {
	doc, err := html.Parse(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	var nav, fallbackNav *html.Node
	var findNav func(*html.Node)
	findNav = func(n *html.Node) {
		if n.Type == html.ElementNode && strings.EqualFold(n.Data, "nav") {
			isTOC := false
			for _, a := range n.Attr {
				key := strings.ToLower(a.Key)
				if key == "epub:type" && strings.Contains(strings.ToLower(a.Val), "toc") {
					isTOC = true
				}
				if key == "type" && strings.Contains(strings.ToLower(a.Val), "toc") {
					isTOC = true
				}
			}
			if isTOC && nav == nil {
				nav = n
			} else if fallbackNav == nil {
				fallbackNav = n
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			findNav(c)
		}
	}
	findNav(doc)
	if nav == nil {
		nav = fallbackNav
	}
	if nav == nil {
		return nil
	}
	ol := findFirstDescendant(nav, "ol")
	if ol == nil {
		return nil
	}
	return parseNavOL(ol, baseDir, opfDir)
}

func findFirstDescendant(n *html.Node, tag string) *html.Node {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && strings.EqualFold(c.Data, tag) {
			return c
		}
		if found := findFirstDescendant(c, tag); found != nil {
			return found
		}
	}
	return nil
}

func parseNavOL(ol *html.Node, baseDir, opfDir string) []model.TOCNode {
	nodes := make([]model.TOCNode, 0)
	for li := ol.FirstChild; li != nil; li = li.NextSibling {
		if li.Type != html.ElementNode || !strings.EqualFold(li.Data, "li") {
			continue
		}
		var anchor *html.Node
		for c := li.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.ElementNode && strings.EqualFold(c.Data, "a") {
				anchor = c
				break
			}
		}
		if anchor == nil {
			anchor = findFirstDescendant(li, "a")
		}
		if anchor == nil {
			// 可能直接是 span + 嵌套 ol
			if span := findFirstDescendant(li, "span"); span != nil {
				children := []model.TOCNode{}
				if childOL := findFirstDescendant(li, "ol"); childOL != nil {
					children = parseNavOL(childOL, baseDir, opfDir)
				}
				title := singleLineText(span)
				if title != "" || len(children) > 0 {
					nodes = append(nodes, model.TOCNode{Title: title, Href: "", Children: children})
				}
			}
			continue
		}
		title := strings.TrimSpace(singleLineText(anchor))
		href := ""
		for _, a := range anchor.Attr {
			if strings.EqualFold(a.Key, "href") {
				if zipPath, frag, _, ok := resolveZipHref(baseDir, a.Val); ok {
					if rel, ok := opfRel(zipPath, opfDir); ok {
						href = rel
						if frag != "" {
							href += "#" + frag
						}
					}
				}
				break
			}
		}
		children := make([]model.TOCNode, 0)
		if childOL := findChildElement(li, "ol"); childOL != nil {
			children = parseNavOL(childOL, baseDir, opfDir)
		}
		if title != "" || href != "" || len(children) > 0 {
			nodes = append(nodes, model.TOCNode{Title: title, Href: href, Children: children})
		}
	}
	return nodes
}

func findChildElement(n *html.Node, tag string) *html.Node {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && strings.EqualFold(c.Data, tag) {
			return c
		}
	}
	return nil
}

// extractEPUBResource 从 EPUB 容器中解出单个资源。
func extractEPUBResource(ctx context.Context, src plugin.Source, href string) (plugin.ExtractedResource, error) {
	if err := ctx.Err(); err != nil {
		return plugin.ExtractedResource{}, apperr.IO("extract canceled", map[string]any{"error": err.Error()})
	}
	if href == "" || strings.Contains(href, "\\") {
		return plugin.ExtractedResource{}, apperr.NotFound("resource not found", map[string]any{"href": href})
	}
	clean := path.Clean(href)
	if clean != href || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
		return plugin.ExtractedResource{}, apperr.NotFound("resource not found", map[string]any{"href": href})
	}
	archive, err := openEPUBArchive(src)
	if err != nil {
		return plugin.ExtractedResource{}, err
	}
	// href 是相对 OPF 目录的路径，需要结合 container.xml 定位实际 zip 路径。
	opfPath := ""
	if containerBytes, err := archive.read("META-INF/container.xml"); err == nil {
		var container epubContainer
		if unmarshalXML(containerBytes, &container) == nil {
			for _, rf := range container.Rootfiles {
				p := strings.TrimPrefix(path.Clean(strings.ReplaceAll(rf.FullPath, "\\", "/")), "/")
				if p != "" && p != "." {
					opfPath = p
					if strings.EqualFold(rf.MediaType, "application/oebps-package+xml") {
						break
					}
				}
			}
		}
	}
	zipPath := clean
	if opfPath != "" {
		opfDir := path.Dir(opfPath)
		if opfDir == "." {
			opfDir = ""
		}
		if opfDir != "" {
			zipPath = path.Join(opfDir, clean)
		}
	}
	data, err := archive.read(zipPath)
	if err != nil {
		return plugin.ExtractedResource{}, apperr.NotFound("resource not found", map[string]any{"href": href})
	}
	return plugin.ExtractedResource{Data: data, MediaType: guessMediaType(clean)}, nil
}

func guessMediaType(name string) string {
	ext := strings.ToLower(path.Ext(name))
	switch ext {
	case ".xhtml":
		return "application/xhtml+xml"
	case ".html", ".htm":
		return "text/html"
	case ".css":
		return "text/css"
	case ".js":
		return "application/javascript"
	case ".json":
		return "application/json"
	case ".svg":
		return "image/svg+xml"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".woff":
		return "font/woff"
	case ".woff2":
		return "font/woff2"
	case ".ttf":
		return "font/ttf"
	case ".otf":
		return "font/otf"
	case ".ncx":
		return "application/x-dtbncx+xml"
	}
	if mt := mime.TypeByExtension(ext); mt != "" {
		return mt
	}
	return "application/octet-stream"
}
