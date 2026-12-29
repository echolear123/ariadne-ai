"""Ariadne Library Agent 工具插件（8 个核心工具）。

仅暴露只读/常规写作工具；rebuild / verify / merge 仅作为 REST 管理员接口。
"""

from __future__ import annotations

import uuid
from typing import Any, Dict, Optional, Tuple

from services.library_service import Err, Ok

_EMPTY_CITATION_PREFIX = "calibre://"


# ============================================================
# 依赖获取（测试可通过 monkeypatch 替换）
# ============================================================

def _get_service():
    from api.deps import get_library_service
    return get_library_service()


def _get_notes():
    from api.deps import get_agent
    return get_agent().notes


def _get_canvas_store():
    import services.canvas_store as canvas_store
    return canvas_store


def _error(code: str, message: str, details: Optional[Dict[str, Any]] = None) -> dict:
    return {"error": {"code": code, "message": message, "details": dict(details or {})}}


def _unwrap(result) -> Tuple[Optional[Dict[str, Any]], Optional[dict]]:
    if isinstance(result, Err):
        err = result.error
        return None, _error(err.code, err.message, err.details)
    value = result.value if isinstance(result, Ok) else result
    if not isinstance(value, dict):
        return None, _error("E_ENGINE_PROTOCOL", "unexpected service payload", {})
    return value, None


def _require_int(args: dict, key: str) -> int:
    value = args.get(key)
    if isinstance(value, bool) or not isinstance(value, int) or value <= 0:
        raise ValueError(f"{key} must be a positive integer")
    return value


def _optional_bool(value: Any, default: bool = False) -> bool:
    if value is None:
        return default
    if isinstance(value, bool):
        return value
    return str(value).strip().lower() in ("1", "true", "yes", "on")


def _chunk_citation(book_id: int, chapter_id: Optional[str], cfi: Optional[str]) -> str:
    anchor = (cfi or "").strip()
    if not anchor and chapter_id:
        anchor = f"ariadne:{chapter_id}:0"
    if anchor:
        return f"{_EMPTY_CITATION_PREFIX}{int(book_id)}#{anchor}"
    return f"{_EMPTY_CITATION_PREFIX}{int(book_id)}"


# ============================================================
# 工具实现
# ============================================================

def _library_search(args: dict) -> dict:
    query = args.get("query")
    if not isinstance(query, str):
        raise ValueError("query must be a string")
    raw_limit = args.get("limit", 5)
    if isinstance(raw_limit, bool):
        raise ValueError("limit must be an integer")
    try:
        limit = int(raw_limit)
    except (TypeError, ValueError) as exc:
        raise ValueError("limit must be an integer") from exc
    limit = max(1, min(limit, 50))
    data, err = _unwrap(_get_service().search_books(query, limit=limit))
    if err:
        return err
    items = []
    for raw in data.get("items") or []:
        if not isinstance(raw, dict):
            continue
        book = raw.get("book") if isinstance(raw.get("book"), dict) else raw
        item = {
            "book_id": book.get("id"),
            "title": book.get("title", ""),
            "authors": list(book.get("authors") or []),
            "formats": list(book.get("formats") or []),
            "has_cover": bool(book.get("has_cover")),
        }
        if raw.get("snippet"):
            item["snippet"] = raw["snippet"]
        items.append(item)
    return {"total": int(data.get("total") or len(items)), "items": items}


def _library_get_book(args: dict) -> dict:
    book_id = _require_int(args, "book_id")
    data, err = _unwrap(_get_service().get_book(book_id))
    if err:
        return err
    return {"book": data.get("book")}


def _library_read_chapter(args: dict) -> dict:
    book_id = _require_int(args, "book_id")
    chapter_id = args.get("chapter_id") or None
    format_name = args.get("format") or None
    max_chars = args.get("max_chars", 4000)
    if isinstance(max_chars, bool):
        raise ValueError("max_chars must be an integer")
    try:
        max_chars = max(1, int(max_chars))
    except (TypeError, ValueError) as exc:
        raise ValueError("max_chars must be an integer") from exc
    service = _get_service()
    if not chapter_id:
        progress, perr = _unwrap(service.get_progress(book_id, format=format_name or "EPUB", user_id="local"))
        if not perr and progress.get("chapter_id"):
            chapter_id = str(progress["chapter_id"])
    data, err = _unwrap(service.chapter(book_id, chapter_id, format=format_name, user_id="local"))
    if err:
        return err
    full_text = str(data.get("text") or "")
    truncated = len(full_text) > max_chars
    return {
        "book_id": book_id,
        "format": data.get("format", format_name or ""),
        "chapter_id": data.get("chapter_id", chapter_id or ""),
        "title": data.get("title", ""),
        "cfi_base": data.get("cfi_base", ""),
        "text": full_text[:max_chars],
        "truncated": truncated,
        "prev_chapter_id": data.get("prev_chapter_id"),
        "next_chapter_id": data.get("next_chapter_id"),
    }


def _library_update_metadata(args: dict) -> dict:
    book_id = _require_int(args, "book_id")
    patch = args.get("patch")
    if not isinstance(patch, dict):
        raise ValueError("patch must be an object")
    data, err = _unwrap(_get_service().update_metadata(book_id, patch))
    if err:
        return err
    return {"book": data.get("book"), "changed_fields": list(data.get("changed_fields") or [])}


