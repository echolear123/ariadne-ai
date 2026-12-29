package commands

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/model"
	"ariadne/ebook-core/internal/plugin"
	"ariadne/ebook-core/internal/store"
)

func exec(t *testing.T, root, command, payload string) (any, []string, error) {
	t.Helper()
	return Execute(context.Background(), root, command, []byte(payload))
}

func TestVersionAndCapabilities(t *testing.T) {
	data, warnings, err := exec(t, t.TempDir(), "version", `{}`)
	if err != nil || len(warnings) != 0 {
		t.Fatalf("version error = %v warnings=%v", err, warnings)
	}
	vd, ok := data.(VersionData)
	if !ok || vd.EngineVersion == "" || vd.ContractVersion != "1" {
		t.Fatalf("version data = %#v", data)
	}
	caps := strings.Join(vd.Capabilities, ",")
	for _, want := range []string{"command:import", "command:manifest", "command:chapter", "command:extract-resource", "command:search", "command:convert", "command:scrape", "format:EPUB", "format:PDF", "format:TXT", "format:MD", "format:MOBI", "format:AZW3", "format:CBZ"} {
		if !strings.Contains(caps, want) {
			t.Fatalf("capabilities missing %q: %v", want, vd.Capabilities)
		}
	}
}

func TestCommandErrors(t *testing.T) {
	root := t.TempDir()
	if _, _, err := exec(t, root, "nope", `{}`); err == nil || apperr.From(err).Code != "E_INVALID_INPUT" {
		t.Fatalf("unknown command error = %v", err)
	}
	if _, _, err := exec(t, root, "export", `{}`); err == nil || apperr.From(err).Code != "E_NOT_IMPLEMENTED" {
		t.Fatalf("unimplemented command error = %v", err)
	}
	if _, _, err := exec(t, root, "column-list", `{}`); err == nil || apperr.From(err).Code != "E_NOT_IMPLEMENTED" {
		t.Fatalf("column-list should be E_NOT_IMPLEMENTED, got %v", err)
	}
	if _, _, err := exec(t, root, "list", `not-json`); err == nil || apperr.From(err).Code != "E_INVALID_INPUT" {
		t.Fatalf("invalid payload error = %v", err)
	}
}

