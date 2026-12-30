"""Library 服务层测试（离线：注入 fake runner / fake vector store / tmp user DB）"""

import json
import sqlite3

import pytest

from services import library_service as ls
from services.library_service import (
    EngineError,
    Err,
    Ok,
    RunnerResult,
    create_library_service,
    lookup_python_format,
    lookup_python_scraper,
    make_library_chunk_id,
    register_format,
    register_hook,
    register_scraper,
    reset_registries_for_tests,
    split_chapter_chunks,
    split_text_chunks,
)


@pytest.fixture(autouse=True)
def _clean_registries():
    reset_registries_for_tests()
    yield
    reset_registries_for_tests()


def _ok_stdout(data, warnings=None):
    return json.dumps({
        "ok": True,
        "data": data,
        "warnings": warnings or [],
        "meta": {"engine_version": "0.3.0", "contract_version": "1"},
    }, ensure_ascii=False)


def _err_stdout(code, message, details=None):
    return json.dumps({
        "ok": False,
        "error": {"code": code, "message": message, "details": details or {}},
        "warnings": [],
        "meta": {"engine_version": "0.3.0", "contract_version": "1"},
    }, ensure_ascii=False)


def ok_result(data, warnings=None):
    return RunnerResult(0, _ok_stdout(data, warnings), "")


def err_result(code, message, details=None, rc=2):
    return RunnerResult(rc, _err_stdout(code, message, details), "")


class CommandRunner:
    """按 command 分发响应，并记录调用参数。"""

    def __init__(self, handler=None, responses=None):
        self.handler = handler
        self.responses = list(responses or [])
        self.calls = []

    def __call__(self, argv, stdin_text):
        command = argv[-1]
        payload = json.loads(stdin_text) if stdin_text else {}
        self.calls.append((command, payload))
        if self.handler is not None:
            return self.handler(command, payload)
        if not self.responses:
            raise AssertionError(f"unexpected runner call: {command}")
        return self.responses.pop(0)


def make_service(tmp_path, runner, **kwargs):
    return create_library_service(
        tmp_path / "library",
        engine_path=tmp_path / "ebook-core",
        runner=runner,
        user_db=tmp_path / "library-user.db",
        **kwargs,
    )


class FakeVectorStore:
    def __init__(self):
        self._state = {"_text_store": {}}
        self.added_batches = []
        self.deleted_sources = []
        self.search_results = []
        self.keyword_results = []

    def list_entries(self, source_filter=None):
        items = []
        for doc_id, meta in self._state["_text_store"].items():
            src = meta.get("source", "")
            if source_filter and source_filter not in src:
                continue
            items.append({"id": doc_id, "source": src, "chunk_index": meta.get("chunk_index", 0)})
        return items

    def add_chunks(self, chunks):
        self.added_batches.append(list(chunks))
        for chunk in chunks:
            self._state["_text_store"][chunk["id"]] = dict(chunk)

    def delete_by_source(self, source):
        ids = [k for k, v in self._state["_text_store"].items() if v.get("source") == source]
        for k in ids:
            self._state["_text_store"].pop(k, None)
        self.deleted_sources.append(source)
        return len(ids)

    def search(self, query, top_k=5):
        return list(self.search_results)[:top_k]

    def keyword_search(self, query, top_k=5):
        return list(self.keyword_results)[:top_k]


class FakeSourceManifest:
    def __init__(self):
        self.entries = []

    def record_library_sources(self, entries):
        self.entries.extend(entries)
        return "ok"


# ============================================================
# library-user.db
# ============================================================

