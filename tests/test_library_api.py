"""Library REST API + OPDS 1.2 测试（离线：fake runner / tmp 目录）"""

import base64
import hashlib
import io
import json
import sqlite3
import xml.etree.ElementTree as ET
from pathlib import Path
from types import SimpleNamespace

import pytest

import app as app_module
import config
from api import library as api_library
from services.library_service import Ok, RunnerResult, create_library_service

ATOM = "http://www.w3.org/2005/Atom"
DC = "http://purl.org/dc/terms/"
OPENSEARCH = "http://a9.com/-/spec/opensearch/1.1/"

EPUB_BYTES = b"PK\x03\x04fake-epub-content"
JPEG_BYTES = b"\xff\xd8\xff\xe0fake-cover-jpeg"
THUMB_BYTES = b"\xff\xd8\xff\xe0fake-thumb-jpeg"
PNG_BYTES = b"\x89PNG\r\n\x1a\nfake-resource-png"
PNG_SHA = hashlib.sha256(PNG_BYTES).hexdigest()


def _stdout(data):
    return json.dumps({
        "ok": True, "data": data, "warnings": [],
        "meta": {"engine_version": "0.3.0", "contract_version": "1"},
    }, ensure_ascii=False)


def _err_stdout(code, message, details=None):
    return json.dumps({
        "ok": False,
        "error": {"code": code, "message": message, "details": details or {}},
        "warnings": [],
        "meta": {"engine_version": "0.3.0", "contract_version": "1"},
    }, ensure_ascii=False)


class FakeAuditor:
    def __init__(self):
        self.entries = []

    def log_action(self, action, detail, level="INFO"):
        self.entries.append({"action": action, "detail": detail, "level": level})


class FakeVectorStore:
    def __init__(self):
        self._state = {"_text_store": {}}
        self.added = []
        self.deleted = []

    def list_entries(self, source_filter=None):
        return [
            {"id": k, "source": v.get("source", ""), "chunk_index": v.get("chunk_index", 0)}
            for k, v in self._state["_text_store"].items()
            if not source_filter or source_filter in v.get("source", "")
        ]

    def add_chunks(self, chunks):
        self.added.extend(chunks)
        for c in chunks:
            self._state["_text_store"][c["id"]] = dict(c)

    def delete_by_source(self, source):
        ids = [k for k, v in self._state["_text_store"].items() if v.get("source") == source]
        for k in ids:
            self._state["_text_store"].pop(k, None)
        self.deleted.append(source)
        return len(ids)

    def search(self, query, top_k=5):
        return list(self._state.get("_search", []))

    def keyword_search(self, query, top_k=5):
        return []


class FakeSourceManifest:
    def __init__(self):
        self.entries = []

    def record_library_sources(self, entries):
        self.entries.extend(entries)
        return ""


