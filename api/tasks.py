"""优先级任务提醒 API - 轻量 JSON 文件存储"""

import json
import os
import secrets
import threading
from datetime import datetime
from pathlib import Path

from flask import Blueprint, jsonify, request

import config

bp = Blueprint("tasks", __name__)

DATA_FILE = Path(config.TASKS_FILE)
_LOCK = threading.RLock()
VALID_PRIORITIES = {"urgent", "high", "medium", "low"}


def _load() -> list:
    with _LOCK:
        if not DATA_FILE.exists():
            return []
        try:
            data = json.loads(DATA_FILE.read_text(encoding="utf-8"))
            return data if isinstance(data, list) else []
        except Exception:
            return []


def _save(items: list):
    with _LOCK:
        DATA_FILE.parent.mkdir(parents=True, exist_ok=True)
        tmp = DATA_FILE.with_name(f".{DATA_FILE.name}.{secrets.token_hex(4)}.tmp")
        tmp.write_text(json.dumps(items, ensure_ascii=False, indent=2), encoding="utf-8")
        os.replace(tmp, DATA_FILE)


def _clean_priority(value, default="medium"):
    value = str(value or "").strip().lower()
    return value if value in VALID_PRIORITIES else default


def _clean_due(value):
    if value in (None, ""):
        return None
    return str(value).strip()


@bp.route("/api/tasks", methods=["GET"])
def list_tasks():
    return jsonify(_load())


@bp.route("/api/tasks", methods=["POST"])
def create_task():
    data = request.get_json(silent=True) or {}
    title = str(data.get("title") or "").strip()
    if not title:
        return jsonify({"error": "任务内容不能为空"}), 400
    task = {
        "id": secrets.token_hex(4),
        "title": title,
        "priority": _clean_priority(data.get("priority")),
        "due_at": _clean_due(data.get("due_at")),
        "done": bool(data.get("done", False)),
        "created_at": datetime.now().isoformat(timespec="seconds"),
    }
    items = _load()
    items.insert(0, task)
    _save(items)
    return jsonify(task), 201


@bp.route("/api/tasks/<task_id>", methods=["PATCH"])
def update_task(task_id):
    patch = request.get_json(silent=True) or {}
    items = _load()
    target = next((it for it in items if it.get("id") == task_id), None)
    if target is None:
        return jsonify({"error": "任务不存在"}), 404

    if "title" in patch:
        title = str(patch.get("title") or "").strip()
        if not title:
            return jsonify({"error": "任务内容不能为空"}), 400
        target["title"] = title
    if "priority" in patch:
        target["priority"] = _clean_priority(patch.get("priority"), target.get("priority", "medium"))
    if "due_at" in patch:
        target["due_at"] = _clean_due(patch.get("due_at"))
    if "done" in patch:
        target["done"] = bool(patch.get("done"))

    _save(items)
    return jsonify(target)


@bp.route("/api/tasks/<task_id>", methods=["DELETE"])
def delete_task(task_id):
    items = _load()
    remaining = [it for it in items if it.get("id") != task_id]
    if len(remaining) == len(items):
        return jsonify({"error": "任务不存在"}), 404
    _save(remaining)
    return jsonify({"ok": True})