def test_user_db_progress_and_annotations(tmp_path):
    runner = CommandRunner(responses=[])
    service = make_service(tmp_path, runner)

    default_progress = service.get_progress(2, "EPUB", "alice")
    assert isinstance(default_progress, Ok)
    assert default_progress.value["cfi"] == ""
    assert default_progress.value["percent"] == 0.0

    saved = service.save_progress(1, "epubcfi(/6/4[c1]!/4)", 0.42, format="epub",
                                  chapter_id="c1", chapter_title="第一章", user_id="alice")
    assert isinstance(saved, Ok)
    assert saved.value["format"] == "EPUB"
    assert saved.value["percent"] == pytest.approx(0.42)

    updated = service.save_progress(1, "epubcfi(/6/4[c1]!/4/2/1:10)", 0.8,
                                    format="EPUB", chapter_id="c1", chapter_title="第一章", user_id="alice")
    assert isinstance(updated, Ok) and updated.value["percent"] == pytest.approx(0.8)
    assert service.get_progress(1, "EPUB", "alice").value["cfi"].endswith(":10)")
    # 用户隔离
    assert service.get_progress(1, "EPUB", "bob").value["cfi"] == ""
    # 非法百分比
    bad = service.save_progress(1, "x", 1.5, user_id="alice")
    assert isinstance(bad, Err) and bad.error.code == "E_INVALID_INPUT"

    # 数据库 Schema / WAL
    conn = sqlite3.connect(str(tmp_path / "library-user.db"))
    try:
        assert conn.execute("PRAGMA journal_mode").fetchone()[0].lower() == "wal"
        assert conn.execute("PRAGMA user_version").fetchone()[0] == 1
        tables = {r[0] for r in conn.execute("SELECT name FROM sqlite_master WHERE type='table'")}
        assert {"reading_progress", "annotations"} <= tables
    finally:
        conn.close()

    created = service.create_annotation(
        1, "epubcfi(/6/4[c1]!/4/2/1:0)", "被划线的文字",
        format="EPUB", note="我的想法", color="yellow",
        chapter_id="c1", chapter_title="第一章", user_id="alice",
    )
    assert isinstance(created, Ok)
    ann_id = created.value["id"]
    assert created.value["note"] == "我的想法"
    assert len(service.list_annotations(1, user_id="alice").value) == 1
    assert service.list_annotations(1, user_id="bob").value == []

    assert isinstance(service.create_annotation(1, "x", "y", color="orange", user_id="alice"), Err)

    patch_denied = service.update_annotation(ann_id, {"note": "hack"}, user_id="bob")
    assert isinstance(patch_denied, Err) and patch_denied.error.code == "E_NOT_FOUND"
    patched = service.update_annotation(ann_id, {"note": "修订", "color": "green"}, user_id="alice")
    assert isinstance(patched, Ok)
    assert patched.value["note"] == "修订" and patched.value["color"] == "green"
    assert isinstance(service.delete_annotation(ann_id, user_id="bob"), Err)
    deleted = service.delete_annotation(ann_id, user_id="alice")
    assert isinstance(deleted, Ok) and deleted.value["deleted"] is True
    assert service.list_annotations(1, user_id="alice").value == []

    # cleanup 清理用户数据
    service.save_progress(1, "cfi", 0.1, user_id="alice")
    service.create_annotation(1, "cfi", "text", user_id="alice")
    cleaned = service.cleanup_book_user_data(1)
    assert isinstance(cleaned, Ok)
    assert cleaned.value == {"progress": 1, "annotations": 1}
    assert service.get_progress(1, "EPUB", "alice").value["cfi"] == ""


def test_cover_lookup_reads_sqlite_without_engine(tmp_path):
    lib_root = tmp_path / "library"
    book_dir = lib_root / "books" / "Author A" / "书 (1)"
    book_dir.mkdir(parents=True)
    (book_dir / "cover.jpg").write_bytes(b"FULL-COVER")
    (book_dir / "thumb.jpg").write_bytes(b"THUMB-COVER")
    conn = sqlite3.connect(str(lib_root / "metadata.db"))
    conn.execute("CREATE TABLE books (id INTEGER PRIMARY KEY, path TEXT, cover TEXT)")
    conn.execute("INSERT INTO books(id, path, cover) VALUES (1, ?, ?)", ("Author A/书 (1)", "cover.jpg"))
    conn.commit()
    conn.close()

    def forbidden_runner(argv, stdin_text):
        raise AssertionError("cover_lookup must not invoke ebook-core or runner")

    service = make_service(tmp_path, CommandRunner(handler=forbidden_runner))

    thumb = service.cover_lookup(1, "thumb")
    assert isinstance(thumb, Ok)
    assert thumb.value == {"path": "Author A/书 (1)", "cover_file": "thumb.jpg"}
    full = service.cover_lookup(1, "full")
    assert isinstance(full, Ok) and full.value["cover_file"] == "cover.jpg"
    missing = service.cover_lookup(999, "thumb")
    assert isinstance(missing, Err) and missing.error.code == "E_NOT_FOUND"
    bad_size = service.cover_lookup(1, "large")
    assert isinstance(bad_size, Err) and bad_size.error.code == "E_INVALID_INPUT"
    assert service._state["calls"] == 0
    service.close()


