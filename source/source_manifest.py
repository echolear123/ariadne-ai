"""源文件清单维护器 - 函数式架构

扫描 source/ 发现新增/更新的文件，记录时间戳，同名文件视为版本更新。

工厂: create_source_manifest(source_dir, manifest_path, *, on_debug=None, log=None)
返回 SimpleNamespace 含: refresh, get_traceability, get_full_manifest, _state
"""

import json
import re
from pathlib import Path
from types import SimpleNamespace
from typing import List, Dict, Optional
from datetime import datetime

from interfaces.types import DebugCallback, LogCallback


# ============================================================
# 纯函数
# ============================================================

def _format_mtime(ts) -> str:
    try:
        return datetime.fromtimestamp(float(ts)).strftime("%Y-%m-%d %H:%M")
    except Exception:
        return str(ts)[:16]


def _scan_files(source_dir: Path) -> Dict[str, List[dict]]:
    """扫描所有文件，按文件名分组 (支持平铺和递归目录)"""
    result = {}
    paths = []
    if source_dir and source_dir.exists():
        paths.extend(sorted(source_dir.rglob("*")))
    for path in paths:
        if path.is_dir() or path.name.startswith(".") or path.name.startswith("__"):
            continue
        if path.suffix.lower() in (".py", ".pyc", ".json"):
            continue
        if path.name == "filename_map.json" or path.name.startswith("_"):
            continue
        # 用相对路径作为 key，确保 knowledge_base 递归文件不冲突
        try:
            name = str(path.relative_to(source_dir)).replace("\\", "/")
        except ValueError:
            name = path.name
        stat = path.stat()
        entry = {
            "path": str(path),
            "size": stat.st_size,
            "mtime": stat.st_mtime,
            "suffix": path.suffix.lower()
        }
        if name not in result:
            result[name] = []
        result[name].append(entry)
    return result


def _parse_manifest(manifest_path: Path) -> Dict[str, List[dict]]:
    """解析已有 manifest 文件"""
    if not manifest_path.exists():
        return {}
    text = manifest_path.read_text(encoding="utf-8")
    result = {}
    current_name = None
    for line in text.split("\n"):
        if line.startswith("## "):
            current_name = line[3:].strip().lstrip("`").rstrip("`")
            result[current_name] = []
        elif current_name and line.startswith("- ") and "修改时间" in line:
            m = re.search(r'修改时间: ([\d\-: ]+).*大小: (\d+)', line)
            if m:
                result[current_name].append({
                    "mtime_str": m.group(1),
                    "size": int(m.group(2))
                })
    return result


def _diff(old_index: dict, new_files: dict) -> tuple:
    newly_added = []
    updated = []
    for name, entries in new_files.items():
        if name not in old_index:
            newly_added.append({"name": name, "mtime": entries[-1]["mtime"]})
        elif len(entries) > len(old_index.get(name, [])):
            updated.append({"name": name, "mtime": entries[-1]["mtime"]})
    return newly_added, updated


def _build_library_section(library_sources: List[dict]) -> List[str]:
    """纯函数：将书库 RAG 溯源条目渲染为 Markdown 段落（无条目时返回空列表）。"""
    if not library_sources:
        return []
    lines = ["# Ariadne Library 溯源", ""]
    for entry in sorted(library_sources, key=lambda e: str(e.get("source", ""))):
        source = str(entry.get("source", "")).strip()
        if not source:
            continue
        lines.append(f"## `{source}`")
        lines.append(f"- 书籍 ID: {entry.get('book_id', '')}")
        lines.append(f"- 格式: {entry.get('format', '')}")
        chapter_title = str(entry.get("chapter_title", "")).strip()
        chapter_id = str(entry.get("chapter_id", "")).strip()
        lines.append(f"- 章节: {chapter_title} ({chapter_id})")
        lines.append(f"- 引用前缀: `{entry.get('citation_prefix', '')}`")
        lines.append(f"- 更新时间: {entry.get('updated_at', '')}")
        lines.append("")
    return lines


def _build_manifest(files: dict, library_sources: Optional[List[dict]] = None) -> str:
    now = datetime.now().strftime("%Y-%m-%d %H:%M")
    lines = [
        "# 源文件清单",
        f"> 自动维护 | 最后扫描: {now}",
        f"> 目录: `source/`",
        "",
    ]
    for name in sorted(files.keys()):
        entries = files[name]
        lines.append(f"## `{name}`")
        lines.append(f"- 版本数: {len(entries)}")
        for i, e in enumerate(entries, 1):
            mtime = _format_mtime(e["mtime"])
            lines.append(f"- v{i}. 修改时间: {mtime}, 大小: {e['size']} 字节, 格式: {e['suffix']}")
        lines.append("")
    lines.extend(_build_library_section(library_sources or []))
    return "\n".join(lines)


def _load_library_sources(path: Optional[Path]) -> Dict[str, dict]:
    if not path or not path.exists():
        return {}
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
    except Exception:
        return {}
    if not isinstance(data, dict):
        return {}
    return {str(k): v for k, v in data.items() if isinstance(v, dict)}


def _save_library_sources(path: Path, entries: Dict[str, dict]) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    tmp = path.with_name(f".{path.name}.tmp")
    tmp.write_text(json.dumps(entries, ensure_ascii=False, indent=2), encoding="utf-8")
    tmp.replace(path)


# ============================================================
# 状态操作
# ============================================================

