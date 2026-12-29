// Package scrape 实现可插拔元数据刮削器（OpenLibrary / Google Books）。
// 响应解析为纯函数，HTTP 通过注入的 FetchFunc 完成，便于离线单测。
package scrape

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/model"
	"ariadne/ebook-core/internal/plugin"
	"ariadne/ebook-core/internal/textnorm"
)

const (
	providerOpenLibrary = "openlibrary"
	providerGoogleBooks = "google_books"
	maxResponseBytes    = 4 << 20
	defaultTimeout      = 10 * time.Second
)

func init() {
	_ = plugin.RegisterScraper(providerOpenLibrary, openLibraryScrape)
	_ = plugin.RegisterScraper(providerGoogleBooks, googleBooksScrape)
}

// DefaultFetch 是默认 HTTP 适配器（带超时与响应体上限）；测试通过注入 FetchFunc 避免联网。
func DefaultFetch(ctx context.Context, method, rawURL string, headers map[string]string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, nil)
	if err != nil {
		return 0, nil, apperr.IO("failed to build HTTP request", map[string]any{"url": rawURL, "error": err.Error()})
	}
	req.Header.Set("User-Agent", "AriadneLibrary/0.1")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	client := &http.Client{Timeout: defaultTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, apperr.IO("HTTP request failed", map[string]any{"url": rawURL, "error": err.Error()})
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return resp.StatusCode, nil, apperr.IO("failed to read HTTP response", map[string]any{"url": rawURL, "error": err.Error()})
	}
	if len(body) > maxResponseBytes {
		return resp.StatusCode, nil, apperr.IO("HTTP response exceeds size limit", map[string]any{"url": rawURL, "limit": maxResponseBytes})
	}
	return resp.StatusCode, body, nil
}

// OpenLibraryURL 构造 OpenLibrary search.json 查询 URL（纯函数）。
func OpenLibraryURL(q plugin.ScrapeQuery) string {
	params := url.Values{}
	params.Set("limit", "5")
	params.Set("fields", "key,title,author_name,first_publish_year,publisher,isbn,subject,language,cover_i")
	isbn := strings.TrimSpace(q.ISBN)
	title := strings.TrimSpace(q.Title)
	authors := cleanAuthors(q.Authors)
	switch {
	case isbn != "":
		params.Set("q", "isbn:"+isbn)
	case title != "":
		params.Set("title", title)
		if len(authors) > 0 {
			params.Set("author", strings.Join(authors, " "))
		}
	case len(authors) > 0:
		params.Set("q", strings.Join(authors, " "))
	}
	return "https://openlibrary.org/search.json?" + params.Encode()
}

// GoogleBooksURL 构造 Google Books volumes 查询 URL（纯函数）。
func GoogleBooksURL(q plugin.ScrapeQuery) string {
	params := url.Values{}
	params.Set("maxResults", "5")
	params.Set("printType", "books")
	isbn := strings.TrimSpace(q.ISBN)
	title := strings.TrimSpace(q.Title)
	authors := cleanAuthors(q.Authors)
	parts := make([]string, 0, 2)
	switch {
	case isbn != "":
		parts = append(parts, "isbn:"+isbn)
	default:
		if title != "" {
			parts = append(parts, "intitle:"+title)
		}
		if len(authors) > 0 {
			parts = append(parts, "inauthor:"+authors[0])
		}
	}
	params.Set("q", strings.Join(parts, " "))
	return "https://www.googleapis.com/books/v1/volumes?" + params.Encode()
}

func cleanAuthors(authors []string) []string {
	out := make([]string, 0, len(authors))
	for _, a := range authors {
		if v := strings.TrimSpace(a); v != "" {
			out = append(out, v)
		}
	}
	return out
}

type openLibraryResponse struct {
	Docs []struct {
		Key              string   `json:"key"`
		Title            string   `json:"title"`
		AuthorName       []string `json:"author_name"`
		FirstPublishYear int      `json:"first_publish_year"`
		Publisher        []string `json:"publisher"`
		ISBN             []string `json:"isbn"`
		Subject          []string `json:"subject"`
		Language         []string `json:"language"`
		CoverI           int      `json:"cover_i"`
	} `json:"docs"`
}

