"""隔离控制台 API - SSE 输出流 + 输入转发"""

import json
import queue

from flask import Blueprint, Response, jsonify, request, stream_with_context

from services.sandbox_terminal import SandboxUnavailable, sandbox

bp = Blueprint("terminal", __name__)


@bp.route("/api/terminal/status", methods=["GET"])
def terminal_status():
    return jsonify(sandbox.status())


@bp.route("/api/terminal/stream", methods=["GET"])
def terminal_stream():
    """SSE: 输出历史 + 实时终端输出"""

    def generate():
        try:
            sandbox.ensure_started()
        except SandboxUnavailable as e:
            payload = json.dumps({"message": str(e)}, ensure_ascii=False)
            yield f"event: error\ndata: {payload}\n\n"
            yield "event: done\ndata: {}\n\n"
            return

        q = sandbox.subscribe()
        try:
            history = sandbox.read_recent_output(lines=200)
            if history:
                yield f"event: history\ndata: {json.dumps({'text': history}, ensure_ascii=False)}\n\n"
            yield "event: ready\ndata: {}\n\n"
            while True:
                try:
                    chunk = q.get(timeout=15)
                except queue.Empty:
                    yield ": ping\n\n"
                    continue
                if chunk is None:
                    break
                yield f"event: output\ndata: {json.dumps({'text': chunk}, ensure_ascii=False)}\n\n"
        finally:
            sandbox.unsubscribe(q)

    return Response(
        stream_with_context(generate()),
        mimetype="text/event-stream",
        headers={
            "Cache-Control": "no-cache",
            "X-Accel-Buffering": "no",
        },
    )


@bp.route("/api/terminal/input", methods=["POST"])
def terminal_input():
    data = request.get_json(silent=True) or {}
    payload = data.get("data")
    if not isinstance(payload, str):
        return jsonify({"error": "缺少 data 字符串"}), 400
    try:
        sandbox.write(payload)
    except SandboxUnavailable as e:
        return jsonify({"error": str(e)}), 503
    return jsonify({"ok": True})
