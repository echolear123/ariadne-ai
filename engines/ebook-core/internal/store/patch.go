package store

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/model"
	"ariadne/ebook-core/internal/textnorm"
)

// MetadataPatch 是 update-metadata / import 覆盖字段的原始 JSON 集合。
type MetadataPatch map[string]json.RawMessage

var allowedPatchFields = map[string]bool{
	"title": true, "title_sort": true, "authors": true, "author_sort": true,
	"tags": true, "series": true, "publisher": true, "pubdate": true,
	"language": true, "languages": true, "isbn": true, "rating": true,
	"comments": true, "identifiers": true, "custom": true,
}

func isJSONNull(raw json.RawMessage) bool {
	return strings.TrimSpace(string(raw)) == "null"
}

func decodeStringField(key string, raw json.RawMessage) (string, error) {
	if isJSONNull(raw) {
		return "", nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", apperr.Invalid(fmt.Sprintf("field %q must be a string", key), map[string]any{"field": key})
	}
	return s, nil
}

func decodeStringListField(key string, raw json.RawMessage) ([]string, error) {
	if isJSONNull(raw) {
		return []string{}, nil
	}
	var list []string
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, apperr.Invalid(fmt.Sprintf("field %q must be an array of strings", key), map[string]any{"field": key})
	}
	return list, nil
}

func cloneDetail(d model.BookDetail) model.BookDetail {
	out := d
	out.Authors = append([]string(nil), d.Authors...)
	out.Tags = append([]string(nil), d.Tags...)
	out.Formats = append([]string(nil), d.Formats...)
	out.FormatFiles = append([]model.FormatFile(nil), d.FormatFiles...)
	if d.Series != nil {
		s := *d.Series
		out.Series = &s
	}
	out.Identifiers = make(map[string]string, len(d.Identifiers))
	for k, v := range d.Identifiers {
		out.Identifiers[k] = v
	}
	out.Custom = make(map[string]any, len(d.Custom))
	for k, v := range d.Custom {
		out.Custom[k] = v
	}
	return out
}

func normalizeWhitespace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// normalizeDetail 对书目详情做统一归一化与一致性校验。
func normalizeDetail(d *model.BookDetail) error {
	d.Title = strings.TrimSpace(d.Title)
	if d.Title == "" {
		return apperr.Invalid("title must not be empty", nil)
	}
	d.TitleSort = strings.TrimSpace(d.TitleSort)
	if d.TitleSort == "" {
		d.TitleSort = textnorm.TitleSort(d.Title)
	}
	if d.TitleSort == "" {
		d.TitleSort = d.Title
	}
	// 作者
	names := make([]string, 0, len(d.Authors))
	for _, a := range d.Authors {
		if v := normalizeWhitespace(a); v != "" {
			names = append(names, v)
		}
	}
	d.Authors = textnorm.NormalizeNames(names)
	d.AuthorSort = strings.TrimSpace(d.AuthorSort)
	if d.AuthorSort == "" {
		d.AuthorSort = textnorm.CombineAuthorSort(d.Authors)
	}
	d.Tags = textnorm.NormalizeTags(d.Tags)
	d.Publisher = strings.TrimSpace(d.Publisher)
	if strings.TrimSpace(d.Pubdate) == "" {
		d.Pubdate = ""
	} else if iso, ok := textnorm.NormalizeDate(d.Pubdate); ok {
		d.Pubdate = iso
	} else {
		return apperr.Invalid("invalid pubdate", map[string]any{"pubdate": d.Pubdate})
	}
	d.Language = textnorm.NormalizeLanguage(d.Language)
	if d.Series != nil {
		d.Series.Name = strings.TrimSpace(d.Series.Name)
		if d.Series.Name == "" {
			d.Series = nil
		} else if d.Series.Index == 0 {
			d.Series.Index = 1.0
		}
	}
	if d.Rating < 0 || d.Rating > 5 {
		return apperr.Invalid("rating must be between 0 and 5", map[string]any{"rating": d.Rating})
	}
	// 标识符归一化
	ids := make(map[string]string, len(d.Identifiers))
	for k, v := range d.Identifiers {
		typ := strings.ToLower(strings.TrimSpace(k))
		val := strings.TrimSpace(v)
		if typ == "" || val == "" {
			continue
		}
		if typ == "isbn" {
			norm, ok := textnorm.NormalizeISBN(val)
			if !ok {
				continue
			}
			val = norm
		}
		ids[typ] = val
	}
	d.ISBN = strings.TrimSpace(d.ISBN)
	if d.ISBN != "" {
		norm, ok := textnorm.NormalizeISBN(d.ISBN)
		if !ok {
			return apperr.Invalid("invalid isbn", map[string]any{"isbn": d.ISBN})
		}
		d.ISBN = norm
		ids["isbn"] = norm
	} else if v, ok := ids["isbn"]; ok {
		d.ISBN = v
	}
	d.Identifiers = ids
	d.Comments = strings.TrimSpace(d.Comments)
	if d.Custom == nil {
		d.Custom = map[string]any{}
	}
	if len(d.Custom) > 0 {
		return apperr.Invalid("custom columns are not supported in this version", map[string]any{"custom": d.Custom})
	}
	if d.Authors == nil {
		d.Authors = []string{}
	}
	if d.Tags == nil {
		d.Tags = []string{}
	}
	if d.Formats == nil {
		d.Formats = []string{}
	}
	if d.FormatFiles == nil {
		d.FormatFiles = []model.FormatFile{}
	}
	return nil
}