class ApiHarness:
    def __init__(self, tmp_path, monkeypatch):
        self.tmp_path = tmp_path
        self.monkeypatch = monkeypatch
        self.lib_root = tmp_path / "library"
        self.book_dir = self.lib_root / "books" / "Author A" / "测试书 (1)"
        self.book_dir.mkdir(parents=True)
        (self.book_dir / "book.epub").write_bytes(EPUB_BYTES)
        (self.book_dir / "cover.jpg").write_bytes(JPEG_BYTES)
        (self.book_dir / "thumb.jpg").write_bytes(THUMB_BYTES)
        (self.book_dir / "metadata.opf").write_text("<package/>", encoding="utf-8")
        # 最小 metadata.db 供 status 只读统计
        conn = sqlite3.connect(str(self.lib_root / "metadata.db"))
        conn.execute("CREATE TABLE books (id INTEGER PRIMARY KEY, path TEXT, cover TEXT)")
        conn.execute("CREATE TABLE formats (id INTEGER PRIMARY KEY)")
        conn.executemany(
            "INSERT INTO books(id, path, cover) VALUES (?, ?, ?)",
            [(1, "Author A/测试书 (1)", "cover.jpg"), (2, "Author A/第2本书 (2)", None)],
        )
        conn.executemany("INSERT INTO formats(id) VALUES (?)", [(1,), (2,), (3,)])
        conn.commit()
        conn.close()

        self.calls = []
        self.ctx = {
            "list_total": 3,
            "search_total": 1,
            "import_file_exists": None,
            "import_payload": None,
        }
        self.fake_vs = FakeVectorStore()
        self.fake_manifest = FakeSourceManifest()
        self.runner = self._runner
        self.service = create_library_service(
            self.lib_root,
            engine_path=tmp_path / "ebook-core",
            runner=self.runner,
            user_db=tmp_path / "library-user.db",
            vector_store=self.fake_vs,
            source_manifest=self.fake_manifest,
        )
        self.auditor = FakeAuditor()
        monkeypatch.setattr(api_library, "get_library_service", lambda: self.service)
        monkeypatch.setattr(api_library, "get_auditor", lambda: self.auditor)
        self.client = app_module.app.test_client()

    def detail(self, book_id: int) -> dict:
        cover = book_id == 1
        title = "测试书" if book_id == 1 else f"第{book_id}本书"
        path = f"Author A/测试书 (1)" if book_id == 1 else f"Author A/第{book_id}本书 ({book_id})"
        return {
            "id": book_id,
            "title": title,
            "title_sort": title,
            "authors": ["Author A"],
            "author_sort": "Author A",
            "tags": ["科幻"],
            "series": {"name": "系列", "index": 1.0},
            "publisher": "出版社",
            "pubdate": "2024-01-02T00:00:00Z",
            "language": "zh",
            "isbn": "9780306406157",
            "rating": 4,
            "formats": ["EPUB"],
            "has_cover": cover,
            "path": path,
            "timestamp": "2026-12-29T00:00:00Z",
            "last_modified": "2026-12-29T00:00:00Z",
            "uuid": f"11111111-2222-3333-4444-00000000000{book_id}",
            "identifiers": {"isbn": "9780306406157", "google": "g1"},
            "comments": "简介内容",
            "custom": {},
            "format_files": [{
                "format": "EPUB", "name": "book.epub", "size": len(EPUB_BYTES),
                "sha256": hashlib.sha256(EPUB_BYTES).hexdigest(),
                "added_at": "2026-12-29T00:00:00Z",
            }],
            "cover_file": "cover.jpg" if cover else "",
        }

    def summary(self, book_id: int) -> dict:
        d = self.detail(book_id)
        for key in ("identifiers", "comments", "custom", "format_files", "cover_file"):
            d.pop(key, None)
        return d

    def _runner(self, argv, stdin_text):
        command = argv[-1]
        payload = json.loads(stdin_text) if stdin_text else {}
        self.calls.append((command, payload))
        data = self._handle(command, payload)
        if isinstance(data, RunnerResult):
            return data
        return RunnerResult(0, _stdout(data), "")

    def _handle(self, command, payload):
        if command == "version":
            return {"engine_version": "0.3.0", "contract_version": "1",
                    "capabilities": ["command:import", "format:EPUB"]}
        if command == "init":
            return {"library_root": str(self.lib_root), "schema_version": 1, "created": False}
        if command == "get":
            bid = payload.get("book_id")
            if bid in (1, 2, 3):
                return {"book": self.detail(int(bid))}
            return RunnerResult(3, _err_stdout("E_NOT_FOUND", "book not found", {"book_id": bid}), "")
        if command == "list":
            limit = int(payload.get("limit", 50))
            offset = int(payload.get("offset", 0))
            total = int(self.ctx["list_total"])
            ids = list(range(1, min(total, 3) + 1))[offset:offset + limit]
            return {"total": total, "items": [self.summary(i) for i in ids]}
        if command == "search":
            limit = int(payload.get("limit", 50))
            offset = int(payload.get("offset", 0))
            total = int(self.ctx["search_total"])
            items = [{"book": self.summary(1), "snippet": "三体片段"} for _ in range(total)]
            return {"total": total, "items": items[offset:offset + limit]}
        if command == "import":
            self.ctx["import_payload"] = payload
            self.ctx["import_file_exists"] = Path(payload["path"]).is_file()
            return {
                "book_id": 1, "status": "imported", "duplicate_of": None,
                "formats": ["EPUB"], "book": self.detail(1), "warnings": [],
            }
        if command == "update-metadata":
            return {"book": self.detail(1), "changed_fields": ["title"],
                    "reshelved": False, "formats": ["EPUB"]}
        if command == "delete":
            return {"book_id": int(payload.get("book_id", 1)), "deleted": True}
        if command == "manifest":
            return {
                "book_id": int(payload.get("book_id", 1)), "format": "EPUB",
                "spine": [{"idref": "c1", "linear": True}],
                "toc": [{"id": "c1", "title": "第一章", "href": "text/c1.xhtml", "children": []}],
                "resources": [{
                    "href": "images/pic.png", "media_type": "image/png",
                    "size": len(PNG_BYTES), "sha256": PNG_SHA,
                }],
                "chapters": [{"id": "c1", "title": "第一章", "href": "text/c1.xhtml",
                              "cfi_base": "epubcfi(/6/4[c1]!/4)"}],
            }
        if command == "chapter":
            cid = str(payload.get("chapter_id") or "c1")
            return {
                "book_id": int(payload.get("book_id", 1)), "format": "EPUB",
                "chapter_id": cid, "title": "第一章", "href": "text/c1.xhtml",
                "cfi_base": "epubcfi(/6/4[c1]!/4)", "content": "<p>章节正文</p>",
                "text": "章节正文", "char_count": 4,
                "prev_chapter_id": None, "next_chapter_id": None,
            }
        if command == "extract-resource":
            href = payload.get("href")
            if href != "images/pic.png":
                return RunnerResult(3, _err_stdout("E_NOT_FOUND", "resource not found", {"href": href}), "")
            return {
                "href": href, "media_type": "image/png", "size": len(PNG_BYTES),
                "sha256": PNG_SHA,
                "content_base64": base64.b64encode(PNG_BYTES).decode("ascii"),
            }
        if command == "fts-reindex":
            return {"indexed": 1, "skipped": 0, "failed": []}
        if command == "rebuild":
            return {"books_found": 2, "books_restored": 2, "formats_indexed": 2,
                    "untracked": [], "warnings": []}
        if command == "verify":
            return {"ok": True, "checked_books": 2, "checked_formats": 2, "issues": []}
        if command == "scrape":
            return {"candidates": [{"provider": "openlibrary", "title": "候选书", "isbn": "9780306406157"}],
                    "provider_errors": []}
        return RunnerResult(2, _err_stdout("E_INVALID_INPUT", f"unexpected command {command}"), "")


