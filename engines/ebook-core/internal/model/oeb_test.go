package model

import (
	"encoding/json"
	"testing"
)

func TestBookJSONShape(t *testing.T) {
	book := Book{
		Metadata: Metadata{
			Title:       "示例",
			Authors:     []Author{{Name: "作者", Sort: "作者"}},
			Tags:        []string{},
			Series:      nil,
			Identifiers: map[string]string{"isbn": "9780000000002"},
			Custom:      map[string]any{},
		},
		Manifest:     []ManifestItem{{ID: "c1", Href: "ch1.xhtml", MediaType: "application/xhtml+xml", Properties: []string{}}},
		Spine:        []SpineItem{{IDRef: "c1", Linear: true}},
		TOC:          []TOCNode{{Title: "第一章", Href: "ch1.xhtml", Children: []TOCNode{}}},
		Guide:        []GuideRef{},
		Resources:    []Resource{{Href: "ch1.xhtml", MediaType: "application/xhtml+xml", Size: 10, SHA256: "abc"}},
		SourceFormat: "EPUB",
		Cover:        nil,
	}

	raw, err := json.Marshal(book)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}

	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	for _, key := range []string{"metadata", "manifest", "spine", "toc", "guide", "resources", "source_format", "cover"} {
		if _, ok := decoded[key]; !ok {
			t.Fatalf("book JSON missing key %q", key)
		}
	}
	meta := decoded["metadata"].(map[string]any)
	for _, key := range []string{"title", "authors", "tags", "series", "rating", "identifiers", "custom"} {
		if _, ok := meta[key]; !ok {
			t.Fatalf("metadata JSON missing key %q", key)
		}
	}
	if meta["series"] != nil {
		t.Fatalf("series = %v, want null", meta["series"])
	}
}
