"""多模型与隐私分级路由

根据敏感内容 / 任务类型 / Agent 绑定选择模型供应商，返回 OpenAI 客户端与路由元信息。
"""

import re
import threading

from openai import OpenAI

from services.config_manager import config_manager

SENSITIVE_PATTERNS = [
    r"(?i)(sk-[a-z0-9]{20,}|api[_-]?key\s*[:=])",                 # 密钥
    r"\b\d{17}[\dXx]\b",                                            # 身份证号
    r"\b(?:10|172\.(?:1[6-9]|2\d|3[01])|192\.168)\.\d+\.\d+\b",     # 内网 IP
]

_CLIENTS = {}
_CLIENT_LOCK = threading.Lock()


def contains_sensitive(text: str) -> bool:
    text = text or ""
    return any(re.search(pat, text) for pat in SENSITIVE_PATTERNS)


def _get_client(base_url: str, api_key: str) -> OpenAI:
    key = (base_url, api_key)
    with _CLIENT_LOCK:
        client = _CLIENTS.get(key)
        if client is None:
            client = OpenAI(base_url=base_url, api_key=api_key or "ollama", timeout=60)
            _CLIENTS[key] = client
        return client


def _find_agent(cfg: dict, agent_id: str) -> dict:
    agents = cfg.get("agents") or []
    for agent in agents:
        if agent.get("id") == agent_id:
            return agent
    if agents:
        return agents[0]
    routing = cfg.get("routing") or {}
    return {
        "id": "general",
        "name": "通用助手",
        "provider": routing.get("default_provider", "cloud_default"),
        "system_prompt": "",
        "tools": ["rag", "notes"],
    }


def resolve_route(query: str, agent_id: str = "general", force_local: bool = False,
                  task_type: str = "chat"):
    """返回 (OpenAI客户端, model_name, route_meta)"""
    cfg = config_manager.get(mask_secrets=False)
    routing = cfg.get("routing") or {}
    providers = cfg.get("providers") or {}
    agent = _find_agent(cfg, agent_id)

    sensitive = bool(routing.get("auto_detect_sensitive", True)) and contains_sensitive(query)

    if force_local or sensitive:
        pid = routing.get("privacy_provider") or "local_ollama"
        reason = "force_local" if force_local else "privacy_guard"
    elif task_type in ("title", "summary", "tag"):
        pid = routing.get("lightweight_provider") or routing.get("default_provider") or "cloud_default"
        reason = "lightweight"
    else:
        pid = agent.get("provider") or routing.get("default_provider") or "cloud_default"
        reason = f"agent:{agent.get('id', 'general')}"

    provider = providers.get(pid)
    if not provider or not provider.get("base_url") or not provider.get("model"):
        fallback_pid = routing.get("default_provider") or "cloud_default"
        provider = providers.get(fallback_pid)
        if provider:
            pid = fallback_pid
        else:
            raise RuntimeError(f"模型供应商 {pid} 配置不完整")

    base_url = provider.get("base_url")
    model = provider.get("model")
    if not base_url or not model:
        raise RuntimeError(f"模型供应商 {pid} 缺少 base_url 或 model")

    client = _get_client(base_url, provider.get("api_key") or "ollama")
    meta = {
        "provider_id": pid,
        "provider_name": provider.get("name", pid),
        "model": model,
        "is_local": bool(provider.get("is_local")),
        "reason": reason,
        "agent_id": agent.get("id", "general"),
        "agent_name": agent.get("name", ""),
        "agent": agent,
    }
    return client, model, meta
