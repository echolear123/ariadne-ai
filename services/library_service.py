"""Ariadne Library 服务骨架（Phase 0）。

职责：
- 封装对 Go 核心引擎 ``bin/ebook-core`` 的调用（严格 JSON 信封，契约见 docs/ebook_contract.md 第 5 节）；
- 提供不可变 ``Result`` / ``EngineError`` 与路径解析等纯函数；
- 不直接读写 ``metadata.db`` / ``full-text-search.db``（写入统一收口 Go 引擎）。

工厂：
    create_library_service(
        library_root=None, *, engine_path=None, runner=None,
        timeout_seconds=60.0, on_debug=None, log=None,
    ) -> SimpleNamespace

返回对象含：invoke / version / health / _state。
"""

from __future__ import annotations

import atexit
import hashlib
import http.client
import json
import queue
import shutil
import signal
import socket
import sqlite3
import subprocess
import tempfile
import threading
import time
from urllib.parse import quote
from dataclasses import dataclass, field, replace
from datetime import datetime, timezone
from pathlib import Path
from types import SimpleNamespace
from typing import Any, Callable, Dict, Generic, List, Mapping, Optional, Sequence, Tuple, TypeVar, Union

import config
from interfaces.types import DebugCallback, LogCallback

# ============================================================
# 常量
# ============================================================

CONTRACT_VERSION = "1"
DEFAULT_TIMEOUT_SECONDS = 60.0
CHUNK_SIZE = 800
CHUNK_OVERLAP = 120
CHAPTER_READ_THROTTLE_SECONDS = 300.0
ANNOTATION_COLORS = ("yellow", "green", "blue", "pink", "purple")

T = TypeVar("T")
E = TypeVar("E")


# ============================================================
# 不可变结果与错误
# ============================================================

@dataclass(frozen=True)
class Ok(Generic[T]):
    """成功结果。"""
    value: T


@dataclass(frozen=True)
class Err(Generic[E]):
    """失败结果。"""
    error: E


Result = Union[Ok[T], Err[E]]


@dataclass(frozen=True)
class EngineError:
    """统一错误值；exit_code 仅来自 CLI 退出码时非 0。"""
    code: str
    message: str
    details: Dict[str, Any] = field(default_factory=dict)
    exit_code: int = 0

    def to_dict(self) -> Dict[str, Any]:
        return {
            "code": self.code,
            "message": self.message,
            "details": dict(self.details),
            "exit_code": self.exit_code,
        }


@dataclass(frozen=True)
class EngineVersion:
    engine_version: str
    contract_version: str
    capabilities: Tuple[str, ...] = ()

    def to_dict(self) -> Dict[str, Any]:
        return {
            "engine_version": self.engine_version,
            "contract_version": self.contract_version,
            "capabilities": list(self.capabilities),
        }


@dataclass(frozen=True)
class EngineResponse:
    """解析后的引擎成功响应信封。"""
    data: Dict[str, Any]
    warnings: Tuple[str, ...] = ()
    meta: Dict[str, Any] = field(default_factory=dict)


@dataclass(frozen=True)
class LibraryPaths:
    root: Path
    metadata_db: Path
    fts_db: Path
    books_dir: Path
    user_db: Path

    def to_dict(self) -> Dict[str, str]:
        return {
            "root": str(self.root),
            "metadata_db": str(self.metadata_db),
            "fts_db": str(self.fts_db),
            "books_dir": str(self.books_dir),
            "user_db": str(self.user_db),
        }


@dataclass(frozen=True)
class RunnerResult:
    returncode: int
    stdout: str
    stderr: str = ""


RunnerFn = Callable[[Sequence[str], str], RunnerResult]


# ============================================================
# 纯函数：路径、参数与信封解析
# ============================================================

def resolve_library_root(library_root: Optional[Union[str, Path]] = None) -> Path:
    """解析书库根目录：显式参数优先，其次 config（含环境变量覆盖）。"""
    raw: Union[str, Path] = config.LIBRARY_DIR if library_root is None else library_root
    return Path(raw).expanduser().resolve()


def resolve_engine_path(engine_path: Optional[Union[str, Path]] = None) -> Path:
    """解析 ebook-core 可执行文件路径：显式参数优先，其次 config。"""
    raw: Union[str, Path] = config.EBOOK_CORE_BIN if engine_path is None else engine_path
    return Path(raw).expanduser()


def resolve_library_paths(
    root: Union[str, Path],
    user_db: Optional[Union[str, Path]] = None,
) -> LibraryPaths:
    """依据书库根目录推导各数据文件路径（不创建目录）。"""
    base = Path(root).expanduser().resolve()
    user_db_path = Path(config.LIBRARY_USER_DB if user_db is None else user_db).expanduser()
    return LibraryPaths(
        root=base,
        metadata_db=base / "metadata.db",
        fts_db=base / "full-text-search.db",
        books_dir=base / "books",
        user_db=user_db_path,
    )


def build_argv(
    engine_path: Union[str, Path],
    command: str,
    library_root: Optional[Union[str, Path]] = None,
) -> list[str]:
    """构造 CLI 参数数组（不经过 shell）。"""
    argv: list[str] = [str(engine_path)]
    if library_root is not None:
        argv.extend(["--library-root", str(library_root)])
    argv.append(command)
    return argv


def encode_payload(payload: Optional[Mapping[str, Any]]) -> str:
    """将请求对象编码为紧凑 UTF-8 JSON；payload 必须为映射或 None。"""
    if payload is None:
        payload = {}
    if not isinstance(payload, Mapping):
        raise TypeError(f"payload must be a mapping, got {type(payload).__name__}")
    return json.dumps(dict(payload), ensure_ascii=False, separators=(",", ":"))


def parse_envelope(raw: str, *, exit_code: int = 0) -> Result[EngineResponse, EngineError]:
    """解析引擎 stdout 的单个 JSON 信封（纯函数，不修改入参）。"""
    if not isinstance(raw, str) or not raw.strip():
        return Err(EngineError(
            "E_ENGINE_PROTOCOL",
            "engine produced empty output",
            {"exit_code": exit_code},
            exit_code,
        ))
    try:
        obj = json.loads(raw)
    except (json.JSONDecodeError, TypeError) as exc:
        return Err(EngineError(
            "E_ENGINE_PROTOCOL",
            "engine output is not valid JSON",
            {
                "exit_code": exit_code,
                "parse_error": str(exc),
                "stdout_preview": raw[:200],
            },
            exit_code,
        ))
    if not isinstance(obj, dict):
        return Err(EngineError(
            "E_ENGINE_PROTOCOL",
            "engine envelope must be a JSON object",
            {"exit_code": exit_code},
            exit_code,
        ))

    ok = obj.get("ok")
    if not isinstance(ok, bool):
        return Err(EngineError(
            "E_ENGINE_PROTOCOL",
            "envelope field 'ok' must be a boolean",
            {"exit_code": exit_code},
            exit_code,
        ))

    warnings_raw = obj.get("warnings", [])
    if not isinstance(warnings_raw, list) or not all(isinstance(w, str) for w in warnings_raw):
        return Err(EngineError(
            "E_ENGINE_PROTOCOL",
            "envelope field 'warnings' must be an array of strings",
            {"exit_code": exit_code},
            exit_code,
        ))
    meta_raw = obj.get("meta", {})
    if not isinstance(meta_raw, dict):
        return Err(EngineError(
            "E_ENGINE_PROTOCOL",
            "envelope field 'meta' must be an object",
            {"exit_code": exit_code},
            exit_code,
        ))
    warnings = tuple(warnings_raw)
    meta = dict(meta_raw)

    if ok:
        if "data" not in obj or not isinstance(obj["data"], dict):
            return Err(EngineError(
                "E_ENGINE_PROTOCOL",
                "success envelope must contain object field 'data'",
                {"exit_code": exit_code},
                exit_code,
            ))
        return Ok(EngineResponse(data=dict(obj["data"]), warnings=warnings, meta=meta))

    error_raw = obj.get("error")
    if not isinstance(error_raw, dict):
        return Err(EngineError(
            "E_ENGINE_PROTOCOL",
            "failure envelope must contain object field 'error'",
            {"exit_code": exit_code},
            exit_code,
        ))
    code = error_raw.get("code")
    message = error_raw.get("message")
    details = error_raw.get("details", {})
    if not isinstance(code, str) or not code:
        return Err(EngineError(
            "E_ENGINE_PROTOCOL",
            "error.code must be a non-empty string",
            {"exit_code": exit_code},
            exit_code,
        ))
    if not isinstance(message, str):
        return Err(EngineError(
            "E_ENGINE_PROTOCOL",
            "error.message must be a string",
            {"exit_code": exit_code},
            exit_code,
        ))
    if not isinstance(details, dict):
        return Err(EngineError(
            "E_ENGINE_PROTOCOL",
            "error.details must be an object",
            {"exit_code": exit_code},
            exit_code,
        ))
    return Err(EngineError(
        code=code,
        message=message,
        details=dict(details),
        exit_code=exit_code,
    ))


def run_subprocess(
    argv: Sequence[str],
    stdin_text: str,
    timeout_seconds: float = DEFAULT_TIMEOUT_SECONDS,
) -> RunnerResult:
    """默认 runner：通过子进程调用引擎（不经过 shell）。"""
    completed = subprocess.run(
        list(argv),
        input=stdin_text,
        capture_output=True,
        text=True,
        encoding="utf-8",
        errors="replace",
        timeout=timeout_seconds,
        check=False,
    )
    return RunnerResult(
        returncode=completed.returncode,
        stdout=completed.stdout or "",
        stderr=completed.stderr or "",
    )