# ============================================================
# Hook 注册、同步派发、节流与失败隔离
# ============================================================

def test_import_and_metadata_hooks_with_isolation(tmp_path):
    book_before = {
        "id": 5, "title": "旧名", "title_sort": "旧名", "authors": ["作者"],
        "author_sort": "作者", "tags": [], "series": None, "publisher": "",
        "pubdate": "", "language": "", "isbn": "", "rating": 0,
        "identifiers": {}, "comments": "",
    }
    book_after = dict(book_before, title="新名", tags=["科幻"])

    def handler(command, payload):
        if command == "import":
            if "duplicate" in payload.get("path", ""):
                return ok_result({"book_id": 1, "status": "duplicate", "book": {"id": 1}})
            return ok_result({
                "book_id": 9, "status": "imported", "formats": ["EPUB"],
                "book": {"id": 9, "title": "导入之书", "authors": ["作者 A"], "tags": ["科幻"]},
            })
        if command == "get":
            detail = book_before if "import" not in str(payload.get("_phase")) else book_after
            return ok_result({"book": book_before if payload.get("book_id") == 5 else book_after})
        if command == "update-metadata":
            if payload.get("patch") == {"noop": True}:
                return ok_result({"book": book_before, "changed_fields": []})
            return ok_result({"book": book_after, "changed_fields": ["title", "tags"]})
        if command == "delete":
            return ok_result({"book_id": 5, "deleted": True})
        return err_result("E_INVALID_INPUT", f"unexpected {command}")

    runner = CommandRunner(handler=handler)
    service = make_service(tmp_path, runner)

    imported_events = []
    update_events = []

    def bad_hook(_event):
        raise RuntimeError("hook crashed")

    def err_hook(_event):
        return Err(EngineError("E_HOOK", "hook returned error", {}))

    def ok_import_hook(event):
        imported_events.append(event.to_dict())
        return Ok(None)

    register_hook("on_book_imported", bad_hook)
    register_hook("on_book_imported", err_hook)
    register_hook("on_book_imported", ok_import_hook)
    register_hook("on_metadata_updated", lambda ev: update_events.append(ev.to_dict()) or Ok(None))

    res = service.import_file(tmp_path / "book.epub", metadata={"title": "X"})
    assert isinstance(res, Ok)
    assert len(imported_events) == 1
    payload = imported_events[0]["payload"]
    assert payload["book_id"] == 9 and payload["status"] == "imported"
    assert payload["formats"] == ["EPUB"]
    assert payload["metadata"]["title"] == "导入之书"
    assert payload["source_path"].endswith("book.epub")
    assert "occurred_at" in payload and imported_events[0]["emitted_at"]
    # 两个失败 hook 被隔离记录，未影响主操作与后续 hook
    assert len(service._state["_hook_errors"]) == 2

    # duplicate 不触发 import hook
    service.import_file(tmp_path / "duplicate.epub")
    assert len(imported_events) == 1

    res = service.update_metadata(5, {"title": "新名", "tags": ["科幻"]}, reshelve=False)
    assert isinstance(res, Ok)
    assert len(update_events) == 1
    up = update_events[0]["payload"]
    assert up["book_id"] == 5 and up["changed_fields"] == ["title", "tags"]
    assert up["before"]["title"] == "旧名" and up["after"]["title"] == "新名"

    res = service.update_metadata(5, {"noop": True}, reshelve=False)
    assert isinstance(res, Ok)
    assert len(update_events) == 1


