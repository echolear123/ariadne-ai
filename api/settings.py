"""系统设置 API - 动态配置读取/保存 + 供应商连通性测试"""

from flask import Blueprint, jsonify, request
from openai import OpenAI

from services.config_manager import config_manager

bp = Blueprint("settings", __name__)


@bp.route("/api/settings", methods=["GET"])
def get_settings():
    return jsonify(config_manager.get(mask_secrets=True))


@bp.route("/api/settings", methods=["PUT"])
def save_settings():
    data = request.get_json(silent=True) or {}
    if not isinstance(data, dict):
        return jsonify({"error": "无效配置"}), 400
    return jsonify(config_manager.update(data))


@bp.route("/api/settings/test-provider", methods=["POST"])
def test_provider():
    p = dict(request.get_json(silent=True) or {})
    provider_id = p.get("id") or p.get("provider_id")
    base_url = (p.get("base_url") or "").strip()
    model = (p.get("model") or "").strip()
    api_key = p.get("api_key") or "ollama"

    # 前端可能传回脱敏后的 Key，此时从配置中取真实 Key
    if "****" in str(api_key) or not api_key:
        cfg = config_manager.get(mask_secrets=False)
        providers = cfg.get("providers", {})
        real = providers.get(provider_id)
        if real is None:
            real = next((item for item in providers.values()
                         if item.get("base_url") == base_url and item.get("model") == model), None)
        if real:
            api_key = real.get("api_key") or "ollama"

    if not base_url or not model:
        return jsonify({"ok": False, "msg": "base_url 与 model 不能为空"}), 400

    try:
        client = OpenAI(base_url=base_url, api_key=api_key or "ollama", timeout=8, max_retries=0)
        client.chat.completions.create(
            model=model,
            messages=[{"role": "user", "content": "ping"}],
            max_tokens=5,
        )
        return jsonify({"ok": True, "msg": "连接成功"})
    except Exception as e:
        return jsonify({"ok": False, "msg": str(e)}), 400
