"""个人笔记模块回归测试 (Fake 向量库，不访问网络)"""

from memory.notes_memory import create_notes_memory


class FakeVectorStore:
    def __init__(self):
        self._state = {"_text_store": {}}
        self.removed = []

    def delete_by_source(self, source):
        hits = [k for k, v in self._state["_text_store"].items() if v.get("source") == source]
        for k in hits:
            self._state["_text_store"].pop(k, None)
        self.removed.append(source)
        return len(hits)

    def add_chunks(self, chunks):
        for c in chunks:
            self._state["_text_store"][c["id"]] = {
                "text": c["text"],
                "source": c.get("source", ""),
                "chunk_index": c.get("chunk_index", 0),
            }
        return len(chunks)

    def search(self, query, top_k=5):
        return []


def _make_notes(tmp_path):
    fake = FakeVectorStore()
    notes = create_notes_memory(
        tmp_path / "notes",
        fake,
        index_meta_path=tmp_path / "fast_memory" / "notes_index.json",
        history_dir=tmp_path / "notes_history",
    )
    return notes, fake


def test_create_update_search_and_versions(tmp_path):
    notes, fake = _make_notes(tmp_path)

    note = notes.create("测试笔记", "第一版内容", tags=["学习"])
    assert note["title"] == "测试笔记"
    assert note["content"] == "第一版内容"
    sources = [m.get("source", "") for m in fake._state["_text_store"].values()]
    assert any(s.startswith("notes/") for s in sources)

    updated = notes.update(note["id"], content="第二版内容")
    assert updated["content"] == "第二版内容"

    versions = notes.versions(note["id"])
    assert len(versions) >= 1

    old = versions[-1]["version"]
    restored = notes.restore(note["id"], old)
    assert restored["content"] == "第一版内容"

    hits = notes.search("测试笔记")
    assert any(h["id"] == note["id"] for h in hits)

    assert notes.delete(note["id"]) is True
    assert notes.get(note["id"]) is None


def test_invalid_folder_is_sanitized(tmp_path):
    notes, _ = _make_notes(tmp_path)
    note = notes.create("越权目录", "内容", folder="../../etc")
    assert note["folder"] == "etc"
    created = list((tmp_path / "notes").rglob("*.md"))
    assert len(created) == 1
    assert (tmp_path / "notes").resolve() in created[0].resolve().parents


def test_sync_index_removes_stale_sources(tmp_path):
    notes, fake = _make_notes(tmp_path)
    notes.create("待同步", "内容")
    fake.removed.clear()

    for f in (tmp_path / "notes").rglob("*.md"):
        f.unlink()
    result = notes.sync_index(force=False)
    assert result["removed"] >= 1
    assert any(s.startswith("notes/") for s in fake.removed)


def test_version_store_records_note_changes(tmp_path):
    from services.version_store import create_version_store

    fake = FakeVectorStore()
    store = create_version_store(tmp_path / "versions")
    notes = create_notes_memory(
        tmp_path / "notes",
        fake,
        index_meta_path=tmp_path / "fast_memory" / "notes_index.json",
        history_dir=tmp_path / "notes_history",
        version_store=store,
    )

    note = notes.create("版本笔记", "v1")
    log = store.log("note", note["id"])
    assert len(log) == 1
    assert log[0]["message"] == "创建笔记"

    notes.update(note["id"], content="v2")
    log = store.log("note", note["id"])
    assert len(log) == 2
    assert log[0]["message"] == "编辑笔记"
    diff = store.diff("note", note["id"], log[1]["id"], log[0]["id"])
    assert "+v2" in diff["unified"]
    assert "-v1" in diff["unified"]