// ParseOpenLibrary 解析 OpenLibrary search.json 响应（纯函数）。
func ParseOpenLibrary(body []byte) ([]model.ScrapeCandidate, error) {
	var resp openLibraryResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, apperr.ParseFailed("invalid OpenLibrary response: "+err.Error(), nil)
	}
	out := make([]model.ScrapeCandidate, 0, len(resp.Docs))
	for _, doc := range resp.Docs {
		title := strings.TrimSpace(doc.Title)
		if title == "" {
			continue
		}
		isbn := ""
		for _, raw := range doc.ISBN {
			if norm, ok := textnorm.NormalizeISBN(raw); ok {
				isbn = norm
				break
			}
		}
		tags := make([]string, 0, 8)
		for _, s := range doc.Subject {
			if v := strings.TrimSpace(s); v != "" {
				tags = append(tags, v)
				if len(tags) >= 10 {
					break
				}
			}
		}
		language := ""
		if len(doc.Language) > 0 {
			language = textnorm.NormalizeLanguage(doc.Language[0])
		}
		pubdate := ""
		if doc.FirstPublishYear > 0 {
			if iso, ok := textnorm.NormalizeDate(fmt.Sprintf("%d", doc.FirstPublishYear)); ok {
				pubdate = iso
			}
		}
		publisher := ""
		if len(doc.Publisher) > 0 {
			publisher = strings.TrimSpace(doc.Publisher[0])
		}
		coverURL := ""
		if doc.CoverI > 0 {
			coverURL = fmt.Sprintf("https://covers.openlibrary.org/b/id/%d-L.jpg", doc.CoverI)
		}
		sourceURL := ""
		if key := strings.TrimSpace(doc.Key); key != "" {
			if strings.HasPrefix(key, "/") {
				sourceURL = "https://openlibrary.org" + key
			} else {
				sourceURL = "https://openlibrary.org/" + key
			}
		}
		out = append(out, model.ScrapeCandidate{
			Provider:  providerOpenLibrary,
			Title:     title,
			Authors:   textnorm.NormalizeNames(doc.AuthorName),
			Publisher: publisher,
			Pubdate:   pubdate,
			ISBN:      isbn,
			Tags:      textnorm.NormalizeTags(tags),
			Language:  language,
			Rating:    0,
			CoverURL:  coverURL,
			SourceURL: sourceURL,
			Score:     1.0,
		})
	}
	return out, nil
}

type googleBooksResponse struct {
	Items []struct {
		VolumeInfo struct {
			Title               string   `json:"title"`
			Authors             []string `json:"authors"`
			Publisher           string   `json:"publisher"`
			PublishedDate       string   `json:"publishedDate"`
			IndustryIdentifiers []struct {
				Type       string `json:"type"`
				Identifier string `json:"identifier"`
			} `json:"industryIdentifiers"`
			Categories    []string `json:"categories"`
			Language      string   `json:"language"`
			AverageRating float64  `json:"averageRating"`
			ImageLinks    struct {
				Thumbnail string `json:"thumbnail"`
			} `json:"imageLinks"`
			InfoLink string `json:"infoLink"`
		} `json:"volumeInfo"`
	} `json:"items"`
}

// ParseGoogleBooks 解析 Google Books volumes 响应（纯函数）。
func ParseGoogleBooks(body []byte) ([]model.ScrapeCandidate, error) {
	var resp googleBooksResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, apperr.ParseFailed("invalid Google Books response: "+err.Error(), nil)
	}
	out := make([]model.ScrapeCandidate, 0, len(resp.Items))
	for _, item := range resp.Items {
		vi := item.VolumeInfo
		title := strings.TrimSpace(vi.Title)
		if title == "" {
			continue
		}
		isbn := ""
		for _, ident := range vi.IndustryIdentifiers {
			if strings.EqualFold(ident.Type, "ISBN_13") {
				if norm, ok := textnorm.NormalizeISBN(ident.Identifier); ok {
					isbn = norm
					break
				}
			}
		}
		if isbn == "" {
			for _, ident := range vi.IndustryIdentifiers {
				if norm, ok := textnorm.NormalizeISBN(ident.Identifier); ok {
					isbn = norm
					break
				}
			}
		}
		pubdate := ""
		if raw := strings.TrimSpace(vi.PublishedDate); raw != "" {
			if iso, ok := textnorm.NormalizeDate(raw); ok {
				pubdate = iso
			}
		}
		rating := 0
		if vi.AverageRating > 0 {
			rating = int(math.Round(vi.AverageRating))
			if rating < 0 {
				rating = 0
			}
			if rating > 5 {
				rating = 5
			}
		}
		coverURL := strings.TrimSpace(vi.ImageLinks.Thumbnail)
		if strings.HasPrefix(coverURL, "http://") {
			coverURL = "https://" + strings.TrimPrefix(coverURL, "http://")
		}
		out = append(out, model.ScrapeCandidate{
			Provider:  providerGoogleBooks,
			Title:     title,
			Authors:   textnorm.NormalizeNames(vi.Authors),
			Publisher: strings.TrimSpace(vi.Publisher),
			Pubdate:   pubdate,
			ISBN:      isbn,
			Tags:      textnorm.NormalizeTags(vi.Categories),
			Language:  textnorm.NormalizeLanguage(vi.Language),
			Rating:    rating,
			CoverURL:  coverURL,
			SourceURL: strings.TrimSpace(vi.InfoLink),
			Score:     1.0,
		})
	}
	return out, nil
}

func doProviderQuery(ctx context.Context, provider, queryURL string, fetch plugin.FetchFunc, parse func([]byte) ([]model.ScrapeCandidate, error)) ([]model.ScrapeCandidate, error) {
	status, body, err := fetch(ctx, http.MethodGet, queryURL, map[string]string{"Accept": "application/json"})
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, apperr.IO("metadata provider returned non-200 status", map[string]any{
			"provider": provider, "status": status,
		})
	}
	return parse(body)
}

func openLibraryScrape(ctx context.Context, q plugin.ScrapeQuery, fetch plugin.FetchFunc) ([]model.ScrapeCandidate, error) {
	return doProviderQuery(ctx, providerOpenLibrary, OpenLibraryURL(q), fetch, ParseOpenLibrary)
}

func googleBooksScrape(ctx context.Context, q plugin.ScrapeQuery, fetch plugin.FetchFunc) ([]model.ScrapeCandidate, error) {
	return doProviderQuery(ctx, providerGoogleBooks, GoogleBooksURL(q), fetch, ParseGoogleBooks)
}
