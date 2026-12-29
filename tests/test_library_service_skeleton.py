"""Ariadne Library 服务骨架测试（Phase 0，不依赖真实 ebook-core 二进制）"""

import dataclasses
import json
import subprocess
from pathlib import Path

import pytest

from services import library_service as ls
from services.library_service import (
    EngineError,
    EngineResponse,
    EngineVersion,
    Err,
    Ok,
    RunnerResult,
    build_argv,
    create_library_service,
    encode_payload,
    parse_envelope,
    resolve_engine_path,
    resolve_library_paths,
    resolve_library_root,
)


# ============================================================
# 测试替身
# ============================================================

class FakeRunner:
    """记录调用并按顺序返回预设响应（或抛出异常）。"""

    def __init__(self, responses):
        self.responses = list(responses)
        self.calls = []

    def __call__(self, argv, stdin_text):
        self.calls.append((list(argv), stdin_text))
        if not self.responses:
            raise AssertionError("unexpected runner call")
        response = self.responses.pop(0)
        if isinstance(response, BaseException):
            raise response
        return response


def ok_stdout(data, *, warnings=None):
    return json.dumps(
        {
            "ok": True,
            "data": data,
            "warnings": warnings or [],
            "meta": {"engine_version": "0.1.0-dev", "contract_version": "1"},
        },
        ensure_ascii=False,
    )


def err_stdout(code, message, details=None):
    return json.dumps(
        {
            "ok": False,
            "error": {"code": code, "message": message, "details": details or {}},
            "warnings": [],
            "meta": {"engine_version": "0.1.0-dev", "contract_version": "1"},
        },
        ensure_ascii=False,
    )


def version_payload():
    return {
        "engine_version": "0.1.0-dev",
        "contract_version": "1",
        "capabilities": [],
    }


# ============================================================
# 纯函数：路径与参数
# ============================================================

def test_resolve_paths_from_root(tmp_path):
    root = tmp_path / "library"
    paths = resolve_library_paths(root, user_db=tmp_path / "library-user.db")

    assert paths.root == root.resolve()
    assert paths.metadata_db == root.resolve() / "metadata.db"
    assert paths.fts_db == root.resolve() / "full-text-search.db"
    assert paths.books_dir == root.resolve() / "books"
    assert paths.user_db == tmp_path / "library-user.db"
    assert paths.to_dict()["metadata_db"] == str(paths.metadata_db)


def test_resolve_library_root_prefers_explicit_argument(tmp_path):
    explicit = tmp_path / "explicit"
    resolved = resolve_library_root(explicit)
    assert resolved == explicit.resolve()
    assert resolved != resolve_library_root(None)


def test_resolve_engine_path_prefers_explicit_argument(tmp_path):
    engine = tmp_path / "ebook-core.exe"
    assert resolve_engine_path(engine) == engine
    assert resolve_engine_path(None) == Path(ls.config.EBOOK_CORE_BIN).expanduser()


def test_build_argv_without_root():
    argv = build_argv("/usr/local/bin/ebook-core", "version")
    assert argv == ["/usr/local/bin/ebook-core", "version"]


def test_build_argv_with_root(tmp_path):
    root = tmp_path / "library"
    argv = build_argv("ebook-core", "list", root)
    assert argv == ["ebook-core", "--library-root", str(root), "list"]


def test_encode_payload_compact_and_unicode():
    assert encode_payload(None) == "{}"
    assert encode_payload({}) == "{}"
    assert encode_payload({"q": "科幻", "limit": 10}) == '{"q":"科幻","limit":10}'


def test_encode_payload_rejects_non_mapping():
    with pytest.raises(TypeError):
        encode_payload(["not", "a", "mapping"])


# ============================================================
# 纯函数：信封解析
# ============================================================

def test_parse_envelope_success():
    raw = ok_stdout({"engine_version": "1.2.3"}, warnings=["w1"])
    result = parse_envelope(raw)

    assert isinstance(result, Ok)
    response = result.value
    assert isinstance(response, EngineResponse)
    assert response.data == {"engine_version": "1.2.3"}
    assert response.warnings == ("w1",)
    assert response.meta["contract_version"] == "1"


def test_parse_envelope_failure():
    raw = err_stdout("E_NOT_FOUND", "book not found", {"book_id": 7})
    result = parse_envelope(raw, exit_code=3)

    assert isinstance(result, Err)
    error = result.error
    assert error.code == "E_NOT_FOUND"
    assert error.message == "book not found"
    assert error.details == {"book_id": 7}
    assert error.exit_code == 3


