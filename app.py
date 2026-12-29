"""Agent Web 服务 - Flask + React 前端

启动: python app.py
前端开发: cd frontend && npm run dev (端口 3000, 代理 API 到 7860)
前端构建: cd frontend && npm run build → 静态文件输出到 ../static
访问: http://localhost:7860

路由按领域拆分为 api/ 下的蓝图；共享的 Agent 懒加载在 api/deps.py。
"""

import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).parent))

from flask import Flask, send_from_directory

import config
from api.auth import bp as auth_bp
from api.canvas import bp as canvas_bp
from api.chat import bp as chat_bp
from api.documents import bp as documents_bp
from api.notes import bp as notes_bp
from api.system import bp as system_bp
from api.versions import bp as versions_bp
from api.tasks import bp as tasks_bp
from api.terminal import bp as terminal_bp
from api.settings import bp as settings_bp
from api.library import bp as library_bp

app = Flask(__name__)
# 书库上传默认上限 256MB（可用 LIBRARY_MAX_UPLOAD_MB 覆盖）
app.config['MAX_CONTENT_LENGTH'] = max(16, config.LIBRARY_MAX_UPLOAD_MB) * 1024 * 1024

for _bp in (auth_bp, chat_bp, canvas_bp, notes_bp, documents_bp, system_bp,
            versions_bp, tasks_bp, terminal_bp, settings_bp, library_bp):
    app.register_blueprint(_bp)

# ================================================================
# 静态文件服务 (React 构建产物)
# ================================================================

STATIC_DIR = Path(__file__).parent / "static"


@app.route("/")
def index():
    return send_from_directory(str(STATIC_DIR), "index.html")


@app.route("/assets/<path:filename>")
def serve_assets(filename):
    return send_from_directory(str(STATIC_DIR / "assets"), filename)


# SPA fallback: 非 API 路径如果静态文件存在则返回文件，否则返回 index.html (必须放在最后)
@app.route("/<path:path>")
def spa_fallback(path):
    if not path.startswith("api") and not path.startswith("uploads"):
        file_path = STATIC_DIR / path
        if file_path.exists() and file_path.is_file():
            return send_from_directory(str(STATIC_DIR), path)
        return send_from_directory(str(STATIC_DIR), "index.html")
    return "Not found", 404


if __name__ == "__main__":
    print("=" * 50)
    print("  Agent Web 服务")
    print(f"  模型: {config.LLM_MODEL}  |  ZVec + bge-large-zh-v1.5")
    print("  React 前端已构建完毕")
    print(f"  打开浏览器访问: http://localhost:{config.WEB_PORT}")
    print("=" * 50)
    app.run(host=config.WEB_HOST, port=config.WEB_PORT, debug=False, use_reloader=False)
