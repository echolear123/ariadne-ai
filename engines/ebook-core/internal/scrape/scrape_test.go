package scrape

import (
	"context"
	"errors"
	"strings"
	"testing"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/plugin"
)

func TestURLBuilders(t *testing.T) {
	cases := []struct {
		name       string
		q          plugin.ScrapeQuery
		wantOL     []string
		wantGoogle []string
	}{
		{
			name:       "isbn query",
			q:          plugin.ScrapeQuery{ISBN: "9780306406157", Title: "ignored"},
			wantOL:     []string{"search.json?", "q=isbn%3A9780306406157", "limit=5"},
			wantGoogle: []string{"volumes?", "q=isbn%3A9780306406157", "maxResults=5"},
		},
		{
			name:       "title and author",
			q:          plugin.ScrapeQuery{Title: "三体", Authors: []string{"刘慈欣", "其他"}},
			wantOL:     []string{"title=%E4%B8%89%E4%BD%93", "author="},
			wantGoogle: []string{"q=intitle%3A%E4%B8%89%E4%BD%93+inauthor%3A%E5%88%98%E6%85%88%E6%AC%A3"},
		},
		{
			name:       "author only",
			q:          plugin.ScrapeQuery{Authors: []string{"Author A"}},
			wantOL:     []string{"q=Author+A"},
			wantGoogle: []string{"q=inauthor%3AAuthor+A"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ol := OpenLibraryURL(tc.q)
			gb := GoogleBooksURL(tc.q)
			for _, frag := range tc.wantOL {
				if !strings.Contains(ol, frag) {
					t.Fatalf("OpenLibraryURL = %q, missing %q", ol, frag)
				}
			}
			for _, frag := range tc.wantGoogle {
				if !strings.Contains(gb, frag) {
					t.Fatalf("GoogleBooksURL = %q, missing %q", gb, frag)
				}
			}
		})
	}
}

const openLibrarySample = `{
  "docs": [
    {
      "key": "/works/OL1W",
      "title": "三体",
      "author_name": ["刘慈欣"],
      "first_publish_year": 2008,
      "publisher": ["重庆出版社", "其他社"],
      "isbn": ["bad-isbn", "978-0-306-40615-7"],
      "subject": ["Science Fiction", "Chinese fiction"],
      "language": ["chi"],
      "cover_i": 12345
    },
    {"key": "/works/OL2W", "title": "  "}
  ]
}`

func TestParseOpenLibrary(t *testing.T) {
	cands, err := ParseOpenLibrary([]byte(openLibrarySample))
	if err != nil {
		t.Fatalf("ParseOpenLibrary error = %v", err)
	}
	if len(cands) != 1 {
		t.Fatalf("candidates = %d", len(cands))
	}
	c := cands[0]
	if c.Provider != "openlibrary" || c.Title != "三体" || len(c.Authors) != 1 || c.Authors[0] != "刘慈欣" {
		t.Fatalf("candidate = %#v", c)
	}
	if c.ISBN != "9780306406157" || c.Pubdate != "2008-01-01T00:00:00Z" || c.Language != "zh" {
		t.Fatalf("candidate fields = %#v", c)
	}
	if c.Publisher != "重庆出版社" || len(c.Tags) != 2 || c.CoverURL != "https://covers.openlibrary.org/b/id/12345-L.jpg" {
		t.Fatalf("candidate fields2 = %#v", c)
	}
	if c.SourceURL != "https://openlibrary.org/works/OL1W" {
		t.Fatalf("source URL = %q", c.SourceURL)
	}
	if _, err := ParseOpenLibrary([]byte("{bad")); err == nil || apperr.From(err).Code != "E_PARSE_FAILED" {
		t.Fatalf("bad JSON error = %v", err)
	}
}

