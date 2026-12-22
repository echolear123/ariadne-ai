"""reviewer FAQ ID 一致性与淘汰同步删除测试"""

from pathlib import Path
from types import SimpleNamespace

import core.reviewer as reviewer


class FakeVectorStore:
    def __init__(self):
        self.evicted = []

    def remove_faq(self, faq_id):
        self.evicted.append(faq_id)


def test_faq_id_is_stable_and_prefixed():
    fid = reviewer._faq_id_for("什么是 RAG？")
    assert fid.startswith("faq_")
    assert fid == reviewer._faq_id_for("  什么是 RAG？  ")
    assert fid != reviewer._faq_id_for("什么是 ZVec？")


def test_evict_uses_same_faq_id(tmp_path, monkeypatch):
    faq_file = Path(tmp_path) / "public_faq.md"
    entries = []
    for i in range(3):
        entries.append(
            f"<!-- score:1 | created:2026-01-01 10:00 | last_hit:2026-01-01 10:00 -->\n"
            f"## Q: 问题{i}\n## A:\n答案{i}\n"
        )
    faq_file.write_text("\n".join(entries), encoding="utf-8")

    monkeypatch.setattr(reviewer, "MAX_FAQ_ITEMS", 1)
    monkeypatch.setattr(reviewer, "EVICT_THRESHOLD", 100)

    fake_vs = FakeVectorStore()
    fast_memory = SimpleNamespace(_state={"base_dir": tmp_path})
    state = {
        "long_memory": SimpleNamespace(vector_store=fake_vs),
        "_log": lambda *a, **k: None,
    }

    reviewer._maybe_evict(fast_memory, state)

    expected = {reviewer._faq_id_for(f"问题{i}") for i in range(3)}
    assert set(fake_vs.evicted) == expected
    remaining = faq_file.read_text(encoding="utf-8")
    assert "## Q:" not in remaining


def test_write_faq_returns_hash_id(tmp_path):
    faq_file = Path(tmp_path) / "public_faq.md"
    faq_file.write_text("# FAQ\n", encoding="utf-8")
    fake_vs = FakeVectorStore()
    fast_memory = SimpleNamespace(_state={"base_dir": tmp_path})
    state = {
        "long_memory": SimpleNamespace(vector_store=fake_vs),
        "_log": lambda *a, **k: None,
    }

    fid = reviewer._write_faq(fast_memory, "测试问题", "测试答案", 9, None, state)
    assert fid == reviewer._faq_id_for("测试问题")
    content = faq_file.read_text(encoding="utf-8")
    assert "## Q: 测试问题" in content
