"""Ariadne Library REST API 与 OPDS 1.2。

所有 /api/library 路由统一要求登录用户（X-User-Id），写操作记录审计日志。
"""

from __future__ import annotations

import base64
import hashlib
import json
import mimetypes
import sqlite3
import uuid
from pathlib import Path
from typing import Any, Dict, Optional, Tuple

from flask import Blueprint, Response, g, jsonify, request, send_file

import config
from api.deps import get_auditor, get_library_service
from api.opds import build_acquisition_feed, build_navigation_feed, format_mime
from services.library_service import EngineError, Err, Ok

bp = Blueprint("library", __name__)

_HTTP_STATUS = {
    "E_INVALID_INPUT": 400,
    "E_UNAUTHORIZED": 401,
    "E_FORBIDDEN": 403,
    "E_NOT_FOUND": 404,
    "E_DUPLICATE": 409,
    "E_CONFLICT": 409,
    "E_UNSUPPORTED_FORMAT": 415,
    "E_PARSE_FAILED": 422,
    "E_ENGINE_MISSING": 503,
    "E_ENGINE_EXEC": 503,
    "E_ENGINE_TIMEOUT": 503,
    "E_RAG_UNAVAILABLE": 503,
    "E_NOT_IMPLEMENTED": 501,
}

_IMAGE_MIME = {
    ".jpg": "image/jpeg",
    ".jpeg": "image/jpeg",
    ".png": "image/png",
    ".gif": "image/gif",
    ".webp": "image/webp",
    ".bmp": "image/bmp",
}


# ============================================================
# 鉴权 / 错误 / 通用辅助
# ============================================================

@bp.before_request
def _require_library_user():
    user_id = (request.headers.get("X-User-Id") or "").strip()
    if not user_id or user_id not in config.USERS:
        return _error_json("E_UNAUTHORIZED", "missing or invalid X-User-Id", {}, 401)
    g.library_user_id = user_id


@bp.app_errorhandler(413)
def _payload_too_large(_error):
    return _error_json(
        "E_INVALID_INPUT",
        "upload exceeds size limit",
        {"max_upload_mb": int(getattr(config, "LIBRARY_MAX_UPLOAD_MB", 256))},
        413,
    )


def _error_json(code: str, message: str, details: Optional[Dict[str, Any]] = None,
                status: Optional[int] = None):
    http_status = status if status is not None else _HTTP_STATUS.get(code, 500)
    return jsonify({
        "error": {
            "code": code,
            "message": message,
            "details": dict(details or {}),
        }
    }), http_status


def _result_response(result, success_status: int = 200):
    if isinstance(result, Err):
        err = result.error
        return _error_json(err.code, err.message, err.details)
    return jsonify(result.value), success_status


def _audit(action: str, detail: Dict[str, Any], level: str = "INFO") -> None:
    try:
        get_auditor().log_action(action, detail, level=level)
    except Exception:
        pass


def _json_body(required: bool = True) -> Tuple[Optional[Dict[str, Any]], Any]:
    data = request.get_json(silent=True)
    if data is None:
        if required:
            return None, _error_json("E_INVALID_INPUT", "request body must be a JSON object", {})
        return {}, None
    if not isinstance(data, dict):
        return None, _error_json("E_INVALID_INPUT", "request body must be a JSON object", {})
    return data, None


def _int_query(name: str, default: int, minimum: Optional[int] = None,
               maximum: Optional[int] = None) -> Tuple[Optional[int], Any]:
    raw = request.args.get(name)
    if raw is None or raw == "":
        return default, None
    try:
        value = int(raw)
    except (TypeError, ValueError):
        return None, _error_json("E_INVALID_INPUT", f"invalid integer parameter: {name}",
                                 {"parameter": name, "value": raw})
    if minimum is not None and value < minimum:
        return None, _error_json("E_INVALID_INPUT", f"parameter {name} must be >= {minimum}",
                                 {"parameter": name, "value": value})
    if maximum is not None and value > maximum:
        return None, _error_json("E_INVALID_INPUT", f"parameter {name} must be <= {maximum}",
                                 {"parameter": name, "value": value})
    return value, None