func TestLibraryWorkflowCommands(t *testing.T) {
	root := filepath.Join(t.TempDir(), "library")
	data, _, err := exec(t, root, "init", `{}`)
	if err != nil {
		t.Fatalf("init error = %v", err)
	}
	var initMap map[string]any
	raw, _ := json.Marshal(data)
	_ = json.Unmarshal(raw, &initMap)
	if initMap["created"] != true || initMap["schema_version"] != float64(1) {
		t.Fatalf("init data = %#v", initMap)
	}

	dir := t.TempDir()
	src := filepath.Join(dir, "Commander.txt")
	if err := os.WriteFile(src, []byte("第一章 起点\n正文内容。\n第二章 终点\n结尾内容。\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(map[string]any{
		"path":     src,
		"metadata": map[string]any{"title": "命令测试", "authors": []string{"Author C"}},
	})
	data, _, err = exec(t, root, "import", string(payload))
	if err != nil {
		t.Fatalf("import error = %v", err)
	}
	raw, _ = json.Marshal(data)
	var impMap map[string]any
	_ = json.Unmarshal(raw, &impMap)
	if impMap["status"] != "imported" || impMap["book_id"] != float64(1) {
		t.Fatalf("import data = %#v", impMap)
	}

	// list
	data, _, err = exec(t, root, "list", `{"sort":"title","order":"asc"}`)
	if err != nil {
		t.Fatalf("list error = %v", err)
	}
	raw, _ = json.Marshal(data)
	var listMap map[string]any
	_ = json.Unmarshal(raw, &listMap)
	if listMap["total"] != float64(1) {
		t.Fatalf("list data = %#v", listMap)
	}

	// get
	data, _, err = exec(t, root, "get", `{"book_id":1}`)
	if err != nil {
		t.Fatalf("get error = %v", err)
	}
	raw, _ = json.Marshal(data)
	var getMap struct {
		Book model.BookDetail `json:"book"`
	}
	_ = json.Unmarshal(raw, &getMap)
	if getMap.Book.Title != "命令测试" || getMap.Book.Path != "Author C/命令测试 (1)" {
		t.Fatalf("get book = %#v", getMap.Book)
	}

	// manifest
	data, _, err = exec(t, root, "manifest", `{"book_id":1}`)
	if err != nil {
		t.Fatalf("manifest error = %v", err)
	}
	raw, _ = json.Marshal(data)
	var man model.ManifestResponse
	_ = json.Unmarshal(raw, &man)
	if man.Format != "TXT" || len(man.Chapters) != 2 {
		t.Fatalf("manifest = %#v", man)
	}

	// chapter
	data, _, err = exec(t, root, "chapter", `{"book_id":1,"chapter_id":"c1"}`)
	if err != nil {
		t.Fatalf("chapter error = %v", err)
	}
	raw, _ = json.Marshal(data)
	var ch model.ChapterDoc
	_ = json.Unmarshal(raw, &ch)
	if ch.ChapterID != "c1" || !strings.Contains(ch.Content, "结尾内容") {
		t.Fatalf("chapter = %#v", ch)
	}

	// extract-resource for TXT has no resources -> E_NOT_FOUND
	if _, _, err := exec(t, root, "extract-resource", `{"book_id":1,"href":"images/x.png"}`); err == nil || apperr.From(err).Code != "E_NOT_FOUND" {
		t.Fatalf("extract-resource error = %v", err)
	}

	// update-metadata
	data, _, err = exec(t, root, "update-metadata", `{"book_id":1,"patch":{"tags":["测试"]}}`)
	if err != nil {
		t.Fatalf("update error = %v", err)
	}
	raw, _ = json.Marshal(data)
	var upd map[string]any
	_ = json.Unmarshal(raw, &upd)
	if len(upd["changed_fields"].([]any)) != 1 || upd["changed_fields"].([]any)[0] != "tags" {
		t.Fatalf("update data = %#v", upd)
	}

	// verify
	data, _, err = exec(t, root, "verify", `{"check_hashes":true,"check_fts":true}`)
	if err != nil {
		t.Fatalf("verify error = %v", err)
	}
	raw, _ = json.Marshal(data)
	var verMap map[string]any
	_ = json.Unmarshal(raw, &verMap)
	if verMap["ok"] != true {
		t.Fatalf("verify = %#v", verMap)
	}

	// search（DSL + 2 字短词 LIKE 回退）
	data, _, err = exec(t, root, "search", `{"query":"author:\"Author C\" and text:正文"}`)
	if err != nil {
		t.Fatalf("search error = %v", err)
	}
	raw, _ = json.Marshal(data)
	var searchMap struct {
		Total int `json:"total"`
		Items []struct {
			Book    model.BookSummary `json:"book"`
			Snippet string            `json:"snippet"`
		} `json:"items"`
	}
	_ = json.Unmarshal(raw, &searchMap)
	if searchMap.Total != 1 || len(searchMap.Items) != 1 || searchMap.Items[0].Book.ID != 1 {
		t.Fatalf("search result = %#v", searchMap)
	}

	// convert book_id -> EPUB
	convertedPath := filepath.Join(t.TempDir(), "converted.epub")
	convPayload, _ := json.Marshal(map[string]any{"book_id": 1, "to": "epub", "output_path": convertedPath})
	data, _, err = exec(t, root, "convert", string(convPayload))
	if err != nil {
		t.Fatalf("convert error = %v", err)
	}
	raw, _ = json.Marshal(data)
	var convMap map[string]any
	_ = json.Unmarshal(raw, &convMap)
	if convMap["format"] != "EPUB" || convMap["bytes"].(float64) <= 0 {
		t.Fatalf("convert result = %#v", convMap)
	}
	parsed, _, perr := store.ParseFile(context.Background(), convertedPath, "EPUB")
	if perr != nil || parsed.Metadata.Title != "命令测试" || len(parsed.Chapters) != 2 {
		t.Fatalf("converted EPUB parse = (%#v, %v)", parsed.Metadata, perr)
	}
	// convert 参数错误
	if _, _, err := exec(t, root, "convert", `{"book_id":1,"to":"pdf","output_path":"x"}`); apperr.From(err).Code != "E_INVALID_INPUT" {
		t.Fatalf("bad convert to error = %v", err)
	}
	if _, _, err := exec(t, root, "convert", `{"to":"epub","output_path":"x"}`); apperr.From(err).Code != "E_INVALID_INPUT" {
		t.Fatalf("convert missing source error = %v", err)
	}
	if _, _, err := exec(t, root, "convert", `{"source_path":"`+strings.ReplaceAll(src, "\\", "\\\\")+`","to":"md","output_path":"`+strings.ReplaceAll(filepath.Join(t.TempDir(), "out.md"), "\\", "\\\\")+`"}`); err != nil {
		t.Fatalf("convert source_path error = %v", err)
	}

	// scrape：注册离线 fake provider，验证命令编排与错误隔离
	var capturedQuery plugin.ScrapeQuery
	_ = plugin.RegisterScraper("fake_cmd_provider", func(ctx context.Context, q plugin.ScrapeQuery, fetch plugin.FetchFunc) ([]model.ScrapeCandidate, error) {
		capturedQuery = q
		return []model.ScrapeCandidate{{Title: "候选书", Authors: []string{"作者"}}}, nil
	})
	_ = plugin.RegisterScraper("fake_cmd_fail", func(ctx context.Context, q plugin.ScrapeQuery, fetch plugin.FetchFunc) ([]model.ScrapeCandidate, error) {
		return nil, apperr.IO("provider offline", map[string]any{"provider": "fake_cmd_fail"})
	})
	scrapePayload := `{"title":"测试书","providers":["fake_cmd_provider","fake_cmd_fail","no_such_provider"]}`
	data, _, err = exec(t, root, "scrape", scrapePayload)
	if err != nil {
		t.Fatalf("scrape error = %v", err)
	}
	raw, _ = json.Marshal(data)
	var scrapeMap struct {
		Candidates     []model.ScrapeCandidate `json:"candidates"`
		ProviderErrors []ProviderError         `json:"provider_errors"`
	}
	_ = json.Unmarshal(raw, &scrapeMap)
	if capturedQuery.Title != "测试书" || len(scrapeMap.Candidates) != 1 || scrapeMap.Candidates[0].Provider != "fake_cmd_provider" {
		t.Fatalf("scrape result = %#v query=%#v", scrapeMap, capturedQuery)
	}
	if len(scrapeMap.ProviderErrors) != 2 {
		t.Fatalf("provider_errors = %#v", scrapeMap.ProviderErrors)
	}
	if _, _, err := exec(t, root, "scrape", `{}`); apperr.From(err).Code != "E_INVALID_INPUT" {
		t.Fatalf("scrape empty criteria error = %v", err)
	}
	if _, _, err := exec(t, root, "scrape", `{"isbn":"bad"}`); apperr.From(err).Code != "E_INVALID_INPUT" {
		t.Fatalf("scrape bad isbn error = %v", err)
	}

	// parse 不写库
	data, _, err = exec(t, root, "parse", func() string {
		b, _ := json.Marshal(map[string]string{"path": src})
		return string(b)
	}())
	if err != nil {
		t.Fatalf("parse error = %v", err)
	}
	raw, _ = json.Marshal(data)
	var parseMap map[string]any
	_ = json.Unmarshal(raw, &parseMap)
	if parseMap["cover"] != nil {
		t.Fatalf("TXT parse cover = %#v, want nil", parseMap["cover"])
	}
	if parseMap["book"] == nil {
		t.Fatalf("parse book missing")
	}

	// delete
	data, _, err = exec(t, root, "delete", `{"book_id":1}`)
	if err != nil {
		t.Fatalf("delete error = %v", err)
	}
	raw, _ = json.Marshal(data)
	var delMap map[string]any
	_ = json.Unmarshal(raw, &delMap)
	if delMap["deleted"] != true {
		t.Fatalf("delete = %#v", delMap)
	}
}
