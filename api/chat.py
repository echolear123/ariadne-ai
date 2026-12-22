"""会话管理 + 对话 SSE API"""

import json
import queue
import threading

from flask import Blueprint, Response, jsonify, request, stream_with_context

from api.deps import get_agent
from core.model_router import resolve_route

bp = Blueprint("chat", __name__)


# ============================================================
# 会话管理
# ============================================================

@bp.route("/api/conversations", methods=["GET"])
def list_conversations():
    user_id = request.headers.get("X-User-Id", "default")
    return jsonify(get_agent().session.list_conversations(user_id))


@bp.route("/api/conversation/<conversation_id>", methods=["GET"])
def get_conversation(conversation_id):
    user_id = request.headers.get("X-User-Id", "default")
    data = get_agent().session.get_conversation(user_id, conversation_id)
    if not data:
        return jsonify({"error": "会话不存在"}), 404
    return jsonify(data)


@bp.route("/api/conversation/<conversation_id>", methods=["DELETE"])
def delete_conversation(conversation_id):
    user_id = request.headers.get("X-User-Id", "default")
    ok = get_agent().session.delete_conversation(user_id, conversation_id)
    return jsonify({"ok": ok})


# ============================================================
# 对话核心 (SSE 流式)
# ============================================================

_DONE = object()


@bp.route("/api/chat", methods=["POST"])
def chat():
    data = request.get_json(silent=True) or {}
    query = (data.get("message") or "").strip()
    user_id = data.get("user_id") or request.headers.get("X-User-Id", "default")
    conversation_id = data.get("conversation_id", None)
    if not query:
        return jsonify({"error": "消息不能为空"}), 400

    raw_refs = data.get("references") or []
    references = [
        {"type": str(r.get("type", "")).strip(), "id": str(r.get("id", "")).strip()}
        for r in raw_refs
        if isinstance(r, dict) and r.get("type") in ("doc", "note") and str(r.get("id", "")).strip()
    ][:8]

    agent_id = str(data.get("agent_id") or "general").strip() or "general"
    force_local = bool(data.get("force_local", False))

    try:
        route_client, route_model, route_meta = resolve_route(
            query, agent_id=agent_id, force_local=force_local
        )
        public_route = {k: v for k, v in route_meta.items() if k != "agent"}
    except Exception as e:
        route_client = route_model = route_meta = None
        public_route = {"error": str(e), "agent_id": agent_id}

    def generate():
        ag = get_agent()
        events = queue.Queue()
        result = {"answer": None, "meta": None, "error": None,
                  "conversation_id": conversation_id}

        yield f"event: route\ndata: {json.dumps(public_route, ensure_ascii=False)}\n\n"

        def on_token(token: str):
            events.put(("token", token))

        def _run():
            try:
                # conversation_id=None 表示前端要新建会话 → force_new
                info = ag.session.start(
                    user_id=user_id, conversation_id=conversation_id,
                    force_new=(conversation_id is None)
                )
                cid = info["conversation_id"]
                result["conversation_id"] = cid
                result["answer"], result["meta"] = ag.router.route(
                    query, on_token=on_token, conversation_id=cid,
                    references=references,
                    agent_id=agent_id, force_local=force_local,
                    llm_client=route_client, llm_model=route_model,
                    route_meta=route_meta,
                )
            except Exception as e:
                result["error"] = str(e)
            finally:
                events.put(_DONE)

        threading.Thread(target=_run, daemon=True).start()

        while True:
            item = events.get()
            if item is _DONE:
                break
            yield f"event: token\ndata: {json.dumps({'text': item[1]})}\n\n"

        if result["error"]:
            yield f"event: error\ndata: {json.dumps({'message': result['error']})}\n\n"
            yield "event: done\ndata: {}\n\n"
            return

        answer, meta = result["answer"], result["meta"]
        cid = result.get("conversation_id")
        yield f"event: done\ndata: {json.dumps({'debug': meta.get('debug', []), 'conversation_id': cid})}\n\n"

        threading.Thread(
            target=ag.reviewer.review,
            args=(query, answer, meta),
            daemon=True
        ).start()

    return Response(
        stream_with_context(generate()),
        mimetype="text/event-stream",
        headers={
            "Cache-Control": "no-cache",
            "X-Accel-Buffering": "no",
            "Access-Control-Allow-Origin": "*",
        }
    )
