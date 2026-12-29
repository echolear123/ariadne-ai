"""全局配置 - 修改路径即可切换数据源，无需改动代码"""

import os
from pathlib import Path

# 自动加载 .env 文件
_ENV_PATH = Path(__file__).parent / ".env"
try:
    from dotenv import load_dotenv
    load_dotenv(_ENV_PATH)
except ImportError:
    pass

BASE_DIR = Path(__file__).parent

# === LLM API (硅基流动 / SiliconFlow) ===
# 优先从环境变量读取，支持 .env 文件
LLM_API_KEY = os.environ.get("SF_API_KEY", "your-api-key")
LLM_BASE_URL = os.environ.get("SF_BASE_URL", "https://api.siliconflow.cn/v1")
LLM_MODEL = os.environ.get("LLM_MODEL", "Qwen/Qwen3.5-4B")
EMBEDDING_MODEL = os.environ.get("EMBEDDING_MODEL", "BAAI/bge-large-zh-v1.5")

# === 数据源层 (不可变只读区) ===
SOURCE_DIR = BASE_DIR / "source"
KNOWLEDGE_BASE_DIR = BASE_DIR / "knowledge_base"   # 结构化知识库 (按部门递归)

# === 个人笔记层 (Markdown 为唯一数据源) ===
NOTES_DIR = BASE_DIR / "notes"

# === 双轨记忆层 ===
FAST_MEMORY_DIR = BASE_DIR / "fast_memory"      # 快记忆 Wiki 库
ZVEC_DIR = BASE_DIR / "tech_bureau_zvec"         # ZVec 向量库持久化目录

# === 审计 ===
AUDIT_LOG_PATH = BASE_DIR / "audit.log"

# === 快记忆关键文件 ===
SCHEMA_FILE       = FAST_MEMORY_DIR / "schema.md"
INDEX_FILE        = FAST_MEMORY_DIR / "index.md"
CORRECTIONS_FILE  = FAST_MEMORY_DIR / "corrections.md"
PUBLIC_FAQ_FILE   = FAST_MEMORY_DIR / "public_faq.md"
ENTITIES_DIR      = FAST_MEMORY_DIR / "entities"
DOCS_INDEX_DIR    = FAST_MEMORY_DIR / "docs_index"
DOC_NOTES_FILE    = FAST_MEMORY_DIR / "doc_notes.json"
FILENAME_MAP_FILE = FAST_MEMORY_DIR / "filename_map.json"
SKILLS_DIR        = FAST_MEMORY_DIR / "skills"

# === 插件 (MCP 协议) ===
PLUGINS_DIR       = BASE_DIR / "plugins"

# === 画布 / 上传 ===
CANVASES_DIR      = BASE_DIR / "canvases"
UPLOADS_DIR       = BASE_DIR / "uploads"

# === 统一版本引擎 (类 Git 内容寻址快照) ===
VERSIONS_DIR      = BASE_DIR / "versions"

# === Ariadne Library (电子书库) ===
LIBRARY_DIR         = Path(os.environ.get("ARIADNE_LIBRARY_ROOT", str(BASE_DIR / "library")))
LIBRARY_METADATA_DB = LIBRARY_DIR / "metadata.db"
LIBRARY_FTS_DB      = LIBRARY_DIR / "full-text-search.db"
LIBRARY_BOOKS_DIR   = LIBRARY_DIR / "books"
LIBRARY_USER_DB     = BASE_DIR / "library-user.db"
LIBRARY_MAX_UPLOAD_MB = int(os.environ.get("LIBRARY_MAX_UPLOAD_MB", "256"))
EBOOK_CORE_BIN      = Path(os.environ.get(
    "ARIADNE_EBOOK_CORE",
    str(BASE_DIR / "bin" / ("ebook-core.exe" if os.name == "nt" else "ebook-core")),
))

# === 隔离控制台 (Docker Sandbox) ===
SANDBOX_CONTAINER   = os.environ.get("SANDBOX_CONTAINER", "ariadne-sandbox")
SANDBOX_IMAGE       = os.environ.get("SANDBOX_IMAGE", "ubuntu:22.04")
SANDBOX_WORKSPACE   = BASE_DIR / "workspace"

# === 任务提醒 ===
TASKS_FILE          = BASE_DIR / "data" / "tasks.json"

# === 动态配置 / 多模型路由 (运行时 data/settings.json 优先) ===
SETTINGS_FILE       = BASE_DIR / "data" / "settings.json"
OLLAMA_BASE_URL     = os.environ.get("OLLAMA_BASE_URL", "http://localhost:11434/v1")
OLLAMA_MODEL        = os.environ.get("OLLAMA_MODEL", "qwen2.5:7b")

# === 检索参数 ===
DEFAULT_TOP_K = 5
MATCH_THRESHOLD = 0.3

# === 会话管理 ===
SESSIONS_DB = BASE_DIR / "tech_bureau_sessions.db" # SQLite 会话数据库

# === 摘要参数 ===
SUMMARY_WINDOW_K = 5        # 最近 K 轮保留原文，之前的生成摘要
SUMMARY_TRIGGER_TURNS = 10  # 达到此轮数触发摘要
SUMMARY_TRIGGER_CHARS = 20000  # 达到此总字符数触发摘要
SUMMARY_TRIGGER_MINUTES = 30  # 最旧轮次超过此时间触发摘要

# === 用户认证 ===
# 用户名 → 密码，在此处添加/修改用户
USERS = {
    "admin": "admin123",
}

# === Web 服务 ===
WEB_HOST = "0.0.0.0"
WEB_PORT = 7860
