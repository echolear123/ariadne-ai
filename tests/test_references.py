"""@ 显式引用上下文回归测试"""

from types import SimpleNamespace

from core.router import _resolve_references
from core.context_builder import build_context
from doc_reader import create_doc_reader


def test_resolve_note_and_doc_references():
    notes = SimpleNamespace(get=lambda nid: (
        {"title": "笔记A", "content": "这是笔记正文"} if nid == "n1" else None
    ))
    doc_reader = SimpleNamespace(read=lambda name, max_chars=4000: (
        {"title": "文档B", "content": "这是文档正文"} if name == "b.md" else None
    ))
    state = {"notes": notes, "doc_reader": doc_reader}

    ctx, resolved = _resolve_references(state, [
        {"type": "note", "id": "n1"},
        {"type": "doc", "id": "b.md"},
        {"type": "note", "id": "missing"},
        {"type": "note", "id": "n1"},  # 去重
        {"type": "bad", "id": "x"},
    ])

    assert "[引用笔记: 笔记A]" in ctx and "这是笔记正文" in ctx
    assert "[引用文档: 文档B]" in ctx and "这是文档正文" in ctx
    assert len(resolved) == 2


def test_reference_context_injected_before_memory():
    ctx = build_context(
        schema="sys",
        query="问题",
        memory_entries=[],
        reference_context="[引用笔记: A]\n内容",
    )
    assert "【用户显式引用" in ctx
    assert ctx.index("【用户显式引用") < ctx.index("【用户问题】")


def test_doc_reader_read_file(tmp_path):
    source = tmp_path / "source"
    source.mkdir()
    (source / "a.md").write_text("# 标题\n文档内容", encoding="utf-8")
    reader = create_doc_reader(source, tmp_path / "docs_index", filename_map_path=tmp_path / "fm.json")

    doc = reader.read("a.md")
    assert doc["title"] == "a.md"
    assert "文档内容" in doc["content"]
    assert reader.read("nope.md") is None
