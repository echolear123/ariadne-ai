"""插件 / 管理 / 向量库 API"""

from flask import Blueprint, jsonify, request

from api.deps import get_agent

bp = Blueprint("system", __name__)


# ============================================================
# 插件
# ============================================================

@bp.route("/api/plugins", methods=["GET"])
def list_plugins():
    return jsonify(get_agent().plugin_loader.list_plugins())


@bp.route("/api/plugins/<plugin_name>/<tool_name>", methods=["POST"])
def call_plugin_tool(plugin_name, tool_name):
    ag = get_agent()
    data = request.get_json(silent=True) or {}
    result = ag.plugin_loader.mcp_call_tool(f"{plugin_name}.{tool_name}", data)
    return jsonify(result)


# ============================================================
# 管理
# ============================================================

@bp.route("/api/correct", methods=["POST"])
def correct():
    data = request.get_json(silent=True) or {}
    get_agent().correct(data["keyword"], data["content"])
    return jsonify({"status": "ok"})


@bp.route("/api/reload", methods=["POST"])
def reload_skills():
    get_agent().reload_skills()
    return jsonify({"status": "ok"})


@bp.route("/api/audit", methods=["GET"])
def audit():
    return jsonify({"logs": get_agent().audit_report(limit=50)})


@bp.route("/api/index", methods=["POST"])
def index_docs():
    get_agent().index_source_documents()
    return jsonify({"status": "ok"})


# ============================================================
# 向量库管理
# ============================================================

@bp.route("/api/vector-entries", methods=["GET"])
def list_vector_entries():
    ag = get_agent()
    source = request.args.get("source", "")
    entries = ag.vector_store.list_entries(source_filter=source if source else None)
    return jsonify({"total": len(entries), "entries": entries})


@bp.route("/api/vector-entry/<path:doc_id>", methods=["DELETE"])
def delete_vector_entry(doc_id):
    ag = get_agent()
    if ag.vector_store.delete_entry(doc_id):
        return jsonify({"ok": True, "id": doc_id})
    return jsonify({"ok": False, "error": "条目不存在"}), 404


@bp.route("/api/vector-stats", methods=["GET"])
def vector_stats():
    ag = get_agent()
    sources = {}
    for meta in ag.vector_store._state["_text_store"].values():
        src = meta.get("source", "(unknown)")
        sources[src] = sources.get(src, 0) + 1
    return jsonify({
        "total_entries": ag.vector_store.count(),
        "total_sources": len(sources),
        "sources": sources,
    })


@bp.route("/api/vector-optimize", methods=["POST"])
def vector_optimize():
    ag = get_agent()
    try:
        ag.vector_store._state["_collection"].optimize()
        return jsonify({"ok": True, "message": "索引已重建"})
    except Exception as e:
        return jsonify({"ok": False, "error": str(e)}), 500
