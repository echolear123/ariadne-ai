"""个人笔记层 - 函数式架构

以 Markdown + frontmatter 作为唯一数据源，向量索引交给 vector_store。
这样笔记可以直接用编辑器/Obsidian 管理，也不会被数据库锁定。

工厂: create_notes_memory(notes_dir, vector_store, *, index_meta_path=None,
                          on_debug=None, log=None)
返回 SimpleNamespace 含: list, get, create, update, delete, save_answer,
                         sync_index, _state
"""

import hashlib
import json
import os
import re
import secrets
import threading
from datetime import datetime
from pathlib import Path
from types import SimpleNamespace
from typing import Dict, List, Optional

from interfaces.types import DebugCallback, LogCallback

_NOTE_LOCK = threading.RLock()
_CHUNK_SIZE = 500
_CHUNK_OVERLAP = 80


# ============================================================
# frontmatter / 文件处理
# ============================================================

def _now() -> str:
    return datetime.now().isoformat(timespec="seconds")


def _safe_folder(folder: str) -> Path:
    """只允许相对子目录，阻止 ../、盘符和绝对路径逃逸"""
    if not folder:
        return Path()
    parts = [
        p for p in re.split(r"[\\/]+", str(folder))
        if p and p not in (".", "..") and ":" not in p
    ]
    return Path(*parts) if parts else Path()


def _safe_filename(title: str, note_id: str) -> str:
    name = re.sub(r'[\\/:*?"<>|#\n\r\t]', " ", title or "").strip()
    name = re.sub(r"\s+", " ", name)[:60].strip()
    if not name:
        name = "笔记"
    return f"{name}_{note_id[-6:]}.md"


def _parse_value(raw: str):
    raw = raw.strip()
    try:
        return json.loads(raw)
    except Exception:
        if raw.startswith("[") and raw.endswith("]"):
            return [x.strip().strip('"').strip("'")
                    for x in raw[1:-1].split(",") if x.strip()]
        return raw


def _parse_note(path: Path) -> dict:
    """解析 Markdown 笔记；没有 frontmatter 的文件也能被导入"""
    raw = path.read_text(encoding="utf-8", errors="replace")
    meta: Dict[str, object] = {}
    body = raw

    if raw.startswith("---"):
        parts = raw.split("---", 2)
        if len(parts) >= 3:
            header, body = parts[1], parts[2].lstrip("\n")
            for line in header.splitlines():
                if not line.strip() or ":" not in line:
                    continue
                key, value = line.split(":", 1)
                meta[key.strip()] = _parse_value(value)

    title = str(meta.get("title") or "").strip()
    if not title:
        for line in body.splitlines():
            if line.startswith("# "):
                title = line[2:].strip()
                break
    if not title:
        title = path.stem

    tags = meta.get("tags") or []
    if isinstance(tags, str):
        tags = [x.strip() for x in re.split(r"[,，]", tags) if x.strip()]
    source_refs = meta.get("source_refs") or []
    if isinstance(source_refs, str):
        source_refs = [source_refs]

    note_id = str(meta.get("id") or f"note_{path.stem}")
    return {
        "id": note_id,
        "title": title,
        "tags": [str(t).strip() for t in tags if str(t).strip()],
        "source_refs": [str(x) for x in source_refs if str(x).strip()],
        "created": str(meta.get("created") or ""),
        "updated": str(meta.get("updated") or ""),
        "body": body,
    }


def _render_note(note: dict) -> str:
    header = [
        "---",
        f"id: {json.dumps(note['id'], ensure_ascii=False)}",
        f"title: {json.dumps(note['title'], ensure_ascii=False)}",
        f"tags: {json.dumps(note['tags'], ensure_ascii=False)}",
        f"source_refs: {json.dumps(note['source_refs'], ensure_ascii=False)}",
        f"created: {json.dumps(note['created'], ensure_ascii=False)}",
        f"updated: {json.dumps(note['updated'], ensure_ascii=False)}",
        "---",
    ]
    return "\n".join(header) + "\n\n" + note["body"].lstrip("\n").rstrip() + "\n"


def _atomic_write(path: Path, content: str) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    tmp = path.with_name(f".{path.name}.{secrets.token_hex(4)}.tmp")
    tmp.write_text(content, encoding="utf-8")
    os.replace(tmp, path)


def _relative_source(notes_dir: Path, path: Path) -> str:
    return f"notes/{path.relative_to(notes_dir).as_posix()}"


