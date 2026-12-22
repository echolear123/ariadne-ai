"""统一版本引擎 - 类 Git 的内容寻址快照

与业务解耦：只接收 target_type / target_id 与可 JSON 序列化的快照数据，
不关心业务对象如何读写、如何回滚。

存储布局:
    versions/
      objects/<blob[:2]>/<blob>.json      # 内容寻址对象 (相同内容只存一份)
      commits/<target_key>/<id>.json      # 提交节点 (含 parent, message, blob)
      refs/<target_key>.json              # 当前 HEAD 指针

工厂: create_version_store(base_dir) -> SimpleNamespace
返回: head, commit, log, get_commit, diff, _state
"""

import difflib
import hashlib
import json
import os
import re
import secrets
import threading
import time
from datetime import datetime
from pathlib import Path
from types import SimpleNamespace
from typing import Any, Optional

_LOCK = threading.RLock()


def _now() -> str:
    return datetime.now().isoformat(timespec="seconds")


def _canonical(data: Any) -> str:
    return json.dumps(data, ensure_ascii=False, sort_keys=True, separators=(",", ":"))


def _sha1(text: str) -> str:
    return hashlib.sha1(text.encode("utf-8")).hexdigest()


def _safe_key(value: str) -> str:
    return re.sub(r"[^a-zA-Z0-9_.-]", "_", str(value))


def _target_key(target_type: str, target_id: str) -> str:
    return f"{_safe_key(target_type)}__{_safe_key(target_id)}"


def _atomic_write(path: Path, payload: dict) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    tmp = path.with_name(f".{path.name}.{secrets.token_hex(4)}.tmp")
    tmp.write_text(json.dumps(payload, ensure_ascii=False, indent=2), encoding="utf-8")
    os.replace(tmp, path)


# ============================================================
# 快照文本化 / 差异
# ============================================================

def _canvas_text(data: dict) -> str:
    lines = [f"# {data.get('title', '未命名画布')}", ""]
    for node in data.get("nodes", []):
        nd = node.get("data") or {}
        lines.append(f"## {nd.get('title', node.get('id', '卡片'))}")
        lines.append(str(nd.get("content", "")))
        lines.append("")
    edges = data.get("edges", [])
    if edges:
        lines.append("## 连线")
        nodes = {n.get("id"): (n.get("data") or {}).get("title", n.get("id")) for n in data.get("nodes", [])}
        for e in edges:
            label = f" ({e.get('label')})" if e.get("label") else ""
            lines.append(f"- {nodes.get(e.get('source'), e.get('source'))} → {nodes.get(e.get('target'), e.get('target'))}{label}")
    return "\n".join(lines)


def _note_text(data: dict) -> str:
    return str(data.get("content", ""))


def _as_text(target_type: str, data: dict) -> str:
    if target_type == "canvas":
        return _canvas_text(data)
    if target_type == "note":
        return _note_text(data)
    return json.dumps(data, ensure_ascii=False, indent=2, sort_keys=True)


def _meta_changes(target_type: str, a: dict, b: dict) -> list:
    """比较正文之外的元信息变化"""
    changes = []
    if target_type == "note":
        fields = ("title", "tags", "source_refs", "folder")
    elif target_type == "canvas":
        fields = ("title",)
    else:
        return changes
    for key in fields:
        if a.get(key) != b.get(key):
            changes.append({"field": key, "from": a.get(key), "to": b.get(key)})
    if target_type == "canvas":
        for key, label in (("nodes", "卡片数量"), ("edges", "连线数量")):
            if len(a.get(key, [])) != len(b.get(key, [])):
                changes.append({
                    "field": label,
                    "from": len(a.get(key, [])),
                    "to": len(b.get(key, [])),
                })
    return changes


# ============================================================
# 工厂
# ============================================================

