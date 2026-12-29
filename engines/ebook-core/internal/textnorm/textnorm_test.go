package textnorm

import "testing"

func TestNormalizeFormat(t *testing.T) {
	cases := []struct{ in, want string }{
		{"epub", "EPUB"},
		{".PDF", "PDF"},
		{" markdown ", "MD"},
		{"azw", "AZW3"},
		{"text", "TXT"},
	}
	for _, tc := range cases {
		if got := NormalizeFormat(tc.in); got != tc.want {
			t.Errorf("NormalizeFormat(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestSanitizeSegment(t *testing.T) {
	cases := []struct {
		name, in string
		max      int
		want     string
	}{
		{name: "illegal chars", in: `A/B\C:D*E?F"G<H>I|J`, max: 80, want: `A_B_C_D_E_F_G_H_I_J`},
		{name: "whitespace and control", in: "  A\t\nB  ", max: 80, want: "A B"},
		{name: "trim dots and spaces", in: " Title... ", max: 80, want: "Title"},
		{name: "empty falls back", in: " ... ", max: 80, want: "unknown"},
		{name: "control only", in: "\x00\x01", max: 80, want: "unknown"},
		{name: "truncate runes", in: "一二三四五六", max: 3, want: "一二三"},
		{name: "nfkc", in: "ＡＢＣ", max: 80, want: "ABC"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := SanitizeSegment(tc.in, tc.max); got != tc.want {
				t.Fatalf("SanitizeSegment(%q,%d) = %q, want %q", tc.in, tc.max, got, tc.want)
			}
		})
	}
}

func TestTitleSort(t *testing.T) {
	cases := []struct{ in, want string }{
		{"The Hobbit", "hobbit"},
		{"A Tale of Two Cities", "tale of two cities"},
		{"《三体》", "三体"},
		{"  Hello   World  ", "hello world"},
		{"An", "an"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := TitleSort(tc.in); got != tc.want {
			t.Errorf("TitleSort(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestAuthorSortAndCombine(t *testing.T) {
	cases := []struct{ in, want string }{
		{"  Author   A ", "Author A"},
		{"Asimov,   Isaac", "Asimov, Isaac"},
		{"刘慈欣", "刘慈欣"},
	}
	for _, tc := range cases {
		if got := AuthorSort(tc.in); got != tc.want {
			t.Errorf("AuthorSort(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if got := CombineAuthorSort([]string{"Author A", " Author B ", ""}); got != "Author A & Author B" {
		t.Errorf("CombineAuthorSort = %q", got)
	}
}

func TestNormalizeTags(t *testing.T) {
	got := NormalizeTags([]string{" SciFi ", "scifi", "", "小说", "小说"})
	want := []string{"SciFi", "小说"}
	if len(got) != len(want) {
		t.Fatalf("NormalizeTags = %#v, want %#v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("NormalizeTags = %#v, want %#v", got, want)
		}
	}
	if NormalizeTags(nil) == nil {
		t.Fatalf("NormalizeTags(nil) must be non-nil empty slice")
	}
}

func TestNormalizeLanguage(t *testing.T) {
	cases := map[string]string{
		"zh-CN": "zh",
		"ZHO":   "zh",
		"en_US": "en",
		"eng":   "en",
		"jpn":   "ja",
		"":      "",
		"xx-YY": "xx",
	}
	for in, want := range cases {
		if got := NormalizeLanguage(in); got != want {
			t.Errorf("NormalizeLanguage(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNormalizeISBN(t *testing.T) {
	cases := []struct {
		name   string
		in     string
		want   string
		wantOK bool
	}{
		{name: "isbn13 valid", in: "978-0-306-40615-7", want: "9780306406157", wantOK: true},
		{name: "isbn13 urn", in: "urn:isbn:9780306406157", want: "9780306406157", wantOK: true},
		{name: "isbn10 valid", in: "0-306-40615-2", want: "0306406152", wantOK: true},
		{name: "isbn10 X", in: "0-8044-2957-X", want: "080442957X", wantOK: true},
		{name: "isbn13 invalid checksum", in: "9780306406158", want: "", wantOK: false},
		{name: "isbn10 invalid", in: "0306406153", want: "", wantOK: false},
		{name: "garbage", in: "not-an-isbn", want: "", wantOK: false},
		{name: "empty", in: "", want: "", wantOK: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := NormalizeISBN(tc.in)
			if got != tc.want || ok != tc.wantOK {
				t.Fatalf("NormalizeISBN(%q) = (%q,%v), want (%q,%v)", tc.in, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestExtractISBN(t *testing.T) {
	got := ExtractISBN("本书 ISBN: 978-0-306-40615-7 出版")
	if got != "9780306406157" {
		t.Fatalf("ExtractISBN = %q", got)
	}
	if ExtractISBN("no isbn here") != "" {
		t.Fatalf("ExtractISBN should return empty when absent")
	}
}

func TestNormalizeDate(t *testing.T) {
	cases := []struct {
		in     string
		want   string
		wantOK bool
	}{
		{"2024-01-02", "2024-01-02T00:00:00Z", true},
		{"2024-01", "2024-01-01T00:00:00Z", true},
		{"2024", "2024-01-01T00:00:00Z", true},
		{"2024-01-02T08:30:00+08:00", "2024-01-02T00:30:00Z", true},
		{"2024-01-02T00:00:00Z", "2024-01-02T00:00:00Z", true},
		{"not a date", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		got, ok := NormalizeDate(tc.in)
		if got != tc.want || ok != tc.wantOK {
			t.Errorf("NormalizeDate(%q) = (%q,%v), want (%q,%v)", tc.in, got, ok, tc.want, tc.wantOK)
		}
	}
}

func TestBookPaths(t *testing.T) {
	rel := BookRelPath("Author A", "Example Book", 12)
	if rel != "Author A/Example Book (12)" {
		t.Fatalf("BookRelPath = %q", rel)
	}
	if got := FileNameForTitle("Example Book", "epub"); got != "Example Book.epub" {
		t.Fatalf("FileNameForTitle = %q", got)
	}
	if got := FileNameForTitle("", "EPUB"); got != "unknown.epub" {
		t.Fatalf("FileNameForTitle fallback = %q", got)
	}
	id, ok := ParseDirID("Example Book (12)")
	if !ok || id != 12 {
		t.Fatalf("ParseDirID = (%d,%v), want (12,true)", id, ok)
	}
	id, ok = ParseDirID("Example Book (0)")
	if ok || id != 0 {
		t.Fatalf("ParseDirID zero = (%d,%v), want (0,false)", id, ok)
	}
	if stem := FileNameStem("C:\\books\\Example.epub"); stem != "Example" {
		t.Fatalf("FileNameStem = %q", stem)
	}
}