def _scan_files(notes_dir: Path) -> List[Path]:
    if not notes_dir.exists():
        return []
    files = []
    for p in notes_dir.rglob("*.md"):
        if not p.is_file():
            continue
        if any(part.startswith(".") for part in p.relative_to(notes_dir).parts):
            continue
        files.append(p)
    return sorted(files)


def _find_note_path(notes_dir: Path, note_id: str) -> Optional[Path]:
    for path in _scan_files(notes_dir):
        try:
            note = _parse_note(path)
        except Exception:
            continue
        if note["id"] == note_id:
            return path
    # 兼容直接传相对路径，但必须仍位于 notes_dir 内
    direct = notes_dir / note_id
    try:
        direct.resolve().relative_to(notes_dir.resolve())
    except ValueError:
        return None
    if direct.is_file() and direct.suffix.lower() == ".md":
        return direct
    return None


def _history_note_dir(state: dict, note_id: str) -> Path:
    return state["history_dir"] / re.sub(r"[^a-zA-Z0-9_.-]", "_", note_id)


def _save_version(state: dict, note: dict) -> Optional[str]:
    """保存当前笔记快照，最多保留 30 个版本"""
    folder = _history_note_dir(state, note["id"])
    folder.mkdir(parents=True, exist_ok=True)
    version = datetime.now().strftime("%Y%m%d_%H%M%S_%f")
    path = folder / f"{version}.md"
    _atomic_write(path, _render_note(note))
    files = sorted(folder.glob("*.md"), key=lambda p: p.stem, reverse=True)
    for old in files[30:]:
        try:
            old.unlink()
        except Exception:
            pass
    return version


def list_versions(state: dict, note_id: str) -> List[dict]:
    folder = _history_note_dir(state, note_id)
    if not folder.exists():
        return []
    versions = []
    for path in sorted(folder.glob("*.md"), key=lambda p: p.stem, reverse=True):
        try:
            note = _parse_note(path)
        except Exception:
            continue
        versions.append({
            "version": path.stem,
            "title": note["title"],
            "updated": note["updated"],
            "preview": re.sub(r"\s+", " ", note["body"])[:140],
        })
    return versions


def get_version(state: dict, note_id: str, version: str) -> Optional[dict]:
    if not re.fullmatch(r"[0-9_]+", version or ""):
        return None
    path = _history_note_dir(state, note_id) / f"{version}.md"
    if not path.is_file():
        return None
    note = _parse_note(path)
    return {
        "version": version,
        "title": note["title"],
        "tags": note["tags"],
        "source_refs": note["source_refs"],
        "updated": note["updated"],
        "content": note["body"].rstrip(),
    }


def restore_version(state: dict, note_id: str, version: str) -> Optional[dict]:
    with _NOTE_LOCK:
        path = _find_note_path(state["notes_dir"], note_id)
        if not path:
            return None
        old_note = _parse_note(path)
        snapshot = get_version(state, note_id, version)
        if not snapshot:
            return None
        _save_version(state, old_note)
        note = {
            "id": old_note["id"],
            "title": snapshot["title"],
            "tags": snapshot["tags"],
            "source_refs": snapshot["source_refs"],
            "created": old_note["created"] or _now(),
            "updated": _now(),
            "body": snapshot["content"],
        }
        _atomic_write(path, _render_note(note))
        meta = _load_index_meta(state)
        _index_note(state, path, note, meta)
        _save_index_meta(state, meta)
        _commit_note_version(state, note, path, f"恢复历史版本 {version}")
    result = _note_summary(path, state["notes_dir"], note)
    result["content"] = note["body"]
    return result


def _extract_links(text: str) -> List[str]:
    """提取 [[笔记标题]] / [[笔记标题|别名]] 形式的内部链接"""
    links = []
    for item in re.findall(r"\[\[([^\]]+)\]\]", text):
        target = item.split("|", 1)[0].strip()
        if target and target not in links:
            links.append(target)
    return links


def _note_summary(path: Path, notes_dir: Path, note: dict) -> dict:
    raw = note["body"].strip()
    rel = path.relative_to(notes_dir)
    folder = rel.parent.as_posix() if rel.parent.parts else ""
    return {
        "id": note["id"],
        "title": note["title"],
        "tags": note["tags"],
        "source_refs": note["source_refs"],
        "created": note["created"],
        "updated": note["updated"],
        "folder": folder,
        "source": _relative_source(notes_dir, path),
        "preview": re.sub(r"\s+", " ", raw)[:180],
        "links": _extract_links(note["body"]),
    }