def _parse_bool(value: Any, default: bool = False) -> Tuple[Optional[bool], Any]:
    if value is None:
        return default, None
    if isinstance(value, bool):
        return value, None
    if isinstance(value, str):
        low = value.strip().lower()
        if low in ("1", "true", "yes", "on"):
            return True, None
        if low in ("0", "false", "no", "off", ""):
            return False, None
    return None, _error_json("E_INVALID_INPUT", "expected a boolean value", {"value": value})


def _book_or_error(book_id: int) -> Tuple[Optional[Dict[str, Any]], Any]:
    result = get_library_service().get_book(book_id)
    if isinstance(result, Err):
        err = result.error
        return None, _error_json(err.code, err.message, err.details)
    book = (result.value or {}).get("book")
    if not isinstance(book, dict):
        return None, _error_json("E_ENGINE_PROTOCOL", "invalid book payload from engine", {}, 500)
    return book, None


def _books_root(service) -> Path:
    state = getattr(service, "_state", {}) or {}
    paths = state.get("paths")
    if paths is not None and getattr(paths, "books_dir", None) is not None:
        return Path(paths.books_dir)
    root = Path(state.get("library_root") or config.LIBRARY_DIR)
    return root / "books"


def _safe_book_file(book: Dict[str, Any], filename: str, service) -> Optional[Path]:
    rel = str(book.get("path") or "")
    name = str(filename or "")
    if not rel or not name or name in (".", "..") or "/" in name or "\\" in name or "\x00" in name:
        return None
    books_root = _books_root(service).resolve()
    try:
        path = (books_root / rel / name).resolve()
        path.relative_to(books_root)
    except (ValueError, OSError):
        return None
    return path


def _image_mime(filename: str) -> str:
    suffix = Path(filename or "").suffix.lower()
    return _IMAGE_MIME.get(suffix) or mimetypes.guess_type(filename or "")[0] or "image/jpeg"


def _etag_matches(header_value: Optional[str], etag: str) -> bool:
    if not header_value:
        return False
    for part in header_value.split(","):
        token = part.strip()
        if token.startswith("W/"):
            token = token[2:].strip()
        token = token.strip('"')
        if token == etag:
            return True
    return False


def _admin_guard():
    user_id = getattr(g, "library_user_id", "")
    if user_id != "admin":
        return _error_json("E_FORBIDDEN", "admin privileges required", {"user_id": user_id}, 403)
    return None


def _dsl_quote(value: str) -> str:
    return '"' + str(value).replace("\\", "\\\\").replace('"', '\\"') + '"'


# ============================================================
# 状态 / 书架 / 搜索 / 导入
# ============================================================

@bp.route("/api/library/status", methods=["GET"])
def library_status():
    return _result_response(get_library_service().status())


def _books_listing():
    limit, err = _int_query("limit", 50, 1, 500)
    if err:
        return err
    offset, err = _int_query("offset", 0, 0)
    if err:
        return err
    sort = request.args.get("sort") or None
    order = request.args.get("order") or None
    q = (request.args.get("q") or "").strip()
    service = get_library_service()
    if q:
        result = service.search_books(q, limit=limit, offset=offset, sort=sort, order=order)
    else:
        result = service.list_books(limit=limit, offset=offset, sort=sort, order=order)
    return _result_response(result)


@bp.route("/api/library/books", methods=["GET"])
def library_books():
    return _books_listing()


@bp.route("/api/library/search", methods=["GET"])
def library_search():
    return _books_listing()


@bp.route("/api/library/books/<int:book_id>", methods=["GET"])
def library_get_book(book_id: int):
    return _result_response(get_library_service().get_book(book_id))


