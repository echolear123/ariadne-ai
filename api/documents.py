"""文档管理与图片上传 API"""

import json
import uuid
from datetime import datetime
from pathlib import Path

from flask import Blueprint, jsonify, request, send_from_directory

import config
from api.deps import get_agent

bp = Blueprint("documents", __name__)

UPLOADS_DIR = Path(config.UPLOADS_DIR)
UPLOADS_DIR.mkdir(parents=True, exist_ok=True)


def _format_size(size: float) -> str:
    if size < 1024:
        return f"{size} B"
    if size < 1024 * 1024:
        return f"{size / 1024:.1f} KB"
    return f"{size / (1024 * 1024):.1f} MB"


@bp.route("/uploads/<path:filename>")
def serve_upload(filename):
    return send_from_directory(str(UPLOADS_DIR), filename)


@bp.route("/api/upload", methods=["POST"])
def upload_file():
    """上传图片，返回可访问 URL"""
    if 'file' not in request.files:
        return jsonify({"error": "没有文件"}), 400
    file = request.files['file']
    if not file.filename:
        return jsonify({"error": "没有选择文件"}), 400

    ext = Path(file.filename).suffix.lower()
    if ext not in {'.png', '.jpg', '.jpeg', '.gif', '.webp', '.svg', '.bmp'}:
        return jsonify({"error": f"不支持的文件格式: {ext}"}), 400

    filename = f"{uuid.uuid4().hex[:12]}{ext}"
    file.save(str(UPLOADS_DIR / filename))
    return jsonify({"url": f"/uploads/{filename}", "filename": filename})


@bp.route("/api/upload-document", methods=["POST"])
def upload_document():
    """上传文档到知识库，自动解析并入库到向量库"""
    if 'file' not in request.files:
        return jsonify({"error": "没有文件"}), 400
    file = request.files['file']
    if not file.filename:
        return jsonify({"error": "没有选择文件"}), 400

    ext = Path(file.filename).suffix.lower()
    if ext not in {'.pdf', '.docx', '.txt', '.md'}:
        return jsonify({"error": f"不支持的文档格式: {ext}，支持 PDF/DOCX/TXT/MD"}), 400

    source_dir = Path(config.SOURCE_DIR)
    source_dir.mkdir(parents=True, exist_ok=True)
    filename = file.filename
    filepath = source_dir / filename
    if filepath.exists():
        filename = f"{Path(filename).stem}_{datetime.now().strftime('%Y%m%d_%H%M%S')}{ext}"
        filepath = source_dir / filename
    file.save(str(filepath))

    ag = get_agent()
    result = ag.index_single_document(str(filepath))
    if result.get("ok"):
        return jsonify({
            "status": "ok",
            "filename": filename,
            "chunks": result["chunks"],
            "message": f"文档 '{filename}' 已成功入库，共 {result['chunks']} 个文本块",
        })
    return jsonify({
        "status": "error",
        "filename": filename,
        "error": result.get("error", "入库失败"),
    }), 500


@bp.route("/api/documents", methods=["GET"])
def list_documents():
    """列出所有已入库文档"""
    source_dir = Path(config.SOURCE_DIR)
    notes = {}
    notes_path = Path(config.DOC_NOTES_FILE)
    if notes_path.exists():
        try:
            notes = json.loads(notes_path.read_text(encoding="utf-8"))
        except Exception:
            pass

    docs = []
    if source_dir.exists():
        for f in sorted(source_dir.iterdir()):
            if f.is_file() and f.suffix.lower() in {'.pdf', '.docx', '.txt', '.md'}:
                stat = f.stat()
                docs.append({
                    "filename": f.name,
                    "size": stat.st_size,
                    "size_display": _format_size(stat.st_size),
                    "modified": datetime.fromtimestamp(stat.st_mtime).strftime("%Y-%m-%d %H:%M"),
                    "notes": notes.get(f.name, ""),
                })
    return jsonify(docs)


@bp.route("/api/document/<path:filename>/download", methods=["GET"])
def download_document(filename):
    """下载原始文档"""
    filepath = Path(config.SOURCE_DIR) / filename
    if not filepath.exists():
        return jsonify({"error": "文件不存在"}), 404
    return send_from_directory(str(config.SOURCE_DIR), filename, as_attachment=True)


@bp.route("/api/document/<path:filename>", methods=["DELETE"])
def delete_document_api(filename):
    """删除文档及向量条目"""
    result = get_agent().delete_document(filename)
    if result.get("ok"):
        return jsonify(result)
    return jsonify(result), 404 if "不存在" in str(result.get("error", "")) else 500


@bp.route("/api/document/<path:filename>/notes", methods=["PUT"])
def update_document_notes_api(filename):
    """更新文档备注"""
    data = request.get_json(silent=True) or {}
    result = get_agent().update_document_notes(filename, (data.get("notes") or "").strip())
    return jsonify(result)