// applyPatch 应用 update-metadata 的 JSON Merge Patch（不修改入参原始 map）。
func applyPatch(d *model.BookDetail, patch MetadataPatch) error {
	for key := range patch {
		if !allowedPatchFields[key] {
			return apperr.Invalid("unknown metadata field", map[string]any{"field": key})
		}
	}

	titleChanged := false
	titleSortExplicit := false
	if raw, ok := patch["title"]; ok {
		v, err := decodeStringField("title", raw)
		if err != nil {
			return err
		}
		v = strings.TrimSpace(v)
		if v == "" {
			return apperr.Invalid("title must not be empty", map[string]any{"field": "title"})
		}
		d.Title = v
		titleChanged = true
	}
	if raw, ok := patch["title_sort"]; ok {
		v, err := decodeStringField("title_sort", raw)
		if err != nil {
			return err
		}
		v = strings.TrimSpace(v)
		if isJSONNull(raw) || v == "" {
			d.TitleSort = ""
		} else {
			d.TitleSort = v
			titleSortExplicit = true
		}
	}
	if titleChanged && !titleSortExplicit && d.TitleSort == "" {
		d.TitleSort = textnorm.TitleSort(d.Title)
	} else if titleChanged && !titleSortExplicit {
		// title 改变但未显式给出 title_sort 时重新推导
		d.TitleSort = textnorm.TitleSort(d.Title)
	}

	authorsExplicit := false
	if raw, ok := patch["authors"]; ok {
		list, err := decodeStringListField("authors", raw)
		if err != nil {
			return err
		}
		names := make([]string, 0, len(list))
		for _, a := range list {
			if v := normalizeWhitespace(a); v != "" {
				names = append(names, v)
			}
		}
		d.Authors = textnorm.NormalizeNames(names)
		authorsExplicit = true
	}
	authorSortExplicit := false
	if raw, ok := patch["author_sort"]; ok {
		v, err := decodeStringField("author_sort", raw)
		if err != nil {
			return err
		}
		v = strings.TrimSpace(v)
		if isJSONNull(raw) || v == "" {
			d.AuthorSort = textnorm.CombineAuthorSort(d.Authors)
		} else {
			d.AuthorSort = v
			authorSortExplicit = true
		}
	}
	if authorsExplicit && !authorSortExplicit {
		d.AuthorSort = textnorm.CombineAuthorSort(d.Authors)
	}

	if raw, ok := patch["tags"]; ok {
		list, err := decodeStringListField("tags", raw)
		if err != nil {
			return err
		}
		d.Tags = textnorm.NormalizeTags(list)
	}
	if raw, ok := patch["series"]; ok {
		if isJSONNull(raw) {
			d.Series = nil
		} else {
			var obj struct {
				Name  string   `json:"name"`
				Index *float64 `json:"index"`
			}
			if err := json.Unmarshal(raw, &obj); err != nil {
				return apperr.Invalid("series must be an object {name, index}", map[string]any{"field": "series"})
			}
			name := strings.TrimSpace(obj.Name)
			if name == "" {
				d.Series = nil
			} else {
				idx := 1.0
				if obj.Index != nil {
					idx = *obj.Index
				}
				if idx == 0 {
					idx = 1.0
				}
				d.Series = &model.Series{Name: name, Index: idx}
			}
		}
	}
	if raw, ok := patch["publisher"]; ok {
		v, err := decodeStringField("publisher", raw)
		if err != nil {
			return err
		}
		d.Publisher = strings.TrimSpace(v)
	}
	if raw, ok := patch["pubdate"]; ok {
		v, err := decodeStringField("pubdate", raw)
		if err != nil {
			return err
		}
		v = strings.TrimSpace(v)
		if v == "" {
			d.Pubdate = ""
		} else if iso, ok := textnorm.NormalizeDate(v); ok {
			d.Pubdate = iso
		} else {
			return apperr.Invalid("invalid pubdate", map[string]any{"field": "pubdate", "value": v})
		}
	}
	if raw, ok := patch["languages"]; ok {
		list, err := decodeStringListField("languages", raw)
		if err != nil {
			return err
		}
		langs := make([]string, 0, len(list))
		for _, l := range list {
			if code := textnorm.NormalizeLanguage(l); code != "" {
				langs = append(langs, code)
			}
		}
		if len(langs) > 0 {
			d.Language = langs[0]
		} else {
			d.Language = ""
		}
	} else if raw, ok := patch["language"]; ok {
		v, err := decodeStringField("language", raw)
		if err != nil {
			return err
		}
		d.Language = textnorm.NormalizeLanguage(v)
	}
	if raw, ok := patch["rating"]; ok {
		if isJSONNull(raw) {
			d.Rating = 0
		} else {
			var r int
			if err := json.Unmarshal(raw, &r); err != nil {
				return apperr.Invalid("rating must be an integer", map[string]any{"field": "rating"})
			}
			if r < 0 || r > 5 {
				return apperr.Invalid("rating must be between 0 and 5", map[string]any{"field": "rating"})
			}
			d.Rating = r
		}
	}
	if raw, ok := patch["comments"]; ok {
		v, err := decodeStringField("comments", raw)
		if err != nil {
			return err
		}
		d.Comments = strings.TrimSpace(v)
	}

	// isbn 与 identifiers 保持一致
	ids := make(map[string]string, len(d.Identifiers))
	for k, v := range d.Identifiers {
		ids[k] = v
	}
	isbnPresent := false
	isbnVal := d.ISBN
	if raw, ok := patch["isbn"]; ok {
		isbnPresent = true
		v, err := decodeStringField("isbn", raw)
		if err != nil {
			return err
		}
		v = strings.TrimSpace(v)
		if v == "" {
			isbnVal = ""
			delete(ids, "isbn")
		} else {
			norm, ok := textnorm.NormalizeISBN(v)
			if !ok {
				return apperr.Invalid("invalid isbn", map[string]any{"field": "isbn", "value": v})
			}
			isbnVal = norm
			ids["isbn"] = norm
		}
	}
	if raw, ok := patch["identifiers"]; ok {
		if isJSONNull(raw) {
			ids = map[string]string{}
			if !isbnPresent {
				isbnVal = ""
			}
		} else {
			var m map[string]string
			if err := json.Unmarshal(raw, &m); err != nil {
				return apperr.Invalid("identifiers must be an object of string values", map[string]any{"field": "identifiers"})
			}
			ids = map[string]string{}
			for k, v := range m {
				typ := strings.ToLower(strings.TrimSpace(k))
				val := strings.TrimSpace(v)
				if typ == "" || val == "" {
					return apperr.Invalid("identifier type and value must not be empty", map[string]any{"field": "identifiers"})
				}
				if typ == "isbn" {
					norm, ok := textnorm.NormalizeISBN(val)
					if !ok {
						return apperr.Invalid("invalid isbn identifier", map[string]any{"field": "identifiers", "value": val})
					}
					ids["isbn"] = norm
					if !isbnPresent {
						isbnVal = norm
					}
					continue
				}
				ids[typ] = val
			}
			if !isbnPresent {
				if v, ok := ids["isbn"]; ok {
					isbnVal = v
				} else {
					isbnVal = ""
				}
			}
		}
	}
	d.ISBN = isbnVal
	if d.ISBN != "" {
		ids["isbn"] = d.ISBN
	} else {
		delete(ids, "isbn")
	}
	d.Identifiers = ids

	if raw, ok := patch["custom"]; ok {
		if !isJSONNull(raw) {
			var m map[string]json.RawMessage
			if err := json.Unmarshal(raw, &m); err != nil {
				return apperr.Invalid("custom must be an object", map[string]any{"field": "custom"})
			}
			if len(m) > 0 {
				return apperr.Invalid("custom columns are not supported in this version", map[string]any{"field": "custom"})
			}
		}
		d.Custom = map[string]any{}
	}
	return nil
}