@bp.route("/api/library/books/import", methods=["POST"])
def library_import_book():
    max_mb = int(getattr(config, "LIBRARY_MAX_UPLOAD_MB", 256))
    content_length = request.content_length
    if content_length is not None and content_length > max_mb * 1024 * 1024:
        return _error_json("E_INVALID_INPUT", "upload exceeds size limit",
                           {"max_upload_mb": max_mb}, 413)
    if "file" not in request.files:
        return _error_json("E_INVALID_INPUT", "multipart field 'file' is required", {})
    upload = request.files["file"]
    if not upload or not upload.filename:
        return _error_json("E_INVALID_INPUT", "uploaded file is empty", {})
    metadata = None
    raw_metadata = request.form.get("metadata")
    if raw_metadata:
        try:
            metadata = json.loads(raw_metadata)
        except json.JSONDecodeError as exc:
            return _error_json("E_INVALID_INPUT", "metadata must be valid JSON object",
                               {"error": str(exc)})
        if not isinstance(metadata, dict):
            return _error_json("E_INVALID_INPUT", "metadata must be a JSON object", {})
    suffix = Path(upload.filename).suffix.lower()
    temp_dir = Path(config.UPLOADS_DIR) / "library"
    temp_dir.mkdir(parents=True, exist_ok=True)
    temp_path = temp_dir / f"{uuid.uuid4().hex}{suffix}"
    try:
        upload.save(str(temp_path))
        result = get_library_service().import_file(temp_path, metadata=metadata)
    finally:
        try:
            temp_path.unlink(missing_ok=True)
        except OSError:
            pass
    if isinstance(result, Err):
        err = result.error
        return _error_json(err.code, err.message, err.details)
    data = result.value
    _audit("library.import", {
        "user_id": getattr(g, "library_user_id", ""),
        "book_id": data.get("book_id"),
        "status": data.get("status"),
        "filename": upload.filename,
    })
    return jsonify(data)


@bp.route("/api/library/books/<int:book_id>", methods=["PATCH"])
def library_update_book(book_id: int):
    data, err = _json_body()
    if err:
        return err
    patch = data.get("patch")
    if not isinstance(patch, dict):
        return _error_json("E_INVALID_INPUT", "patch must be a JSON object", {})
    reshelve, err = _parse_bool(data.get("reshelve"), True)
    if err:
        return err
    result = get_library_service().update_metadata(book_id, patch, reshelve=reshelve)
    if isinstance(result, Err):
        return _result_response(result)
    _audit("library.update_metadata", {
        "user_id": getattr(g, "library_user_id", ""),
        "book_id": book_id,
        "changed_fields": list(result.value.get("changed_fields") or []),
    })
    return jsonify(result.value)


@bp.route("/api/library/books/<int:book_id>", methods=["DELETE"])
def library_delete_book(book_id: int):
    purge, err = _parse_bool(request.args.get("purge_files"), True)
    if err:
        return err
    result = get_library_service().delete_book(book_id, purge_files=purge)
    if isinstance(result, Err):
        return _result_response(result)
    _audit("library.delete", {
        "user_id": getattr(g, "library_user_id", ""),
        "book_id": book_id,
        "purge_files": purge,
    })
    return jsonify(result.value)


# ============================================================
# 文件 / 封面 / 资源
# ============================================================

def _cover_lookup_readonly(service, book_id: int, size: str):
    """封面路径查询：优先复用 service.cover_lookup（只读 sqlite），绝不调用 ebook-core。"""
    fn = getattr(service, "cover_lookup", None)
    if callable(fn):
        return fn(book_id, size)
    db_path = Path(_books_root(service)).parent / "metadata.db"
    if not db_path.exists():
        return Err(EngineError("E_NOT_FOUND", "book not found", {"book_id": book_id}))
    try:
        conn = sqlite3.connect(f"{db_path.resolve().as_uri()}?mode=ro", uri=True, timeout=2.0)
        conn.row_factory = sqlite3.Row
        try:
            row = conn.execute("SELECT path, cover FROM books WHERE id = ?", (book_id,)).fetchone()
        finally:
            conn.close()
    except sqlite3.Error as exc:
        return Err(EngineError("E_DB", f"failed to read cover metadata: {exc}", {}))
    if row is None:
        return Err(EngineError("E_NOT_FOUND", "book not found", {"book_id": book_id}))
    rel_path = str(row["path"] or "").strip()
    chosen = str(row["cover"] or "").strip()
    if not rel_path:
        return Err(EngineError("E_NOT_FOUND", "cover not found", {"book_id": book_id}))
    if size == "thumb":
        candidate = Path(_books_root(service)) / rel_path / "thumb.jpg"
        if candidate.is_file():
            chosen = "thumb.jpg"
    if not chosen:
        return Err(EngineError("E_NOT_FOUND", "cover not found", {"book_id": book_id}))
    return Ok({"path": rel_path, "cover_file": chosen})