@pytest.fixture
def api(tmp_path, monkeypatch):
    return ApiHarness(tmp_path, monkeypatch)


AUTH = {"X-User-Id": "admin"}


def test_auth_required_for_all_library_routes(api):
    endpoints = [
        ("GET", "/api/library/status"),
        ("GET", "/api/library/books"),
        ("GET", "/api/library/search"),
        ("GET", "/api/library/books/1"),
        ("POST", "/api/library/books/import"),
        ("GET", "/api/library/opds"),
        ("GET", "/api/library/opds/books"),
        ("POST", "/api/library/rebuild"),
        ("POST", "/api/library/verify"),
    ]
    for method, path in endpoints:
        resp = api.client.open(path, method=method)
        assert resp.status_code == 401, (method, path)
        body = resp.get_json()
        assert body["error"]["code"] == "E_UNAUTHORIZED"
    resp = api.client.get("/api/library/status", headers={"X-User-Id": "nobody"})
    assert resp.status_code == 401
    resp = api.client.get("/api/library/status", headers=AUTH)
    assert resp.status_code == 200
    body = resp.get_json()
    assert body["books"] == 2 and body["formats"] == 3
    assert body["engine_version"] == "0.3.0"
    assert body["contract_version"] == "1"


def test_books_list_search_get_update_delete(api):
    resp = api.client.get("/api/library/books?limit=2&offset=0&sort=title&order=asc", headers=AUTH)
    assert resp.status_code == 200
    data = resp.get_json()
    assert data["total"] == 3 and len(data["items"]) == 2

    resp = api.client.get("/api/library/books?limit=-1", headers=AUTH)
    assert resp.status_code == 400
    assert resp.get_json()["error"]["code"] == "E_INVALID_INPUT"

    resp = api.client.get("/api/library/books?q=author:刘慈欣&limit=5", headers=AUTH)
    assert resp.status_code == 200
    search_call = [p for c, p in api.calls if c == "search"][-1]
    assert search_call["query"] == "author:刘慈欣" and search_call["limit"] == 5
    assert resp.get_json()["total"] == 1

    resp = api.client.get("/api/library/search?q=三体", headers=AUTH)
    assert resp.status_code == 200

    resp = api.client.get("/api/library/books/1", headers=AUTH)
    assert resp.status_code == 200
    assert resp.get_json()["book"]["title"] == "测试书"
    assert api.client.get("/api/library/books/99", headers=AUTH).status_code == 404

    resp = api.client.patch("/api/library/books/1", headers=AUTH,
                            json={"patch": {"title": "新书名"}, "reshelve": False})
    assert resp.status_code == 200
    update_call = [p for c, p in api.calls if c == "update-metadata"][-1]
    assert update_call["patch"] == {"title": "新书名"} and update_call["reshelve"] is False
    assert any(e["action"] == "library.update_metadata" for e in api.auditor.entries)

    resp = api.client.delete("/api/library/books/1?purge_files=false", headers=AUTH)
    assert resp.status_code == 200
    delete_call = [p for c, p in api.calls if c == "delete"][-1]
    assert delete_call["book_id"] == 1 and delete_call["purge_files"] is False
    assert any(e["action"] == "library.delete" for e in api.auditor.entries)


