package plugin

import (
	"context"
	"io"
	"testing"

	"ariadne/ebook-core/internal/model"
)

func TestBytesSource(t *testing.T) {
	src := NewBytesSource("a.txt", []byte("hello"))
	if src.Size() != 5 || src.Name() != "a.txt" {
		t.Fatalf("unexpected source metadata")
	}
	buf := make([]byte, 5)
	n, err := src.ReadAt(buf, 0)
	if err != nil || n != 5 || string(buf) != "hello" {
		t.Fatalf("ReadAt = (%d,%v,%q)", n, err, string(buf))
	}
	if _, err := src.ReadAt(buf, 10); err != io.EOF {
		t.Fatalf("ReadAt past end err = %v, want EOF", err)
	}
}

func TestRegisterAndLookupFormat(t *testing.T) {
	decode := func(ctx context.Context, src Source) (model.Book, error) {
		return model.Book{}, nil
	}
	if err := RegisterFormat(".testfmt", decode, nil); err != nil {
		t.Fatalf("RegisterFormat error = %v", err)
	}
	if err := RegisterFormat("TESTFMT", decode, nil); err == nil {
		// duplicate is allowed (last wins)
	}
	codec, ok := LookupFormat("testfmt")
	if !ok || codec.Ext != "TESTFMT" || codec.Decode == nil || codec.Encode != nil {
		t.Fatalf("LookupFormat = (%#v,%v)", codec, ok)
	}
	if _, ok := LookupFormat("nope"); ok {
		t.Fatalf("LookupFormat unknown should be false")
	}
	// cleanup registry entry to keep other tests deterministic
	registryMu.Lock()
	delete(codecs, "TESTFMT")
	registryMu.Unlock()
}

func TestRegisterResourceExtractorAndScraper(t *testing.T) {
	decode := func(ctx context.Context, src Source) (model.Book, error) { return model.Book{}, nil }
	if err := RegisterFormat("RESFMT", decode, nil); err != nil {
		t.Fatalf("RegisterFormat error = %v", err)
	}
	extractor := func(ctx context.Context, src Source, href string) (ExtractedResource, error) {
		return ExtractedResource{Data: []byte(href), MediaType: "text/plain"}, nil
	}
	if err := RegisterResourceExtractor("resfmt", extractor); err != nil {
		t.Fatalf("RegisterResourceExtractor error = %v", err)
	}
	codec, _ := LookupFormat("RESFMT")
	if codec.ExtractResource == nil {
		t.Fatalf("ExtractResource not attached")
	}
	if err := RegisterScraper("demo", func(ctx context.Context, q ScrapeQuery, fetch FetchFunc) ([]model.ScrapeCandidate, error) {
		return nil, nil
	}); err != nil {
		t.Fatalf("RegisterScraper error = %v", err)
	}
	if _, ok := LookupScraper("demo"); !ok {
		t.Fatalf("LookupScraper(demo) not found")
	}
	if err := RegisterFormat("", decode, nil); err == nil {
		t.Fatalf("RegisterFormat empty ext should fail")
	}
	if err := RegisterFormat("X", nil, nil); err == nil {
		t.Fatalf("RegisterFormat nil decode should fail")
	}
	registryMu.Lock()
	delete(codecs, "RESFMT")
	delete(scrapers, "demo")
	registryMu.Unlock()
}