@bp.route("/api/library/books/<int:book_id>/cover", methods=["GET"])
def library_cover(book_id: int):
    size = (request.args.get("size") or "full").strip().lower()
    if size not in ("full", "thumb"):
        return _error_json("E_INVALID_INPUT", "size must be full or thumb", {"size": size})
    service = get_library_service()
    lookup = _cover_lookup_readonly(service, book_id, size)
    if isinstance(lookup, Err):
        return _result_response(lookup)
    record = lookup.value or {}
    chosen = str(record.get("cover_file") or "")
    rel_path = str(record.get("path") or "")
    if not chosen or not rel_path:
        return _error_json("E_NOT_FOUND", "cover not found", {"book_id": book_id})
    path = _safe_book_file({"path": rel_path}, chosen, service)
    if path is None or not path.is_file():
        return _error_json("E_NOT_FOUND", "cover not found", {"book_id": book_id})
    data = path.read_bytes()
    etag = hashlib.sha256(data).hexdigest()
    headers = {"Cache-Control": "private, max-age=86400", "ETag": f'"{etag}"'}
    if _etag_matches(request.headers.get("If-None-Match"), etag):
        return Response(status=304, headers=headers)
    return Response(data, status=200, mimetype=_image_mime(chosen), headers=headers)


@bp.route("/api/library/books/<int:book_id>/file/<format>", methods=["GET"])
def library_download_file(book_id: int, format: str):
    service = get_library_service()
    book, err = _book_or_error(book_id)
    if err:
        return err
    wanted = format.strip().upper()
    chosen = None
    for ff in book.get("format_files") or []:
        if str(ff.get("format") or "").upper() == wanted:
            chosen = ff
            break
    if chosen is None:
        return _error_json("E_NOT_FOUND", "format not found for book",
                           {"book_id": book_id, "format": wanted})
    path = _safe_book_file(book, str(chosen.get("name") or ""), service)
    if path is None or not path.is_file():
        return _error_json("E_NOT_FOUND", "format file not found",
                           {"book_id": book_id, "format": wanted})
    return send_file(path, as_attachment=True,
                     download_name=str(chosen.get("name") or path.name),
                     mimetype="application/octet-stream")


def _extract_resource_bytes(service, book_id: int, href: str, fmt: Optional[str]):
    result = service.extract_resource(book_id, href, format=fmt, mode="base64")
    if isinstance(result, Ok):
        value = result.value
        try:
            data = base64.b64decode(value.get("content_base64") or "", validate=True)
        except Exception as exc:
            return Err(EngineError("E_ENGINE_PROTOCOL", f"invalid base64 resource: {exc}", {}))
        return Ok((data, str(value.get("media_type") or "application/octet-stream"),
                   str(value.get("sha256") or "")))
    if isinstance(result, Err):
        err = result.error
        if err.code == "E_INVALID_INPUT" and "limit_bytes" in err.details:
            temp_dir = Path(config.UPLOADS_DIR) / "library"
            temp_dir.mkdir(parents=True, exist_ok=True)
            temp_path = temp_dir / f"resource_{uuid.uuid4().hex}.bin"
            try:
                res2 = service.extract_resource(book_id, href, format=fmt, mode="file",
                                                output_path=temp_path)
                if isinstance(res2, Err):
                    return res2
                if not temp_path.is_file():
                    return Err(EngineError("E_IO", "engine did not write resource file", {}))
                data = temp_path.read_bytes()
                sha = str(res2.value.get("sha256") or hashlib.sha256(data).hexdigest())
                return Ok((data, str(res2.value.get("media_type") or "application/octet-stream"), sha))
            finally:
                try:
                    temp_path.unlink(missing_ok=True)
                except OSError:
                    pass
        return result
    return result