@pytest.mark.parametrize(
    "raw",
    [
        "",
        "   ",
        "{broken",
        "[]",
        '"text"',
        json.dumps({"data": {}}),
        json.dumps({"ok": "true", "data": {}}),
        json.dumps({"ok": True, "warnings": "x", "data": {}}),
        json.dumps({"ok": True, "warnings": [], "data": []}),
        json.dumps({"ok": True, "warnings": []}),
        json.dumps({"ok": False, "warnings": []}),
        json.dumps({"ok": False, "warnings": [], "error": "boom"}),
        json.dumps({"ok": False, "warnings": [], "error": {"message": "x"}}),
        json.dumps({"ok": False, "warnings": [], "error": {"code": "E_IO", "message": 1}}),
        json.dumps({"ok": False, "warnings": [], "error": {"code": "E_IO", "message": "x", "details": []}}),
        json.dumps({"ok": True, "warnings": [], "data": {}, "meta": []}),
    ],
)
def test_parse_envelope_protocol_errors(raw):
    result = parse_envelope(raw, exit_code=2)
    assert isinstance(result, Err)
    assert result.error.code == "E_ENGINE_PROTOCOL"
    assert result.error.exit_code == 2


# ============================================================
# 不可变模型
# ============================================================

def test_result_and_error_are_frozen():
    ok = Ok({"a": 1})
    with pytest.raises(dataclasses.FrozenInstanceError):
        ok.value = {}

    err = Err(EngineError("E_IO", "disk", {"path": "a"}))
    with pytest.raises(dataclasses.FrozenInstanceError):
        err.error = None

    copied = err.error.to_dict()
    copied["details"]["path"] = "mutated"
    assert err.error.details == {"path": "a"}


def test_engine_version_to_dict():
    version = EngineVersion("0.1.0-dev", "1", ("format:EPUB",))
    assert version.to_dict() == {
        "engine_version": "0.1.0-dev",
        "contract_version": "1",
        "capabilities": ["format:EPUB"],
    }


# ============================================================
# 服务工厂与调用
# ============================================================

def test_service_version_success(tmp_path):
    runner = FakeRunner([RunnerResult(0, ok_stdout(version_payload()))])
    engine = tmp_path / "ebook-core.exe"
    service = create_library_service(tmp_path / "lib", engine_path=engine, runner=runner)

    result = service.version()

    assert isinstance(result, Ok)
    assert result.value == EngineVersion("0.1.0-dev", "1", ())
    assert len(runner.calls) == 1
    argv, stdin_text = runner.calls[0]
    assert argv == [str(engine), "--library-root", str((tmp_path / "lib").resolve()), "version"]
    assert stdin_text == "{}"
    assert service._state["calls"] == 1


def test_service_invoke_encodes_payload_and_returns_response(tmp_path):
    runner = FakeRunner([
        RunnerResult(0, ok_stdout({"total": 0, "items": []}, warnings=["partial"])),
    ])
    debug_events, log_events = [], []
    service = create_library_service(
        tmp_path / "lib",
        engine_path=tmp_path / "ebook-core.exe",
        runner=runner,
        on_debug=lambda module, action, detail: debug_events.append((module, action, detail)),
        log=lambda action, level, detail: log_events.append((action, level, detail)),
    )

    result = service.invoke("list", {"q": "科幻", "limit": 10})

    assert isinstance(result, Ok)
    assert result.value.data == {"total": 0, "items": []}
    assert result.value.warnings == ("partial",)
    assert runner.calls[0][1] == '{"q":"科幻","limit":10}'
    assert any(action == "invoke" for _, action, _ in debug_events)
    assert any(level == "WARN" for _, level, _ in log_events)


def test_service_version_missing_engine(tmp_path):
    runner = FakeRunner([FileNotFoundError("no such file")])
    service = create_library_service(
        tmp_path / "lib", engine_path=tmp_path / "missing", runner=runner,
    )

    result = service.version()

    assert isinstance(result, Err)
    assert result.error.code == "E_ENGINE_MISSING"
    assert result.error.exit_code == 127


def test_service_version_timeout(tmp_path):
    runner = FakeRunner([subprocess.TimeoutExpired(cmd="ebook-core", timeout=0.1)])
    service = create_library_service(
        tmp_path / "lib",
        engine_path=tmp_path / "ebook-core.exe",
        runner=runner,
        timeout_seconds=0.1,
    )

    result = service.version()

    assert isinstance(result, Err)
    assert result.error.code == "E_ENGINE_TIMEOUT"
    assert result.error.exit_code == 124