# ============================================================
# 索引
# ============================================================

def _chunk_text(text: str) -> List[str]:
    text = re.sub(r"\n{3,}", "\n\n", text).strip()
    if not text:
        return []
    chunks: List[str] = []
    start = 0
    while start < len(text):
        end = min(start + _CHUNK_SIZE, len(text))
        piece = text[start:end].strip()
        if piece:
            chunks.append(piece)
        if end >= len(text):
            break
        start = max(end - _CHUNK_OVERLAP, start + 1)
    return chunks


def _chunk_id(source: str, index: int) -> str:
    digest = hashlib.md5(f"{source}:{index}".encode("utf-8")).hexdigest()[:16]
    return f"note_{digest}"


def _note_chunks(note: dict, source: str) -> List[dict]:
    title = note["title"]
    tags = "、".join(note["tags"])
    header = f"[个人笔记: {title}]"
    if tags:
        header += f"\n标签: {tags}"
    chunks = []
    for i, piece in enumerate(_chunk_text(note["body"])):
        chunks.append({
            "id": _chunk_id(source, i),
            "text": f"{header}\n{piece}",
            "source": source,
            "chunk_index": i,
        })
    if not chunks:
        chunks.append({
            "id": _chunk_id(source, 0),
            "text": header,
            "source": source,
            "chunk_index": 0,
        })
    return chunks


def _load_index_meta(state: dict) -> dict:
    path = state["index_meta_path"]
    if not path.exists():
        return {}
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
        return data if isinstance(data, dict) else {}
    except Exception:
        return {}


def _save_index_meta(state: dict, meta: dict) -> None:
    _atomic_write(state["index_meta_path"], json.dumps(meta, ensure_ascii=False, indent=2))


def _index_note(state: dict, path: Path, note: dict, meta: dict) -> bool:
    source = _relative_source(state["notes_dir"], path)
    try:
        state["vector_store"].delete_by_source(source)
        state["vector_store"].add_chunks(_note_chunks(note, source))
        stat = path.stat()
        meta[source] = {
            "mtime_ns": stat.st_mtime_ns,
            "size": stat.st_size,
            "note_id": note["id"],
        }
        if state.get("_log"):
            state["_log"]("notes", "INFO", f"indexed note: {source}")
        return True
    except Exception as e:
        if state.get("_on_debug"):
            state["_on_debug"]("notes", "index_error", {"source": source, "error": str(e)})
        if state.get("_log"):
            state["_log"]("notes", "ERROR", f"index note failed: {source} - {e}")
        return False


# ============================================================
# CRUD
# ============================================================

def list_notes(state: dict, query: str = "", tag: str = "",
               folder: str = "") -> List[dict]:
    notes = []
    for path in _scan_files(state["notes_dir"]):
        try:
            note = _parse_note(path)
        except Exception:
            continue
        summary = _note_summary(path, state["notes_dir"], note)
        if tag and tag not in note["tags"]:
            continue
        if folder and summary["folder"] != folder:
            continue
        if query:
            haystack = f"{note['title']}\n{' '.join(note['tags'])}\n{note['body']}".lower()
            if query.lower() not in haystack:
                continue
        notes.append(summary)
    notes.sort(key=lambda n: n.get("updated", ""), reverse=True)
    return notes


def search_notes(state: dict, query: str, tag: str = "", limit: int = 20) -> List[dict]:
    """全文 + 语义混合搜索，向量不可用时自动退化为全文匹配"""
    query = (query or "").strip()
    if not query:
        return list_notes(state, tag=tag)[:limit]

    records = []
    by_source = {}
    for path in _scan_files(state["notes_dir"]):
        try:
            note = _parse_note(path)
        except Exception:
            continue
        if tag and tag not in note["tags"]:
            continue
        summary = _note_summary(path, state["notes_dir"], note)
        records.append((note, summary))
        by_source[summary["source"]] = summary

    # 语义召回
    ordered = []
    try:
        results = state["vector_store"].search(query, top_k=max(limit * 2, 8))
        for item in results:
            source = item.get("source", "")
            if not source.startswith("notes/"):
                continue
            summary = by_source.get(source)
            if not summary or summary["id"] in {n["id"] for n in ordered}:
                continue
            summary = dict(summary)
            summary["score"] = item.get("score")
            ordered.append(summary)
    except Exception as e:
        if state.get("_log"):
            state["_log"]("notes", "ERROR", f"note semantic search failed: {e}")

    # 全文补齐
    q = query.lower()
    for note, summary in records:
        if summary["id"] in {n["id"] for n in ordered}:
            continue
        haystack = f"{note['title']}\n{' '.join(note['tags'])}\n{note['body']}".lower()
        if q in haystack:
            ordered.append(summary)

    return ordered[:limit]


