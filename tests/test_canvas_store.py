"""画布存储 + canvas_md 插件单卡操作回归测试"""

import services.canvas_store as canvas_store
from plugins.canvas_md import main as canvas_plugin


def test_canvas_crud(tmp_path, monkeypatch):
    monkeypatch.setattr(canvas_store, "CANVASES_DIR", tmp_path)
    monkeypatch.setattr(canvas_store, "VERSION_STORE", None)

    created = canvas_store.create_canvas("测试画布")
    cid = created["id"]
    assert (tmp_path / f"{cid}.json").exists()
    assert created["title"] == "测试画布"

    loaded = canvas_store.load_canvas(cid)
    assert loaded["id"] == cid
    assert loaded["nodes"] == []

    loaded["title"] = "改名"
    saved = canvas_store.save_canvas(loaded)
    assert saved["title"] == "改名"
    assert saved["updated_at"]

    assert len(canvas_store.list_canvases()) == 1
    assert canvas_store.delete_canvas(cid) is True
    assert canvas_store.load_canvas(cid) is None


def test_plugin_node_lifecycle(tmp_path, monkeypatch):
    monkeypatch.setattr(canvas_store, "CANVASES_DIR", tmp_path)
    monkeypatch.setattr(canvas_store, "VERSION_STORE", None)
    cid = canvas_store.create_canvas("节点测试")["id"]

    added = canvas_plugin.tool_call("add_node", {
        "canvas_id": cid, "title": "原标题", "content": "# 正文"
    })
    assert added["status"] == "ok"
    nid = added["node_id"]

    got = canvas_plugin.tool_call("get_node", {"canvas_id": cid, "node_id": nid})
    assert got["node"]["title"] == "原标题"

    updated = canvas_plugin.tool_call("update_node", {
        "canvas_id": cid, "node_id": nid, "title": "新标题", "content": "## 新正文"
    })
    assert updated["status"] == "ok"
    assert updated["node"]["content"] == "## 新正文"

    deleted = canvas_plugin.tool_call("delete_node", {"canvas_id": cid, "node_id": nid})
    assert deleted["status"] == "ok"
    missing = canvas_plugin.tool_call("get_node", {"canvas_id": cid, "node_id": nid})
    assert "error" in missing
