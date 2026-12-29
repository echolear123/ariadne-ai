"""OPDS 1.2 Feed 纯构造器（Atom XML，不访问数据库/文件）。"""

from __future__ import annotations

import math
import uuid
import xml.etree.ElementTree as ET
from datetime import datetime, timezone
from typing import Any, Dict, List, Mapping, Optional
from urllib.parse import urlencode

ATOM = "http://www.w3.org/2005/Atom"
DC = "http://purl.org/dc/terms/"
OPDS = "http://opds-spec.org/2010/catalog"
OPENSEARCH = "http://a9.com/-/spec/opensearch/1.1/"

ACQUISITION_REL = "http://opds-spec.org/acquisition"
IMAGE_REL = "http://opds-spec.org/image"
THUMBNAIL_REL = "http://opds-spec.org/image/thumbnail"

ET.register_namespace("", ATOM)
ET.register_namespace("dc", DC)
ET.register_namespace("opds", OPDS)
ET.register_namespace("opensearch", OPENSEARCH)

FORMAT_MIME = {
    "EPUB": "application/epub+zip",
    "PDF": "application/pdf",
    "TXT": "text/plain",
    "MD": "text/markdown",
    "MOBI": "application/x-mobipocket-ebook",
    "AZW3": "application/vnd.amazon.ebook",
    "CBZ": "application/vnd.comicbook+zip",
}
IMAGE_MIME_BY_EXT = {
    ".jpg": "image/jpeg",
    ".jpeg": "image/jpeg",
    ".png": "image/png",
    ".gif": "image/gif",
    ".webp": "image/webp",
}


def _now_iso() -> str:
    return datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def format_mime(fmt: str) -> str:
    return FORMAT_MIME.get((fmt or "").upper(), "application/octet-stream")


def _image_mime(filename: str) -> str:
    low = (filename or "").lower()
    for ext, mime in IMAGE_MIME_BY_EXT.items():
        if low.endswith(ext):
            return mime
    return "image/jpeg"


def _el(parent: ET.Element, tag: str, text: Optional[str] = None,
        attrib: Optional[Mapping[str, str]] = None) -> ET.Element:
    elem = ET.SubElement(parent, tag, dict(attrib or {}))
    if text is not None:
        elem.text = text
    return elem


def _atom(tag: str) -> str:
    return f"{{{ATOM}}}{tag}"


def _feed_id(seed: str) -> str:
    return f"urn:uuid:{uuid.uuid5(uuid.NAMESPACE_URL, seed)}"


def _truncate(text: str, limit: int = 2000) -> str:
    value = (text or "").strip()
    if len(value) <= limit:
        return value
    return value[:limit]


def _build_query(params: Optional[Mapping[str, Any]]) -> str:
    clean: Dict[str, str] = {}
    for key, value in (params or {}).items():
        if value is None or value == "":
            continue
        clean[key] = str(value)
    return urlencode(sorted(clean.items()))


def _serialize(root: ET.Element) -> bytes:
    return ET.tostring(root, encoding="utf-8", xml_declaration=True)


def build_navigation_feed(base_url: str, *, updated: Optional[str] = None) -> bytes:
    """构造根导航 Feed（OPDS 1.2 Navigation Feed）。"""
    base = base_url.rstrip("/")
    now = updated or _now_iso()
    root = ET.Element(_atom("feed"))
    _el(root, _atom("id"), _feed_id(f"{base}/api/library/opds"))
    _el(root, _atom("title"), "Ariadne Library")
    _el(root, _atom("updated"), now)
    _el(root, _atom("link"), attrib={
        "rel": "self", "href": f"{base}/api/library/opds",
        "type": "application/atom+xml;profile=opds-catalog;kind=navigation",
    })
    _el(root, _atom("link"), attrib={"rel": "start", "href": f"{base}/api/library/opds"})
    _el(root, _atom("link"), attrib={
        "rel": "search", "href": f"{base}/api/library/opds/search?q={{searchTerms}}",
        "type": "application/atom+xml",
    })
    entry = _el(root, _atom("entry"))
    _el(entry, _atom("id"), _feed_id(f"{base}/api/library/opds/books"))
    _el(entry, _atom("title"), "所有书籍")
    _el(entry, _atom("updated"), now)
    _el(entry, _atom("content"), "浏览书库全部书籍", attrib={"type": "text"})
    _el(entry, _atom("link"), attrib={
        "rel": "subsection",
        "href": f"{base}/api/library/opds/books",
        "type": "application/atom+xml;profile=opds-catalog;kind=acquisition",
    })
    return _serialize(root)


