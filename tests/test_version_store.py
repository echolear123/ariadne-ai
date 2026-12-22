"""统一版本引擎回归测试"""

from services.version_store import create_version_store


def test_commit_log_and_noop(tmp_path):
    store = create_version_store(tmp_path)

    c1 = store.commit("note", "n1", {"title": "标题", "content": "版本一"}, message="创建笔记")
    assert c1["id"] and c1["parent"] is None
    assert len(store.log("note", "n1")) == 1

    same = store.commit("note", "n1", {"title": "标题", "content": "版本一"}, message="重复")
    assert same["id"] == c1["id"]
    assert len(store.log("note", "n1")) == 1

    c2 = store.commit("note", "n1", {"title": "标题", "content": "版本二"}, message="编辑笔记")
    assert c2["parent"] == c1["id"]
    log = store.log("note", "n1")
    assert [item["id"] for item in log] == [c2["id"], c1["id"]]


def test_coalesce_amends_auto_commits(tmp_path):
    store = create_version_store(tmp_path)
    base = store.commit("canvas", "c1", {"title": "画布", "nodes": []}, message="创建画布")

    a = store.commit("canvas", "c1", {"title": "画布", "nodes": [{"id": "a"}]},
                     message="自动保存", coalesce_seconds=3600)
    b = store.commit("canvas", "c1", {"title": "画布", "nodes": [{"id": "b"}]},
                     message="自动保存", coalesce_seconds=3600)

    log = store.log("canvas", "c1")
    assert len(log) == 2
    assert log[0]["id"] == b["id"]
    assert log[0]["parent"] == base["id"]
    assert store.head("canvas", "c1")["id"] == b["id"]


def test_get_commit_and_diff(tmp_path):
    store = create_version_store(tmp_path)
    c1 = store.commit("note", "n1", {
        "title": "旧标题", "content": "第一行\n旧内容", "tags": ["a"], "folder": ""
    }, message="初始")
    c2 = store.commit("note", "n1", {
        "title": "新标题", "content": "第一行\n新内容", "tags": ["a", "b"], "folder": ""
    }, message="修改")

    snap = store.get_commit("note", "n1", c1["id"])
    assert snap["data"]["content"] == "第一行\n旧内容"

    diff = store.diff("note", "n1", c1["id"], c2["id"])
    assert "-旧内容" in diff["unified"]
    assert "+新内容" in diff["unified"]
    assert diff["added"] >= 1 and diff["removed"] >= 1
    fields = {change["field"] for change in diff["changes"]}
    assert "title" in fields and "tags" in fields

    assert store.get_commit("note", "n1", "../bad") is None
    assert store.get_commit("note", "other", c1["id"]) is None


def test_canvas_diff_counts(tmp_path):
    store = create_version_store(tmp_path)
    c1 = store.commit("canvas", "c1", {
        "title": "画布", "nodes": [], "edges": []
    }, message="空画布")
    c2 = store.commit("canvas", "c1", {
        "title": "画布",
        "nodes": [{"id": "n1", "data": {"title": "卡片", "content": "内容"}}],
        "edges": [],
    }, message="加卡片")
    diff = store.diff("canvas", "c1", c1["id"], c2["id"])
    assert "## 卡片" in diff["unified"]
    fields = {change["field"] for change in diff["changes"]}
    assert "卡片数量" in fields