# ============================================================
# Hook / 插件注册表（模块级声明式注册）
# ============================================================

@dataclass(frozen=True)
class HookEvent:
    """派发给 hook 的事件对象。"""
    event: str
    payload: Mapping[str, Any]
    emitted_at: str

    def to_dict(self) -> Dict[str, Any]:
        return {
            "event": self.event,
            "payload": dict(self.payload),
            "emitted_at": self.emitted_at,
        }


_registry_lock = threading.RLock()
_hooks: Dict[str, List[Callable[[HookEvent], Any]]] = {}
_py_scrapers: Dict[str, Callable[..., Any]] = {}
_py_formats: Dict[str, Tuple[Optional[Callable[..., Any]], Optional[Callable[..., Any]]]] = {}


def register_hook(event: str, fn: Callable[[HookEvent], Any]) -> None:
    """注册生命周期 Hook（事件：on_book_imported/on_metadata_updated/on_highlight_created/on_chapter_read）。"""
    if not isinstance(event, str) or not event.strip():
        raise ValueError("hook event must be a non-empty string")
    if not callable(fn):
        raise ValueError("hook handler must be callable")
    with _registry_lock:
        _hooks.setdefault(event.strip(), []).append(fn)


def register_scraper(name: str, scrape_fn: Callable[..., Any]) -> None:
    """注册 Python 元数据刮削插件（响应解析为纯函数，网络通过注入完成）。"""
    if not isinstance(name, str) or not name.strip():
        raise ValueError("scraper name must be a non-empty string")
    if not callable(scrape_fn):
        raise ValueError("scraper must be callable")
    with _registry_lock:
        _py_scrapers[name.strip()] = scrape_fn


def register_format(ext: str, decode_fn: Optional[Callable[..., Any]],
                    encode_fn: Optional[Callable[..., Any]] = None) -> None:
    """注册 Python 格式扩展（核心解析仍由 Go 引擎完成）。"""
    normalized = ext.strip().lstrip(".").upper() if isinstance(ext, str) else ""
    if not normalized:
        raise ValueError("format ext must be a non-empty string")
    if decode_fn is not None and not callable(decode_fn):
        raise ValueError("decode_fn must be callable or None")
    if encode_fn is not None and not callable(encode_fn):
        raise ValueError("encode_fn must be callable or None")
    with _registry_lock:
        _py_formats[normalized] = (decode_fn, encode_fn)


def lookup_python_scraper(name: str) -> Optional[Callable[..., Any]]:
    with _registry_lock:
        return _py_scrapers.get(name)


def lookup_python_format(ext: str) -> Optional[Tuple[Optional[Callable[..., Any]], Optional[Callable[..., Any]]]]:
    normalized = ext.strip().lstrip(".").upper() if isinstance(ext, str) else ""
    with _registry_lock:
        return _py_formats.get(normalized)


def reset_registries_for_tests() -> None:
    """清空模块级注册表（仅测试使用）。"""
    with _registry_lock:
        _hooks.clear()
        _py_scrapers.clear()
        _py_formats.clear()


# ============================================================
# 纯函数：时间、切片、锚点、元数据快照
# ============================================================

def now_iso() -> str:
    return datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def metadata_snapshot(detail: Mapping[str, Any]) -> Dict[str, Any]:
    """提取用于 Hook 载荷的元数据快照（纯函数，不修改入参）。"""
    return {
        "id": detail.get("id"),
        "title": detail.get("title", ""),
        "title_sort": detail.get("title_sort", ""),
        "authors": list(detail.get("authors") or []),
        "author_sort": detail.get("author_sort", ""),
        "tags": list(detail.get("tags") or []),
        "series": detail.get("series"),
        "publisher": detail.get("publisher", ""),
        "pubdate": detail.get("pubdate", ""),
        "language": detail.get("language", ""),
        "isbn": detail.get("isbn", ""),
        "rating": detail.get("rating", 0),
        "identifiers": dict(detail.get("identifiers") or {}),
        "comments": detail.get("comments", ""),
    }


