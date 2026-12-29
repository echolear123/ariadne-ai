"""Library Agent 插件测试：8 个核心工具、错误隔离、画布/笔记对接与 loader 协议"""

import json
from pathlib import Path

import pytest

import config
import services.canvas_store as canvas_store
from plugins.library import main as library_plugin
from plugins.loader import create_plugin_loader
from services.library_service import EngineError, Err, Ok


class FakeService:
    def __init__(self):
        self.calls = []
        self.chapter_text = "0123456789abcdefghij"
        self.error_on = {}

    def search_books(self, query, limit=50, offset=0, sort=None, order=None):
        self.calls.append(("search_books", {"query": query, "limit": limit}))
        if "search_books" in self.error_on:
            return Err(self.error_on["search_books"])
        return Ok({
            "total": 1,
            "items": [{
                "book": {
                    "id": 7, "title": "三体", "authors": ["刘慈欣"],
                    "formats": ["EPUB"], "has_cover": True,
                },
                "snippet": "三体片段",
            }],
        })

    def get_book(self, book_id):
        self.calls.append(("get_book", book_id))
        if "get_book" in self.error_on:
            return Err(self.error_on["get_book"])
        return Ok({"book": {
            "id": book_id, "title": "三体", "authors": ["刘慈欣"],
            "formats": ["EPUB"], "has_cover": True, "format_files": [],
        }})

    def get_progress(self, book_id, format="EPUB", user_id="local"):
        self.calls.append(("get_progress", {"book_id": book_id, "format": format, "user_id": user_id}))
        return Ok({"book_id": book_id, "format": format, "user_id": user_id,
                   "cfi": "", "percent": 0.3, "chapter_id": "c1",
                   "chapter_title": "第一章", "updated_at": ""})

    def chapter(self, book_id, chapter_id=None, format=None, user_id="local", emit_hook=True):
        self.calls.append(("chapter", {"book_id": book_id, "chapter_id": chapter_id,
                                       "format": format, "user_id": user_id}))
        if "chapter" in self.error_on:
            return Err(self.error_on["chapter"])
        cid = chapter_id or "c1"
        return Ok({
            "book_id": book_id, "format": format or "EPUB",
            "chapter_id": cid, "title": "第一章",
            "href": f"text/{cid}.xhtml",
            "cfi_base": f"epubcfi(/6/4[{cid}]!/4)",
            "content": "<p>x</p>", "text": self.chapter_text,
            "char_count": len(self.chapter_text),
            "prev_chapter_id": "c0", "next_chapter_id": "c2",
        })

    def update_metadata(self, book_id, patch, reshelve=True):
        self.calls.append(("update_metadata", {"book_id": book_id, "patch": patch}))
        if "update_metadata" in self.error_on:
            return Err(self.error_on["update_metadata"])
        return Ok({"book": {"id": book_id, **patch}, "changed_fields": list(patch.keys())})

    def ingest_rag(self, book_id, format=None, chapter_ids=None, force=False, user_id="local"):
        self.calls.append(("ingest_rag", {"book_id": book_id, "format": format,
                                          "chapter_ids": chapter_ids, "force": force,
                                          "user_id": user_id}))
        if "ingest_rag" in self.error_on:
            return Err(self.error_on["ingest_rag"])
        return Ok({"book_id": book_id, "format": format or "EPUB",
                   "chunks_added": 2, "chunks_deleted": 0, "chapters": 1})

    def scrape(self, book_id=None, isbn=None, title=None, authors=None, providers=None):
        self.calls.append(("scrape", {"book_id": book_id, "isbn": isbn, "title": title,
                                      "authors": authors, "providers": providers}))
        if "scrape" in self.error_on:
            return Err(self.error_on["scrape"])
        return Ok({
            "candidates": [{"provider": "openlibrary", "title": "候选书"}],
            "provider_errors": [],
        })


class FakeNotes:
    def __init__(self):
        self.created = []

    def create(self, title, content, tags=None, source_refs=None, folder=""):
        self.created.append({
            "title": title, "content": content, "tags": tags,
            "source_refs": source_refs, "folder": folder,
        })
        return {"id": "note_123", "title": title, "content": content}