def test_highlight_hook_and_chapter_read_throttle(tmp_path):
    now = [100.0]

    def handler(command, payload):
        if command == "chapter":
            cid = payload.get("chapter_id") or "c1"
            return ok_result({
                "book_id": payload.get("book_id", 1), "format": "EPUB",
                "chapter_id": cid, "title": f"标题-{cid}", "href": f"text/{cid}.xhtml",
                "cfi_base": f"epubcfi(/6/4[{cid}]!/4)", "content": "<p>正文</p>",
                "text": "正文", "char_count": 2, "prev_chapter_id": None,
                "next_chapter_id": None,
            })
        if command == "delete":
            return ok_result({"book_id": payload.get("book_id", 1), "deleted": True})
        if command == "get":
            return ok_result({"book": {"id": 1, "title": "T"}})
        return err_result("E_INVALID_INPUT", "unexpected")

    runner = CommandRunner(handler=handler)
    service = make_service(tmp_path, runner, clock=lambda: now[0])

    chapter_events = []
    highlight_events = []
    register_hook("on_chapter_read", lambda ev: chapter_events.append(ev.to_dict()) or Ok(None))
    register_hook("on_highlight_created", lambda ev: highlight_events.append(ev.to_dict()) or Ok(None))

    assert isinstance(service.chapter(1, "c1", format="EPUB", user_id="alice"), Ok)
    assert len(chapter_events) == 1
    ev = chapter_events[0]["payload"]
    assert ev["book_id"] == 1 and ev["chapter_id"] == "c1" and ev["user_id"] == "alice"
    assert ev["format"] == "EPUB" and ev["cfi"] == "epubcfi(/6/4[c1]!/4)"
    assert ev["percent"] == 0.0 and "occurred_at" in ev

    # 5 分钟内同用户同章节不重复触发
    now[0] = 200.0
    assert isinstance(service.chapter(1, "c1", format="EPUB", user_id="alice"), Ok)
    assert len(chapter_events) == 1
    # 到 5 分钟边界后再次触发
    now[0] = 400.0
    assert isinstance(service.chapter(1, "c1", format="EPUB", user_id="alice"), Ok)
    assert len(chapter_events) == 2
    # 不同章节 / 不同用户分别触发
    assert isinstance(service.chapter(1, "c2", format="EPUB", user_id="alice"), Ok)
    assert isinstance(service.chapter(1, "c1", format="EPUB", user_id="bob"), Ok)
    assert len(chapter_events) == 4

    ann = service.create_annotation(1, "epubcfi(/6/4[c1]!/4/2/1:0)", "摘录",
                                    format="EPUB", note="想法", color="blue",
                                    chapter_id="c1", chapter_title="第一章", user_id="alice")
    assert isinstance(ann, Ok)
    assert len(highlight_events) == 1
    hp = highlight_events[0]["payload"]
    assert hp["annotation_id"] == ann.value["id"] and hp["color"] == "blue"
    assert hp["user_id"] == "alice" and hp["text_excerpt"] == "摘录"

    # 删除书目触发用户数据补偿清理
    assert isinstance(service.save_progress(1, "cfi", 0.3, user_id="alice"), Ok)
    assert service.list_annotations(1, user_id="alice").value
    assert isinstance(service.delete_book(1), Ok)
    assert service.list_annotations(1, user_id="alice").value == []
    assert service.get_progress(1, "EPUB", "alice").value["cfi"] == ""


# ============================================================
# 纯函数切片 / 锚点 / chunk ID
# ============================================================