@bp.route("/api/library/books/<int:book_id>/resources/<path:relpath>", methods=["GET"])
def library_resource(book_id: int, relpath: str):
    rel = str(relpath or "").replace("\\", "/")
    if (not rel or rel.startswith("/") or "\x00" in rel or
            any(part in ("", ".", "..") for part in rel.split("/"))):
        return _error_json("E_NOT_FOUND", "resource not found", {"href": relpath})
    service = get_library_service()
    fmt = request.args.get("format") or None
    man = service.manifest(book_id, format=fmt)
    if isinstance(man, Err):
        return _result_response(man)
    resources = man.value.get("resources") or []
    allowed = any(isinstance(r, dict) and str(r.get("href") or "") == rel for r in resources)
    if not allowed:
        return _error_json("E_NOT_FOUND", "resource not in manifest", {"href": rel})
    resolved_fmt = str(man.value.get("format") or fmt or "")
    extracted = _extract_resource_bytes(service, book_id, rel, resolved_fmt or None)
    if isinstance(extracted, Err):
        return _result_response(extracted)
    data, media_type, sha = extracted.value
    headers = {"Cache-Control": "private, max-age=86400"}
    if sha:
        headers["ETag"] = f'"{sha}"'
        if _etag_matches(request.headers.get("If-None-Match"), sha):
            return Response(status=304, headers=headers)
    return Response(data, status=200, mimetype=media_type or "application/octet-stream",
                    headers=headers)


# ============================================================
# 阅读器：manifest / chapter
# ============================================================

@bp.route("/api/library/books/<int:book_id>/manifest", methods=["GET"])
def library_manifest(book_id: int):
    service = get_library_service()
    book, err = _book_or_error(book_id)
    if err:
        return err
    fmt = request.args.get("format") or None
    result = service.manifest(book_id, format=fmt)
    if isinstance(result, Err):
        return _result_response(result)
    data = dict(result.value)
    data["book"] = book
    for key in ("spine", "toc", "resources", "chapters"):
        if data.get(key) is None:
            data[key] = []
    return jsonify(data)


@bp.route("/api/library/books/<int:book_id>/chapters/<chapter_id>", methods=["GET"])
def library_chapter(book_id: int, chapter_id: str):
    fmt = request.args.get("format") or None
    user_id = getattr(g, "library_user_id", "local")
    result = get_library_service().chapter(book_id, chapter_id, format=fmt, user_id=user_id)
    if isinstance(result, Err):
        return _result_response(result)
    data = result.value
    _audit("library.read_chapter", {
        "user_id": user_id,
        "book_id": book_id,
        "chapter_id": str(data.get("chapter_id") or chapter_id),
        "format": data.get("format"),
    })
    return jsonify(data)


# ============================================================
# 进度 / 划线批注
# ============================================================

@bp.route("/api/library/books/<int:book_id>/progress", methods=["GET"])
def library_get_progress(book_id: int):
    _, err = _book_or_error(book_id)
    if err:
        return err
    fmt = request.args.get("format") or "EPUB"
    user_id = getattr(g, "library_user_id", "local")
    return _result_response(get_library_service().get_progress(book_id, format=fmt, user_id=user_id))


@bp.route("/api/library/books/<int:book_id>/progress", methods=["PUT"])
def library_save_progress(book_id: int):
    data, err = _json_body()
    if err:
        return err
    _, err = _book_or_error(book_id)
    if err:
        return err
    if "cfi" not in data or not isinstance(data.get("cfi"), str):
        return _error_json("E_INVALID_INPUT", "cfi is required and must be a string", {})
    percent = data.get("percent")
    if isinstance(percent, bool) or not isinstance(percent, (int, float)):
        return _error_json("E_INVALID_INPUT", "percent is required and must be a number", {})
    fmt = str(data.get("format") or "EPUB")
    user_id = getattr(g, "library_user_id", "local")
    result = get_library_service().save_progress(
        book_id, data["cfi"], float(percent),
        format=fmt,
        chapter_id=str(data.get("chapter_id") or ""),
        chapter_title=str(data.get("chapter_title") or ""),
        user_id=user_id,
    )
    if isinstance(result, Err):
        return _result_response(result)
    _audit("library.update_progress", {
        "user_id": user_id,
        "book_id": book_id,
        "format": result.value.get("format"),
        "percent": result.value.get("percent"),
        "chapter_id": result.value.get("chapter_id"),
    })
    return jsonify(result.value)


@bp.route("/api/library/books/<int:book_id>/annotations", methods=["GET"])
def library_list_annotations(book_id: int):
    _, err = _book_or_error(book_id)
    if err:
        return err
    fmt = request.args.get("format") or None
    user_id = getattr(g, "library_user_id", "local")
    result = get_library_service().list_annotations(book_id, format=fmt, user_id=user_id)
    if isinstance(result, Err):
        return _result_response(result)
    return jsonify({"items": result.value})