def list_tags(state: dict) -> List[dict]:
    counts: Dict[str, int] = {}
    for path in _scan_files(state["notes_dir"]):
        try:
            note = _parse_note(path)
        except Exception:
            continue
        for tag in note["tags"]:
            counts[tag] = counts.get(tag, 0) + 1
    return [
        {"tag": tag, "count": count}
        for tag, count in sorted(counts.items(), key=lambda x: (-x[1], x[0]))
    ]


def get_note(state: dict, note_id: str) -> Optional[dict]:
    path = _find_note_path(state["notes_dir"], note_id)
    if not path:
        return None
    note = _parse_note(path)
    data = _note_summary(path, state["notes_dir"], note)
    data["content"] = note["body"].rstrip()
    return data


def get_related_notes(state: dict, note_id: str, limit: int = 5) -> dict:
    """相关笔记 + 反向链接，用于笔记详情页的知识串联"""
    current_path = _find_note_path(state["notes_dir"], note_id)
    if not current_path:
        return {"related": [], "backlinks": []}

    current = _parse_note(current_path)
    current_source = _relative_source(state["notes_dir"], current_path)
    records = []
    for path in _scan_files(state["notes_dir"]):
        try:
            note = _parse_note(path)
        except Exception:
            continue
        if path == current_path:
            continue
        records.append((path, note, _note_summary(path, state["notes_dir"], note)))

    if not records:
        return {"related": [], "backlinks": []}

    # 1. 向量相似度
    related = []
    by_source = {summary["source"]: (path, note, summary) for path, note, summary in records}
    try:
        query = f"{current['title']}\n{current['body'][:300]}"
        results = state["vector_store"].search(query, top_k=max(limit * 3, 8))
        for item in results:
            source = item.get("source", "")
            if not source.startswith("notes/") or source == current_source:
                continue
            record = by_source.get(source)
            if not record:
                continue
            summary = dict(record[2])
            summary["score"] = item.get("score")
            if summary["id"] not in {x["id"] for x in related}:
                related.append(summary)
            if len(related) >= limit:
                break
    except Exception as e:
        if state.get("_log"):
            state["_log"]("notes", "ERROR", f"related notes search failed: {e}")

    # 2. 标签重合度兜底
    if len(related) < limit:
        current_tags = set(current["tags"])
        candidates = []
        for path, note, summary in records:
            if summary["id"] in {x["id"] for x in related}:
                continue
            overlap = len(current_tags & set(note["tags"]))
            if overlap:
                candidates.append((overlap, summary))
        candidates.sort(key=lambda x: -x[0])
        related.extend(summary for _, summary in candidates[:limit - len(related)])

    # 3. 反向链接
    targets = {current["title"].lower(), current["id"].lower(),
               current_path.stem.lower(), current_source.lower()}
    backlinks = []
    for path, note, summary in records:
        if any(link.lower() in targets for link in _extract_links(note["body"])):
            backlinks.append(summary)

    return {"related": related, "backlinks": backlinks}


def _folder_string(notes_dir: Path, path: Path) -> str:
    try:
        rel = path.relative_to(notes_dir)
        return rel.parent.as_posix() if rel.parent.parts else ""
    except Exception:
        return ""


def _commit_note_version(state: dict, note: dict, path: Path,
                         message: str, coalesce_seconds: int = 0) -> None:
    """写入统一版本引擎（未注入 version_store 时静默跳过）"""
    store = state.get("version_store")
    if not store:
        return
    try:
        store.commit(
            "note",
            note["id"],
            {
                "title": note["title"],
                "content": note["body"].rstrip(),
                "tags": note["tags"],
                "source_refs": note["source_refs"],
                "folder": _folder_string(state["notes_dir"], path),
            },
            message=message,
            coalesce_seconds=coalesce_seconds,
        )
    except Exception as e:
        if state.get("_log"):
            state["_log"]("notes", "ERROR", f"version commit failed: {note['id']} - {e}")