def test_upload_import_metadata_and_temp_cleanup(api):
    resp = api.client.post(
        "/api/library/books/import",
        headers=AUTH,
        data={
            "file": (io.BytesIO(EPUB_BYTES), "my-book.epub"),
            "metadata": json.dumps({"title": "上传书", "tags": ["测试"]}),
        },
        content_type="multipart/form-data",
    )
    assert resp.status_code == 200, resp.get_data(as_text=True)
    body = resp.get_json()
    assert body["book_id"] == 1 and body["status"] == "imported"
    assert api.ctx["import_file_exists"] is True
    payload = api.ctx["import_payload"]
    assert payload["metadata"] == {"title": "上传书", "tags": ["测试"]}
    # 临时文件已清理
    upload_dir = Path(config.UPLOADS_DIR) / "library"
    assert not list(upload_dir.glob("*.epub"))
    assert any(e["action"] == "library.import" and e["detail"]["book_id"] == 1
               for e in api.auditor.entries)

    missing = api.client.post("/api/library/books/import", headers=AUTH, data={},
                              content_type="multipart/form-data")
    assert missing.status_code == 400
    bad_meta = api.client.post(
        "/api/library/books/import", headers=AUTH,
        data={"file": (io.BytesIO(EPUB_BYTES), "b.epub"), "metadata": "{bad json"},
        content_type="multipart/form-data",
    )
    assert bad_meta.status_code == 400
    # 配置上限生效
    api.monkeypatch.setattr(config, "LIBRARY_MAX_UPLOAD_MB", 0)
    too_large = api.client.post(
        "/api/library/books/import", headers=AUTH,
        data={"file": (io.BytesIO(EPUB_BYTES), "big.epub")},
        content_type="multipart/form-data",
    )
    assert too_large.status_code == 413
    assert too_large.get_json()["error"]["code"] == "E_INVALID_INPUT"


