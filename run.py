"""启动 Web 服务 (Waitress 多线程生产模式)"""
import os
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).parent))

from waitress import serve
from app import app
import config

WEB_THREADS = max(4, int(os.environ.get("WEB_THREADS", "8")))

# 预热常驻 ebook-core serve，避免首个书库请求承担进程冷启动
try:
    from services.library_service import install_serve_signal_handlers
    install_serve_signal_handlers()
    from api.deps import get_library_service
    _lib = get_library_service()
    _lib.version()
except Exception:
    pass

print(f"  AI Agent Web 服务")
print(f"  模型: {config.LLM_MODEL}  |  ZVec + bge-large-zh-v1.5")
print(f"  打开浏览器访问: http://localhost:{config.WEB_PORT}")
print(f"  并发线程: {WEB_THREADS}")
print("=" * 50)
# Waitress 为多线程模型；ThreadPool 并发处理 API 请求（等价于 Flask threaded=True）
serve(app, host=config.WEB_HOST, port=config.WEB_PORT, threads=WEB_THREADS)
