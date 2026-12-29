package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"ariadne/ebook-core/internal/apperr"
)

type searchFixture struct {
	store    *Store
	santiID  int64
	earthID  int64
	noAuthID int64
	coverID  int64
	mathID   int64
}

func setupSearchFixture(t *testing.T) searchFixture {
	t.Helper()
	s, root := openTestStore(t)
	dir := t.TempDir()
	fx := searchFixture{store: s}

	texts := []struct {
		file    string
		content string
		patch   string
	}{
		{
			file:    "santi.txt",
			content: "第一章 三体世界\n黑暗森林法则与你好世界。",
			patch:   `{"title":"三体","authors":["刘慈欣"],"tags":["科幻","小说"],"series":{"name":"三体","index":1},"rating":5,"isbn":"978-0-306-40615-7","language":"zh","pubdate":"2024-01-02","publisher":"重庆出版社","identifiers":{"google":"g-santi"}}`,
		},
		{
			file:    "earth.txt",
			content: "第一章 前传\n三体 前传内容。",
			patch:   `{"title":"地球往事","authors":["刘慈欣"],"tags":["科幻"],"rating":4}`,
		},
		{
			file:    "noauthor.txt",
			content: "没有作者的正文",
			patch:   `{"title":"无作者的书","tags":["其他"],"rating":3}`,
		},
		{
			file:    "math.txt",
			content: "percent content",
			patch:   `{"title":"100% Math","authors":["Author M"],"rating":2}`,
		},
	}
	for _, item := range texts {
		p := writeTempFile(t, dir, item.file, item.content)
		res, err := s.Import(context.Background(), ImportOptions{Path: p, Metadata: mustPatch(t, item.patch)})
		if err != nil {
			t.Fatalf("import %s: %v", item.file, err)
		}
		switch item.file {
		case "santi.txt":
			fx.santiID = res.BookID
		case "earth.txt":
			fx.earthID = res.BookID
		case "noauthor.txt":
			fx.noAuthID = res.BookID
		case "math.txt":
			fx.mathID = res.BookID
		}
	}
	// EPUB 带封面
	epubPath := filepath.Join(dir, "cover.epub")
	if err := os.WriteFile(epubPath, buildStoreEPUB(t, "封面之书", "Author E", makeCoverPNG(t, 64, 96), []byte{1, 2, 3}), 0o644); err != nil {
		t.Fatalf("write epub: %v", err)
	}
	epubRes, err := s.Import(context.Background(), ImportOptions{
		Path: epubPath, Metadata: mustPatch(t, `{"title":"封面之书","authors":["Author E"],"tags":["测试"]}`),
	})
	if err != nil {
		t.Fatalf("import epub: %v", err)
	}
	fx.coverID = epubRes.BookID
	_ = root
	return fx
}

func (fx searchFixture) run(t *testing.T, query string) (SearchResult, error) {
	t.Helper()
	return fx.store.Search(context.Background(), SearchOptions{Query: query})
}

func idsOf(res SearchResult) map[int64]bool {
	out := map[int64]bool{}
	for _, item := range res.Items {
		out[item.Book.ID] = true
	}
	return out
}

func TestSearchDSLFilters(t *testing.T) {
	fx := setupSearchFixture(t)

	cases := []struct {
		name      string
		query     string
		wantTotal int
		wantIDs   []int64
	}{
		{name: "author and tag", query: "author:刘慈欣 and tag:科幻", wantTotal: 2, wantIDs: []int64{fx.santiID, fx.earthID}},
		{name: "author not tag", query: "author:刘慈欣 AND NOT tag:小说", wantTotal: 1, wantIDs: []int64{fx.earthID}},
		{name: "not author includes empty authors", query: "not author:刘慈欣", wantTotal: 3, wantIDs: []int64{fx.noAuthID, fx.coverID, fx.mathID}},
		{name: "bare metadata term", query: "三体", wantTotal: 1, wantIDs: []int64{fx.santiID}},
		{name: "title exact", query: `title="三体"`, wantTotal: 1, wantIDs: []int64{fx.santiID}},
		{name: "isbn hyphen insensitive", query: "isbn:978-0-306-40615-7", wantTotal: 1, wantIDs: []int64{fx.santiID}},
		{name: "format epub", query: "format:epub", wantTotal: 1, wantIDs: []int64{fx.coverID}},
		{name: "identifier type:value", query: "identifier:google:g-santi", wantTotal: 1, wantIDs: []int64{fx.santiID}},
		{name: "pubdate year prefix", query: "pubdate:2024", wantTotal: 1, wantIDs: []int64{fx.santiID}},
		{name: "pubdate comparison", query: "pubdate:>=2024-01-01", wantTotal: 1, wantIDs: []int64{fx.santiID}},
		{name: "pubdate not equal includes nulls", query: "pubdate:!=2024", wantTotal: 4},
		{name: "rating gte", query: "rating:>=4", wantTotal: 2, wantIDs: []int64{fx.santiID, fx.earthID}},
		{name: "series contains", query: "series:三体", wantTotal: 1, wantIDs: []int64{fx.santiID}},
		{name: "has cover", query: "has:cover", wantTotal: 1, wantIDs: []int64{fx.coverID}},
		{name: "not has cover", query: "not has:cover", wantTotal: 4},
		{name: "publisher", query: "publisher:重庆", wantTotal: 1, wantIDs: []int64{fx.santiID}},
		{name: "language normalized", query: "lang:zh-CN", wantTotal: 2, wantIDs: []int64{fx.santiID, fx.coverID}},
		{name: "literal percent escape", query: "title:%", wantTotal: 1, wantIDs: []int64{fx.mathID}},
		{name: "or group", query: "tag:测试 or tag:其他", wantTotal: 2, wantIDs: []int64{fx.noAuthID, fx.coverID}},
		{name: "negated term minus", query: "-tag:科幻", wantTotal: 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := fx.run(t, tc.query)
			if err != nil {
				t.Fatalf("Search(%q) error = %v", tc.query, err)
			}
			if res.Total != tc.wantTotal {
				t.Fatalf("Search(%q) total = %d, want %d (items=%#v)", tc.query, res.Total, tc.wantTotal, res.Items)
			}
			if len(tc.wantIDs) > 0 {
				got := idsOf(res)
				for _, id := range tc.wantIDs {
					if !got[id] {
						t.Fatalf("Search(%q) missing id %d, got=%#v", tc.query, id, got)
					}
				}
			}
		})
	}
}