def test_service_version_exec_error(tmp_path):
    runner = FakeRunner([PermissionError("denied")])
    service = create_library_service(
        tmp_path / "lib", engine_path=tmp_path / "ebook-core.exe", runner=runner,
    )

    result = service.version()

    assert isinstance(result, Err)
    assert result.error.code == "E_ENGINE_EXEC"
    assert result.error.exit_code == 126


def test_service_propagates_engine_error_envelope(tmp_path):
    runner = FakeRunner([
        RunnerResult(2, err_stdout("E_INVALID_INPUT", "unknown command: foo", {"command": "foo"}), ""),
    ])
    service = create_library_service(
        tmp_path / "lib", engine_path=tmp_path / "ebook-core.exe", runner=runner,
    )

    result = service.invoke("foo", {})

    assert isinstance(result, Err)
    assert result.error.code == "E_INVALID_INPUT"
    assert result.error.message == "unknown command: foo"
    assert result.error.details == {"command": "foo"}
    assert result.error.exit_code == 2


def test_service_rejects_malformed_stdout(tmp_path):
    runner = FakeRunner([RunnerResult(1, "not json", "panic trace")])
    service = create_library_service(
        tmp_path / "lib", engine_path=tmp_path / "ebook-core.exe", runner=runner,
    )

    result = service.version()

    assert isinstance(result, Err)
    assert result.error.code == "E_ENGINE_PROTOCOL"
    assert result.error.exit_code == 1
    assert result.error.details["stderr"] == "panic trace"


def test_service_rejects_success_envelope_with_nonzero_exit(tmp_path):
    runner = FakeRunner([RunnerResult(1, ok_stdout(version_payload()), "")])
    service = create_library_service(
        tmp_path / "lib", engine_path=tmp_path / "ebook-core.exe", runner=runner,
    )

    result = service.version()

    assert isinstance(result, Err)
    assert result.error.code == "E_ENGINE_PROTOCOL"
    assert result.error.exit_code == 1


def test_service_version_rejects_bad_payload(tmp_path):
    cases = [
        {"engine_version": "", "contract_version": "1", "capabilities": []},
        {"engine_version": "1", "capabilities": []},
        {"engine_version": "1", "contract_version": "1", "capabilities": "nope"},
        {"engine_version": "1", "contract_version": "1", "capabilities": [1]},
    ]
    for data in cases:
        runner = FakeRunner([RunnerResult(0, ok_stdout(data))])
        service = create_library_service(
            tmp_path / "lib", engine_path=tmp_path / "ebook-core.exe", runner=runner,
        )
        result = service.version()
        assert isinstance(result, Err), data
        assert result.error.code == "E_ENGINE_PROTOCOL", data


def test_service_invoke_validates_arguments_without_spawning(tmp_path):
    runner = FakeRunner([])
    service = create_library_service(
        tmp_path / "lib", engine_path=tmp_path / "ebook-core.exe", runner=runner,
    )

    bad_command = service.invoke("", {})
    assert isinstance(bad_command, Err)
    assert bad_command.error.code == "E_INVALID_INPUT"

    flag_command = service.invoke("--version", {})
    assert isinstance(flag_command, Err)
    assert flag_command.error.code == "E_INVALID_INPUT"

    bad_payload = service.invoke("list", ["not", "a", "mapping"])
    assert isinstance(bad_payload, Err)
    assert bad_payload.error.code == "E_INVALID_INPUT"

    unserializable = service.invoke("list", {"bad": object()})
    assert isinstance(unserializable, Err)
    assert unserializable.error.code == "E_INVALID_INPUT"

    assert runner.calls == []
    assert service._state["calls"] == 0


def test_service_health_success(tmp_path):
    runner = FakeRunner([RunnerResult(0, ok_stdout(version_payload()))])
    engine = tmp_path / "ebook-core.exe"
    engine.write_text("fake", encoding="utf-8")
    service = create_library_service(
        tmp_path / "lib", engine_path=engine, runner=runner,
    )

    result = service.health()

    assert isinstance(result, Ok)
    payload = result.value
    assert payload["engine_exists"] is True
    assert payload["engine_version"] == "0.1.0-dev"
    assert payload["contract_version"] == "1"
    assert payload["paths"]["metadata_db"].endswith("metadata.db")
    assert payload["paths"]["user_db"].endswith("library-user.db")


def test_service_health_propagates_error(tmp_path):
    runner = FakeRunner([FileNotFoundError("missing")])
    service = create_library_service(
        tmp_path / "lib", engine_path=tmp_path / "missing", runner=runner,
    )

    result = service.health()

    assert isinstance(result, Err)
    assert result.error.code == "E_ENGINE_MISSING"
