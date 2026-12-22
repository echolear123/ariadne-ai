"""任务提醒 API 与隔离控制台插件回归测试"""

import json
from pathlib import Path

import api.tasks as tasks_api
import app as app_module
from plugins.sandbox_terminal import main as terminal_plugin
from services.sandbox_terminal import SandboxUnavailable, sandbox


# ============================================================
# 任务 API
# ============================================================

def test_tasks_crud(tmp_path, monkeypatch):
    data_file = tmp_path / "tasks.json"
    monkeypatch.setattr(tasks_api, "DATA_FILE", Path(data_file))
    client = app_module.app.test_client()

    res = client.post("/api/tasks", json={"title": "写周报", "priority": "high", "due_at": "2026-12-23T10:00"})
    assert res.status_code == 201
    task = res.get_json()
    tid = task["id"]
    assert task["priority"] == "high" and task["done"] is False

    # 非法优先级降级为 medium
    res = client.post("/api/tasks", json={"title": "喝水", "priority": "unknown"})
    second = res.get_json()
    assert second["priority"] == "medium"

    # 空标题拒绝
    assert client.post("/api/tasks", json={"title": "  "}).status_code == 400

    res = client.patch(f"/api/tasks/{tid}", json={"done": True})
    assert res.status_code == 200 and res.get_json()["done"] is True

    items = client.get("/api/tasks").get_json()
    assert len(items) == 2
    stored = json.loads(data_file.read_text(encoding="utf-8"))
    assert stored[0]["id"] == second["id"]
    assert stored[1]["id"] == tid

    res = client.delete(f"/api/tasks/{tid}")
    assert res.status_code == 200
    assert client.delete("/api/tasks/not-exist").status_code == 404
    assert len(client.get("/api/tasks").get_json()) == 1


def test_tasks_persist_across_calls(tmp_path, monkeypatch):
    data_file = tmp_path / "nested" / "tasks.json"
    monkeypatch.setattr(tasks_api, "DATA_FILE", data_file)
    client = app_module.app.test_client()
    client.post("/api/tasks", json={"title": "持久化测试"})
    assert data_file.exists()
    items = client.get("/api/tasks").get_json()
    assert items[0]["title"] == "持久化测试"


# ============================================================
# 隔离控制台插件
# ============================================================

def test_terminal_read_recent_output():
    with sandbox._lock:
        old = list(sandbox.buffer)
        sandbox.buffer.clear()
        sandbox.buffer.extend(["line1\n", "line2\n", "line3\n"])
    try:
        res = terminal_plugin.tool_call("terminal_read", {"lines": 2})
        assert "line2" in res["output"] and "line3" in res["output"]
        assert "line1" not in res["output"]
    finally:
        with sandbox._lock:
            sandbox.buffer.clear()
            sandbox.buffer.extend(old)


def test_terminal_exec_requires_confirm_for_dangerous(monkeypatch):
    called = []
    monkeypatch.setattr(sandbox, "write", lambda data: called.append(data))

    res = terminal_plugin.tool_call("terminal_exec", {"command": "rm -rf /workspace"})
    assert res.get("need_confirm") is True
    assert called == []

    res = terminal_plugin.tool_call("terminal_exec", {"command": "rm -rf /workspace", "confirmed": True})
    assert res.get("status") == "ok"
    assert called and called[0].startswith("rm -rf /workspace")


def test_terminal_exec_safe_and_error(monkeypatch):
    called = []
    monkeypatch.setattr(sandbox, "write", lambda data: called.append(data))
    res = terminal_plugin.tool_call("terminal_exec", {"command": "ls -la"})
    assert res["status"] == "ok" and called == ["ls -la\n"]

    def fail(data):
        raise SandboxUnavailable("Docker 沙箱不可用")

    monkeypatch.setattr(sandbox, "write", fail)
    res = terminal_plugin.tool_call("terminal_exec", {"command": "pwd"})
    assert "Docker 沙箱不可用" in res["error"]