def test_cover_etag_and_file_download(api):
    engine_calls_before = len(api.calls)
    resp = api.client.get("/api/library/books/1/cover", headers=AUTH)
    assert resp.status_code == 200
    assert resp.data == JPEG_BYTES
    assert resp.mimetype == "image/jpeg"
    etag = resp.headers["ETag"]
    assert etag.startswith('"') and etag.endswith('"')
    assert "private" in resp.headers["Cache-Control"] and "max-age=86400" in resp.headers["Cache-Control"]

    cached = api.client.get("/api/library/books/1/cover", headers={**AUTH, "If-None-Match": etag})
    assert cached.status_code == 304 and cached.data == b""

    thumb = api.client.get("/api/library/books/1/cover?size=thumb", headers=AUTH)
    assert thumb.status_code == 200 and thumb.data == THUMB_BYTES

    assert api.client.get("/api/library/books/2/cover", headers=AUTH).status_code == 404
    assert api.client.get("/api/library/books/1/cover?size=huge", headers=AUTH).status_code == 400
    # 封面请求绝不触发 ebook-core（runner 调用次数不变）
    assert len(api.calls) == engine_calls_before

    download = api.client.get("/api/library/books/1/file/EPUB", headers=AUTH)
    assert download.status_code == 200 and download.data == EPUB_BYTES
    assert "attachment" in download.headers.get("Content-Disposition", "")
    assert api.client.get("/api/library/books/1/file/PDF", headers=AUTH).status_code == 404


def test_reader_manifest_chapter_resource_and_traversal_guard(api):
    resp = api.client.get("/api/library/books/1/manifest", headers=AUTH)
    assert resp.status_code == 200
    data = resp.get_json()
    assert data["book"]["id"] == 1
    assert data["format"] == "EPUB" and len(data["chapters"]) == 1
    assert data["chapters"][0]["id"] == "c1"

    resp = api.client.get("/api/library/books/1/chapters/c1", headers=AUTH)
    assert resp.status_code == 200
    assert resp.get_json()["chapter_id"] == "c1"
    assert any(e["action"] == "library.read_chapter" and e["detail"]["chapter_id"] == "c1"
               for e in api.auditor.entries)

    resp = api.client.get("/api/library/books/1/resources/images/pic.png?format=EPUB", headers=AUTH)
    assert resp.status_code == 200
    assert resp.data == PNG_BYTES and resp.mimetype == "image/png"
    assert resp.headers["ETag"] == f'"{PNG_SHA}"'

    # 未在白名单 / 路径穿越
    resp = api.client.get("/api/library/books/1/resources/images/other.png", headers=AUTH)
    assert resp.status_code == 404
    for bad in ("..%2Fsecret.txt", "images%2F..%2Fsecret.txt", "images/../../secret"):
        resp = api.client.get(f"/api/library/books/1/resources/{bad}", headers=AUTH)
        assert resp.status_code in (404, 400, 308), (bad, resp.status_code)
        assert b"secret" not in resp.data or resp.status_code in (404, 400)


def test_progress_annotations_isolation_and_audit(api):
    api.monkeypatch.setitem(config.USERS, "bob", "bob123")
    resp = api.client.get("/api/library/books/1/progress", headers=AUTH)
    assert resp.status_code == 200 and resp.get_json()["cfi"] == ""

    resp = api.client.put("/api/library/books/1/progress", headers=AUTH, json={
        "format": "EPUB", "cfi": "epubcfi(/6/4[c1]!/4/2/1:20)",
        "percent": 0.5, "chapter_id": "c1", "chapter_title": "第一章",
    })
    assert resp.status_code == 200
    saved = resp.get_json()
    assert saved["cfi"].endswith(":20)") and saved["percent"] == 0.5
    assert any(e["action"] == "library.update_progress" for e in api.auditor.entries)

    bob_headers = {"X-User-Id": "bob"}
    bob_progress = api.client.get("/api/library/books/1/progress", headers=bob_headers)
    assert bob_progress.status_code == 200 and bob_progress.get_json()["cfi"] == ""

    bad = api.client.put("/api/library/books/1/progress", headers=AUTH,
                         json={"cfi": "x", "percent": 1.5})
    assert bad.status_code == 400
    missing_book = api.client.put("/api/library/books/99/progress", headers=AUTH,
                                  json={"cfi": "x", "percent": 0.1})
    assert missing_book.status_code == 404

    created = api.client.post("/api/library/books/1/annotations", headers=AUTH, json={
        "cfi": "epubcfi(/6/4[c1]!/4/2/1:10)", "text_excerpt": "摘录",
        "note": "想法", "color": "yellow", "format": "EPUB",
        "chapter_id": "c1", "chapter_title": "第一章",
    })
    assert created.status_code == 200
    ann = created.get_json()
    ann_id = ann["id"]
    assert ann["note"] == "想法"
    assert any(e["action"] == "library.create_annotation" for e in api.auditor.entries)

    listed = api.client.get("/api/library/books/1/annotations", headers=AUTH)
    assert listed.status_code == 200 and len(listed.get_json()["items"]) == 1
    bob_listed = api.client.get("/api/library/books/1/annotations", headers=bob_headers)
    assert bob_listed.status_code == 200 and bob_listed.get_json()["items"] == []

    forbidden_update = api.client.patch(f"/api/library/annotations/{ann_id}", headers=bob_headers,
                                        json={"note": "bob edit"})
    assert forbidden_update.status_code == 404
    updated = api.client.patch(f"/api/library/annotations/{ann_id}", headers=AUTH,
                               json={"note": "修订", "color": "green"})
    assert updated.status_code == 200 and updated.get_json()["color"] == "green"

    bad_color = api.client.post("/api/library/books/1/annotations", headers=AUTH,
                                json={"cfi": "x", "text_excerpt": "y", "color": "black"})
    assert bad_color.status_code == 400

    forbidden_delete = api.client.delete(f"/api/library/annotations/{ann_id}", headers=bob_headers)
    assert forbidden_delete.status_code == 404
    deleted = api.client.delete(f"/api/library/annotations/{ann_id}", headers=AUTH)
    assert deleted.status_code == 200 and deleted.get_json()["deleted"] is True
    assert any(e["action"] == "library.delete_annotation" for e in api.auditor.entries)