def _find_chunk_break(text: str, start: int, end: int) -> int:
    search_from = start + max(1, (end - start) // 2)
    idx = text.rfind("\n\n", search_from, end)
    if idx >= search_from:
        return idx + 2
    best = -1
    for mark in "。！？.!?;\n":
        pos = text.rfind(mark, search_from, end)
        if pos > best:
            best = pos
    if best >= search_from:
        return best + 1
    return end


def split_text_chunks(text: str, size: int = CHUNK_SIZE,
                      overlap: int = CHUNK_OVERLAP) -> List[Tuple[int, str]]:
    """纯函数：按窗口切片文本，优先段落/句末断句，返回 (起始字符偏移, 切片文本)。"""
    if not isinstance(text, str) or not text.strip():
        return []
    size = int(size) if size and size > 0 else CHUNK_SIZE
    overlap = int(overlap) if overlap and overlap > 0 else 0
    if overlap >= size:
        overlap = max(0, size - 1)
    length = len(text)
    chunks: List[Tuple[int, str]] = []
    start = 0
    while start < length:
        end = min(start + size, length)
        if end < length:
            end = _find_chunk_break(text, start, end)
            if end <= start:
                end = min(start + size, length)
        raw = text[start:end]
        stripped = raw.strip()
        if stripped:
            leading = len(raw) - len(raw.lstrip())
            chunks.append((start + leading, stripped))
        if end >= length:
            break
        next_start = end - overlap
        if next_start <= start:
            next_start = end
        start = next_start
    return chunks


def make_library_chunk_id(book_id: int, format: str, chapter_id: str, index: int) -> str:
    fmt = (format or "EPUB").upper()
    digest = hashlib.blake2b(str(chapter_id).encode("utf-8"), digest_size=4).hexdigest()
    return f"lib{int(book_id)}_{fmt.lower()}_{digest}_c{int(index)}"


def _chunk_anchor(format: str, chapter_id: str, cfi_base: str, offset: int) -> str:
    fmt = (format or "EPUB").upper()
    base = (cfi_base or "").strip()
    if fmt == "EPUB" and base.startswith("epubcfi(") and base.endswith(")"):
        return f"{base[:-1]}/2/1:{int(offset)})"
    return f"ariadne:{chapter_id}:{int(offset)}"


def split_chapter_chunks(
    text: str,
    *,
    book_id: int,
    format: str,
    chapter_id: str,
    chapter_title: str = "",
    cfi_base: str = "",
    size: int = CHUNK_SIZE,
    overlap: int = CHUNK_OVERLAP,
) -> List[Dict[str, Any]]:
    """纯函数：将章节正文切分为带溯源字段的 RAG chunk 列表（幂等）。"""
    fmt = (format or "EPUB").upper()
    source = f"library/{int(book_id)}/{fmt}#{chapter_id}"
    result: List[Dict[str, Any]] = []
    for index, (offset, chunk_text) in enumerate(split_text_chunks(text, size, overlap)):
        anchor = _chunk_anchor(fmt, chapter_id, cfi_base, offset)
        result.append({
            "id": make_library_chunk_id(book_id, fmt, chapter_id, index),
            "text": chunk_text,
            "source": source,
            "chunk_index": index,
            "book_id": int(book_id),
            "format": fmt,
            "chapter_id": str(chapter_id),
            "chapter_title": chapter_title or "",
            "cfi": anchor,
            "citation": f"calibre://{int(book_id)}#{anchor}",
        })
    return result


# ============================================================
# library-user.db（Python 独立用户数据，WAL）
# ============================================================

_USER_DB_SCHEMA = """
CREATE TABLE IF NOT EXISTS reading_progress (
  book_id       INTEGER NOT NULL,
  format        TEXT NOT NULL DEFAULT 'EPUB' COLLATE NOCASE,
  user_id       TEXT NOT NULL DEFAULT 'local',
  cfi           TEXT NOT NULL DEFAULT '',
  percent       REAL NOT NULL DEFAULT 0 CHECK (percent BETWEEN 0 AND 1),
  chapter_id    TEXT NOT NULL DEFAULT '',
  chapter_title TEXT NOT NULL DEFAULT '',
  updated_at    TEXT NOT NULL,
  PRIMARY KEY (book_id, format, user_id)
);
CREATE TABLE IF NOT EXISTS annotations (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  book_id       INTEGER NOT NULL,
  format        TEXT NOT NULL DEFAULT 'EPUB' COLLATE NOCASE,
  user_id       TEXT NOT NULL DEFAULT 'local',
  cfi           TEXT NOT NULL,
  chapter_id    TEXT NOT NULL DEFAULT '',
  chapter_title TEXT NOT NULL DEFAULT '',
  text_excerpt  TEXT NOT NULL DEFAULT '',
  note          TEXT NOT NULL DEFAULT '',
  color         TEXT NOT NULL DEFAULT 'yellow' CHECK (color IN ('yellow','green','blue','pink','purple')),
  created_at    TEXT NOT NULL,
  updated_at    TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS annotations_book_idx ON annotations(book_id, created_at);
CREATE INDEX IF NOT EXISTS annotations_user_idx ON annotations(user_id, book_id);
PRAGMA user_version = 1;
"""


def _open_user_db(path: Path) -> sqlite3.Connection:
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    conn = sqlite3.connect(str(path), timeout=5.0)
    conn.row_factory = sqlite3.Row
    conn.execute("PRAGMA journal_mode=WAL")
    conn.execute("PRAGMA synchronous=NORMAL")
    conn.execute("PRAGMA foreign_keys=ON")
    conn.executescript(_USER_DB_SCHEMA)
    conn.commit()
    return conn


def _row_to_progress(row: sqlite3.Row) -> Dict[str, Any]:
    return {
        "book_id": int(row["book_id"]),
        "format": row["format"],
        "user_id": row["user_id"],
        "cfi": row["cfi"],
        "percent": float(row["percent"]),
        "chapter_id": row["chapter_id"],
        "chapter_title": row["chapter_title"],
        "updated_at": row["updated_at"],
    }


def _row_to_annotation(row: sqlite3.Row) -> Dict[str, Any]:
    return {
        "id": int(row["id"]),
        "book_id": int(row["book_id"]),
        "format": row["format"],
        "user_id": row["user_id"],
        "cfi": row["cfi"],
        "chapter_id": row["chapter_id"],
        "chapter_title": row["chapter_title"],
        "text_excerpt": row["text_excerpt"],
        "note": row["note"],
        "color": row["color"],
        "created_at": row["created_at"],
        "updated_at": row["updated_at"],
    }


# ============================================================
# 服务工厂
# ============================================================

class _ServeTimeout(Exception):
    """常驻 serve 请求超时（不降级 CLI，避免重复执行写命令）。"""


class _ServeClient:
    """ebook-core serve 常驻进程客户端：持久化 HTTP/1.1 Keep-Alive，崩溃自动重启。"""

    def __init__(self, engine_path: Path, library_root: Path, timeout_seconds: float,
                 on_debug: Optional[DebugCallback] = None,
                 log: Optional[LogCallback] = None) -> None:
        self.engine_path = str(engine_path)
        self.library_root = str(library_root)
        self.timeout_seconds = float(timeout_seconds)
        self._on_debug = on_debug
        self._log = log
        self._lock = threading.RLock()
        self._proc: Optional[subprocess.Popen] = None
        self._conn: Optional[http.client.HTTPConnection] = None
        self._host = ""
        self._port = 0
        self.addr = ""
        self._startup_timeout = min(10.0, max(2.0, float(timeout_seconds)))

    def _debug(self, action: str, detail: Any) -> None:
        if self._on_debug is not None:
            self._on_debug("library_service", action, detail)

    def _log_error(self, message: str) -> None:
        if self._log is not None:
            self._log("library_service", "ERROR", message)

    def _terminate_locked(self) -> None:
        if self._conn is not None:
            try:
                self._conn.close()
            except Exception:
                pass
            self._conn = None
        proc = self._proc
        self._proc = None
        self.addr = ""
        self._host = ""
        self._port = 0
        if proc is not None:
            try:
                if proc.poll() is None:
                    proc.terminate()
                    try:
                        proc.wait(timeout=2.0)
                    except subprocess.TimeoutExpired:
                        proc.kill()
                        proc.wait(timeout=2.0)
            except Exception:
                pass
            try:
                if proc.stdout is not None:
                    proc.stdout.close()
            except Exception:
                pass

    def _read_first_line(self, proc: subprocess.Popen) -> str:
        if proc.stdout is None:
            return ""
        q: "queue.Queue[str]" = queue.Queue(maxsize=1)

        def _reader() -> None:
            try:
                q.put(proc.stdout.readline() or "")
            except Exception:
                q.put("")

        thread = threading.Thread(target=_reader, daemon=True)
        thread.start()
        try:
            return q.get(timeout=self._startup_timeout)
        except queue.Empty:
            return ""

    def _start_locked(self) -> None:
        self._terminate_locked()
        argv = [
            self.engine_path,
            "--library-root",
            self.library_root,
            "serve",
            "--addr",
            "127.0.0.1:0",
        ]
        proc = subprocess.Popen(
            argv,
            stdin=subprocess.DEVNULL,
            stdout=subprocess.PIPE,
            stderr=subprocess.DEVNULL,
            text=True,
            encoding="utf-8",
            errors="replace",
            bufsize=1,
        )
        first_line = self._read_first_line(proc)
        addr = first_line.strip()
        host, sep, port_text = addr.rpartition(":")
        try:
            port = int(port_text)
        except ValueError:
            port = 0
        if not sep or not host or port <= 0:
            try:
                if proc.poll() is None:
                    proc.terminate()
                proc.wait(timeout=2.0)
            except Exception:
                pass
            try:
                if proc.stdout is not None:
                    proc.stdout.close()
            except Exception:
                pass
            raise RuntimeError(f"ebook-core serve failed to announce address (got {first_line!r})")
        self._proc = proc
        self.addr = addr
        self._host = host
        self._port = port
        self._conn = http.client.HTTPConnection(host, port, timeout=self.timeout_seconds)
        self._debug("serve_start", {"addr": addr, "pid": proc.pid})

    def _target(self) -> str:
        if self._host == "127.0.0.1" or self._host == "localhost":
            return f"http://{self._host}:{self._port}/"
        return f"http://{self._host}:{self._port}/"

    def _send_locked(self, command: str, body: str) -> Tuple[int, str]:
        if self._proc is None or self._proc.poll() is not None or self._conn is None:
            self._start_locked()
        assert self._conn is not None
        path = "/rpc/" + quote(command, safe="-._~")
        headers = {
            "Content-Type": "application/json; charset=utf-8",
            "Connection": "keep-alive",
        }
        self._conn.request("POST", path, body=body.encode("utf-8"), headers=headers)
        resp = self._conn.getresponse()
        raw = resp.read()
        status = resp.status
        text = raw.decode("utf-8", errors="replace")
        if resp.will_close or status != 200:
            try:
                self._conn.close()
            except Exception:
                pass
            self._conn = http.client.HTTPConnection(self._host, self._port, timeout=self.timeout_seconds)
        return status, text

    def request(self, command: str, body: str) -> Tuple[int, str]:
        """发送 RPC；连接断开时自动重启 serve 并重试一次；超时抛 _ServeTimeout。"""
        with self._lock:
            try:
                return self._send_locked(command, body)
            except (TimeoutError, socket.timeout) as exc:
                self._terminate_locked()
                raise _ServeTimeout(str(exc)) from exc
            except (http.client.HTTPException, OSError) as first_exc:
                self._debug("serve_restart", {"error": str(first_exc)})
                self._terminate_locked()
                try:
                    self._start_locked()
                    return self._send_locked(command, body)
                except (TimeoutError, socket.timeout) as exc:
                    self._terminate_locked()
                    raise _ServeTimeout(str(exc)) from exc
                except Exception as exc:
                    self._terminate_locked()
                    raise RuntimeError(f"serve restart failed: {exc}") from first_exc

    def close(self) -> None:
        with self._lock:
            self._terminate_locked()


_serve_clients_lock = threading.Lock()
_serve_clients: set = set()
_serve_signal_lock = threading.Lock()
_serve_signal_installed = False
_previous_signal_handlers: Dict[int, Any] = {}


def _shutdown_all_serve_clients() -> None:
    with _serve_clients_lock:
        clients = list(_serve_clients)
        _serve_clients.clear()
    for client in clients:
        try:
            client.close()
        except Exception:
            pass


def install_serve_signal_handlers() -> None:
    """在主进程收到 SIGTERM / SIGINT / SIGBREAK 时回收常驻 ebook-core 子进程。"""
    global _serve_signal_installed
    if threading.current_thread() is not threading.main_thread():
        return
    with _serve_signal_lock:
        if _serve_signal_installed:
            return
        for name in ("SIGTERM", "SIGINT", "SIGBREAK"):
            sig = getattr(signal, name, None)
            if sig is None:
                continue
            try:
                previous = signal.getsignal(sig)
            except (ValueError, OSError):
                continue
            if getattr(previous, "_ariadne_serve_cleanup", False):
                continue
            _previous_signal_handlers[sig] = previous

            def _handler(signum, frame, _sig=sig):
                _shutdown_all_serve_clients()
                prev_handler = _previous_signal_handlers.get(_sig)
                if callable(prev_handler):
                    return prev_handler(signum, frame)
                if _sig == getattr(signal, "SIGINT", None):
                    raise KeyboardInterrupt
                raise SystemExit(0)

            _handler._ariadne_serve_cleanup = True
            try:
                signal.signal(sig, _handler)
            except (ValueError, OSError, RuntimeError):
                continue
        _serve_signal_installed = True


atexit.register(_shutdown_all_serve_clients)


def create_library_service(
    library_root: Optional[Union[str, Path]] = None,
    *,
    engine_path: Optional[Union[str, Path]] = None,
    runner: Optional[RunnerFn] = None,
    timeout_seconds: float = DEFAULT_TIMEOUT_SECONDS,
    user_db: Optional[Union[str, Path]] = None,
    vector_store: Optional[Any] = None,
    vector_store_resolver: Optional[Callable[[], Any]] = None,
    notes_resolver: Optional[Callable[[], Any]] = None,
    source_manifest: Optional[Any] = None,
    clock: Optional[Callable[[], float]] = None,
    on_debug: Optional[DebugCallback] = None,
    log: Optional[LogCallback] = None,
) -> SimpleNamespace:
    """创建 Library 服务门面（Phase 3：CLI 封装、用户库、Hook、RAG 与检索融合）。"""
    root = resolve_library_root(library_root)
    engine = resolve_engine_path(engine_path)
    paths = resolve_library_paths(root, user_db=user_db)

    state: Dict[str, Any] = {
        "library_root": root,
        "engine_path": engine,
        "paths": paths,
        "timeout_seconds": float(timeout_seconds),
        "runner": runner if runner is not None else run_subprocess,
        "on_debug": on_debug,
        "log": log,
        "calls": 0,
        "user_db": paths.user_db,
        "vector_store": vector_store,
        "vector_store_resolver": vector_store_resolver,
        "notes_resolver": notes_resolver,
        "source_manifest": source_manifest,
        "clock": clock if clock is not None else time.monotonic,
        "_chapter_read_throttle": {},
        "_hook_errors": [],
        # 优先使用常驻 serve（持久 HTTP Session）；注入 runner 时走 CLI 以便测试隔离
        "serve_enabled": runner is None and engine.exists(),
        "serve_client": None,
        "_serve_skip_until": 0.0,
        "_serve_init_lock": threading.Lock(),
        "_meta_ro_conn": None,
        "_meta_ro_path": "",
        "_meta_ro_lock": threading.RLock(),
    }

    def _meta_ro_conn() -> sqlite3.Connection:
        """复用只读 sqlite3 连接（mode=ro），避免高频封面/状态请求重复打开数据库。"""
        db_path = state["paths"].metadata_db
        with state["_meta_ro_lock"]:
            conn = state.get("_meta_ro_conn")
            path_key = str(db_path)
            if conn is not None and state.get("_meta_ro_path") == path_key:
                return conn
            if conn is not None:
                try:
                    conn.close()
                except Exception:
                    pass
                state["_meta_ro_conn"] = None
            conn = sqlite3.connect(
                f"{db_path.resolve().as_uri()}?mode=ro",
                uri=True,
                timeout=2.0,
                check_same_thread=False,
            )
            conn.row_factory = sqlite3.Row
            state["_meta_ro_conn"] = conn
            state["_meta_ro_path"] = path_key
            return conn

    def _get_serve_client() -> Optional[_ServeClient]:
        if not state.get("serve_enabled"):
            return None
        client = state.get("serve_client")
        if client is not None:
            return client
        with state["_serve_init_lock"]:
            client = state.get("serve_client")
            if client is not None:
                return client
            candidate = _ServeClient(
                engine, root, state["timeout_seconds"],
                on_debug=state.get("on_debug"), log=state.get("log"),
            )
            candidate.request("version", "{}")  # 预热并验证常驻服务可用
            install_serve_signal_handlers()
            state["serve_client"] = candidate
            with _serve_clients_lock:
                _serve_clients.add(candidate)
            return candidate

    def _debug(action: str, detail: Any) -> None:
        cb = state.get("on_debug")
        if cb is not None:
            cb("library_service", action, detail)

    def _log(action: str, level: str, detail: str) -> None:
        cb = state.get("log")
        if cb is not None:
            cb(action, level, detail)

    def invoke(
        command: str,
        payload: Optional[Mapping[str, Any]] = None,
    ) -> Result[EngineResponse, EngineError]:
        """调用 ebook-core 子命令并解析信封。"""
        if not isinstance(command, str) or not command or command.startswith("-"):
            return Err(EngineError(
                "E_INVALID_INPUT",
                "command must be a non-empty string",
                {"command": command},
            ))
        if payload is not None and not isinstance(payload, Mapping):
            return Err(EngineError(
                "E_INVALID_INPUT",
                "payload must be a JSON object",
                {"type": type(payload).__name__},
            ))
        try:
            stdin_text = encode_payload(payload)
        except (TypeError, ValueError) as exc:
            return Err(EngineError(
                "E_INVALID_INPUT",
                "payload is not JSON serializable",
                {"error": str(exc)},
            ))

        engine_path: Path = state["engine_path"]
        argv = build_argv(engine_path, command, state["library_root"])
        state["calls"] += 1
        _debug("invoke", {"command": command, "argv": argv})

        result: Optional[RunnerResult] = None
        if state.get("serve_enabled") and time.monotonic() >= float(state.get("_serve_skip_until", 0.0)):
            try:
                serve_client = _get_serve_client()
                if serve_client is not None:
                    status, body = serve_client.request(command, stdin_text)
                    result = RunnerResult(
                        returncode=0 if status == 200 else 1,
                        stdout=body,
                        stderr="",
                    )
                    _debug("invoke_serve", {"command": command, "addr": serve_client.addr, "status": status})
            except _ServeTimeout:
                _log("library_service", "ERROR", f"serve timeout: {command}")
                return Err(EngineError(
                    "E_ENGINE_TIMEOUT",
                    f"ebook-core serve timed out after {state['timeout_seconds']}s",
                    {"command": command, "timeout_seconds": state["timeout_seconds"]},
                    124,
                ))
            except Exception as exc:
                _log("library_service", "WARN", f"serve unavailable, fallback to CLI: {exc}")
                state["_serve_skip_until"] = time.monotonic() + 3.0
                result = None

        if result is None:
            runner: RunnerFn = state["runner"]
            try:
                result = runner(argv, stdin_text)
            except FileNotFoundError as exc:
                _log("library_service", "ERROR", f"engine missing: {engine_path}")
                return Err(EngineError(
                    "E_ENGINE_MISSING",
                    f"ebook-core not found: {engine_path}",
                    {"engine_path": str(engine_path), "error": str(exc)},
                    127,
                ))
            except subprocess.TimeoutExpired:
                _log("library_service", "ERROR", f"engine timeout: {command}")
                return Err(EngineError(
                    "E_ENGINE_TIMEOUT",
                    f"ebook-core timed out after {state['timeout_seconds']}s",
                    {"command": command, "timeout_seconds": state["timeout_seconds"]},
                    124,
                ))
            except OSError as exc:
                _log("library_service", "ERROR", f"engine exec failed: {exc}")
                return Err(EngineError(
                    "E_ENGINE_EXEC",
                    f"failed to start ebook-core: {exc}",
                    {"engine_path": str(engine_path), "error": str(exc)},
                    126,
                ))

        if not isinstance(result, RunnerResult):
            return Err(EngineError(
                "E_ENGINE_PROTOCOL",
                "runner must return RunnerResult",
                {"type": type(result).__name__},
            ))

        parsed = parse_envelope(result.stdout, exit_code=result.returncode)
        if isinstance(parsed, Ok):
            if result.returncode != 0:
                return Err(EngineError(
                    "E_ENGINE_PROTOCOL",
                    "engine returned success envelope with non-zero exit code",
                    {"exit_code": result.returncode, "stderr": result.stderr[:500]},
                    result.returncode,
                ))
            if parsed.value.warnings:
                _log("library_service", "WARN", "; ".join(parsed.value.warnings))
            return parsed

        error = parsed.error
        if error.code == "E_ENGINE_PROTOCOL" and result.stderr.strip():
            error = replace(
                error,
                details={**error.details, "stderr": result.stderr[:500]},
            )
        _debug("invoke_failed", {"command": command, "error": error.to_dict()})
        return Err(error)

    def _invoke_data(command: str, payload: Optional[Mapping[str, Any]] = None) -> Result[Dict[str, Any], EngineError]:
        response = invoke(command, payload)
        if isinstance(response, Err):
            return response
        return Ok(dict(response.value.data))

    def version() -> Result[EngineVersion, EngineError]:
        """查询引擎版本与契约版本。"""
        response = invoke("version", {})
        if isinstance(response, Err):
            return response
        data = response.value.data
        engine_version = data.get("engine_version")
        contract_version = data.get("contract_version")
        capabilities = data.get("capabilities", [])
        if not isinstance(engine_version, str) or not engine_version:
            return Err(EngineError(
                "E_ENGINE_PROTOCOL",
                "version response missing engine_version",
                {"data": data},
            ))
        if not isinstance(contract_version, str) or not contract_version:
            return Err(EngineError(
                "E_ENGINE_PROTOCOL",
                "version response missing contract_version",
                {"data": data},
            ))
        if not isinstance(capabilities, list) or not all(isinstance(c, str) for c in capabilities):
            return Err(EngineError(
                "E_ENGINE_PROTOCOL",
                "version response capabilities must be an array of strings",
                {"data": data},
            ))
        return Ok(EngineVersion(
            engine_version=engine_version,
            contract_version=contract_version,
            capabilities=tuple(capabilities),
        ))

    def health() -> Result[Dict[str, Any], EngineError]:
        """版本探活 + 路径信息（不创建目录，不检查书库是否已初始化）。"""
        version_result = version()
        if isinstance(version_result, Err):
            return version_result
        v = version_result.value
        return Ok({
            "engine_path": str(state["engine_path"]),
            "engine_exists": state["engine_path"].exists(),
            "library_root": str(state["library_root"]),
            "engine_version": v.engine_version,
            "contract_version": v.contract_version,
            "capabilities": list(v.capabilities),
            "paths": paths.to_dict(),
        })

    # ---- Hook 派发 ----

    def dispatch_hooks(event_name: str, payload: Mapping[str, Any]) -> List[EngineError]:
        with _registry_lock:
            handlers = list(_hooks.get(event_name, []))
        occurred = now_iso()
        if not handlers:
            return []
        event_payload = dict(payload)
        event_payload.setdefault("occurred_at", occurred)
        event = HookEvent(event=event_name, payload=event_payload, emitted_at=occurred)
        errors: List[EngineError] = []
        for fn in handlers:
            try:
                res = fn(event)
                if isinstance(res, Err):
                    err = res.error if isinstance(res.error, EngineError) else EngineError(
                        "E_HOOK", str(res.error), {"event": event_name})
                    errors.append(err)
                    _log("library_service", "ERROR", f"hook {event_name} failed: {err.message}")
            except Exception as exc:  # 单 hook 失败隔离
                err = EngineError(
                    "E_HOOK", str(exc),
                    {"event": event_name, "handler": getattr(fn, "__name__", repr(fn))},
                )
                errors.append(err)
                _log("library_service", "ERROR", f"hook {event_name} failed: {exc}")
        if errors:
            state["_hook_errors"] = errors
        return errors

    # ---- 书库高层操作 ----

    def init_library() -> Result[Dict[str, Any], EngineError]:
        return _invoke_data("init", {})

    def parse_file(path: Union[str, Path], format: Optional[str] = None) -> Result[Dict[str, Any], EngineError]:
        payload: Dict[str, Any] = {"path": str(path)}
        if format:
            payload["format"] = format
        return _invoke_data("parse", payload)

    def import_file(path: Union[str, Path], metadata: Optional[Mapping[str, Any]] = None,
                    dedupe: Optional[str] = None, on_conflict: Optional[str] = None
                    ) -> Result[Dict[str, Any], EngineError]:
        payload: Dict[str, Any] = {"path": str(path)}
        if metadata is not None:
            payload["metadata"] = dict(metadata)
        if dedupe:
            payload["dedupe"] = dedupe
        if on_conflict:
            payload["on_conflict"] = on_conflict
        res = _invoke_data("import", payload)
        if isinstance(res, Err):
            return res
        data = res.value
        if data.get("status") in ("imported", "merged"):
            dispatch_hooks("on_book_imported", {
                "book_id": data.get("book_id"),
                "status": data.get("status"),
                "formats": list(data.get("formats") or []),
                "metadata": metadata_snapshot(data.get("book") or {}),
                "source_path": str(path),
            })
        return res

    def list_books(limit: int = 50, offset: int = 0,
                   sort: Optional[str] = None, order: Optional[str] = None
                   ) -> Result[Dict[str, Any], EngineError]:
        payload: Dict[str, Any] = {"limit": limit, "offset": offset}
        if sort is not None:
            payload["sort"] = sort
        if order is not None:
            payload["order"] = order
        return _invoke_data("list", payload)

    def search_books(query: str, limit: int = 50, offset: int = 0,
                     sort: Optional[str] = None, order: Optional[str] = None
                     ) -> Result[Dict[str, Any], EngineError]:
        payload: Dict[str, Any] = {"query": query, "limit": limit, "offset": offset}
        if sort is not None:
            payload["sort"] = sort
        if order is not None:
            payload["order"] = order
        return _invoke_data("search", payload)

    def get_book(book_id: int) -> Result[Dict[str, Any], EngineError]:
        return _invoke_data("get", {"book_id": book_id})

    def manifest(book_id: int, format: Optional[str] = None) -> Result[Dict[str, Any], EngineError]:
        payload: Dict[str, Any] = {"book_id": book_id}
        if format:
            payload["format"] = format
        return _invoke_data("manifest", payload)

    def chapter(book_id: int, chapter_id: Optional[str] = None,
                format: Optional[str] = None, user_id: str = "local",
                emit_hook: bool = True) -> Result[Dict[str, Any], EngineError]:
        payload: Dict[str, Any] = {"book_id": book_id}
        if chapter_id:
            payload["chapter_id"] = chapter_id
        if format:
            payload["format"] = format
        res = _invoke_data("chapter", payload)
        if isinstance(res, Err):
            return res
        data = res.value
        if emit_hook:
            cid = str(data.get("chapter_id", ""))
            fmt = str(data.get("format", "") or (format or ""))
            key = (str(user_id), int(book_id), cid)
            now = float(state["clock"]())
            throttle = state["_chapter_read_throttle"]
            last = throttle.get(key)
            if last is None or now - last >= CHAPTER_READ_THROTTLE_SECONDS:
                throttle[key] = now
                percent = 0.0
                prog = get_progress(book_id, fmt or "EPUB", user_id)
                if isinstance(prog, Ok):
                    percent = float(prog.value.get("percent", 0.0))
                dispatch_hooks("on_chapter_read", {
                    "book_id": int(book_id),
                    "format": fmt,
                    "user_id": str(user_id),
                    "chapter_id": cid,
                    "chapter_title": data.get("title", ""),
                    "cfi": data.get("cfi_base", ""),
                    "percent": percent,
                })
        return res

    def extract_resource(book_id: int, href: str, format: Optional[str] = None,
                         mode: str = "base64", output_path: Optional[Union[str, Path]] = None
                         ) -> Result[Dict[str, Any], EngineError]:
        payload: Dict[str, Any] = {"book_id": book_id, "href": href, "mode": mode}
        if format:
            payload["format"] = format
        if output_path is not None:
            payload["output_path"] = str(output_path)
        return _invoke_data("extract-resource", payload)

    def update_metadata(book_id: int, patch: Mapping[str, Any],
                        reshelve: bool = True) -> Result[Dict[str, Any], EngineError]:
        before_snapshot: Optional[Dict[str, Any]] = None
        before_res = _invoke_data("get", {"book_id": book_id})
        if isinstance(before_res, Ok):
            before_snapshot = metadata_snapshot(before_res.value.get("book") or {})
        res = _invoke_data("update-metadata", {
            "book_id": book_id, "patch": dict(patch), "reshelve": bool(reshelve),
        })
        if isinstance(res, Err):
            return res
        data = res.value
        changed = list(data.get("changed_fields") or [])
        if changed:
            dispatch_hooks("on_metadata_updated", {
                "book_id": book_id,
                "changed_fields": changed,
                "before": before_snapshot or {},
                "after": metadata_snapshot(data.get("book") or {}),
            })
        return res

    def delete_book(book_id: int, purge_files: bool = True) -> Result[Dict[str, Any], EngineError]:
        res = _invoke_data("delete", {"book_id": book_id, "purge_files": bool(purge_files)})
        if isinstance(res, Err):
            return res
        cleanup = cleanup_book_user_data(book_id)
        if isinstance(cleanup, Err):
            _log("library_service", "WARN", f"user data cleanup failed: {cleanup.error.message}")
        return res

    def reindex(book_ids: Optional[Sequence[int]] = None,
                force: bool = False) -> Result[Dict[str, Any], EngineError]:
        payload: Dict[str, Any] = {"force": bool(force)}
        if book_ids is not None:
            payload["book_ids"] = [int(b) for b in book_ids]
        return _invoke_data("fts-reindex", payload)

    def rebuild(from_opf: bool = True) -> Result[Dict[str, Any], EngineError]:
        return _invoke_data("rebuild", {"from_opf": bool(from_opf)})

    def verify(check_hashes: bool = True, check_fts: bool = True) -> Result[Dict[str, Any], EngineError]:
        return _invoke_data("verify", {"check_hashes": bool(check_hashes), "check_fts": bool(check_fts)})

    def convert(book_id: Optional[int] = None, source_path: Optional[Union[str, Path]] = None,
                format: Optional[str] = None, from_format: Optional[str] = None,
                to: Optional[str] = None, output_path: Optional[Union[str, Path]] = None
                ) -> Result[Dict[str, Any], EngineError]:
        payload: Dict[str, Any] = {}
        if book_id is not None:
            payload["book_id"] = int(book_id)
        if source_path is not None:
            payload["source_path"] = str(source_path)
        if format:
            payload["format"] = format
        if from_format:
            payload["from"] = from_format
        if to:
            payload["to"] = to
        if output_path is not None:
            payload["output_path"] = str(output_path)
        return _invoke_data("convert", payload)

    def scrape(book_id: Optional[int] = None, isbn: Optional[str] = None,
               title: Optional[str] = None, authors: Optional[Sequence[str]] = None,
               providers: Optional[Sequence[str]] = None) -> Result[Dict[str, Any], EngineError]:
        payload: Dict[str, Any] = {}
        if book_id is not None:
            payload["book_id"] = int(book_id)
        if isbn:
            payload["isbn"] = isbn
        if title:
            payload["title"] = title
        if authors:
            payload["authors"] = list(authors)
        if providers:
            payload["providers"] = list(providers)
        return _invoke_data("scrape", payload)

    def status() -> Result[Dict[str, Any], EngineError]:
        ver = version()
        if isinstance(ver, Err):
            return ver
        books = formats = 0
        db_path = state["paths"].metadata_db
        if db_path.exists():
            try:
                with state["_meta_ro_lock"]:
                    conn = _meta_ro_conn()
                    books = int(conn.execute("SELECT COUNT(*) FROM books").fetchone()[0] or 0)
                    formats = int(conn.execute("SELECT COUNT(*) FROM formats").fetchone()[0] or 0)
            except sqlite3.Error as exc:
                _log("library_service", "WARN", f"status read failed: {exc}")
        return Ok({
            "engine_version": ver.value.engine_version,
            "contract_version": ver.value.contract_version,
            "library_root": str(state["library_root"]),
            "books": books,
            "formats": formats,
        })

    def cover_lookup(book_id: int, size: str = "full") -> Result[Dict[str, Any], EngineError]:
        """只读 sqlite3 查询封面路径（不启动/调用 ebook-core 进程）。"""
        if isinstance(book_id, bool) or not isinstance(book_id, int) or book_id <= 0:
            return Err(EngineError("E_INVALID_INPUT", "book_id must be positive", {"book_id": book_id}))
        wanted_size = str(size or "full").strip().lower()
        if wanted_size not in ("full", "thumb"):
            return Err(EngineError("E_INVALID_INPUT", "size must be full or thumb", {"size": size}))
        db_path = state["paths"].metadata_db
        if not db_path.exists():
            return Err(EngineError("E_NOT_FOUND", "book not found", {"book_id": book_id}))
        try:
            with state["_meta_ro_lock"]:
                conn = _meta_ro_conn()
                row = conn.execute("SELECT path, cover FROM books WHERE id = ?", (book_id,)).fetchone()
        except sqlite3.Error as exc:
            return Err(EngineError("E_DB", f"failed to read cover metadata: {exc}", {}))
        if row is None:
            return Err(EngineError("E_NOT_FOUND", "book not found", {"book_id": book_id}))
        rel_path = str(row["path"] or "").strip()
        cover_file = str(row["cover"] or "").strip()
        if not rel_path:
            return Err(EngineError("E_NOT_FOUND", "cover not found", {"book_id": book_id}))
        chosen = cover_file
        if wanted_size == "thumb":
            thumb_path = state["paths"].books_dir / rel_path / "thumb.jpg"
            if thumb_path.is_file():
                chosen = "thumb.jpg"
        if not chosen:
            return Err(EngineError("E_NOT_FOUND", "cover not found", {"book_id": book_id}))
        return Ok({"path": rel_path, "cover_file": chosen})

    def close() -> None:
        client = state.get("serve_client")
        if client is not None:
            try:
                client.close()
            finally:
                state["serve_client"] = None
                with _serve_clients_lock:
                    _serve_clients.discard(client)
        conn = state.get("_meta_ro_conn")
        if conn is not None:
            try:
                conn.close()
            except Exception:
                pass
            state["_meta_ro_conn"] = None

    # ---- library-user.db 操作 ----

    def _user_db_connect() -> sqlite3.Connection:
        return _open_user_db(Path(state["user_db"]))

    def get_progress(book_id: int, format: str = "EPUB",
                     user_id: str = "local") -> Result[Dict[str, Any], EngineError]:
        if not isinstance(book_id, int) or book_id <= 0:
            return Err(EngineError("E_INVALID_INPUT", "book_id must be positive", {"book_id": book_id}))
        fmt = (format or "EPUB").upper()
        try:
            conn = _user_db_connect()
            try:
                row = conn.execute(
                    "SELECT * FROM reading_progress WHERE book_id = ? AND format = ? AND user_id = ?",
                    (book_id, fmt, str(user_id)),
                ).fetchone()
            finally:
                conn.close()
        except Exception as exc:
            return Err(EngineError("E_DB", f"failed to read progress: {exc}", {}))
        if row is None:
            return Ok({
                "book_id": book_id, "format": fmt, "user_id": str(user_id),
                "cfi": "", "percent": 0.0, "chapter_id": "",
                "chapter_title": "", "updated_at": "",
            })
        return Ok(_row_to_progress(row))

    def save_progress(book_id: int, cfi: str, percent: float,
                      format: str = "EPUB", chapter_id: str = "",
                      chapter_title: str = "", user_id: str = "local"
                      ) -> Result[Dict[str, Any], EngineError]:
        if not isinstance(book_id, int) or book_id <= 0:
            return Err(EngineError("E_INVALID_INPUT", "book_id must be positive", {"book_id": book_id}))
        try:
            pct = float(percent)
        except (TypeError, ValueError):
            return Err(EngineError("E_INVALID_INPUT", "percent must be a number", {"percent": percent}))
        if pct < 0 or pct > 1:
            return Err(EngineError("E_INVALID_INPUT", "percent must be between 0 and 1", {"percent": percent}))
        if not isinstance(cfi, str):
            return Err(EngineError("E_INVALID_INPUT", "cfi must be a string", {}))
        fmt = (format or "EPUB").upper()
        updated = now_iso()
        try:
            conn = _user_db_connect()
            try:
                with conn:
                    conn.execute(
                        """INSERT INTO reading_progress
                           (book_id, format, user_id, cfi, percent, chapter_id, chapter_title, updated_at)
                           VALUES (?, ?, ?, ?, ?, ?, ?, ?)
                           ON CONFLICT(book_id, format, user_id) DO UPDATE SET
                             cfi = excluded.cfi, percent = excluded.percent,
                             chapter_id = excluded.chapter_id, chapter_title = excluded.chapter_title,
                             updated_at = excluded.updated_at""",
                        (book_id, fmt, str(user_id), cfi, pct,
                         str(chapter_id or ""), str(chapter_title or ""), updated),
                    )
                row = conn.execute(
                    "SELECT * FROM reading_progress WHERE book_id = ? AND format = ? AND user_id = ?",
                    (book_id, fmt, str(user_id)),
                ).fetchone()
            finally:
                conn.close()
        except Exception as exc:
            return Err(EngineError("E_DB", f"failed to save progress: {exc}", {}))
        return Ok(_row_to_progress(row))

    def list_annotations(book_id: int, format: Optional[str] = None,
                         user_id: str = "local") -> Result[List[Dict[str, Any]], EngineError]:
        if not isinstance(book_id, int) or book_id <= 0:
            return Err(EngineError("E_INVALID_INPUT", "book_id must be positive", {"book_id": book_id}))
        try:
            conn = _user_db_connect()
            try:
                if format:
                    rows = conn.execute(
                        "SELECT * FROM annotations WHERE book_id = ? AND user_id = ? AND format = ? ORDER BY created_at, id",
                        (book_id, str(user_id), format.upper()),
                    ).fetchall()
                else:
                    rows = conn.execute(
                        "SELECT * FROM annotations WHERE book_id = ? AND user_id = ? ORDER BY created_at, id",
                        (book_id, str(user_id)),
                    ).fetchall()
            finally:
                conn.close()
        except Exception as exc:
            return Err(EngineError("E_DB", f"failed to list annotations: {exc}", {}))
        return Ok([_row_to_annotation(r) for r in rows])

    def create_annotation(book_id: int, cfi: str, text_excerpt: str,
                          format: str = "EPUB", note: str = "", color: str = "yellow",
                          chapter_id: str = "", chapter_title: str = "",
                          user_id: str = "local") -> Result[Dict[str, Any], EngineError]:
        if not isinstance(book_id, int) or book_id <= 0:
            return Err(EngineError("E_INVALID_INPUT", "book_id must be positive", {"book_id": book_id}))
        if not isinstance(cfi, str) or not cfi.strip():
            return Err(EngineError("E_INVALID_INPUT", "cfi is required", {}))
        if not isinstance(text_excerpt, str) or not text_excerpt.strip():
            return Err(EngineError("E_INVALID_INPUT", "text_excerpt is required", {}))
        if color not in ANNOTATION_COLORS:
            return Err(EngineError("E_INVALID_INPUT", "invalid annotation color",
                                   {"color": color, "allowed": list(ANNOTATION_COLORS)}))
        fmt = (format or "EPUB").upper()
        ts = now_iso()
        excerpt = text_excerpt[:2000]
        try:
            conn = _user_db_connect()
            try:
                with conn:
                    cur = conn.execute(
                        """INSERT INTO annotations
                           (book_id, format, user_id, cfi, chapter_id, chapter_title,
                            text_excerpt, note, color, created_at, updated_at)
                           VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)""",
                        (book_id, fmt, str(user_id), cfi, str(chapter_id or ""),
                         str(chapter_title or ""), excerpt, str(note or ""), color, ts, ts),
                    )
                    ann_id = int(cur.lastrowid)
                row = conn.execute("SELECT * FROM annotations WHERE id = ?", (ann_id,)).fetchone()
            finally:
                conn.close()
        except Exception as exc:
            return Err(EngineError("E_DB", f"failed to create annotation: {exc}", {}))
        annotation = _row_to_annotation(row)
        dispatch_hooks("on_highlight_created", {
            "annotation_id": annotation["id"],
            "book_id": annotation["book_id"],
            "format": annotation["format"],
            "user_id": annotation["user_id"],
            "cfi": annotation["cfi"],
            "text_excerpt": annotation["text_excerpt"],
            "note": annotation["note"],
            "color": annotation["color"],
        })
        return Ok(annotation)

    def update_annotation(annotation_id: int, patch: Mapping[str, Any],
                          user_id: str = "local") -> Result[Dict[str, Any], EngineError]:
        if not isinstance(annotation_id, int) or annotation_id <= 0:
            return Err(EngineError("E_INVALID_INPUT", "annotation_id must be positive", {}))
        if not isinstance(patch, Mapping):
            return Err(EngineError("E_INVALID_INPUT", "patch must be an object", {}))
        allowed = {"text_excerpt", "note", "color", "cfi"}
        unknown = [k for k in patch if k not in allowed]
        if unknown:
            return Err(EngineError("E_INVALID_INPUT", "unknown annotation field", {"fields": unknown}))
        updates: Dict[str, Any] = {}
        if "text_excerpt" in patch:
            v = patch["text_excerpt"]
            if not isinstance(v, str) or not v.strip():
                return Err(EngineError("E_INVALID_INPUT", "text_excerpt must be a non-empty string", {}))
            updates["text_excerpt"] = v[:2000]
        if "note" in patch:
            if not isinstance(patch["note"], str):
                return Err(EngineError("E_INVALID_INPUT", "note must be a string", {}))
            updates["note"] = patch["note"]
        if "color" in patch:
            if patch["color"] not in ANNOTATION_COLORS:
                return Err(EngineError("E_INVALID_INPUT", "invalid annotation color",
                                       {"color": patch["color"], "allowed": list(ANNOTATION_COLORS)}))
            updates["color"] = patch["color"]
        if "cfi" in patch:
            if not isinstance(patch["cfi"], str) or not patch["cfi"].strip():
                return Err(EngineError("E_INVALID_INPUT", "cfi must be a non-empty string", {}))
            updates["cfi"] = patch["cfi"]
        try:
            conn = _user_db_connect()
            try:
                existing = conn.execute(
                    "SELECT * FROM annotations WHERE id = ? AND user_id = ?",
                    (annotation_id, str(user_id)),
                ).fetchone()
                if existing is None:
                    return Err(EngineError("E_NOT_FOUND", "annotation not found", {"id": annotation_id}))
                if updates:
                    updates["updated_at"] = now_iso()
                    set_clause = ", ".join(f"{k} = ?" for k in updates)
                    params = list(updates.values()) + [annotation_id, str(user_id)]
                    with conn:
                        conn.execute(
                            f"UPDATE annotations SET {set_clause} WHERE id = ? AND user_id = ?",
                            params,
                        )
                row = conn.execute("SELECT * FROM annotations WHERE id = ?", (annotation_id,)).fetchone()
            finally:
                conn.close()
        except Exception as exc:
            return Err(EngineError("E_DB", f"failed to update annotation: {exc}", {}))
        return Ok(_row_to_annotation(row))

    def delete_annotation(annotation_id: int, user_id: str = "local"
                          ) -> Result[Dict[str, Any], EngineError]:
        if not isinstance(annotation_id, int) or annotation_id <= 0:
            return Err(EngineError("E_INVALID_INPUT", "annotation_id must be positive", {}))
        try:
            conn = _user_db_connect()
            try:
                with conn:
                    cur = conn.execute(
                        "DELETE FROM annotations WHERE id = ? AND user_id = ?",
                        (annotation_id, str(user_id)),
                    )
                    deleted = cur.rowcount
            finally:
                conn.close()
        except Exception as exc:
            return Err(EngineError("E_DB", f"failed to delete annotation: {exc}", {}))
        if not deleted:
            return Err(EngineError("E_NOT_FOUND", "annotation not found", {"id": annotation_id}))
        return Ok({"id": annotation_id, "deleted": True})

    def cleanup_book_user_data(book_id: int) -> Result[Dict[str, int], EngineError]:
        if not isinstance(book_id, int) or book_id <= 0:
            return Err(EngineError("E_INVALID_INPUT", "book_id must be positive", {"book_id": book_id}))
        try:
            conn = _user_db_connect()
            try:
                with conn:
                    p = conn.execute("DELETE FROM reading_progress WHERE book_id = ?", (book_id,)).rowcount
                    a = conn.execute("DELETE FROM annotations WHERE book_id = ?", (book_id,)).rowcount
            finally:
                conn.close()
        except Exception as exc:
            return Err(EngineError("E_DB", f"failed to cleanup user data: {exc}", {}))
        return Ok({"progress": int(p or 0), "annotations": int(a or 0)})

    def merge_books(target_book_id: int, source_book_ids: Sequence[int],
                    move_formats: bool = True) -> Result[Dict[str, Any], EngineError]:
        """管理员合并：把源书格式与缺失元数据并入目标书，随后删除源书。"""
        if isinstance(target_book_id, bool) or not isinstance(target_book_id, int) or target_book_id <= 0:
            return Err(EngineError("E_INVALID_INPUT", "target_book_id must be positive", {}))
        if not isinstance(source_book_ids, (list, tuple)) or not source_book_ids:
            return Err(EngineError("E_INVALID_INPUT", "source_book_ids must be a non-empty array", {}))
        source_ids: List[int] = []
        for sid in source_book_ids:
            if isinstance(sid, bool) or not isinstance(sid, int) or sid <= 0:
                return Err(EngineError("E_INVALID_INPUT", "source_book_ids must contain positive integers", {}))
            if sid == target_book_id:
                return Err(EngineError("E_INVALID_INPUT", "cannot merge a book into itself", {"book_id": sid}))
            if sid in source_ids:
                return Err(EngineError("E_INVALID_INPUT", "duplicate source book id", {"book_id": sid}))
            source_ids.append(sid)

        target_res = _invoke_data("get", {"book_id": target_book_id})
        if isinstance(target_res, Err):
            return target_res
        target_book = target_res.value.get("book") or {}
        if not isinstance(target_book, dict) or not target_book.get("path"):
            return Err(EngineError("E_ENGINE_PROTOCOL", "target book payload is invalid", {}))
        target_formats = {
            str(ff.get("format") or "").upper()
            for ff in (target_book.get("format_files") or [])
            if isinstance(ff, Mapping)
        }
        source_books: List[Dict[str, Any]] = []
        all_formats = set(target_formats)
        for sid in source_ids:
            sres = _invoke_data("get", {"book_id": sid})
            if isinstance(sres, Err):
                return sres
            sbook = sres.value.get("book") or {}
            source_books.append(sbook)
            for ff in sbook.get("format_files") or []:
                if not isinstance(ff, Mapping):
                    continue
                fmt = str(ff.get("format") or "").upper()
                if fmt in all_formats:
                    return Err(EngineError(
                        "E_CONFLICT", "format already exists in merge target or another source",
                        {"format": fmt, "book_id": sid, "target_book_id": target_book_id},
                    ))
                all_formats.add(fmt)

        moved: List[str] = []
        books_root = paths.books_dir
        with tempfile.TemporaryDirectory(prefix="ariadne-merge-") as tmpdir:
            staged: List[tuple] = []
            for sid, sbook in zip(source_ids, source_books):
                source_dir = books_root / str(sbook.get("path") or "")
                for ff in sbook.get("format_files") or []:
                    if not isinstance(ff, Mapping):
                        continue
                    fmt = str(ff.get("format") or "").upper()
                    name = str(ff.get("name") or "")
                    src_path = source_dir / name
                    if not name or not src_path.is_file():
                        return Err(EngineError("E_IO", "source format file is missing",
                                               {"book_id": sid, "format": fmt}))
                    suffix = Path(name).suffix or f".{fmt.lower()}"
                    dest = Path(tmpdir) / f"src{sid}_{fmt}{suffix}"
                    try:
                        shutil.copy2(src_path, dest)
                    except OSError as exc:
                        return Err(EngineError("E_IO", f"failed to stage format file: {exc}", {}))
                    staged.append((sid, fmt, dest))

            # 删除源书（含文件与 FTS），然后通过 import 归并进目标书
            for sid in source_ids:
                dres = _invoke_data("delete", {"book_id": sid, "purge_files": True})
                if isinstance(dres, Err):
                    return dres
                cleanup_book_user_data(sid)

            target_patch: Dict[str, Any] = {
                "title": str(target_book.get("title") or ""),
                "authors": [str(a) for a in (target_book.get("authors") or [])],
            }
            if target_book.get("title_sort"):
                target_patch["title_sort"] = str(target_book["title_sort"])
            if "author_sort" in target_book:
                target_patch["author_sort"] = str(target_book.get("author_sort") or "")
            source_by_id = {sid: sbook for sid, sbook in zip(source_ids, source_books)}
            for sid, fmt, staged_path in staged:
                import_patch = dict(target_patch)
                sbook = source_by_id.get(sid) or {}
                for key in ("publisher", "pubdate", "language", "isbn", "comments"):
                    value = sbook.get(key)
                    if isinstance(value, str) and value.strip():
                        import_patch[key] = value
                if sbook.get("tags"):
                    import_patch["tags"] = list(sbook["tags"])
                if isinstance(sbook.get("series"), Mapping) and sbook["series"].get("name"):
                    import_patch["series"] = dict(sbook["series"])
                if isinstance(sbook.get("rating"), int) and sbook["rating"] > 0:
                    import_patch["rating"] = sbook["rating"]
                if isinstance(sbook.get("identifiers"), Mapping) and sbook["identifiers"]:
                    ids = dict(sbook["identifiers"])
                    if isinstance(sbook.get("isbn"), str) and sbook["isbn"]:
                        ids.setdefault("isbn", sbook["isbn"])
                    import_patch["identifiers"] = ids
                ires = _invoke_data("import", {"path": str(staged_path), "metadata": import_patch})
                if isinstance(ires, Err):
                    return ires
                idata = ires.value
                if idata.get("status") != "merged" or int(idata.get("book_id") or 0) != target_book_id:
                    return Err(EngineError(
                        "E_CONFLICT", "format could not be merged into target book",
                        {"book_id": sid, "format": fmt, "import_status": idata.get("status"),
                         "imported_book_id": idata.get("book_id")},
                    ))
                moved.append(fmt)
                dispatch_hooks("on_book_imported", {
                    "book_id": target_book_id,
                    "status": "merged",
                    "formats": moved[:],
                    "metadata": metadata_snapshot(idata.get("book") or target_book),
                    "source_path": str(staged_path),
                })
        final_res = _invoke_data("get", {"book_id": target_book_id})
        final_book = final_res.value.get("book") if isinstance(final_res, Ok) else target_book
        return Ok({
            "book": final_book,
            "merged_book_ids": source_ids,
            "moved_formats": moved,
        })

    # ---- RAG / 混合检索 ----

    def _get_vector_store() -> Optional[Any]:
        if state.get("vector_store") is not None:
            return state["vector_store"]
        resolver = state.get("vector_store_resolver")
        if callable(resolver):
            try:
                vs = resolver()
                if vs is not None:
                    state["vector_store"] = vs
                return vs
            except Exception as exc:
                _log("library_service", "ERROR", f"vector store resolver failed: {exc}")
        return None

    def _get_source_manifest() -> Optional[Any]:
        if state.get("source_manifest") is not None:
            return state["source_manifest"]
        try:
            from source.source_manifest import create_source_manifest
            sm = create_source_manifest(
                config.SOURCE_DIR,
                Path(config.FAST_MEMORY_DIR) / "source_manifest.md",
                knowledge_base_dir=config.KNOWLEDGE_BASE_DIR,
                library_sources_path=Path(config.FAST_MEMORY_DIR) / "source_manifest_library.json",
            )
            state["source_manifest"] = sm
            return sm
        except Exception as exc:
            _log("library_service", "WARN", f"source manifest unavailable: {exc}")
            return None

    def _vector_source_ids(vs: Any, source: str) -> set:
        ids = set()
        try:
            if hasattr(vs, "list_entries"):
                for entry in vs.list_entries(source_filter=source) or []:
                    if isinstance(entry, Mapping) and entry.get("source") == source and entry.get("id"):
                        ids.add(str(entry["id"]))
                return ids
        except Exception:
            pass
        try:
            text_store = getattr(vs, "_state", {}).get("_text_store", {})
            for cid, meta in text_store.items():
                if isinstance(meta, Mapping) and meta.get("source") == source:
                    ids.add(str(cid))
        except Exception:
            pass
        return ids

    def ingest_rag(book_id: int, format: Optional[str] = None,
                   chapter_ids: Optional[Sequence[str]] = None,
                   force: bool = False, user_id: str = "local"
                   ) -> Result[Dict[str, Any], EngineError]:
        vs = _get_vector_store()
        if vs is None:
            return Err(EngineError("E_RAG_UNAVAILABLE", "vector store is not configured", {}))
        man_payload: Dict[str, Any] = {"book_id": book_id}
        if format:
            man_payload["format"] = format
        man_res = _invoke_data("manifest", man_payload)
        if isinstance(man_res, Err):
            return man_res
        man = man_res.value
        fmt = str(man.get("format") or format or "EPUB").upper()
        chapters = [c for c in (man.get("chapters") or []) if isinstance(c, Mapping)]
        chapter_map = {str(c.get("id")): c for c in chapters if c.get("id")}
        if chapter_ids is not None:
            if not isinstance(chapter_ids, (list, tuple)):
                return Err(EngineError("E_INVALID_INPUT", "chapter_ids must be an array", {}))
            wanted = [str(c) for c in chapter_ids]
            missing = [c for c in wanted if c not in chapter_map]
            if missing:
                return Err(EngineError("E_NOT_FOUND", "chapter not found",
                                       {"book_id": book_id, "chapter_ids": missing}))
            selected = [chapter_map[c] for c in wanted]
        else:
            selected = chapters
        added = deleted = processed = 0
        warnings: List[str] = []
        manifest_entries: List[Dict[str, Any]] = []
        for ch in selected:
            cid = str(ch.get("id") or "")
            if not cid:
                continue
            cres = _invoke_data("chapter", {"book_id": book_id, "format": fmt, "chapter_id": cid})
            if isinstance(cres, Err):
                return cres
            chap = cres.value
            chunks = split_chapter_chunks(
                str(chap.get("text") or ""),
                book_id=int(book_id),
                format=fmt,
                chapter_id=cid,
                chapter_title=str(chap.get("title") or ch.get("title") or ""),
                cfi_base=str(chap.get("cfi_base") or ""),
            )
            processed += 1
            if not chunks:
                continue
            source = chunks[0]["source"]
            if force:
                try:
                    n = vs.delete_by_source(source)
                    deleted += int(n or 0)
                except Exception as exc:
                    return Err(EngineError("E_RAG_UNAVAILABLE", f"failed to delete vectors: {exc}", {}))
                to_add = chunks
            else:
                existing_ids = _vector_source_ids(vs, source)
                to_add = [c for c in chunks if c["id"] not in existing_ids]
            if to_add:
                try:
                    vs.add_chunks(to_add)
                except Exception as exc:
                    return Err(EngineError("E_RAG_UNAVAILABLE", f"failed to add vectors: {exc}", {}))
                added += len(to_add)
            manifest_entries.append({
                "source": source,
                "book_id": int(book_id),
                "format": fmt,
                "chapter_id": cid,
                "chapter_title": str(chap.get("title") or ch.get("title") or ""),
                "cfi": str(chap.get("cfi_base") or ""),
                "citation_prefix": f"calibre://{int(book_id)}#",
                "updated_at": now_iso(),
            })
        if manifest_entries:
            sm = _get_source_manifest()
            if sm is not None and hasattr(sm, "record_library_sources"):
                try:
                    sm.record_library_sources(manifest_entries)
                except Exception as exc:
                    warnings.append(f"source manifest update failed: {exc}")
                    _log("library_service", "WARN", f"source manifest update failed: {exc}")
        result: Dict[str, Any] = {
            "book_id": int(book_id),
            "format": fmt,
            "chunks_added": added,
            "chunks_deleted": deleted,
            "chapters": processed,
        }
        if warnings:
            result["warnings"] = warnings
        return Ok(result)

    def _enrich_vector_item(item: Any) -> Any:
        if not isinstance(item, Mapping):
            return item
        out = dict(item)
        source = str(out.get("source") or "")
        if source.startswith("library/") and not out.get("citation"):
            try:
                head, cid = source[len("library/"):].split("#", 1)
                book_part, fmt = head.split("/", 1)
                bid = int(book_part)
                anchor = out.get("cfi") or f"ariadne:{cid}:0"
                out.setdefault("book_id", bid)
                out.setdefault("format", fmt)
                out.setdefault("chapter_id", cid)
                out.setdefault("cfi", anchor)
                out.setdefault("citation", f"calibre://{bid}#{anchor}")
            except Exception:
                pass
        return out

    def hybrid_search(query: str, top_k: int = 5) -> Result[Dict[str, Any], EngineError]:
        if not isinstance(query, str) or not query.strip():
            return Err(EngineError("E_INVALID_INPUT", "query must not be empty", {}))
        try:
            k = max(1, min(int(top_k), 50))
        except (TypeError, ValueError):
            return Err(EngineError("E_INVALID_INPUT", "top_k must be an integer", {}))
        errors: List[str] = []
        structured: List[Dict[str, Any]] = []
        sres = _invoke_data("search", {"query": query, "limit": k})
        if isinstance(sres, Ok):
            for item in sres.value.get("items") or []:
                if not isinstance(item, Mapping):
                    continue
                book = item.get("book") or {}
                structured.append({
                    "kind": "library_search",
                    "book": book,
                    "book_id": book.get("id"),
                    "title": book.get("title", ""),
                    "snippet": item.get("snippet", ""),
                })
        else:
            errors.append(sres.error.message)
        vs = _get_vector_store()
        semantic_raw: List[Any] = []
        if vs is not None:
            try:
                semantic_raw.extend(list(vs.search(query, top_k=k) or []))
            except Exception as exc:
                errors.append(str(exc))
            try:
                if hasattr(vs, "keyword_search"):
                    semantic_raw.extend(list(vs.keyword_search(query, top_k=k) or []))
            except Exception:
                pass
        semantic: List[Any] = []
        seen = set()
        for item in semantic_raw:
            enriched = _enrich_vector_item(item)
            if isinstance(enriched, Mapping):
                key = enriched.get("id") or (enriched.get("source"), enriched.get("chunk_index"))
                if key in seen:
                    continue
                seen.add(key)
            semantic.append(enriched)
        items = list(structured)
        for item in semantic:
            if isinstance(item, Mapping):
                items.append({**item, "kind": item.get("kind", "vector")})
        result: Dict[str, Any] = {
            "query": query,
            "structured": structured,
            "semantic": semantic,
            "items": items,
        }
        if errors:
            result["errors"] = errors
        return Ok(result)

    return SimpleNamespace(
        invoke=invoke,
        version=version,
        health=health,
        dispatch_hooks=dispatch_hooks,
        init_library=init_library,
        parse_file=parse_file,
        import_file=import_file,
        list_books=list_books,
        search_books=search_books,
        get_book=get_book,
        manifest=manifest,
        chapter=chapter,
        extract_resource=extract_resource,
        update_metadata=update_metadata,
        delete_book=delete_book,
        merge_books=merge_books,
        reindex=reindex,
        rebuild=rebuild,
        verify=verify,
        convert=convert,
        scrape=scrape,
        status=status,
        cover_lookup=cover_lookup,
        close=close,
        get_progress=get_progress,
        save_progress=save_progress,
        list_annotations=list_annotations,
        create_annotation=create_annotation,
        update_annotation=update_annotation,
        delete_annotation=delete_annotation,
        cleanup_book_user_data=cleanup_book_user_data,
        ingest_rag=ingest_rag,
        hybrid_search=hybrid_search,
        _state=state,
    )


__all__ = [
    "ANNOTATION_COLORS",
    "CHUNK_OVERLAP",
    "CHUNK_SIZE",
    "CHAPTER_READ_THROTTLE_SECONDS",
    "CONTRACT_VERSION",
    "DEFAULT_TIMEOUT_SECONDS",
    "EngineError",
    "EngineResponse",
    "EngineVersion",
    "Err",
    "HookEvent",
    "LibraryPaths",
    "Ok",
    "Result",
    "RunnerFn",
    "RunnerResult",
    "build_argv",
    "create_library_service",
    "encode_payload",
    "lookup_python_format",
    "lookup_python_scraper",
    "make_library_chunk_id",
    "metadata_snapshot",
    "now_iso",
    "parse_envelope",
    "register_format",
    "register_hook",
    "register_scraper",
    "reset_registries_for_tests",
    "resolve_engine_path",
    "resolve_library_paths",
    "resolve_library_root",
    "run_subprocess",
    "split_chapter_chunks",
    "split_text_chunks",
]