@bp.route("/api/library/books/<int:book_id>/annotations", methods=["POST"])
def library_create_annotation(book_id: int):
    data, err = _json_body()
    if err:
        return err
    _, err = _book_or_error(book_id)
    if err:
        return err
    cfi = data.get("cfi")
    text_excerpt = data.get("text_excerpt")
    if not isinstance(cfi, str) or not cfi.strip():
        return _error_json("E_INVALID_INPUT", "cfi is required", {})
    if not isinstance(text_excerpt, str) or not text_excerpt.strip():
        return _error_json("E_INVALID_INPUT", "text_excerpt is required", {})
    user_id = getattr(g, "library_user_id", "local")
    result = get_library_service().create_annotation(
        book_id,
        cfi=cfi,
        text_excerpt=text_excerpt,
        format=str(data.get("format") or "EPUB"),
        note=str(data.get("note") or ""),
        color=str(data.get("color") or "yellow"),
        chapter_id=str(data.get("chapter_id") or ""),
        chapter_title=str(data.get("chapter_title") or ""),
        user_id=user_id,
    )
    if isinstance(result, Err):
        return _result_response(result)
    _audit("library.create_annotation", {
        "user_id": user_id,
        "book_id": book_id,
        "annotation_id": result.value.get("id"),
        "format": result.value.get("format"),
        "color": result.value.get("color"),
    })
    return jsonify(result.value)


@bp.route("/api/library/annotations/<int:annotation_id>", methods=["PATCH"])
def library_update_annotation(annotation_id: int):
    data, err = _json_body()
    if err:
        return err
    user_id = getattr(g, "library_user_id", "local")
    result = get_library_service().update_annotation(annotation_id, data, user_id=user_id)
    if isinstance(result, Err):
        return _result_response(result)
    _audit("library.update_annotation", {
        "user_id": user_id,
        "annotation_id": annotation_id,
        "book_id": result.value.get("book_id"),
    })
    return jsonify(result.value)


@bp.route("/api/library/annotations/<int:annotation_id>", methods=["DELETE"])
def library_delete_annotation(annotation_id: int):
    user_id = getattr(g, "library_user_id", "local")
    result = get_library_service().delete_annotation(annotation_id, user_id=user_id)
    if isinstance(result, Err):
        return _result_response(result)
    _audit("library.delete_annotation", {
        "user_id": user_id,
        "annotation_id": annotation_id,
    })
    return jsonify(result.value)


@bp.route("/api/library/scrape", methods=["POST"])
def library_scrape_candidates():
    data, err = _json_body()
    if err:
        return err
    book_id = data.get("book_id")
    if book_id is not None and (isinstance(book_id, bool) or not isinstance(book_id, int) or book_id <= 0):
        return _error_json("E_INVALID_INPUT", "book_id must be a positive integer", {})
    authors = data.get("authors")
    if authors is not None and (not isinstance(authors, list) or not all(isinstance(a, str) for a in authors)):
        return _error_json("E_INVALID_INPUT", "authors must be an array of strings", {})
    providers = data.get("providers")
    if providers is not None and (not isinstance(providers, list) or not all(isinstance(p, str) for p in providers)):
        return _error_json("E_INVALID_INPUT", "providers must be an array of strings", {})
    result = get_library_service().scrape(
        book_id=book_id,
        isbn=(data.get("isbn") or None) if isinstance(data.get("isbn"), str) else None,
        title=(data.get("title") or None) if isinstance(data.get("title"), str) else None,
        authors=authors,
        providers=providers,
    )
    if isinstance(result, Err):
        return _result_response(result)
    _audit("library.scrape", {
        "user_id": getattr(g, "library_user_id", ""),
        "book_id": book_id,
        "candidates": len(result.value.get("candidates") or []),
    })
    return jsonify(result.value)


# ============================================================
# RAG / 维护接口
# ============================================================