def test_chunking_pure_boundary_and_idempotent():
    text = "".join(f"第{i}句内容。" for i in range(300))
    chunks = split_chapter_chunks(
        text, book_id=42, format="epub", chapter_id="ch1",
        chapter_title="第一章", cfi_base="epubcfi(/6/4[ch1]!/4)",
    )
    again = split_chapter_chunks(
        text, book_id=42, format="epub", chapter_id="ch1",
        chapter_title="第一章", cfi_base="epubcfi(/6/4[ch1]!/4)",
    )
    assert chunks == again
    assert len(chunks) > 1
    ids = [c["id"] for c in chunks]
    assert len(ids) == len(set(ids))
    for index, chunk in enumerate(chunks):
        assert len(chunk["text"]) <= 800
        assert len(chunk["id"]) <= 64 and chunk["id"].isascii()
        assert chunk["id"].startswith("lib42_epub_")
        assert chunk["chunk_index"] == index
        assert chunk["source"] == "library/42/EPUB#ch1"
        assert chunk["book_id"] == 42 and chunk["format"] == "EPUB"
        assert chunk["chapter_id"] == "ch1" and chunk["chapter_title"] == "第一章"
        assert chunk["citation"].startswith("calibre://42#epubcfi(")
        assert chunk["cfi"].startswith("epubcfi(/6/4[ch1]!/4/2/1:")
    assert chunks[0]["cfi"] == "epubcfi(/6/4[ch1]!/4/2/1:0)"
    # 句子边界：切片以中文句号结尾
    assert all(c["text"].endswith("。") for c in chunks)

    # 段落优先切分
    para_text = "\n\n".join("A" * 150 for _ in range(10))
    raw_chunks = split_text_chunks(para_text, size=400, overlap=80)
    assert len(raw_chunks) > 1
    assert all(len(c[1]) <= 400 for c in raw_chunks)

    # 非 EPUB 锚点
    txt_chunks = split_chapter_chunks("hello", book_id=7, format="TXT", chapter_id="c0")
    assert txt_chunks[0]["cfi"] == "ariadne:c0:0"
    assert txt_chunks[0]["citation"] == "calibre://7#ariadne:c0:0"
    assert txt_chunks[0]["text"] == "hello"
    assert make_library_chunk_id(7, "TXT", "c0", 0) == txt_chunks[0]["id"]
    # 空白文本无切片
    assert split_chapter_chunks("  \n ", book_id=1, format="TXT", chapter_id="c0") == []


# ============================================================
# RAG / 混合检索 / source manifest
# ============================================================

