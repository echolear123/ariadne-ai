"""Web API 共享依赖"""

import threading
from pathlib import Path

import config
from audit.logger import create_audit_logger
from core.agent import create_agent

# 懒加载 Agent 单例
_agent = None
_agent_lock = threading.Lock()

# 懒加载 Library 服务与审计器（不阻塞应用启动，不自动访问网络）
_library_service = None
_library_lock = threading.Lock()
_auditor = None
_auditor_lock = threading.Lock()


def get_agent():
    global _agent
    if _agent is None:
        with _agent_lock:
            if _agent is None:
                print("[Agent] 正在初始化函数式 Agent (ZVec + Wiki)...")
                _agent = create_agent()
                print("[Agent] 初始化完成")
    return _agent


def get_auditor():
    """轻量审计器（仅写 audit.log，不初始化 Agent）。"""
    global _auditor
    if _auditor is None:
        with _auditor_lock:
            if _auditor is None:
                _auditor = create_audit_logger(Path(config.AUDIT_LOG_PATH))
    return _auditor


def get_library_service():
    """懒加载书库服务；向量库/笔记依赖在真正需要时才初始化 Agent。"""
    global _library_service
    if _library_service is None:
        with _library_lock:
            if _library_service is None:
                from services.library_service import create_library_service

                _library_service = create_library_service(
                    config.LIBRARY_DIR,
                    engine_path=config.EBOOK_CORE_BIN,
                    user_db=config.LIBRARY_USER_DB,
                    vector_store_resolver=lambda: get_agent().vector_store,
                    notes_resolver=lambda: get_agent().notes,
                )
    return _library_service


def reset_library_service_for_tests(service=None) -> None:
    """测试辅助：覆盖或清空 Library 服务单例。"""
    global _library_service
    _library_service = service