func TestSearchFullTextTrigramAndShortFallback(t *testing.T) {
	fx := setupSearchFixture(t)

	// 4 字中文走 trigram FTS
	res, err := fx.run(t, "text:黑暗森林")
	if err != nil {
		t.Fatalf("text trigram error = %v", err)
	}
	if res.Total != 1 || res.Items[0].Book.ID != fx.santiID || res.Items[0].Snippet == "" {
		t.Fatalf("text trigram = %#v", res)
	}
	if len([]rune(res.Items[0].Snippet)) > 240 {
		t.Fatalf("snippet too long: %d", len([]rune(res.Items[0].Snippet)))
	}

	// 2 字中文走 LIKE 回退
	res, err = fx.run(t, "text:三体")
	if err != nil {
		t.Fatalf("short fallback error = %v", err)
	}
	if res.Total != 2 {
		t.Fatalf("short fallback total = %d, items=%#v", res.Total, res.Items)
	}
	got := idsOf(res)
	if !got[fx.santiID] || !got[fx.earthID] {
		t.Fatalf("short fallback ids = %#v", got)
	}

	// 多词 AND（长词 + 短词必须同时命中同一本书）
	res, err = fx.run(t, `tag:科幻 and text:"黑暗森林 法则"`)
	if err != nil {
		t.Fatalf("combined text error = %v", err)
	}
	if res.Total != 1 || res.Items[0].Book.ID != fx.santiID {
		t.Fatalf("combined text = %#v", res)
	}
	res, err = fx.run(t, `tag:科幻 and text:前传`)
	if err != nil || res.Total != 1 || res.Items[0].Book.ID != fx.earthID {
		t.Fatalf("short text combined = (%#v, %v)", res, err)
	}

	// NOT text 空值安全
	res, err = fx.run(t, "tag:科幻 and not text:前传")
	if err != nil || res.Total != 1 || res.Items[0].Book.ID != fx.santiID {
		t.Fatalf("not text = (%#v, %v)", res, err)
	}

	// rank 模式默认按相关性
	res, err = fx.run(t, "text:三体")
	if err != nil || res.Total != 2 || len(res.Items) == 0 || res.Items[0].Rank == nil {
		t.Fatalf("rank mode = (%#v, %v)", res, err)
	}
}