def create_version_store(base_dir, *, log=None) -> SimpleNamespace:
    with _LOCK:
        root = Path(base_dir)
        objects_dir = root / "objects"
        commits_dir = root / "commits"
        refs_dir = root / "refs"
        for d in (objects_dir, commits_dir, refs_dir):
            d.mkdir(parents=True, exist_ok=True)

    state = {
        "root": root,
        "objects_dir": objects_dir,
        "commits_dir": commits_dir,
        "refs_dir": refs_dir,
        "_log": log,
    }

    def _object_path(blob: str) -> Path:
        return objects_dir / blob[:2] / f"{blob}.json"

    def _write_object(data: dict) -> str:
        canonical = _canonical(data)
        blob = _sha1(canonical)
        path = _object_path(blob)
        if not path.exists():
            _atomic_write(path, {"data": data})
        return blob

    def _read_object(blob: str) -> dict:
        path = _object_path(blob)
        payload = json.loads(path.read_text(encoding="utf-8"))
        return payload.get("data", {})

    def _commit_dir(target_type: str, target_id: str) -> Path:
        return commits_dir / _target_key(target_type, target_id)

    def _commit_path(target_type: str, target_id: str, commit_id: str) -> Path:
        return _commit_dir(target_type, target_id) / f"{commit_id}.json"

    def _read_commit(target_type: str, target_id: str, commit_id: Optional[str]) -> Optional[dict]:
        if not commit_id:
            return None
        path = _commit_path(target_type, target_id, commit_id)
        if not path.is_file():
            return None
        try:
            return json.loads(path.read_text(encoding="utf-8"))
        except Exception:
            return None

    def _ref_path(target_type: str, target_id: str) -> Path:
        return refs_dir / f"{_target_key(target_type, target_id)}.json"

    def _read_head_id(target_type: str, target_id: str) -> Optional[str]:
        path = _ref_path(target_type, target_id)
        if not path.is_file():
            return None
        try:
            return json.loads(path.read_text(encoding="utf-8")).get("head")
        except Exception:
            return None

    def _write_head(target_type: str, target_id: str, commit_id: str) -> None:
        _atomic_write(_ref_path(target_type, target_id), {
            "head": commit_id,
            "updated_at": _now(),
        })

    # ---- 对外能力 ----

    def head(target_type: str, target_id: str) -> Optional[dict]:
        with _LOCK:
            return _read_commit(target_type, target_id, _read_head_id(target_type, target_id))

    def commit(target_type: str, target_id: str, data: dict, message: str = "",
               coalesce_seconds: int = 0) -> Optional[dict]:
        """创建一个快照提交。

        - 内容未变化时不产生新提交，直接返回当前 HEAD
        - coalesce_seconds > 0 时，对短时间内的连续自动提交执行 amend（保持历史干净）
        """
        with _LOCK:
            if not target_type or not target_id:
                return None
            blob = _write_object(data)
            ref_id = _read_head_id(target_type, target_id)
            prev = _read_commit(target_type, target_id, ref_id)

            if prev and prev.get("blob") == blob:
                return prev

            now = _now()
            ts = time.time()
            message = (message or "更新").strip()
            parent = ref_id
            amend_prev = None

            if (
                coalesce_seconds > 0
                and prev
                and prev.get("auto")
                and prev.get("message") == message
                and ts - float(prev.get("ts", 0)) <= coalesce_seconds
            ):
                parent = prev.get("parent")
                amend_prev = prev

            commit_id = _sha1(
                f"{parent}|{blob}|{message}|{now}|{secrets.token_hex(4)}"
            )[:12]
            record = {
                "id": commit_id,
                "type": target_type,
                "target_id": target_id,
                "parent": parent,
                "message": message,
                "created_at": now,
                "ts": ts,
                "blob": blob,
                "auto": bool(coalesce_seconds),
            }
            _atomic_write(_commit_path(target_type, target_id, commit_id), record)
            _write_head(target_type, target_id, commit_id)

            if amend_prev and amend_prev.get("id") != commit_id:
                try:
                    _commit_path(target_type, target_id, amend_prev["id"]).unlink()
                except OSError:
                    pass

            if state.get("_log"):
                state["_log"]("version", "INFO", f"{target_type}/{target_id}: {message} ({commit_id})")
            return record

    def log(target_type: str, target_id: str, limit: int = 50) -> list:
        with _LOCK:
            items = []
            commit_id = _read_head_id(target_type, target_id)
            seen = set()
            while commit_id and commit_id not in seen and len(items) < limit:
                seen.add(commit_id)
                rec = _read_commit(target_type, target_id, commit_id)
                if not rec:
                    break
                items.append(rec)
                commit_id = rec.get("parent")
            return items

    def get_commit(target_type: str, target_id: str, commit_id: str) -> Optional[dict]:
        if not re.fullmatch(r"[0-9a-f]{6,40}", commit_id or ""):
            return None
        with _LOCK:
            rec = _read_commit(target_type, target_id, commit_id)
            if not rec:
                return None
            try:
                data = _read_object(rec["blob"])
            except Exception:
                return None
            return {"commit": rec, "data": data}

    def diff(target_type: str, target_id: str, from_id: Optional[str] = None,
             to_id: Optional[str] = None) -> dict:
        """对比两个提交（to_id 为空表示当前 HEAD；from_id 为空表示空状态）"""
        with _LOCK:
            head_id = _read_head_id(target_type, target_id)
            to_rec = _read_commit(target_type, target_id, to_id or head_id) if (to_id or head_id) else None
            from_rec = _read_commit(target_type, target_id, from_id) if from_id else None
            if (to_id or head_id) and not to_rec:
                raise ValueError("目标提交不存在")
            if from_id and not from_rec:
                raise ValueError("起始提交不存在")

            data_from = _read_object(from_rec["blob"]) if from_rec else {}
            data_to = _read_object(to_rec["blob"]) if to_rec else {}

        text_from = _as_text(target_type, data_from)
        text_to = _as_text(target_type, data_to)
        lines = list(difflib.unified_diff(
            text_from.splitlines(),
            text_to.splitlines(),
            fromfile=from_rec["id"] if from_rec else "(空)",
            tofile=to_rec["id"] if to_rec else "(空)",
            lineterm="",
        ))
        added = sum(1 for ln in lines if ln.startswith("+") and not ln.startswith("+++"))
        removed = sum(1 for ln in lines if ln.startswith("-") and not ln.startswith("---"))

        return {
            "from": from_rec["id"] if from_rec else None,
            "to": to_rec["id"] if to_rec else None,
            "unified": "\n".join(lines),
            "changes": _meta_changes(target_type, data_from, data_to),
            "added": added,
            "removed": removed,
        }

    return SimpleNamespace(
        head=head,
        commit=commit,
        log=log,
        get_commit=get_commit,
        diff=diff,
        _state=state,
    )