def create_note(state: dict, title: str, content: str,
                tags: Optional[List[str]] = None,
                source_refs: Optional[List[str]] = None,
                folder: str = "") -> dict:
    title = (title or "").strip() or "未命名笔记"
    note_id = f"note_{datetime.now().strftime('%Y%m%d_%H%M%S')}_{secrets.token_hex(3)}"
    now = _now()
    note = {
        "id": note_id,
        "title": title,
        "tags": tags or [],
        "source_refs": source_refs or [],
        "created": now,
        "updated": now,
        "body": (content or "").strip(),
    }
    with _NOTE_LOCK:
        rel_folder = _safe_folder(folder)
        path = state["notes_dir"] / rel_folder / _safe_filename(title, note_id)
        try:
            path.resolve().relative_to(state["notes_dir"].resolve())
        except ValueError:
            path = state["notes_dir"] / f"{note_id}.md"
        if path.exists():
            path = state["notes_dir"] / rel_folder / f"{note_id}.md"
        _atomic_write(path, _render_note(note))

        meta = _load_index_meta(state)
        indexed = _index_note(state, path, note, meta)
        _save_index_meta(state, meta)
        _commit_note_version(state, note, path, "创建笔记")

    result = _note_summary(path, state["notes_dir"], note)
    result["content"] = note["body"]
    result["indexed"] = indexed
    return result


def update_note(state: dict, note_id: str, *,
                title: Optional[str] = None,
                content: Optional[str] = None,
                tags: Optional[List[str]] = None,
                source_refs: Optional[List[str]] = None,
                folder: Optional[str] = None,
                create_history: bool = True,
                reindex: bool = True,
                commit_message: Optional[str] = None,
                commit_coalesce: int = 0) -> Optional[dict]:
    with _NOTE_LOCK:
        path = _find_note_path(state["notes_dir"], note_id)
        if not path:
            return None
        note = _parse_note(path)
        before = dict(note)
        if title is not None:
            note["title"] = title.strip() or note["title"]
        if content is not None:
            note["body"] = content.strip()
        if tags is not None:
            note["tags"] = [str(t).strip() for t in tags if str(t).strip()]
        if source_refs is not None:
            note["source_refs"] = [str(x) for x in source_refs if str(x).strip()]
        note["updated"] = _now()

        changed = (
            note["title"] != before["title"]
            or note["body"] != before["body"]
            or note["tags"] != before["tags"]
            or note["source_refs"] != before["source_refs"]
        )
        if changed and create_history:
            _save_version(state, before)

        meta = _load_index_meta(state)
        moved = False
        if folder is not None:
            old_source = _relative_source(state["notes_dir"], path)
            target_folder = _safe_folder(folder)
            new_path = state["notes_dir"] / target_folder / path.name
            try:
                new_path.resolve().relative_to(state["notes_dir"].resolve())
            except ValueError:
                new_path = state["notes_dir"] / path.name
            if new_path != path:
                if new_path.exists():
                    new_path = new_path.parent / f"{note['id']}.md"
                new_path.parent.mkdir(parents=True, exist_ok=True)
                os.replace(path, new_path)
                try:
                    state["vector_store"].delete_by_source(old_source)
                except Exception as e:
                    if state.get("_log"):
                        state["_log"]("notes", "ERROR", f"move note index failed: {old_source} - {e}")
                meta.pop(old_source, None)
                path = new_path
                moved = True

        _atomic_write(path, _render_note(note))
        if reindex or moved:
            indexed = _index_note(state, path, note, meta)
            _save_index_meta(state, meta)
        else:
            indexed = False

        if not create_history:
            message = commit_message or "自动保存"
            coalesce = commit_coalesce or 1800
        else:
            message = commit_message or ("移动笔记" if moved else "编辑笔记")
            coalesce = commit_coalesce
        _commit_note_version(state, note, path, message, coalesce)

    result = _note_summary(path, state["notes_dir"], note)
    result["content"] = note["body"]
    result["indexed"] = indexed
    return result


def delete_note(state: dict, note_id: str) -> bool:
    with _NOTE_LOCK:
        path = _find_note_path(state["notes_dir"], note_id)
        if not path:
            return False
        source = _relative_source(state["notes_dir"], path)
        try:
            state["vector_store"].delete_by_source(source)
        except Exception as e:
            if state.get("_log"):
                state["_log"]("notes", "ERROR", f"remove note index failed: {source} - {e}")
        path.unlink()
        meta = _load_index_meta(state)
        meta.pop(source, None)
        _save_index_meta(state, meta)
    return True