const googleSample = `{
  "items": [
    {
      "volumeInfo": {
        "title": "The Three-Body Problem",
        "authors": ["Cixin Liu"],
        "publisher": "Tor Books",
        "publishedDate": "2014-11-11",
        "industryIdentifiers": [
          {"type": "ISBN_10", "identifier": "0306406152"},
          {"type": "ISBN_13", "identifier": "978-0-306-40615-7"}
        ],
        "categories": ["Fiction", "Science Fiction"],
        "language": "en-US",
        "averageRating": 4.4,
        "imageLinks": {"thumbnail": "http://books.google.com/books/content?id=abc"},
        "infoLink": "https://books.google.com/books?id=abc"
      }
    },
    {"volumeInfo": {"title": ""}}
  ]
}`

func TestParseGoogleBooks(t *testing.T) {
	cands, err := ParseGoogleBooks([]byte(googleSample))
	if err != nil {
		t.Fatalf("ParseGoogleBooks error = %v", err)
	}
	if len(cands) != 1 {
		t.Fatalf("candidates = %d", len(cands))
	}
	c := cands[0]
	if c.Provider != "google_books" || c.Title != "The Three-Body Problem" || c.ISBN != "9780306406157" {
		t.Fatalf("candidate = %#v", c)
	}
	if c.Pubdate != "2014-11-11T00:00:00Z" || c.Language != "en" || c.Rating != 4 {
		t.Fatalf("candidate fields = %#v", c)
	}
	if c.CoverURL != "https://books.google.com/books/content?id=abc" {
		t.Fatalf("cover URL = %q", c.CoverURL)
	}
	if !strings.HasPrefix(c.SourceURL, "https://books.google.com/") {
		t.Fatalf("source URL = %q", c.SourceURL)
	}
	if _, err := ParseGoogleBooks([]byte("[]")); err == nil || apperr.From(err).Code != "E_PARSE_FAILED" {
		t.Fatalf("bad JSON error = %v", err)
	}
}

func TestScrapersUseInjectedFetchNoNetwork(t *testing.T) {
	olFn, ok := plugin.LookupScraper("openlibrary")
	if !ok {
		t.Fatalf("openlibrary scraper not registered")
	}
	gbFn, ok := plugin.LookupScraper("google_books")
	if !ok {
		t.Fatalf("google_books scraper not registered")
	}
	var requested []string
	fetch := func(ctx context.Context, method, url string, headers map[string]string) (int, []byte, error) {
		requested = append(requested, method+" "+url)
		if strings.Contains(url, "openlibrary.org") {
			return 200, []byte(openLibrarySample), nil
		}
		if strings.Contains(url, "googleapis.com") {
			return 200, []byte(googleSample), nil
		}
		return 404, nil, nil
	}
	olCands, err := olFn(context.Background(), plugin.ScrapeQuery{ISBN: "9780306406157"}, fetch)
	if err != nil || len(olCands) != 1 {
		t.Fatalf("openlibrary scrape = (%#v, %v)", olCands, err)
	}
	gbCands, err := gbFn(context.Background(), plugin.ScrapeQuery{Title: "The Three-Body Problem"}, fetch)
	if err != nil || len(gbCands) != 1 {
		t.Fatalf("google scrape = (%#v, %v)", gbCands, err)
	}
	if len(requested) != 2 || !strings.HasPrefix(requested[0], "GET https://openlibrary.org/") {
		t.Fatalf("requests = %#v", requested)
	}

	// 非 200 与网络错误映射
	if _, err := olFn(context.Background(), plugin.ScrapeQuery{ISBN: "9780306406157"}, func(ctx context.Context, method, url string, headers map[string]string) (int, []byte, error) {
		return 503, []byte("busy"), nil
	}); err == nil || apperr.From(err).Code != "E_IO" {
		t.Fatalf("non-200 error = %v", err)
	}
	if _, err := gbFn(context.Background(), plugin.ScrapeQuery{Title: "x"}, func(ctx context.Context, method, url string, headers map[string]string) (int, []byte, error) {
		return 0, nil, errors.New("network down")
	}); err == nil {
		t.Fatalf("network error should propagate")
	}
}
