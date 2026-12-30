package store

import (
	"fmt"
	"testing"

	"ariadne/ebook-core/internal/model"
)

func TestReaderCacheLRUAndSHAInvalidation(t *testing.T) {
	c := newReaderCache(2)
	k1 := readerCacheKey{bookID: 1, format: "EPUB", sha256: "a"}
	k2 := readerCacheKey{bookID: 2, format: "EPUB", sha256: "b"}
	k3 := readerCacheKey{bookID: 3, format: "EPUB", sha256: "c"}
	c.put(k1, model.Book{Metadata: model.Metadata{Title: "one"}})
	c.put(k2, model.Book{Metadata: model.Metadata{Title: "two"}})
	if b, ok := c.get(k1); !ok || b.Metadata.Title != "one" {
		t.Fatalf("expected cache hit k1, got %+v %v", b, ok)
	}
	c.put(k3, model.Book{Metadata: model.Metadata{Title: "three"}})
	if _, ok := c.get(k2); ok {
		t.Fatalf("expected k2 evicted by LRU")
	}
	if c.len() != 2 {
		t.Fatalf("expected cache len 2, got %d", c.len())
	}

	// 同一本书/格式但 sha 变化必须未命中
	if _, ok := c.get(readerCacheKey{bookID: 1, format: "EPUB", sha256: "changed"}); ok {
		t.Fatalf("expected sha change to invalidate cache entry")
	}
	// 主动失效
	c.invalidateBook(1)
	if _, ok := c.get(k1); ok {
		t.Fatalf("expected invalidateBook to remove entries")
	}
}

func TestPlaceholdersAndBatchEmpty(t *testing.T) {
	if placeholders(3) != "?,?,?" {
		t.Fatalf("placeholders: %s", placeholders(3))
	}
	details, err := loadBookDetailsBatch(nil, nil)
	if err != nil || len(details) != 0 {
		t.Fatalf("empty batch: %v %v", details, err)
	}
	_ = fmt.Sprintf
}