def test_ingest_rag_lazy_idempotent_and_hybrid_search(tmp_path):
    long_text = "".join(f"三体世界第{i}段故事。" for i in range(120))  # >800 字

    def handler(command, payload):
        if command == "manifest":
            return ok_result({
                "book_id": 7, "format": "EPUB",
                "spine": [], "toc": [], "resources": [],
                "chapters": [
                    {"id": "c1", "title": "第一章", "href": "text/c1.xhtml", "cfi_base": "epubcfi(/6/4[c1]!/4)"},
                    {"id": "c2", "title": "第二章", "href": "text/c2.xhtml", "cfi_base": "epubcfi(/6/6[c2]!/4)"},
                ],
            })
        if command == "chapter":
            cid = payload.get("chapter_id")
            if cid == "c1":
                return ok_result({
                    "book_id": 7, "format": "EPUB", "chapter_id": "c1", "title": "第一章",
                    "href": "text/c1.xhtml", "cfi_base": "epubcfi(/6/4[c1]!/4)",
                    "content": "<p>...</p>", "text": long_text, "char_count": len(long_text),
                    "prev_chapter_id": None, "next_chapter_id": "c2",
                })
            if cid == "c2":
                return ok_result({
                    "book_id": 7, "format": "EPUB", "chapter_id": "c2", "title": "第二章",
                    "href": "text/c2.xhtml", "cfi_base": "epubcfi(/6/6[c2]!/4)",
                    "content": "<p>短</p>", "text": "短章节内容。", "char_count": 6,
                    "prev_chapter_id": "c1", "next_chapter_id": None,
                })
            return err_result("E_NOT_FOUND", "chapter not found", {"chapter_id": cid}, 3)
        if command == "search":
            return ok_result({
                "total": 1,
                "items": [{
                    "book": {"id": 7, "title": "三体", "authors": ["刘慈欣"], "formats": ["EPUB"]},
                    "snippet": "三体世界片段",
                }],
            })
        return err_result("E_INVALID_INPUT", "unexpected")

    runner = CommandRunner(handler=handler)
    fake_vs = FakeVectorStore()
    fake_manifest = FakeSourceManifest()
    service = make_service(tmp_path, runner, vector_store=fake_vs, source_manifest=fake_manifest)

    res = service.ingest_rag(7)
    assert isinstance(res, Ok)
    value = res.value
    assert value["book_id"] == 7 and value["format"] == "EPUB"
    assert value["chapters"] == 2
    assert value["chunks_added"] >= 2
    assert value["chunks_deleted"] == 0
    stored = fake_vs._state["_text_store"]
    sources = {meta["source"] for meta in stored.values()}
    assert sources == {"library/7/EPUB#c1", "library/7/EPUB#c2"}
    first = next(meta for meta in stored.values() if meta["source"] == "library/7/EPUB#c1")
    assert first["book_id"] == 7 and first["format"] == "EPUB" and first["chapter_id"] == "c1"
    assert first["citation"].startswith("calibre://7#epubcfi(")
    assert len(fake_manifest.entries) == 2
    assert fake_manifest.entries[0]["citation_prefix"] == "calibre://7#"
    assert all(e["source"].startswith("library/7/EPUB#") for e in fake_manifest.entries)

    # 幂等：再次入库不新增
    before_count = len(stored)
    res2 = service.ingest_rag(7)
    assert isinstance(res2, Ok)
    assert res2.value["chunks_added"] == 0 and res2.value["chunks_deleted"] == 0
    assert len(fake_vs._state["_text_store"]) == before_count

    # force 重建指定章节
    c1_count = sum(1 for meta in stored.values() if meta["source"] == "library/7/EPUB#c1")
    res3 = service.ingest_rag(7, chapter_ids=["c1"], force=True)
    assert isinstance(res3, Ok)
    assert res3.value["chunks_deleted"] == c1_count
    assert res3.value["chunks_added"] == c1_count
    assert any(meta["source"] == "library/7/EPUB#c2" for meta in fake_vs._state["_text_store"].values())

    # 不存在的章节
    missing = service.ingest_rag(7, chapter_ids=["missing"])
    assert isinstance(missing, Err) and missing.error.code == "E_NOT_FOUND"

    # hybrid_search：结构化 + 语义 + 关键词融合，并补全 calibre 引用
    fake_vs.search_results = [
        {"id": "vec1", "text": "三体世界内容", "content": "三体世界内容",
         "source": "library/7/EPUB#c1", "score": 0.9, "chunk_index": 0},
        {"id": "vec2", "text": "笔记内容", "source": "notes/a.md", "score": 0.5, "chunk_index": 0},
    ]
    fake_vs.keyword_results = [
        {"id": "vec1", "text": "三体世界内容", "content": "三体世界内容",
         "source": "library/7/EPUB#c1", "score": 2.0, "chunk_index": 0},
    ]
    hybrid = service.hybrid_search("三体", top_k=3)
    assert isinstance(hybrid, Ok)
    h = hybrid.value
    assert len(h["structured"]) == 1
    assert h["structured"][0]["book_id"] == 7
    assert len(h["semantic"]) == 2  # 去重后
    lib_item = next(item for item in h["semantic"] if item["id"] == "vec1")
    assert lib_item["citation"] == "calibre://7#ariadne:c1:0"
    assert lib_item["book_id"] == 7 and lib_item["chapter_id"] == "c1"
    assert len(h["items"]) == 3

    # 无向量库时 ingest 返回明确错误；hybrid 仍可返回结构化结果
    service_no_vec = make_service(tmp_path / "novec", CommandRunner(handler=handler))
    no_vec_ingest = service_no_vec.ingest_rag(7)
    assert isinstance(no_vec_ingest, Err) and no_vec_ingest.error.code == "E_RAG_UNAVAILABLE"
    only_struct = service_no_vec.hybrid_search("三体", top_k=3)
    assert isinstance(only_struct, Ok)
    assert len(only_struct.value["structured"]) == 1