func TestSearchInjectionAndEscaping(t *testing.T) {
	fx := setupSearchFixture(t)
	queries := []string{
		`title:"x' OR 1=1 --"`,
		`author:"'); DROP TABLE books; --"`,
		`text:"\" OR 1=1 --"`,
		`text:"'; DROP TABLE books; --"`,
		`title:%`,
		`title:_`,
		`title:\`,
	}
	for _, q := range queries {
		res, err := fx.run(t, q)
		if err != nil {
			t.Fatalf("Search(%q) error = %v", q, err)
		}
		if q == `title:"x' OR 1=1 --"` || q == `author:"'); DROP TABLE books; --"` {
			if res.Total != 0 {
				t.Fatalf("injection query %q returned %d rows", q, res.Total)
			}
		}
	}
	// 表仍完整
	list, err := fx.store.List(ListOptions{})
	if err != nil || list.Total != 5 {
		t.Fatalf("books table damaged: total=%d err=%v", list.Total, err)
	}
}

func TestSearchSortPaginationAndErrors(t *testing.T) {
	fx := setupSearchFixture(t)
	base := SearchOptions{Query: "tag:科幻", Sort: "title", Order: "asc", Limit: 1, Offset: 0}
	res, err := fx.store.Search(context.Background(), base)
	if err != nil {
		t.Fatalf("search page 1 error = %v", err)
	}
	if res.Total != 2 || len(res.Items) != 1 {
		t.Fatalf("page1 = %#v", res)
	}
	firstID := res.Items[0].Book.ID
	base.Offset = 1
	res2, err := fx.store.Search(context.Background(), base)
	if err != nil {
		t.Fatalf("search page 2 error = %v", err)
	}
	if len(res2.Items) != 1 || res2.Items[0].Book.ID == firstID {
		t.Fatalf("page2 = %#v (first=%d)", res2, firstID)
	}
	if _, err := fx.store.Search(context.Background(), SearchOptions{Query: "tag:科幻", Sort: "rank"}); apperr.From(err).Code != "E_INVALID_INPUT" {
		t.Fatalf("rank without text error = %v", err)
	}
	if _, err := fx.store.Search(context.Background(), SearchOptions{Query: "tag:科幻", Sort: "bogus"}); apperr.From(err).Code != "E_INVALID_INPUT" {
		t.Fatalf("bad sort error = %v", err)
	}
	if _, err := fx.store.Search(context.Background(), SearchOptions{Query: "tag:科幻", Order: "sideways"}); apperr.From(err).Code != "E_INVALID_INPUT" {
		t.Fatalf("bad order error = %v", err)
	}
	if _, err := fx.store.Search(context.Background(), SearchOptions{Query: "tag:科幻", Limit: 999}); apperr.From(err).Code != "E_INVALID_INPUT" {
		t.Fatalf("bad limit error = %v", err)
	}
	if _, err := fx.store.Search(context.Background(), SearchOptions{Query: "unknown:x"}); apperr.From(err).Code != "E_INVALID_INPUT" {
		t.Fatalf("bad field error = %v", err)
	}
}

func TestFTSReindexIdempotentAndDirtyQueueRecovery(t *testing.T) {
	s, _ := openTestStore(t)
	dir := t.TempDir()
	p := writeTempFile(t, dir, "idem.txt", "第一章 内容\n用于幂等与脏队列测试。")
	res, err := s.Import(context.Background(), ImportOptions{Path: p})
	if err != nil {
		t.Fatal(err)
	}
	id := res.BookID

	// 首次无变化：跳过
	r1, err := s.ReindexFTS(context.Background(), ReindexOptions{})
	if err != nil {
		t.Fatalf("reindex 1 error = %v", err)
	}
	if r1.Indexed != 0 || r1.Skipped != 1 {
		t.Fatalf("reindex 1 = %#v", r1)
	}

	// 模拟 FTS 行丢失 + 脏标记入队：应恢复重建
	if _, err := s.fts.Exec("DELETE FROM books_text WHERE book = ?", id); err != nil {
		t.Fatal(err)
	}
	if err := s.enqueueDirty(id, "TXT"); err != nil {
		t.Fatal(err)
	}
	r2, err := s.ReindexFTS(context.Background(), ReindexOptions{})
	if err != nil {
		t.Fatalf("reindex recovery error = %v", err)
	}
	if r2.Indexed != 1 || r2.Skipped != 0 {
		t.Fatalf("reindex recovery = %#v", r2)
	}
	var dirty int
	_ = s.fts.QueryRow("SELECT COUNT(*) FROM dirtied_formats WHERE book = ?", id).Scan(&dirty)
	if dirty != 0 {
		t.Fatalf("dirty queue not cleared: %d", dirty)
	}

	// 已有相同文本但存在脏标记：不跳过
	if _, err := s.fts.Exec("INSERT OR REPLACE INTO dirtied_formats(book, format, in_progress, queued_at) VALUES (?, 'TXT', 0, ?)", id, nowISO()); err != nil {
		t.Fatal(err)
	}
	r3, err := s.ReindexFTS(context.Background(), ReindexOptions{})
	if err != nil || r3.Indexed != 1 || r3.Skipped != 0 {
		t.Fatalf("reindex dirty same hash = (%#v, %v)", r3, err)
	}

	// 再跑一次幂等跳过
	r4, err := s.ReindexFTS(context.Background(), ReindexOptions{})
	if err != nil || r4.Indexed != 0 || r4.Skipped != 1 {
		t.Fatalf("reindex idempotent = (%#v, %v)", r4, err)
	}

	// 错误状态行即便哈希未变也应重抽
	if _, err := s.fts.Exec("UPDATE books_text SET err_msg = 'EMPTY_TEXT' WHERE book = ?", id); err != nil {
		t.Fatal(err)
	}
	r5, err := s.ReindexFTS(context.Background(), ReindexOptions{})
	if err != nil || r5.Indexed != 1 || r5.Skipped != 0 {
		t.Fatalf("reindex error row = (%#v, %v)", r5, err)
	}
	// force 强制重抽
	r6, err := s.ReindexFTS(context.Background(), ReindexOptions{Force: true})
	if err != nil || r6.Indexed != 1 {
		t.Fatalf("reindex force = (%#v, %v)", r6, err)
	}
}