def test_ingest_rag_admin_endpoints_and_permissions(api):
    api.monkeypatch.setitem(config.USERS, "bob", "bob123")
    scrape = api.client.post("/api/library/scrape", headers=AUTH,
                             json={"book_id": 1, "providers": ["openlibrary"]})
    assert scrape.status_code == 200
    assert scrape.get_json()["candidates"][0]["title"] == "候选书"
    assert api.calls[-1][0] == "scrape"
    assert any(e["action"] == "library.scrape" for e in api.auditor.entries)
    resp = api.client.post("/api/library/books/1/ingest-rag", headers=AUTH,
                           json={"chapter_ids": ["c1"], "force": False})
    assert resp.status_code == 200, resp.get_data(as_text=True)
    data = resp.get_json()
    assert data["book_id"] == 1 and data["chapters"] == 1
    assert data["chunks_added"] >= 1
    assert any(meta["citation"].startswith("calibre://1#") for meta in api.fake_vs._state["_text_store"].values())
    assert api.fake_manifest.entries
    assert any(e["action"] == "library.ingest_rag" for e in api.auditor.entries)

    bad = api.client.post("/api/library/books/1/ingest-rag", headers=AUTH,
                          json={"chapter_ids": "not-a-list"})
    assert bad.status_code == 400

    # reindex 允许登录用户；rebuild/verify/merge 仅 admin
    reindex = api.client.post("/api/library/reindex", headers=AUTH, json={"force": True})
    assert reindex.status_code == 200 and reindex.get_json()["indexed"] == 1
    bob = {"X-User-Id": "bob"}
    for path in ("/api/library/rebuild", "/api/library/verify", "/api/library/books/merge"):
        resp = api.client.post(path, headers=bob, json={})
        assert resp.status_code == 403
        assert resp.get_json()["error"]["code"] == "E_FORBIDDEN"

    rebuild = api.client.post("/api/library/rebuild", headers=AUTH, json={"from_opf": True})
    assert rebuild.status_code == 200 and rebuild.get_json()["books_restored"] == 2
    verify = api.client.post("/api/library/verify", headers=AUTH,
                             json={"check_hashes": True, "check_fts": False})
    assert verify.status_code == 200 and verify.get_json()["ok"] is True
    assert any(e["action"] == "library.rebuild" for e in api.auditor.entries)
    assert any(e["action"] == "library.verify" for e in api.auditor.entries)


def _xml(resp):
    assert resp.status_code == 200, resp.get_data(as_text=True)
    assert resp.mimetype == "application/atom+xml"
    return ET.fromstring(resp.data)


