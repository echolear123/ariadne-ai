"""动态配置管理器 - 运行时热更新

优先级: data/settings.json > config.py 默认值
更新后新请求立即生效，无需重启服务。
"""

import copy
import json
import os
import secrets
import threading
from pathlib import Path

import config

SETTINGS_PATH = Path(config.SETTINGS_FILE)


def _default_settings() -> dict:
    return {
        "providers": {
            "cloud_default": {
                "name": "云端大模型 (SiliconFlow)",
                "base_url": config.LLM_BASE_URL,
                "api_key": config.LLM_API_KEY,
                "model": config.LLM_MODEL,
                "is_local": False,
            },
            "local_ollama": {
                "name": "本地隐私模型 (Ollama)",
                "base_url": config.OLLAMA_BASE_URL,
                "api_key": "ollama",
                "model": config.OLLAMA_MODEL,
                "is_local": True,
            },
        },
        "routing": {
            "default_provider": "cloud_default",
            "privacy_provider": "local_ollama",
            "lightweight_provider": "local_ollama",
            "auto_detect_sensitive": True,
        },
        "rag": {
            "top_k": config.DEFAULT_TOP_K,
            "match_threshold": config.MATCH_THRESHOLD,
            "enable_fast_memory": True,
        },
        "agents": [
            {
                "id": "general",
                "name": "通用助手",
                "provider": "cloud_default",
                "system_prompt": "你是 Ariadne AI 知识助手。",
                "tools": ["rag", "notes"],
            },
            {
                "id": "privacy",
                "name": "隐私本地专家",
                "provider": "local_ollama",
                "system_prompt": "仅基于本地资料严谨作答。",
                "tools": ["rag", "notes"],
            },
            {
                "id": "devops",
                "name": "运维排错专家",
                "provider": "cloud_default",
                "system_prompt": "擅长 Linux/Docker 排错。",
                "tools": ["terminal", "rag"],
            },
        ],
    }


def _deep_merge(base, override):
    """默认配置兜底：读取旧 settings 时补齐新增字段"""
    if not isinstance(base, dict) or not isinstance(override, dict):
        return copy.deepcopy(override)
    result = copy.deepcopy(base)
    for key, value in override.items():
        if key in result and isinstance(result[key], dict) and isinstance(value, dict):
            result[key] = _deep_merge(result[key], value)
        else:
            result[key] = copy.deepcopy(value)
    return result


def _mask_key(value: str) -> str:
    if not value or value == "ollama":
        return value
    if len(value) <= 8:
        return "****"
    return value[:4] + "****" + value[-4:]


class ConfigManager:
    def __init__(self, settings_path=None):
        self.path = Path(settings_path) if settings_path else SETTINGS_PATH
        self._lock = threading.RLock()
        self._data = self._load()

    def _load(self) -> dict:
        defaults = _default_settings()
        if self.path.exists():
            try:
                loaded = json.loads(self.path.read_text(encoding="utf-8"))
                if isinstance(loaded, dict):
                    return _deep_merge(defaults, loaded)
            except Exception:
                pass
        return defaults

    def reload(self) -> dict:
        with self._lock:
            self._data = self._load()
            return self.get(mask_secrets=True)

    def get(self, mask_secrets: bool = False) -> dict:
        with self._lock:
            data = copy.deepcopy(self._data)
        if mask_secrets:
            for provider in data.get("providers", {}).values():
                if provider.get("api_key"):
                    provider["api_key"] = _mask_key(provider["api_key"])
        return data

    def update(self, patch: dict) -> dict:
        if not isinstance(patch, dict):
            return self.get(mask_secrets=True)
        with self._lock:
            patch = copy.deepcopy(patch)

            # 防止前端把脱敏后的 "****" 覆盖回真实 Key
            if isinstance(patch.get("providers"), dict):
                old_providers = self._data.get("providers", {})
                for pid, provider in patch["providers"].items():
                    if not isinstance(provider, dict):
                        continue
                    key = provider.get("api_key", "")
                    if "****" in key and pid in old_providers:
                        provider["api_key"] = old_providers[pid].get("api_key", "")

            merged = _deep_merge(self._data, patch)
            merged = _deep_merge(_default_settings(), merged)
            self._data = merged
            self._save()
        return self.get(mask_secrets=True)

    def _save(self):
        self.path.parent.mkdir(parents=True, exist_ok=True)
        tmp = self.path.with_name(f".{self.path.name}.{secrets.token_hex(4)}.tmp")
        tmp.write_text(json.dumps(self._data, ensure_ascii=False, indent=2), encoding="utf-8")
        os.replace(tmp, self.path)


config_manager = ConfigManager()