def test_source_manifest_extension_preserves_existing_scan(tmp_path):
    from source.source_manifest import create_source_manifest

    source_dir = tmp_path / "source"
    kb_dir = tmp_path / "kb"
    source_dir.mkdir()
    (source_dir / "a.md").write_text("# A\n文档 A", encoding="utf-8")
    kb_dir.mkdir()
    (kb_dir / "b.md").write_text("# B\n文档 B", encoding="utf-8")
    manifest_path = tmp_path / "fast_memory" / "source_manifest.md"
    lib_sources_path = tmp_path / "fast_memory" / "source_manifest_library.json"

    sm = create_source_manifest(
        source_dir, manifest_path,
        knowledge_base_dir=kb_dir,
        library_sources_path=lib_sources_path,
    )
    base_report = sm.refresh()
    base_text = sm.get_full_manifest()
    assert "a.md" in base_text and "kb/b.md" in base_text
    assert "Ariadne Library 溯源" not in base_text
    assert base_report

    sm.record_library_sources([{
        "source": "library/7/EPUB#ch1",
        "book_id": 7,
        "format": "EPUB",
        "chapter_id": "ch1",
        "chapter_title": "第一章",
        "citation_prefix": "calibre://7#",
        "updated_at": "2026-12-29T00:00:00Z",
    }])
    text = sm.get_full_manifest()
    assert "a.md" in text and "kb/b.md" in text
    assert "Ariadne Library 溯源" in text
    assert "library/7/EPUB#ch1" in text
    assert "书籍 ID: 7" in text and "引用前缀: `calibre://7#`" in text
    assert len(sm.list_library_sources()) == 1
    # 再次 refresh 不丢失 library 溯源段
    sm.refresh()
    assert "library/7/EPUB#ch1" in sm.get_full_manifest()


# ============================================================
# 注册表与高层 CLI 封装
# ============================================================

def test_python_registries_and_cli_wrappers(tmp_path):
    calls = []

    def handler(command, payload):
        calls.append((command, payload))
        if command == "version":
            return ok_result({"engine_version": "0.3.0", "contract_version": "1", "capabilities": []})
        if command == "parse":
            return ok_result({"book": {"metadata": {"title": "t"}}, "cover": None})
        if command == "list":
            return ok_result({"total": 0, "items": []})
        if command == "search":
            return ok_result({"total": 0, "items": []})
        if command == "update-metadata":
            return ok_result({"book": {"id": 1, "title": "t"}, "changed_fields": []})
        if command == "manifest":
            return ok_result({"book_id": 1, "format": "EPUB", "chapters": [], "resources": []})
        if command == "convert":
            return ok_result({"output_path": payload.get("output_path"), "format": "MD", "bytes": 1, "warnings": []})
        return ok_result({})

    service = make_service(tmp_path, CommandRunner(handler=handler))

    register_scraper("demo_scraper", lambda q, fetch: [])
    register_format(".demo", lambda src: src, None)
    assert lookup_python_scraper("demo_scraper") is not None
    fmt = lookup_python_format("demo")
    assert fmt is not None and fmt[0] is not None
    with pytest.raises(ValueError):
        register_hook("", lambda ev: Ok(None))
    with pytest.raises(ValueError):
        register_scraper("", lambda q, f: [])
    with pytest.raises(ValueError):
        register_format("", lambda s: s)

    assert service.init_library().value == {}
    assert service.parse_file(tmp_path / "a.epub", format="EPUB").value["book"]["metadata"]["title"] == "t"
    assert service.list_books(limit=10, offset=0, sort="title", order="asc").value["total"] == 0
    assert service.search_books("author:abc", limit=3).value["total"] == 0
    assert service.manifest(1, "EPUB").value["format"] == "EPUB"
    assert service.extract_resource(1, "images/a.png", "EPUB").value == {}
    assert service.update_metadata(1, {"tags": ["x"]}, reshelve=False).value["changed_fields"] == []
    assert service.reindex(book_ids=[1], force=True).value == {}
    assert service.rebuild(from_opf=True).value == {}
    assert service.verify(check_hashes=True, check_fts=False).value == {}
    assert service.scrape(isbn="9780306406157", providers=["openlibrary"]).value == {}
    assert service.convert(book_id=1, to="md", output_path=tmp_path / "out.md").value["format"] == "MD"

    command_map = [c for c, _ in calls]
    assert "parse" in command_map and "convert" in command_map and "verify" in command_map
    convert_payload = next(p for c, p in calls if c == "convert")
    assert convert_payload["output_path"] == str(tmp_path / "out.md")
    parse_payload = next(p for c, p in calls if c == "parse")
    assert parse_payload["path"] == str(tmp_path / "a.epub")

    # status 在无 metadata.db 时返回 0 计数
    status = service.status()
    assert isinstance(status, Ok)
    assert status.value["books"] == 0 and status.value["formats"] == 0
    assert status.value["engine_version"] == "0.3.0"