def build_acquisition_feed(
    base_url: str,
    books: List[Mapping[str, Any]],
    *,
    total: int,
    page: int = 1,
    size: int = 50,
    self_path: str = "/api/library/opds/books",
    query_params: Optional[Mapping[str, Any]] = None,
    title: str = "Ariadne Library",
    updated: Optional[str] = None,
) -> bytes:
    """构造书目 Acquisition Feed（OPDS 1.2 Acquisition Feed）。"""
    base = base_url.rstrip("/")
    now = updated or _now_iso()
    page = max(1, int(page))
    size = max(1, int(size))
    total = max(0, int(total))
    last_page = max(1, int(math.ceil(total / size))) if total else 1

    root = ET.Element(_atom("feed"))
    _el(root, _atom("id"), _feed_id(f"{base}{self_path}?page={page}&size={size}"))
    _el(root, _atom("title"), title)
    _el(root, _atom("updated"), now)

    def feed_href(page_num: int) -> str:
        params = dict(query_params or {})
        params["page"] = page_num
        params["size"] = size
        return f"{base}{self_path}?{_build_query(params)}"

    _el(root, _atom("link"), attrib={
        "rel": "self", "href": feed_href(page),
        "type": "application/atom+xml;profile=opds-catalog;kind=acquisition",
    })
    _el(root, _atom("link"), attrib={"rel": "start", "href": f"{base}/api/library/opds"})
    _el(root, _atom("link"), attrib={
        "rel": "search", "href": f"{base}/api/library/opds/search?q={{searchTerms}}",
        "type": "application/atom+xml",
    })
    _el(root, _atom("link"), attrib={"rel": "first", "href": feed_href(1)})
    _el(root, _atom("link"), attrib={"rel": "last", "href": feed_href(last_page)})
    if page < last_page:
        _el(root, _atom("link"), attrib={"rel": "next", "href": feed_href(page + 1)})
    if page > 1:
        _el(root, _atom("link"), attrib={"rel": "previous", "href": feed_href(page - 1)})

    _el(root, f"{{{OPENSEARCH}}}totalResults", str(total))
    _el(root, f"{{{OPENSEARCH}}}itemsPerPage", str(size))
    _el(root, f"{{{OPENSEARCH}}}startIndex", str((page - 1) * size + 1))

    for book in books:
        book_id = book.get("id")
        if book_id is None:
            continue
        entry = _el(root, _atom("entry"))
        book_uuid = str(book.get("uuid") or uuid.uuid5(uuid.NAMESPACE_URL, f"ariadne-book-{book_id}"))
        _el(entry, _atom("id"), f"urn:uuid:{book_uuid}")
        _el(entry, _atom("title"), str(book.get("title") or "未命名"))
        authors = [str(a).strip() for a in (book.get("authors") or []) if str(a).strip()]
        if not authors:
            authors = ["未知作者"]
        for author in authors:
            author_el = _el(entry, _atom("author"))
            _el(author_el, _atom("name"), author)
        book_updated = str(book.get("last_modified") or book.get("timestamp") or now)
        _el(entry, _atom("updated"), book_updated)
        published = str(book.get("pubdate") or book.get("timestamp") or book_updated)
        _el(entry, _atom("published"), published)
        if book.get("language"):
            _el(entry, f"{{{DC}}}language", str(book["language"]))
        if book.get("isbn"):
            _el(entry, f"{{{DC}}}identifier", f"urn:isbn:{book['isbn']}")
        summary = _truncate(str(book.get("comments") or book.get("title") or ""), 2000)
        _el(entry, _atom("summary"), summary, attrib={"type": "text"})
        for tag in book.get("tags") or []:
            if str(tag).strip():
                _el(entry, _atom("category"), attrib={"term": str(tag), "label": str(tag)})
        for fmt in book.get("format_files") or []:
            if not isinstance(fmt, Mapping):
                continue
            format_name = str(fmt.get("format") or "").upper()
            if not format_name:
                continue
            _el(entry, _atom("link"), attrib={
                "rel": ACQUISITION_REL,
                "href": f"{base}/api/library/opds/books/{book_id}/{format_name}",
                "type": format_mime(format_name),
                "length": str(int(fmt.get("size") or 0)),
            })
        if book.get("cover_file") or book.get("has_cover"):
            cover_mime = _image_mime(str(book.get("cover_file") or "cover.jpg"))
            _el(entry, _atom("link"), attrib={
                "rel": IMAGE_REL,
                "href": f"{base}/api/library/books/{book_id}/cover",
                "type": cover_mime,
            })
            _el(entry, _atom("link"), attrib={
                "rel": THUMBNAIL_REL,
                "href": f"{base}/api/library/books/{book_id}/cover?size=thumb",
                "type": "image/jpeg",
            })
    return _serialize(root)