def test_opds_navigation_acquisition_search_and_file(api):
    resp = api.client.get("/api/library/opds", headers=AUTH)
    assert "profile=opds-catalog" in resp.headers["Content-Type"]
    assert "kind=navigation" in resp.headers["Content-Type"]
    root = _xml(resp)
    assert root.tag == f"{{{ATOM}}}feed"
    entries = root.findall(f"{{{ATOM}}}entry")
    assert len(entries) >= 1
    sub = entries[0].find(f"{{{ATOM}}}link[@rel='subsection']")
    assert sub is not None and sub.attrib["href"].endswith("/api/library/opds/books")
    search_link = root.find(f"{{{ATOM}}}link[@rel='search']")
    assert search_link is not None and "{searchTerms}" in search_link.attrib["href"]

    resp = api.client.get("/api/library/opds/books?page=1&size=2", headers=AUTH)
    assert "kind=acquisition" in resp.headers["Content-Type"]
    feed = _xml(resp)
    assert feed.tag == f"{{{ATOM}}}feed"
    assert feed.find(f"{{{ATOM}}}title").text == "Ariadne Library"
    os_total = feed.find(f"{{{OPENSEARCH}}}totalResults")
    assert os_total is not None and os_total.text == "3"
    links = {l.attrib.get("rel"): l.attrib.get("href") for l in feed.findall(f"{{{ATOM}}}link")}
    assert "first" in links and "last" in links and "next" in links and "previous" not in links
    assert "page=2" in links["next"] and "size=2" in links["next"]
    entries = feed.findall(f"{{{ATOM}}}entry")
    assert len(entries) == 2
    first = entries[0]
    assert first.find(f"{{{ATOM}}}id").text.startswith("urn:uuid:")
    assert first.find(f"{{{ATOM}}}title").text == "测试书"
    assert first.find(f"{{{ATOM}}}author/{{{ATOM}}}name").text == "Author A"
    assert first.find(f"{{{DC}}}language").text == "zh"
    assert first.find(f"{{{DC}}}identifier").text == "urn:isbn:9780306406157"
    assert first.find(f"{{{ATOM}}}summary").text == "简介内容"
    assert first.find(f"{{{ATOM}}}category").attrib["term"] == "科幻"
    acq = [l for l in first.findall(f"{{{ATOM}}}link")
           if l.attrib.get("rel") == "http://opds-spec.org/acquisition"]
    assert any(l.attrib.get("type") == "application/epub+zip"
               and l.attrib.get("length") == str(len(EPUB_BYTES))
               and l.attrib["href"].endswith("/api/library/opds/books/1/EPUB") for l in acq)
    image = first.find(f"{{{ATOM}}}link[@rel='http://opds-spec.org/image']")
    thumb = first.find(f"{{{ATOM}}}link[@rel='http://opds-spec.org/image/thumbnail']")
    assert image is not None and image.attrib["href"].endswith("/api/library/books/1/cover")
    assert thumb is not None and "size=thumb" in thumb.attrib["href"]

    # 第二页存在 previous
    page2 = _xml(api.client.get("/api/library/opds/books?page=2&size=2", headers=AUTH))
    links2 = {l.attrib.get("rel"): l.attrib.get("href") for l in page2.findall(f"{{{ATOM}}}link")}
    assert "previous" in links2 and "next" not in links2
    assert len(page2.findall(f"{{{ATOM}}}entry")) == 1

    # 搜索 feed 使用 DSL 查询
    search_feed = _xml(api.client.get("/api/library/opds/search?q=三体", headers=AUTH))
    assert search_feed.find(f"{{{ATOM}}}title").text.startswith("搜索：")
    search_calls = [p for c, p in api.calls if c == "search"]
    assert search_calls and search_calls[-1]["query"] == "三体"

    # 文件下载流
    file_resp = api.client.get("/api/library/opds/books/1/EPUB", headers=AUTH)
    assert file_resp.status_code == 200 and file_resp.data == EPUB_BYTES
    assert file_resp.mimetype == "application/epub+zip"
    assert api.client.get("/api/library/opds/books/1/PDF", headers=AUTH).status_code == 404