@bp.route("/api/library/books/<int:book_id>/ingest-rag", methods=["POST"])
def library_ingest_rag(book_id: int):
    data, err = _json_body(required=False)
    if err:
        return err
    chapter_ids = data.get("chapter_ids")
    if chapter_ids is not None:
        if not isinstance(chapter_ids, list) or not all(isinstance(c, str) for c in chapter_ids):
            return _error_json("E_INVALID_INPUT", "chapter_ids must be an array of strings", {})
    force, err = _parse_bool(data.get("force"), False)
    if err:
        return err
    fmt = data.get("format") or None
    user_id = getattr(g, "library_user_id", "local")
    result = get_library_service().ingest_rag(
        book_id, format=fmt, chapter_ids=chapter_ids, force=force, user_id=user_id,
    )
    if isinstance(result, Err):
        return _result_response(result)
    _audit("library.ingest_rag", {
        "user_id": user_id,
        "book_id": book_id,
        "format": result.value.get("format"),
        "chunks_added": result.value.get("chunks_added"),
        "chapters": result.value.get("chapters"),
    })
    return jsonify(result.value)


@bp.route("/api/library/reindex", methods=["POST"])
def library_reindex():
    data, err = _json_body(required=False)
    if err:
        return err
    book_ids = data.get("book_ids")
    if book_ids is not None:
        if not isinstance(book_ids, list) or not all(isinstance(b, int) and not isinstance(b, bool) for b in book_ids):
            return _error_json("E_INVALID_INPUT", "book_ids must be an array of integers", {})
    force, err = _parse_bool(data.get("force"), False)
    if err:
        return err
    result = get_library_service().reindex(book_ids=book_ids, force=force)
    if isinstance(result, Err):
        return _result_response(result)
    _audit("library.reindex", {
        "user_id": getattr(g, "library_user_id", ""),
        "indexed": result.value.get("indexed"),
        "skipped": result.value.get("skipped"),
    })
    return jsonify(result.value)


@bp.route("/api/library/rebuild", methods=["POST"])
def library_rebuild():
    guard = _admin_guard()
    if guard:
        return guard
    data, err = _json_body(required=False)
    if err:
        return err
    from_opf, err = _parse_bool(data.get("from_opf"), True)
    if err:
        return err
    result = get_library_service().rebuild(from_opf=from_opf)
    if isinstance(result, Err):
        return _result_response(result)
    _audit("library.rebuild", {
        "user_id": getattr(g, "library_user_id", ""),
        "books_restored": result.value.get("books_restored"),
    })
    return jsonify(result.value)


@bp.route("/api/library/verify", methods=["POST"])
def library_verify():
    guard = _admin_guard()
    if guard:
        return guard
    data, err = _json_body(required=False)
    if err:
        return err
    check_hashes, err = _parse_bool(data.get("check_hashes"), True)
    if err:
        return err
    check_fts, err = _parse_bool(data.get("check_fts"), True)
    if err:
        return err
    result = get_library_service().verify(check_hashes=check_hashes, check_fts=check_fts)
    if isinstance(result, Err):
        return _result_response(result)
    _audit("library.verify", {
        "user_id": getattr(g, "library_user_id", ""),
        "ok": result.value.get("ok"),
        "issues": len(result.value.get("issues") or []),
    })
    return jsonify(result.value)


@bp.route("/api/library/books/merge", methods=["POST"])
def library_merge_books():
    guard = _admin_guard()
    if guard:
        return guard
    data, err = _json_body()
    if err:
        return err
    target_id = data.get("target_book_id")
    source_ids = data.get("source_book_ids")
    if not isinstance(target_id, int) or isinstance(target_id, bool) or target_id <= 0:
        return _error_json("E_INVALID_INPUT", "target_book_id must be a positive integer", {})
    if (not isinstance(source_ids, list) or not source_ids or
            not all(isinstance(s, int) and not isinstance(s, bool) and s > 0 for s in source_ids)):
        return _error_json("E_INVALID_INPUT", "source_book_ids must be a non-empty integer array", {})
    move_formats, err = _parse_bool(data.get("move_formats"), True)
    if err:
        return err
    service = get_library_service()
    merge_fn = getattr(service, "merge_books", None)
    if not callable(merge_fn):
        return _error_json("E_NOT_IMPLEMENTED", "books merge is not implemented", {}, 501)
    result = merge_fn(target_id, source_ids, move_formats=move_formats)
    if isinstance(result, Err):
        return _result_response(result)
    _audit("library.merge", {
        "user_id": getattr(g, "library_user_id", ""),
        "target_book_id": target_id,
        "source_book_ids": list(source_ids),
    })
    return jsonify(result.value)