def refresh_manifest(state: dict) -> str:
    """扫描 source/ + knowledge_base/，更新 manifest，返回新增/变更摘要"""
    source_dir = state["source_dir"]
    kb_dir = state.get("knowledge_base_dir")
    manifest_path = state["manifest_path"]

    files = {}
    files.update(_scan_files(source_dir))
    if kb_dir and kb_dir.exists():
        kb_files = _scan_files(kb_dir)
        for k, v in kb_files.items():
            prefixed_key = f"kb/{k}"
            files[prefixed_key] = v

    old_index = _parse_manifest(manifest_path)
    new_entries, updated_entries = _diff(old_index, files)
    library_sources_path = state.get("library_sources_path")
    library_entries = list(_load_library_sources(library_sources_path).values()) if library_sources_path else []
    manifest_text = _build_manifest(files, library_entries)
    manifest_path.write_text(manifest_text, encoding="utf-8")

    report = ""
    if new_entries:
        report += "**新增文件:**\n" + "\n".join(
            f"- `{entry['name']}` (首次发现 {_format_mtime(entry['mtime'])})"
            for entry in new_entries) + "\n\n"
    if updated_entries:
        report += "**更新文件 (同名):**\n" + "\n".join(
            f"- `{entry['name']}` (更新于 {_format_mtime(entry['mtime'])})"
            for entry in updated_entries) + "\n\n"
    if not new_entries and not updated_entries:
        report = "目录无变化。"

    if state.get("_on_debug"):
        state["_on_debug"]("source_manifest", "refresh",
                           {"new": len(new_entries), "updated": len(updated_entries)})
    if state.get("_log"):
        state["_log"]("manifest", "INFO", f"refreshed: +{len(new_entries)} ~{len(updated_entries)}")

    return report


def get_traceability(state: dict, filename: str) -> str:
    """获取某个文件的可追溯信息"""
    manifest_path = state["manifest_path"]
    index = _parse_manifest(manifest_path)
    if filename not in index:
        return f"[未找到 {filename} 的目录记录]"
    entries = index[filename]
    if len(entries) == 1:
        e = entries[0]
        return f"`{filename}`: 唯一版本，添加于 {e.get('mtime_str', '?')}, 大小 {e['size']} 字节"
    lines = [f"`{filename}` 共有 {len(entries)} 个版本:"]
    for i, e in enumerate(entries, 1):
        lines.append(f"  v{i}. 修改于 {e.get('mtime_str', '?')}, 大小 {e['size']} 字节")
    return "\n".join(lines)


def get_full_manifest(state: dict) -> str:
    manifest_path = state["manifest_path"]
    if manifest_path.exists():
        return manifest_path.read_text(encoding="utf-8")
    return "(源文件清单尚未生成)"


def record_library_sources(state: dict, entries: List[dict]) -> str:
    """批量登记书库章节溯源条目并刷新清单（保持 source/kb 扫描逻辑不变）。"""
    library_sources_path = state.get("library_sources_path")
    if not library_sources_path:
        return ""
    merged = _load_library_sources(library_sources_path)
    for entry in entries:
        if not isinstance(entry, dict):
            continue
        source = str(entry.get("source", "")).strip()
        if not source:
            continue
        merged[source] = dict(entry)
    _save_library_sources(library_sources_path, merged)
    return refresh_manifest(state)


def list_library_sources(state: dict) -> List[dict]:
    library_sources_path = state.get("library_sources_path")
    if not library_sources_path:
        return []
    return list(_load_library_sources(library_sources_path).values())


# ============================================================
# 工厂
# ============================================================

def create_source_manifest(source_dir: Path, manifest_path: Path, *,
                           knowledge_base_dir: Path = None,
                           library_sources_path: Path = None,
                           on_debug: DebugCallback = None,
                           log: LogCallback = None) -> SimpleNamespace:
    """创建源文件清单管理模块

    Args:
        source_dir: 源文件目录
        manifest_path: 清单输出路径
        knowledge_base_dir: 结构化知识库目录 (递归扫描)
        library_sources_path: 可选，书库 RAG 溯源条目 JSON 持久化路径
        on_debug: 调试回调
        log: 日志回调

    Returns:
        SimpleNamespace with:
          - refresh() -> str: 刷新清单，返回摘要
          - get_traceability(filename) -> str: 文件可追溯信息
          - get_full_manifest() -> str: 完整清单文本
          - record_library_sources(entries) -> str: 登记书库溯源条目并刷新
          - list_library_sources() -> List[dict]
          - _state: 内部状态 (调试用)
    """
    state = {
        "source_dir": Path(source_dir),
        "knowledge_base_dir": Path(knowledge_base_dir) if knowledge_base_dir else None,
        "manifest_path": Path(manifest_path),
        "library_sources_path": Path(library_sources_path) if library_sources_path else None,
        "_on_debug": on_debug,
        "_log": log,
    }
    state["source_dir"].mkdir(parents=True, exist_ok=True)
    state["manifest_path"].parent.mkdir(parents=True, exist_ok=True)

    return SimpleNamespace(
        refresh=lambda: refresh_manifest(state),
        get_traceability=lambda filename: get_traceability(state, filename),
        get_full_manifest=lambda: get_full_manifest(state),
        record_library_sources=lambda entries: record_library_sources(state, entries),
        list_library_sources=lambda: list_library_sources(state),
        # 扩展/调试接口
        _state=state,
    )
