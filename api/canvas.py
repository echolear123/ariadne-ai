"""画布与单卡片 AI API"""

from flask import Blueprint, jsonify, request

import services.canvas_store as canvas_store
from core.model_router import resolve_route
from plugins.canvas_md.ai import run_card_ai

bp = Blueprint("canvas", __name__)


@bp.route("/api/canvases", methods=["GET"])
def list_canvases():
    return jsonify(canvas_store.list_canvases())


@bp.route("/api/canvas/<canvas_id>", methods=["GET"])
def get_canvas(canvas_id):
    data = canvas_store.load_canvas(canvas_id)
    return jsonify(data or canvas_store.empty_canvas(canvas_id))


@bp.route("/api/canvas", methods=["POST"])
def create_canvas():
    data = request.get_json(silent=True) or {}
    canvas_data = canvas_store.create_canvas(data.get("title", "新画布"))
    return jsonify(canvas_data)


@bp.route("/api/canvas/<canvas_id>", methods=["PUT"])
def update_canvas(canvas_id):
    data = request.get_json(silent=True)
    if not data:
        return jsonify({"error": "无效数据"}), 400
    data["id"] = canvas_id
    if not data.get("created_at"):
        existing = canvas_store.load_canvas(canvas_id)
        if existing and existing.get("created_at"):
            data["created_at"] = existing["created_at"]
        else:
            data.pop("created_at", None)
    canvas_store.save_canvas(data)
    return jsonify({"ok": True, "canvas_id": canvas_id})


@bp.route("/api/canvas/<canvas_id>", methods=["DELETE"])
def delete_canvas_api(canvas_id):
    canvas_store.delete_canvas(canvas_id)
    return jsonify({"ok": True})


@bp.route("/api/canvas/<canvas_id>/card/<node_id>/ai", methods=["POST"])
def canvas_card_ai(canvas_id, node_id):
    """对单张卡片执行 AI 提问或改写，返回 Markdown 结果（不直接改画布）"""
    data = request.get_json(silent=True) or {}
    action = (data.get("action") or "ask").strip()
    instruction = (data.get("instruction") or "").strip()

    canvas = canvas_store.load_canvas(canvas_id)
    if canvas is None:
        return jsonify({"error": "画布不存在"}), 404
    node = next((n for n in canvas.get("nodes", []) if n.get("id") == node_id), None)
    if node is None:
        return jsonify({"error": "卡片不存在"}), 404

    try:
        llm_client, llm_model, _route = resolve_route(instruction or "", task_type="chat")
        result = run_card_ai(
            llm_client, llm_model, canvas, node, action, instruction
        )
    except ValueError as e:
        return jsonify({"error": str(e)}), 400
    except Exception as e:
        return jsonify({"error": f"AI 调用失败: {e}"}), 502

    return jsonify({
        "canvas_id": canvas_id,
        "node_id": node_id,
        "action": action,
        "title": (node.get("data") or {}).get("title", ""),
        "content": result,
    })