@pytest.fixture
def plugin_env(tmp_path, monkeypatch):
    import api.deps as api_deps
    fake = FakeService()
    notes = FakeNotes()
    monkeypatch.setattr(library_plugin, "_get_service", lambda: fake)
    monkeypatch.setattr(library_plugin, "_get_notes", lambda: notes)
    monkeypatch.setattr(api_deps, "get_library_service", lambda: fake)
    monkeypatch.setattr(canvas_store, "CANVASES_DIR", tmp_path / "canvases")
    monkeypatch.setattr(canvas_store, "VERSION_STORE", None)
    return fake, notes, tmp_path


def test_plugin_json_and_loader_expose_only_eight_core_tools(monkeypatch):
    plugin_dir = Path(config.PLUGINS_DIR) / "library"
    manifest = json.loads((plugin_dir / "plugin.json").read_text(encoding="utf-8"))
    names = [tool["name"] for tool in manifest["tools"]]
    expected = [
        "library_search", "library_get_book", "library_read_chapter",
        "library_update_metadata", "library_ingest_rag", "library_create_note",
        "library_send_to_canvas", "library_scrape_candidates",
    ]
    assert names == expected
    for tool in manifest["tools"]:
        assert tool["inputSchema"]["type"] == "object"

    loader = create_plugin_loader(Path(config.PLUGINS_DIR))
    tools = loader.mcp_list_tools()
    library_tools = [t for t in tools if t.get("plugin") == "library"]
    assert sorted(t["name"] for t in library_tools) == sorted(
        f"library.{name}" for name in expected
    )
    for forbidden in ("library.library_rebuild", "library.library_verify", "library.library_metadata_merge"):
        assert all(t["name"] != forbidden for t in tools)


def test_library_search_tool(plugin_env):
    fake, _, _ = plugin_env
    result = library_plugin.tool_call("library_search", {"query": "author:刘慈欣", "limit": 3})
    assert result["total"] == 1
    item = result["items"][0]
    assert item["book_id"] == 7 and item["title"] == "三体"
    assert item["authors"] == ["刘慈欣"] and item["formats"] == ["EPUB"]
    assert item["has_cover"] is True and item["snippet"] == "三体片段"
    assert fake.calls[-1] == ("search_books", {"query": "author:刘慈欣", "limit": 3})


def test_library_get_book_tool(plugin_env):
    fake, _, _ = plugin_env
    result = library_plugin.tool_call("library_get_book", {"book_id": 7})
    assert result["book"]["id"] == 7 and result["book"]["title"] == "三体"
    assert fake.calls[-1] == ("get_book", 7)


def test_library_read_chapter_tool_uses_progress_and_truncates(plugin_env):
    fake, _, _ = plugin_env
    result = library_plugin.tool_call("library_read_chapter", {"book_id": 7, "max_chars": 5})
    assert result["chapter_id"] == "c1"  # 来自 get_progress
    assert result["text"] == "01234" and result["truncated"] is True
    assert result["title"] == "第一章" and result["cfi_base"] == "epubcfi(/6/4[c1]!/4)"
    assert result["prev_chapter_id"] == "c0" and result["next_chapter_id"] == "c2"
    assert ("get_progress", {"book_id": 7, "format": "EPUB", "user_id": "local"}) in fake.calls

    result2 = library_plugin.tool_call("library_read_chapter", {
        "book_id": 7, "chapter_id": "c9", "format": "PDF", "max_chars": 100,
    })
    assert result2["chapter_id"] == "c9" and result2["truncated"] is False
    assert fake.calls[-1][1]["chapter_id"] == "c9" and fake.calls[-1][1]["format"] == "PDF"


def test_library_update_metadata_and_ingest_tools(plugin_env):
    fake, _, _ = plugin_env
    upd = library_plugin.tool_call("library_update_metadata", {
        "book_id": 7, "patch": {"title": "新书名", "rating": 5},
    })
    assert upd["book"]["title"] == "新书名"
    assert upd["changed_fields"] == ["title", "rating"]

    ing = library_plugin.tool_call("library_ingest_rag", {
        "book_id": 7, "chapter_ids": ["c1"], "force": True, "format": "EPUB",
    })
    assert ing["chunks_added"] == 2 and ing["chapters"] == 1
    assert ("ingest_rag", {"book_id": 7, "format": "EPUB",
                           "chapter_ids": ["c1"], "force": True,
                           "user_id": "local"}) in fake.calls