def save_answer_as_note(state: dict, question: str, answer: str,
                        tags: Optional[List[str]] = None) -> dict:
    """把一轮问答沉淀为笔记，并保留回答中的来源引用"""
    question = (question or "").strip()
    answer = (answer or "").strip()
    title = re.sub(r"\s+", " ", question)[:50] or "问答笔记"
    refs = re.findall(r"\[来源[:：]\s*([^\]]+)\]", answer)
    content = f"## 问题\n\n{question}\n\n## 回答\n\n{answer}"
    if refs:
        content += "\n\n## 来源\n\n" + "\n".join(f"- {r}" for r in refs)
    return create_note(
        state, title=title, content=content,
        tags=tags or ["问答", "学习"],
        source_refs=refs,
    )


def sync_index(state: dict, force: bool = False) -> dict:
    """增量同步笔记索引；删除已不存在笔记的旧向量"""
    with _NOTE_LOCK:
        meta = _load_index_meta(state)
        existing_sources = set()
        try:
            existing_sources = {
                m.get("source", "")
                for m in state["vector_store"]._state["_text_store"].values()
                if str(m.get("source", "")).startswith("notes/")
            }
        except Exception:
            pass

        paths = _scan_files(state["notes_dir"])
        present_sources = set()
        indexed = 0
        skipped = 0

        for path in paths:
            try:
                note = _parse_note(path)
            except Exception:
                continue
            source = _relative_source(state["notes_dir"], path)
            present_sources.add(source)
            stat = path.stat()
            record = meta.get(source)
            changed = (
                not record
                or record.get("mtime_ns") != stat.st_mtime_ns
                or record.get("size") != stat.st_size
            )
            if force or source not in existing_sources or changed:
                if _index_note(state, path, note, meta):
                    indexed += 1
                else:
                    skipped += 1
            else:
                skipped += 1

        stale_sources = (set(meta.keys()) | existing_sources) - present_sources
        for source in stale_sources:
            try:
                state["vector_store"].delete_by_source(source)
            except Exception as e:
                if state.get("_log"):
                    state["_log"]("notes", "ERROR", f"remove stale note index failed: {source} - {e}")
            meta.pop(source, None)

        _save_index_meta(state, meta)

    return {
        "indexed": indexed,
        "skipped": skipped,
        "removed": len(stale_sources),
        "total": len(present_sources),
    }


# ============================================================
# 工厂
# ============================================================

def create_notes_memory(notes_dir, vector_store, *,
                        index_meta_path=None,
                        history_dir=None,
                        version_store=None,
                        on_debug: DebugCallback = None,
                        log: LogCallback = None) -> SimpleNamespace:
    notes_dir = Path(notes_dir)
    notes_dir.mkdir(parents=True, exist_ok=True)
    if index_meta_path is None:
        index_meta_path = notes_dir.parent / "fast_memory" / "notes_index.json"
    index_meta_path = Path(index_meta_path)
    history_dir = Path(history_dir) if history_dir else notes_dir.parent / "notes_history"

    state = {
        "notes_dir": notes_dir,
        "vector_store": vector_store,
        "index_meta_path": index_meta_path,
        "history_dir": history_dir,
        "version_store": version_store,
        "_on_debug": on_debug,
        "_log": log,
    }

    return SimpleNamespace(
        list=lambda query="", tag="", folder="": list_notes(state, query, tag, folder),
        search=lambda query, tag="", limit=20: search_notes(state, query, tag, limit),
        tags=lambda: list_tags(state),
        get=lambda note_id: get_note(state, note_id),
        related=lambda note_id, limit=5: get_related_notes(state, note_id, limit),
        versions=lambda note_id: list_versions(state, note_id),
        version=lambda note_id, version: get_version(state, note_id, version),
        restore=lambda note_id, version: restore_version(state, note_id, version),
        create=lambda title, content, tags=None, source_refs=None, folder="": create_note(
            state, title, content, tags, source_refs, folder),
        update=lambda note_id, **kw: update_note(state, note_id, **kw),
        delete=lambda note_id: delete_note(state, note_id),
        save_answer=lambda question, answer, tags=None: save_answer_as_note(
            state, question, answer, tags),
        sync_index=lambda force=False: sync_index(state, force),
        name="NotesMemory",
        priority=2,
        _state=state,
    )