func detailFromBook(book model.Book) model.BookDetail {
	meta := book.Metadata
	authors := make([]string, 0, len(meta.Authors))
	authorSortParts := make([]string, 0, len(meta.Authors))
	for _, a := range meta.Authors {
		name := normalizeWhitespace(a.Name)
		if name == "" {
			continue
		}
		authors = append(authors, name)
		sortName := strings.TrimSpace(a.Sort)
		if sortName == "" {
			sortName = textnorm.AuthorSort(name)
		}
		authorSortParts = append(authorSortParts, sortName)
	}
	d := model.BookDetail{
		BookSummary: model.BookSummary{
			Title:      strings.TrimSpace(meta.Title),
			TitleSort:  strings.TrimSpace(meta.TitleSort),
			Authors:    authors,
			AuthorSort: strings.Join(authorSortParts, " & "),
			Tags:       textnorm.NormalizeTags(meta.Tags),
			Publisher:  strings.TrimSpace(meta.Publisher),
			Pubdate:    strings.TrimSpace(meta.Pubdate),
			Language:   textnorm.NormalizeLanguage(meta.Language),
			ISBN:       strings.TrimSpace(meta.ISBN),
			Rating:     meta.Rating,
			Formats:    []string{},
		},
		Identifiers: map[string]string{},
		Comments:    strings.TrimSpace(meta.Comments),
		Custom:      map[string]any{},
		FormatFiles: []model.FormatFile{},
	}
	if meta.Series != nil {
		s := *meta.Series
		d.Series = &s
	}
	for k, v := range meta.Identifiers {
		typ := strings.ToLower(strings.TrimSpace(k))
		val := strings.TrimSpace(v)
		if typ == "" || val == "" {
			continue
		}
		if typ == "isbn" {
			if norm, ok := textnorm.NormalizeISBN(val); ok {
				d.Identifiers["isbn"] = norm
				if d.ISBN == "" {
					d.ISBN = norm
				}
			}
			continue
		}
		d.Identifiers[typ] = val
	}
	if d.ISBN != "" {
		if norm, ok := textnorm.NormalizeISBN(d.ISBN); ok {
			d.ISBN = norm
			d.Identifiers["isbn"] = norm
		} else {
			d.ISBN = ""
		}
	}
	if meta.Pubdate != "" {
		if iso, ok := textnorm.NormalizeDate(meta.Pubdate); ok {
			d.Pubdate = iso
		} else {
			d.Pubdate = ""
		}
	}
	if d.Rating < 0 || d.Rating > 5 {
		d.Rating = 0
	}
	return d
}

