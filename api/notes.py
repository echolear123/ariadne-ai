"""个人笔记 API"""

from flask import Blueprint, jsonify, request

from api.deps import get_agent

bp = Blueprint("notes", __name__)


def _note_payload(data: dict):
    tags = data.get("tags") or []
    if isinstance(tags, str):
        tags = [t.strip() for t in tags.replace("，", ",").split(",") if t.strip()]
    refs = data.get("source_refs") or []
    if isinstance(refs, str):
        refs = [refs]
    return {
        "title": (data.get("title") or "").strip(),
        "content": data.get("content") or "",
        "tags": [str(t).strip() for t in tags if str(t).strip()],
        "source_refs": [str(r).strip() for r in refs if str(r).strip()],
        "folder": (data.get("folder") or "").strip(),
    }


@bp.route("/api/notes", methods=["GET"])
def list_notes_api():
    """列出个人笔记，可按关键词/标签/目录过滤"""
    ag = get_agent()
    return jsonify(ag.notes.list(
        query=request.args.get("q", "").strip(),
        tag=request.args.get("tag", "").strip(),
        folder=request.args.get("folder", "").strip(),
    ))


@bp.route("/api/notes/search", methods=["GET"])
def search_notes_api():
    """全文 + 语义混合搜索"""
    ag = get_agent()
    query = request.args.get("q", "").strip()
    tag = request.args.get("tag", "").strip()
    limit = request.args.get("limit", 20, type=int)
    return jsonify(ag.notes.search(query, tag=tag, limit=max(1, min(limit, 50))))


@bp.route("/api/notes/tags", methods=["GET"])
def list_note_tags_api():
    """笔记标签及数量，用于侧边栏筛选"""
    return jsonify(get_agent().notes.tags())


@bp.route("/api/notes", methods=["POST"])
def create_note_api():
    """创建一篇 Markdown 笔记并增量索引"""
    ag = get_agent()
    data = request.get_json(silent=True) or {}
    payload = _note_payload(data)
    if not payload["title"] and not payload["content"]:
        return jsonify({"error": "标题和内容不能同时为空"}), 400
    note = ag.notes.create(
        payload["title"], payload["content"],
        tags=payload["tags"], source_refs=payload["source_refs"],
        folder=payload["folder"]
    )
    return jsonify(note), 201


@bp.route("/api/notes/<note_id>", methods=["GET"])
def get_note_api(note_id):
    note = get_agent().notes.get(note_id)
    if not note:
        return jsonify({"error": "笔记不存在"}), 404
    return jsonify(note)


@bp.route("/api/notes/<note_id>", methods=["PUT"])
def update_note_api(note_id):
    ag = get_agent()
    data = request.get_json(silent=True) or {}
    payload = _note_payload(data)
    note = ag.notes.update(
        note_id,
        title=payload["title"] if "title" in data else None,
        content=payload["content"] if "content" in data else None,
        tags=payload["tags"] if "tags" in data else None,
        source_refs=payload["source_refs"] if "source_refs" in data else None,
        folder=payload["folder"] if "folder" in data else None,
        create_history=not bool(data.get("autosave")),
        reindex=not bool(data.get("autosave")),
    )
    if not note:
        return jsonify({"error": "笔记不存在"}), 404
    return jsonify(note)


@bp.route("/api/notes/<note_id>/versions", methods=["GET"])
def list_note_versions_api(note_id):
    return jsonify(get_agent().notes.versions(note_id))


@bp.route("/api/notes/<note_id>/versions/<version>", methods=["GET"])
def get_note_version_api(note_id, version):
    result = get_agent().notes.version(note_id, version)
    if not result:
        return jsonify({"error": "版本不存在"}), 404
    return jsonify(result)


@bp.route("/api/notes/<note_id>/restore", methods=["POST"])
def restore_note_version_api(note_id):
    data = request.get_json(silent=True) or {}
    version = (data.get("version") or "").strip()
    if not version:
        return jsonify({"error": "缺少版本号"}), 400
    note = get_agent().notes.restore(note_id, version)
    if not note:
        return jsonify({"error": "版本不存在或笔记已删除"}), 404
    return jsonify(note)


@bp.route("/api/notes/<note_id>/related", methods=["GET"])
def related_notes_api(note_id):
    """相关笔记与反向链接"""
    limit = request.args.get("limit", 5, type=int)
    return jsonify(get_agent().notes.related(note_id, limit=max(1, min(limit, 20))))


@bp.route("/api/notes/<note_id>", methods=["DELETE"])
def delete_note_api(note_id):
    ag = get_agent()
    if not ag.notes.delete(note_id):
        return jsonify({"error": "笔记不存在"}), 404
    return jsonify({"status": "ok"})


@bp.route("/api/notes/from-answer", methods=["POST"])
def save_answer_note_api():
    """把一轮问答保存为个人笔记"""
    ag = get_agent()
    data = request.get_json(silent=True) or {}
    question = (data.get("question") or "").strip()
    answer = (data.get("answer") or "").strip()
    if not answer:
        return jsonify({"error": "回答内容为空"}), 400
    note = ag.notes.save_answer(question, answer)
    return jsonify(note), 201


@bp.route("/api/notes/reindex", methods=["POST"])
def reindex_notes_api():
    """增量同步 notes/ 目录下的全部 Markdown 笔记"""
    return jsonify(get_agent().notes.sync_index(force=False))
