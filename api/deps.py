"""Web API 共享依赖"""

import threading

from core.agent import create_agent

# 懒加载 Agent 单例
_agent = None
_agent_lock = threading.Lock()


def get_agent():
    global _agent
    if _agent is None:
        with _agent_lock:
            if _agent is None:
                print("[Agent] 正在初始化函数式 Agent (ZVec + Wiki)...")
                _agent = create_agent()
                print("[Agent] 初始化完成")
    return _agent