func snapshotDetailFields(d model.BookDetail) map[string]any {
	seriesSnap := any(nil)
	if d.Series != nil {
		seriesSnap = map[string]any{"name": d.Series.Name, "index": d.Series.Index}
	}
	return map[string]any{
		"title":       d.Title,
		"title_sort":  d.TitleSort,
		"authors":     append([]string(nil), d.Authors...),
		"author_sort": d.AuthorSort,
		"tags":        append([]string(nil), d.Tags...),
		"series":      seriesSnap,
		"publisher":   d.Publisher,
		"pubdate":     d.Pubdate,
		"language":    d.Language,
		"isbn":        d.ISBN,
		"rating":      d.Rating,
		"comments":    d.Comments,
		"identifiers": cloneStringMap(d.Identifiers),
		"custom":      cloneStringMap(nil),
	}
}

func cloneStringMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

var changedFieldOrder = []string{
	"title", "title_sort", "authors", "author_sort", "tags", "series",
	"publisher", "pubdate", "language", "isbn", "rating", "comments", "identifiers", "custom",
}

func computeChangedFields(before, after model.BookDetail) []string {
	b := snapshotDetailFields(before)
	a := snapshotDetailFields(after)
	out := make([]string, 0)
	for _, field := range changedFieldOrder {
		if !reflect.DeepEqual(b[field], a[field]) {
			out = append(out, field)
		}
	}
	return out
}
