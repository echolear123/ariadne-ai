"""统一版本 API - 笔记与画布共用类 Git 版本历史"""

from flask import Blueprint, jsonify, request

import services.canvas_store as canvas_store
from api.deps import get_agent

bp = Blueprint("versions", __name__)

VALID_TYPES = {"note", "canvas"}


def _invalid_type():
    return jsonify({"error": "不支持的版本类型"}), 400


@bp.route("/api/versions/<target_type>/<target_id>", methods=["GET"])
def list_versions(target_type, target_id):
    if target_type not in VALID_TYPES:
        return _invalid_type()
    ag = get_agent()
    limit = request.args.get("limit", 60, type=int)
    commits = ag.versions.log(target_type, target_id, limit=max(1, min(limit, 200)))
    head = ag.versions.head(target_type, target_id)
    return jsonify({
        "target": {"type": target_type, "id": target_id},
        "head": head["id"] if head else None,
        "commits": commits,
    })


@bp.route("/api/versions/<target_type>/<target_id>/commits/<commit_id>", methods=["GET"])
def get_version_snapshot(target_type, target_id, commit_id):
    if target_type not in VALID_TYPES:
        return _invalid_type()
    snapshot = get_agent().versions.get_commit(target_type, target_id, commit_id)
    if not snapshot:
        return jsonify({"error": "版本不存在"}), 404
    return jsonify(snapshot)


@bp.route("/api/versions/<target_type>/<target_id>/diff", methods=["GET"])
def diff_versions(target_type, target_id):
    if target_type not in VALID_TYPES:
        return _invalid_type()
    from_id = request.args.get("from") or None
    to_id = request.args.get("to") or None
    try:
        result = get_agent().versions.diff(target_type, target_id, from_id, to_id)
    except ValueError as e:
        return jsonify({"error": str(e)}), 404
    return jsonify(result)


@bp.route("/api/versions/<target_type>/<target_id>/commit", methods=["POST"])
def create_version_snapshot(target_type, target_id):
    """对当前内容手动打一个快照"""
    if target_type not in VALID_TYPES:
        return _invalid_type()
    ag = get_agent()
    data = request.get_json(silent=True) or {}
    message = (data.get("message") or "手动快照").strip()

    if target_type == "note":
        note = ag.notes.get(target_id)
        if not note:
            return jsonify({"error": "笔记不存在"}), 404
        payload = {
            "title": note["title"],
            "content": note.get("content", ""),
            "tags": note.get("tags", []),
            "source_refs": note.get("source_refs", []),
            "folder": note.get("folder", ""),
        }
    else:
        canvas = canvas_store.load_canvas(target_id)
        if canvas is None:
            return jsonify({"error": "画布不存在"}), 404
        payload = canvas

    commit = ag.versions.commit(target_type, target_id, payload, message=message)
    return jsonify({"ok": True, "commit": commit})


@bp.route("/api/versions/<target_type>/<target_id>/rollback", methods=["POST"])
def rollback_version(target_type, target_id):
    if target_type not in VALID_TYPES:
        return _invalid_type()
    ag = get_agent()
    data = request.get_json(silent=True) or {}
    commit_id = (data.get("commit_id") or "").strip()
    if not commit_id:
        return jsonify({"error": "缺少 commit_id"}), 400

    snapshot = ag.versions.get_commit(target_type, target_id, commit_id)
    if not snapshot:
        return jsonify({"error": "版本不存在"}), 404
    content = snapshot["data"]
    message = f"回滚到 {commit_id}"

    if target_type == "note":
        note = ag.notes.get(target_id)
        if not note:
            return jsonify({"error": "笔记不存在"}), 404
        updated = ag.notes.update(
            target_id,
            title=content.get("title", note["title"]),
            content=content.get("content", ""),
            tags=content.get("tags") or [],
            source_refs=content.get("source_refs") or [],
            folder=content.get("folder", note.get("folder", "")),
            create_history=True,
            reindex=True,
            commit_message=message,
        )
        if not updated:
            return jsonify({"error": "回滚失败"}), 500
        head = ag.versions.head(target_type, target_id)
        return jsonify({"ok": True, "commit": head, "note": updated})

    canvas = canvas_store.load_canvas(target_id)
    if canvas is None:
        return jsonify({"error": "画布不存在"}), 404
    restored = dict(canvas)
    for key in ("title", "nodes", "edges", "drawings"):
        if key in content:
            restored[key] = content[key]
    restored["id"] = target_id
    saved = canvas_store.save_canvas(restored, message=message, coalesce_seconds=0)
    head = ag.versions.head(target_type, target_id)
    return jsonify({"ok": True, "commit": head, "canvas": saved})
