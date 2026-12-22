"""动态配置管理与多模型路由回归测试"""

from types import SimpleNamespace

import api.settings as settings_api
import app as app_module
import core.model_router as model_router
from services.config_manager import ConfigManager


def test_config_manager_mask_and_preserve_secret(tmp_path):
    mgr = ConfigManager(tmp_path / "settings.json")
    data = mgr.get(mask_secrets=True)
    assert "providers" in data and "agents" in data
    masked = data["providers"]["cloud_default"]["api_key"]
    assert "****" in masked
    assert data["providers"]["local_ollama"]["api_key"] == "ollama"

    # 前端回传脱敏 Key 不应覆盖真实 Key
    real_key = mgr.get(mask_secrets=False)["providers"]["cloud_default"]["api_key"]
    data["providers"]["cloud_default"]["model"] = "new-model"
    mgr.update(data)
    after = mgr.get(mask_secrets=False)
    assert after["providers"]["cloud_default"]["api_key"] == real_key
    assert after["providers"]["cloud_default"]["model"] == "new-model"

    # 重载后依然保留
    mgr2 = ConfigManager(tmp_path / "settings.json")
    assert mgr2.get(mask_secrets=False)["providers"]["cloud_default"]["model"] == "new-model"


def _make_cfg():
    return {
        "providers": {
            "cloud_default": {"name": "Cloud", "base_url": "https://cloud/v1", "api_key": "sk-real", "model": "cloud-model", "is_local": False},
            "local_ollama": {"name": "Local", "base_url": "http://localhost:11434/v1", "api_key": "ollama", "model": "qwen", "is_local": True},
        },
        "routing": {
            "default_provider": "cloud_default",
            "privacy_provider": "local_ollama",
            "lightweight_provider": "local_ollama",
            "auto_detect_sensitive": True,
        },
        "rag": {"top_k": 5, "match_threshold": 0.3, "enable_fast_memory": True},
        "agents": [
            {"id": "general", "name": "通用", "provider": "cloud_default", "system_prompt": "p1", "tools": []},
            {"id": "local_agent", "name": "本地", "provider": "local_ollama", "system_prompt": "p2", "tools": []},
        ],
    }


def _fake_manager(cfg):
    return SimpleNamespace(get=lambda mask_secrets=False: cfg)


def test_model_router_agent_and_task_type(monkeypatch):
    cfg = _make_cfg()
    monkeypatch.setattr(model_router, "config_manager", _fake_manager(cfg))

    _client, model, meta = model_router.resolve_route("普通问题", agent_id="general")
    assert meta["provider_id"] == "cloud_default" and meta["is_local"] is False
    assert meta["reason"] == "agent:general" and model == "cloud-model"

    _client, model, meta = model_router.resolve_route("普通问题", agent_id="local_agent")
    assert meta["provider_id"] == "local_ollama" and meta["is_local"] is True

    _client, model, meta = model_router.resolve_route("生成标题", task_type="title")
    assert meta["provider_id"] == "local_ollama" and meta["reason"] == "lightweight"


def test_model_router_privacy_guard(monkeypatch):
    cfg = _make_cfg()
    monkeypatch.setattr(model_router, "config_manager", _fake_manager(cfg))

    _client, _model, meta = model_router.resolve_route("帮我看看 sk-abcdefghijklmnopqrstuvwx 这个 key")
    assert meta["provider_id"] == "local_ollama" and meta["reason"] == "privacy_guard"

    _client, _model, meta = model_router.resolve_route("普通问题", force_local=True)
    assert meta["provider_id"] == "local_ollama" and meta["reason"] == "force_local"

    # 关闭自动检测后不再因敏感内容切本地
    cfg["routing"]["auto_detect_sensitive"] = False
    _client, _model, meta = model_router.resolve_route("sk-abcdefghijklmnopqrstuvwx")
    assert meta["provider_id"] == "cloud_default"


def test_settings_api(tmp_path, monkeypatch):
    mgr = ConfigManager(tmp_path / "settings.json")
    monkeypatch.setattr(settings_api, "config_manager", mgr)
    client = app_module.app.test_client()

    res = client.get("/api/settings")
    assert res.status_code == 200
    body = res.get_json()
    assert "****" in body["providers"]["cloud_default"]["api_key"]

    body["providers"]["cloud_default"]["model"] = "changed-model"
    res = client.put("/api/settings", json=body)
    assert res.status_code == 200
    assert res.get_json()["providers"]["cloud_default"]["model"] == "changed-model"
    assert mgr.get(mask_secrets=False)["providers"]["cloud_default"]["model"] == "changed-model"

    res = client.post("/api/settings/test-provider", json={"base_url": "", "model": ""})
    assert res.status_code == 400 and res.get_json()["ok"] is False