def test_library_create_note_tool(plugin_env):
    fake, notes, _ = plugin_env
    result = library_plugin.tool_call("library_create_note", {
        "book_id": 7, "content": "这是摘录", "chapter_id": "c1",
        "cfi": "epubcfi(/6/4[c1]!/4/2/1:0)",
    })
    assert result["note_id"] == "note_123"
    assert result["title"] == "书摘 #7"
    assert result["citation"] == "calibre://7#epubcfi(/6/4[c1]!/4/2/1:0)"
    assert len(notes.created) == 1
    created = notes.created[0]
    assert created["content"] == "这是摘录"
    assert created["tags"] == ["library"]
    assert created["source_refs"] == ["calibre://7#epubcfi(/6/4[c1]!/4/2/1:0)"]

    # 无 cfi 时用 chapter 兜底锚点
    library_plugin.tool_call("library_create_note", {
        "book_id": 7, "content": "摘录", "title": "我的笔记", "chapter_id": "c2",
    })
    assert notes.created[-1]["title"] == "我的笔记"
    assert notes.created[-1]["source_refs"] == ["calibre://7#ariadne:c2:0"]


def test_library_send_to_canvas_tool(plugin_env):
    _, _, tmp_path = plugin_env
    result = library_plugin.tool_call("library_send_to_canvas", {
        "book_id": 7, "title": "三体卡片", "content": "摘录内容",
        "chapter_id": "c1", "cfi": "epubcfi(/6/4[c1]!/4/2/1:0)",
    })
    assert result["canvas_id"].startswith("canvas_")
    assert result["node_id"].startswith("node_")
    canvas = canvas_store.load_canvas(result["canvas_id"])
    assert canvas["title"] == "三体卡片"
    node = next(n for n in canvas["nodes"] if n["id"] == result["node_id"])
    assert node["type"] == "markdown"
    assert node["data"]["title"] == "三体卡片"
    assert "摘录内容" in node["data"]["content"]
    assert "calibre://7#epubcfi(/6/4[c1]!/4/2/2:0)" not in node["data"]["content"]
    assert "calibre://7#epubcfi(/6/4[c1]!/4/2/1:0)" in node["data"]["content"]

    # 追加到已有画布
    second = library_plugin.tool_call("library_send_to_canvas", {
        "canvas_id": result["canvas_id"], "book_id": 7,
        "title": "第二张", "content": "第二段",
    })
    assert second["canvas_id"] == result["canvas_id"]
    assert second["node_id"] != result["node_id"]
    canvas2 = canvas_store.load_canvas(result["canvas_id"])
    assert len(canvas2["nodes"]) == 2

    # 不存在的画布返回结构化错误
    missing = library_plugin.tool_call("library_send_to_canvas", {
        "canvas_id": "canvas_missing", "book_id": 7, "content": "x",
    })
    assert missing["error"]["code"] == "E_NOT_FOUND"


def test_library_scrape_candidates_tool(plugin_env):
    fake, _, _ = plugin_env
    result = library_plugin.tool_call("library_scrape_candidates", {
        "isbn": "9780306406157", "providers": ["openlibrary"],
    })
    assert result["candidates"][0]["provider"] == "openlibrary"
    assert result["provider_errors"] == []
    assert fake.calls[-1] == ("scrape", {
        "book_id": None, "isbn": "9780306406157", "title": None,
        "authors": None, "providers": ["openlibrary"],
    })


def test_plugin_errors_and_loader_protocol(plugin_env):
    fake, _, _ = plugin_env
    unknown = library_plugin.tool_call("no_such_tool", {})
    assert unknown["error"]["code"] == "E_INVALID_INPUT"

    bad_args = library_plugin.tool_call("library_get_book", {"book_id": "abc"})
    assert bad_args["error"]["code"] == "E_INVALID_INPUT"

    bad_patch = library_plugin.tool_call("library_update_metadata", {"book_id": 7, "patch": "x"})
    assert bad_patch["error"]["code"] == "E_INVALID_INPUT"

    fake.error_on["search_books"] = EngineError("E_ENGINE_TIMEOUT", "engine timed out", {"command": "search"})
    err = library_plugin.tool_call("library_search", {"query": "三体"})
    assert err["error"]["code"] == "E_ENGINE_TIMEOUT"

    # 通过 plugins/loader.py 的 MCP 风格协议调用
    loader = create_plugin_loader(Path(config.PLUGINS_DIR))
    wrapped = loader.mcp_call_tool("library.library_get_book", {"book_id": 7})
    assert "content" in wrapped
    payload = json.loads(wrapped["content"][0]["text"])
    assert payload["book"]["id"] == 7