# ============================================================
# OPDS 1.2
# ============================================================

def _opds_base_url() -> str:
    return request.url_root.rstrip("/")


def _atom_response(body: bytes, kind: str):
    return Response(
        body,
        status=200,
        content_type=f"application/atom+xml;profile=opds-catalog;kind={kind}",
    )


@bp.route("/api/library/opds", methods=["GET"])
def library_opds_root():
    body = build_navigation_feed(_opds_base_url())
    return _atom_response(body, "navigation")


def _opds_acquisition(self_path: str):
    page, err = _int_query("page", 1, 1)
    if err:
        return err
    size, err = _int_query("size", 50, 1, 100)
    if err:
        return err
    q = (request.args.get("q") or "").strip()
    tag = (request.args.get("tag") or "").strip()
    author = (request.args.get("author") or "").strip()
    series = (request.args.get("series") or "").strip()
    parts = []
    if q:
        parts.append(f"({q})" if (tag or author or series) else q)
    if tag:
        parts.append(f"tag:{_dsl_quote(tag)}")
    if author:
        parts.append(f"author:{_dsl_quote(author)}")
    if series:
        parts.append(f"series:{_dsl_quote(series)}")
    query = " and ".join(parts)
    service = get_library_service()
    offset = (page - 1) * size
    if query:
        result = service.search_books(query, limit=size, offset=offset,
                                      sort="title", order="asc")
    else:
        result = service.list_books(limit=size, offset=offset, sort="title", order="asc")
    if isinstance(result, Err):
        return _result_response(result)
    data = result.value
    total = int(data.get("total") or 0)
    raw_items = data.get("items") or []
    books: list[Dict[str, Any]] = []
    for item in raw_items:
        summary = item.get("book") if isinstance(item, dict) and isinstance(item.get("book"), dict) else item
        if not isinstance(summary, dict) or summary.get("id") is None:
            continue
        book_id = int(summary["id"])
        detail_res = service.get_book(book_id)
        if isinstance(detail_res, Ok) and isinstance(detail_res.value.get("book"), dict):
            books.append(detail_res.value["book"])
        else:
            fallback = dict(summary)
            fallback.setdefault("format_files", [
                {"format": f, "name": "", "size": 0} for f in (summary.get("formats") or [])
            ])
            fallback.setdefault("cover_file", "cover.jpg" if summary.get("has_cover") else "")
            books.append(fallback)
    query_params = {k: v for k, v in (("q", q), ("tag", tag), ("author", author), ("series", series)) if v}
    title = f"搜索：{q}" if q else "Ariadne Library"
    body = build_acquisition_feed(
        _opds_base_url(), books,
        total=total, page=page, size=size,
        self_path=self_path, query_params=query_params, title=title,
    )
    return _atom_response(body, "acquisition")


@bp.route("/api/library/opds/books", methods=["GET"])
def library_opds_books():
    return _opds_acquisition("/api/library/opds/books")


@bp.route("/api/library/opds/search", methods=["GET"])
def library_opds_search():
    return _opds_acquisition("/api/library/opds/search")


@bp.route("/api/library/opds/books/<int:book_id>/<format>", methods=["GET"])
def library_opds_acquisition_file(book_id: int, format: str):
    service = get_library_service()
    book, err = _book_or_error(book_id)
    if err:
        return err
    wanted = format.strip().upper()
    chosen = None
    for ff in book.get("format_files") or []:
        if str(ff.get("format") or "").upper() == wanted:
            chosen = ff
            break
    if chosen is None:
        return _error_json("E_NOT_FOUND", "format not found for book",
                           {"book_id": book_id, "format": wanted})
    path = _safe_book_file(book, str(chosen.get("name") or ""), service)
    if path is None or not path.is_file():
        return _error_json("E_NOT_FOUND", "format file not found",
                           {"book_id": book_id, "format": wanted})
    return send_file(path, as_attachment=False,
                     download_name=str(chosen.get("name") or path.name),
                     mimetype=format_mime(wanted))
