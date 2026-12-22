"""画布存储层 - 统一的画布读写入口

Web API 与 canvas_md 插件共用同一份文件读写逻辑，避免多套实现导致字段/时间戳不一致。
"""

import json
import os
import secrets
import threading
import uuid
from datetime import datetime
from pathlib import Path
from typing import Optional

import config
from services.version_store import create_version_store

CANVASES_DIR = Path(config.CANVASES_DIR)
CANVASES_DIR.mkdir(parents=True, exist_ok=True)

# 画布版本引擎实例（测试中可替换为临时目录或 None）
VERSION_STORE = create_version_store(config.VERSIONS_DIR)

# 画布级读改写锁：插件与 API 的单次操作在锁内完成
LOCK = threading.RLock()


def _now() -> str:
    return datetime.now().isoformat(timespec="seconds")


def _normalize(data: dict, canvas_id: str) -> dict:
    data.setdefault("id", canvas_id)
    data.setdefault("title", canvas_id)
    data.setdefault("nodes", [])
    data.setdefault("edges", [])
    data.setdefault("drawings", [])
    data.setdefault("created_at", _now())
    data.setdefault("updated_at", data["created_at"])
    for node in data["nodes"]:
        node.setdefault("type", "markdown")
    return data


def _atomic_write(path: Path, data: dict) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    tmp = path.with_name(f".{path.name}.{secrets.token_hex(4)}.tmp")
    tmp.write_text(json.dumps(data, ensure_ascii=False, indent=2), encoding="utf-8")
    os.replace(tmp, path)


def load_canvas(canvas_id: str) -> Optional[dict]:
    """读取画布；不存在或损坏返回 None"""
    path = CANVASES_DIR / f"{canvas_id}.json"
    if not path.is_file():
        return None
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
    except Exception:
        return None
    if not isinstance(data, dict):
        return None
    return _normalize(data, canvas_id)


def empty_canvas(canvas_id: str) -> dict:
    now = _now()
    return _normalize({
        "id": canvas_id,
        "title": canvas_id,
        "nodes": [],
        "edges": [],
        "drawings": [],
        "created_at": now,
        "updated_at": now,
    }, canvas_id)


def save_canvas(data: dict, *, message: Optional[str] = "自动保存",
                coalesce_seconds: int = 120) -> dict:
    """写入画布，自动维护 created_at / updated_at，并写入版本快照

    message=None 时不记录版本；连续自动保存按 coalesce_seconds 合并为一次提交。
    """
    with LOCK:
        canvas_id = data.get("id")
        if not canvas_id:
            raise ValueError("画布缺少 id")
        normalized = _normalize(dict(data), canvas_id)
        normalized["updated_at"] = _now()
        _atomic_write(CANVASES_DIR / f"{canvas_id}.json", normalized)
        if message is not None and VERSION_STORE is not None:
            try:
                VERSION_STORE.commit(
                    "canvas", canvas_id, normalized,
                    message=message, coalesce_seconds=coalesce_seconds,
                )
            except Exception:
                pass
        return normalized


def create_canvas(title: str = "新画布") -> dict:
    canvas_id = f"canvas_{uuid.uuid4().hex[:10]}"
    now = _now()
    data = _normalize({
        "id": canvas_id,
        "title": title or "新画布",
        "nodes": [],
        "edges": [],
        "drawings": [],
        "created_at": now,
        "updated_at": now,
    }, canvas_id)
    save_canvas(data, message="创建画布", coalesce_seconds=0)
    return data


def delete_canvas(canvas_id: str) -> bool:
    with LOCK:
        path = CANVASES_DIR / f"{canvas_id}.json"
        if not path.exists():
            return False
        path.unlink()
        return True


def list_canvases() -> list:
    files = sorted(CANVASES_DIR.glob("*.json"), key=lambda f: f.stat().st_mtime, reverse=True)
    result = []
    for f in files:
        try:
            data = json.loads(f.read_text(encoding="utf-8"))
            result.append({
                "id": data.get("id", f.stem),
                "title": data.get("title", ""),
                "node_count": len(data.get("nodes", [])),
                "updated_at": data.get("updated_at", ""),
            })
        except Exception:
            continue
    return result
