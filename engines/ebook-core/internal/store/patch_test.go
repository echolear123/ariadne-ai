package store

import (
	"encoding/json"
	"testing"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/model"
)

func baseDetailForPatch() model.BookDetail {
	return model.BookDetail{
		BookSummary: model.BookSummary{
			ID: 1, Title: "Old Title", TitleSort: "old title",
			Authors: []string{"Old Author"}, AuthorSort: "Old Author",
			Tags: []string{"old"}, ISBN: "0306406152",
			Rating: 1, Language: "en", Pubdate: "2020-01-01T00:00:00Z",
		},
		Identifiers: map[string]string{"isbn": "0306406152", "google": "g0"},
		Custom:      map[string]any{},
	}
}

func TestApplyPatchTable(t *testing.T) {
	cases := []struct {
		name        string
		patch       string
		wantErrCode string
		check       func(t *testing.T, d model.BookDetail)
	}{
		{
			name:  "title change recomputes title_sort",
			patch: `{"title":"The New Book"}`,
			check: func(t *testing.T, d model.BookDetail) {
				if d.Title != "The New Book" || d.TitleSort != "new book" {
					t.Fatalf("title/title_sort = %q / %q", d.Title, d.TitleSort)
				}
			},
		},
		{
			name:  "authors recompute author_sort",
			patch: `{"authors":["Author B"," Author B ","Author A"]}`,
			check: func(t *testing.T, d model.BookDetail) {
				if len(d.Authors) != 2 || d.AuthorSort != "Author B & Author A" {
					t.Fatalf("authors=%#v author_sort=%q", d.Authors, d.AuthorSort)
				}
			},
		},
		{
			name:  "explicit author_sort override",
			patch: `{"authors":["Author B"],"author_sort":"B, Author"}`,
			check: func(t *testing.T, d model.BookDetail) {
				if d.AuthorSort != "B, Author" {
					t.Fatalf("author_sort = %q", d.AuthorSort)
				}
			},
		},
		{
			name:  "tags normalized",
			patch: `{"tags":[" SciFi ","scifi","小说",""]}`,
			check: func(t *testing.T, d model.BookDetail) {
				if len(d.Tags) != 2 || d.Tags[0] != "SciFi" || d.Tags[1] != "小说" {
					t.Fatalf("tags = %#v", d.Tags)
				}
			},
		},
		{
			name:  "series set and clear",
			patch: `{"series":{"name":" 基地 ","index":2.5}}`,
			check: func(t *testing.T, d model.BookDetail) {
				if d.Series == nil || d.Series.Name != "基地" || d.Series.Index != 2.5 {
					t.Fatalf("series = %#v", d.Series)
				}
			},
		},
		{
			name:  "series null clears",
			patch: `{"series":null}`,
			check: func(t *testing.T, d model.BookDetail) {
				if d.Series != nil {
					t.Fatalf("series = %#v, want nil", d.Series)
				}
			},
		},
		{
			name:  "languages override language",
			patch: `{"language":"fr","languages":["zh-CN","eng"]}`,
			check: func(t *testing.T, d model.BookDetail) {
				if d.Language != "zh" {
					t.Fatalf("language = %q", d.Language)
				}
			},
		},
		{
			name:  "isbn patched adds identifier",
			patch: `{"isbn":"978-0-306-40615-7"}`,
			check: func(t *testing.T, d model.BookDetail) {
				if d.ISBN != "9780306406157" || d.Identifiers["isbn"] != "9780306406157" {
					t.Fatalf("isbn=%q ids=%#v", d.ISBN, d.Identifiers)
				}
			},
		},
		{
			name:  "isbn null clears from identifiers",
			patch: `{"isbn":null}`,
			check: func(t *testing.T, d model.BookDetail) {
				if d.ISBN != "" {
					t.Fatalf("isbn = %q", d.ISBN)
				}
				if _, ok := d.Identifiers["isbn"]; ok {
					t.Fatalf("isbn identifier should be removed: %#v", d.Identifiers)
				}
			},
		},
		{
			name:  "identifiers replacement sets isbn",
			patch: `{"identifiers":{"google":"g1","isbn":"0-306-40615-2"}}`,
			check: func(t *testing.T, d model.BookDetail) {
				if d.ISBN != "0306406152" || d.Identifiers["google"] != "g1" {
					t.Fatalf("isbn=%q ids=%#v", d.ISBN, d.Identifiers)
				}
			},
		},
		{
			name:  "identifiers null clears isbn when isbn not present",
			patch: `{"identifiers":null}`,
			check: func(t *testing.T, d model.BookDetail) {
				if d.ISBN != "" || len(d.Identifiers) != 0 {
					t.Fatalf("isbn=%q ids=%#v", d.ISBN, d.Identifiers)
				}
			},
		},
		{
			name:        "wrong type errors",
			patch:       `{"tags":"not-array"}`,
			wantErrCode: "E_INVALID_INPUT",
		},
		{
			name:        "unknown field errors",
			patch:       `{"unknown":"x"}`,
			wantErrCode: "E_INVALID_INPUT",
		},
		{
			name:        "invalid isbn errors",
			patch:       `{"isbn":"123"}`,
			wantErrCode: "E_INVALID_INPUT",
		},
		{
			name:        "invalid pubdate errors",
			patch:       `{"pubdate":"2024-13-40"}`,
			wantErrCode: "E_INVALID_INPUT",
		},
		{
			name:        "rating out of range",
			patch:       `{"rating":9}`,
			wantErrCode: "E_INVALID_INPUT",
		},
		{
			name:        "custom unsupported",
			patch:       `{"custom":{"#edition":"精装"}}`,
			wantErrCode: "E_INVALID_INPUT",
		},
		{
			name:        "empty title rejected",
			patch:       `{"title":"   "}`,
			wantErrCode: "E_INVALID_INPUT",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := baseDetailForPatch()
			var patch MetadataPatch
			if err := json.Unmarshal([]byte(tc.patch), &patch); err != nil {
				t.Fatalf("bad patch fixture: %v", err)
			}
			err := applyPatch(&d, patch)
			if err == nil {
				err = normalizeDetail(&d)
			}
			if tc.wantErrCode != "" {
				if err == nil {
					t.Fatalf("expected error %s, got nil", tc.wantErrCode)
				}
				if got := apperr.From(err).Code; got != tc.wantErrCode {
					t.Fatalf("error code = %s, want %s (%v)", got, tc.wantErrCode, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			tc.check(t, d)
		})
	}
}