def _library_ingest_rag(args: dict) -> dict:
    book_id = _require_int(args, "book_id")
    chapter_ids = args.get("chapter_ids")
    if chapter_ids is not None:
        if not isinstance(chapter_ids, list) or not all(isinstance(c, str) for c in chapter_ids):
            raise ValueError("chapter_ids must be an array of strings")
    data, err = _unwrap(_get_service().ingest_rag(
        book_id,
        format=args.get("format") or None,
        chapter_ids=chapter_ids,
        force=_optional_bool(args.get("force"), False),
        user_id="local",
    ))
    if err:
        return err
    return data


def _library_create_note(args: dict) -> dict:
    book_id = _require_int(args, "book_id")
    content = args.get("content")
    if not isinstance(content, str) or not content.strip():
        raise ValueError("content must be a non-empty string")
    title = str(args.get("title") or f"书摘 #{book_id}").strip() or f"书摘 #{book_id}"
    chapter_id = args.get("chapter_id") or None
    citation = _chunk_citation(book_id, str(chapter_id) if chapter_id else None, args.get("cfi"))
    try:
        notes = _get_notes()
        source_refs = [citation] if citation != f"{_EMPTY_CITATION_PREFIX}{book_id}" else []
        note = notes.create(title, content, tags=["library"], source_refs=source_refs)
    except Exception as exc:
        return _error("E_IO", f"failed to create note: {exc}", {})
    if not isinstance(note, dict) or not note.get("id"):
        return _error("E_IO", "note service returned invalid result", {})
    return {
        "note_id": note.get("id"),
        "title": note.get("title", title),
        "citation": citation,
    }


def _library_send_to_canvas(args: dict) -> dict:
    book_id = _require_int(args, "book_id")
    content = args.get("content")
    if not isinstance(content, str) or not content.strip():
        raise ValueError("content must be a non-empty string")
    title = str(args.get("title") or f"读书卡片 #{book_id}").strip() or f"读书卡片 #{book_id}"
    chapter_id = args.get("chapter_id") or None
    citation = _chunk_citation(book_id, str(chapter_id) if chapter_id else None, args.get("cfi"))
    card_content = content
    if citation != f"{_EMPTY_CITATION_PREFIX}{book_id}":
        card_content = f"{content}\n\n---\n引用：{citation}"
    canvas_id = str(args.get("canvas_id") or "").strip()
    try:
        cs = _get_canvas_store()
        if canvas_id:
            existing = cs.load_canvas(canvas_id)
            if existing is None:
                return _error("E_NOT_FOUND", "canvas not found", {"canvas_id": canvas_id})
        else:
            created = cs.create_canvas(title)
            canvas_id = str(created.get("id") or "")
            if not canvas_id:
                return _error("E_IO", "failed to create canvas", {})
        node_id = f"node_{uuid.uuid4().hex[:8]}"
        with cs.LOCK:
            canvas = cs.load_canvas(canvas_id) or cs.empty_canvas(canvas_id)
            canvas.setdefault("nodes", []).append({
                "id": node_id,
                "type": "markdown",
                "x": 200, "y": 200, "width": 350, "height": 250,
                "data": {"title": title, "content": card_content},
            })
            cs.save_canvas(canvas)
    except Exception as exc:
        return _error("E_IO", f"failed to send card to canvas: {exc}", {})
    return {"canvas_id": canvas_id, "node_id": node_id}


def _library_scrape_candidates(args: dict) -> dict:
    book_id = args.get("book_id")
    if book_id is not None:
        if isinstance(book_id, bool) or not isinstance(book_id, int) or book_id <= 0:
            raise ValueError("book_id must be a positive integer")
    authors = args.get("authors")
    if authors is not None and (not isinstance(authors, list) or not all(isinstance(a, str) for a in authors)):
        raise ValueError("authors must be an array of strings")
    providers = args.get("providers")
    if providers is not None and (not isinstance(providers, list) or not all(isinstance(p, str) for p in providers)):
        raise ValueError("providers must be an array of strings")
    data, err = _unwrap(_get_service().scrape(
        book_id=book_id,
        isbn=args.get("isbn"),
        title=args.get("title"),
        authors=authors,
        providers=providers,
    ))
    if err:
        return err
    return {
        "candidates": list(data.get("candidates") or []),
        "provider_errors": list(data.get("provider_errors") or []),
    }


_TOOLS = {
    "library_search": _library_search,
    "library_get_book": _library_get_book,
    "library_read_chapter": _library_read_chapter,
    "library_update_metadata": _library_update_metadata,
    "library_ingest_rag": _library_ingest_rag,
    "library_create_note": _library_create_note,
    "library_send_to_canvas": _library_send_to_canvas,
    "library_scrape_candidates": _library_scrape_candidates,
}


def tool_call(tool_name: str, arguments: dict) -> dict:
    """插件入口：仅允许 8 个核心工具。"""
    handler = _TOOLS.get(tool_name)
    if handler is None:
        return _error("E_INVALID_INPUT", f"未知工具: {tool_name}", {"tool": tool_name})
    if arguments is None:
        arguments = {}
    if not isinstance(arguments, dict):
        return _error("E_INVALID_INPUT", "arguments must be an object", {})
    try:
        return handler(arguments)
    except ValueError as exc:
        return _error("E_INVALID_INPUT", str(exc), {})
    except Exception as exc:
        return _error("E_INTERNAL", str(exc), {})
