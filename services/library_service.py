"""Ariadne Library 服务骨架（Phase 0）。

职责：
- 封装对 Go 核心引擎 ``bin/ebook-core`` 的调用（严格 JSON 信封，契约见 docs/ebook_contract.md 第 5 节）；
- 提供不可变 ``Result`` / ``EngineError`` 与路径解析等纯函数；
- 不直接读写 ``metadata.db`` / ``full-text-search.db``（写入统一收口 Go 引擎）。

工厂：
    create_library_service(
        library_root=None, *, engine_path=None, runner=None,
        timeout_seconds=60.0, on_debug=None, log=None,
    ) -> SimpleNamespace

返回对象含：invoke / version / health / _state。
"""

from __future__ import annotations

import json
import subprocess
from dataclasses import dataclass, field, replace
from pathlib import Path
from types import SimpleNamespace
from typing import Any, Callable, Dict, Generic, Mapping, Optional, Sequence, Tuple, TypeVar, Union

import config
from interfaces.types import DebugCallback, LogCallback

# ============================================================
# 常量
# ============================================================

CONTRACT_VERSION = "1"
DEFAULT_TIMEOUT_SECONDS = 60.0

T = TypeVar("T")
E = TypeVar("E")


# ============================================================
# 不可变结果与错误
# ============================================================

@dataclass(frozen=True)
class Ok(Generic[T]):
    """成功结果。"""
    value: T


@dataclass(frozen=True)
class Err(Generic[E]):
    """失败结果。"""
    error: E


Result = Union[Ok[T], Err[E]]


@dataclass(frozen=True)
class EngineError:
    """统一错误值；exit_code 仅来自 CLI 退出码时非 0。"""
    code: str
    message: str
    details: Dict[str, Any] = field(default_factory=dict)
    exit_code: int = 0

    def to_dict(self) -> Dict[str, Any]:
        return {
            "code": self.code,
            "message": self.message,
            "details": dict(self.details),
            "exit_code": self.exit_code,
        }


@dataclass(frozen=True)
class EngineVersion:
    engine_version: str
    contract_version: str
    capabilities: Tuple[str, ...] = ()

    def to_dict(self) -> Dict[str, Any]:
        return {
            "engine_version": self.engine_version,
            "contract_version": self.contract_version,
            "capabilities": list(self.capabilities),
        }


@dataclass(frozen=True)
class EngineResponse:
    """解析后的引擎成功响应信封。"""
    data: Dict[str, Any]
    warnings: Tuple[str, ...] = ()
    meta: Dict[str, Any] = field(default_factory=dict)


@dataclass(frozen=True)
class LibraryPaths:
    root: Path
    metadata_db: Path
    fts_db: Path
    books_dir: Path
    user_db: Path

    def to_dict(self) -> Dict[str, str]:
        return {
            "root": str(self.root),
            "metadata_db": str(self.metadata_db),
            "fts_db": str(self.fts_db),
            "books_dir": str(self.books_dir),
            "user_db": str(self.user_db),
        }


@dataclass(frozen=True)
class RunnerResult:
    returncode: int
    stdout: str
    stderr: str = ""


RunnerFn = Callable[[Sequence[str], str], RunnerResult]


# ============================================================
# 纯函数：路径、参数与信封解析
# ============================================================

def resolve_library_root(library_root: Optional[Union[str, Path]] = None) -> Path:
    """解析书库根目录：显式参数优先，其次 config（含环境变量覆盖）。"""
    raw: Union[str, Path] = config.LIBRARY_DIR if library_root is None else library_root
    return Path(raw).expanduser().resolve()


def resolve_engine_path(engine_path: Optional[Union[str, Path]] = None) -> Path:
    """解析 ebook-core 可执行文件路径：显式参数优先，其次 config。"""
    raw: Union[str, Path] = config.EBOOK_CORE_BIN if engine_path is None else engine_path
    return Path(raw).expanduser()


def resolve_library_paths(
    root: Union[str, Path],
    user_db: Optional[Union[str, Path]] = None,
) -> LibraryPaths:
    """依据书库根目录推导各数据文件路径（不创建目录）。"""
    base = Path(root).expanduser().resolve()
    user_db_path = Path(config.LIBRARY_USER_DB if user_db is None else user_db).expanduser()
    return LibraryPaths(
        root=base,
        metadata_db=base / "metadata.db",
        fts_db=base / "full-text-search.db",
        books_dir=base / "books",
        user_db=user_db_path,
    )


def build_argv(
    engine_path: Union[str, Path],
    command: str,
    library_root: Optional[Union[str, Path]] = None,
) -> list[str]:
    """构造 CLI 参数数组（不经过 shell）。"""
    argv: list[str] = [str(engine_path)]
    if library_root is not None:
        argv.extend(["--library-root", str(library_root)])
    argv.append(command)
    return argv


def encode_payload(payload: Optional[Mapping[str, Any]]) -> str:
    """将请求对象编码为紧凑 UTF-8 JSON；payload 必须为映射或 None。"""
    if payload is None:
        payload = {}
    if not isinstance(payload, Mapping):
        raise TypeError(f"payload must be a mapping, got {type(payload).__name__}")
    return json.dumps(dict(payload), ensure_ascii=False, separators=(",", ":"))


def parse_envelope(raw: str, *, exit_code: int = 0) -> Result[EngineResponse, EngineError]:
    """解析引擎 stdout 的单个 JSON 信封（纯函数，不修改入参）。"""
    if not isinstance(raw, str) or not raw.strip():
        return Err(EngineError(
            "E_ENGINE_PROTOCOL",
            "engine produced empty output",
            {"exit_code": exit_code},
            exit_code,
        ))
    try:
        obj = json.loads(raw)
    except (json.JSONDecodeError, TypeError) as exc:
        return Err(EngineError(
            "E_ENGINE_PROTOCOL",
            "engine output is not valid JSON",
            {
                "exit_code": exit_code,
                "parse_error": str(exc),
                "stdout_preview": raw[:200],
            },
            exit_code,
        ))
    if not isinstance(obj, dict):
        return Err(EngineError(
            "E_ENGINE_PROTOCOL",
            "engine envelope must be a JSON object",
            {"exit_code": exit_code},
            exit_code,
        ))

    ok = obj.get("ok")
    if not isinstance(ok, bool):
        return Err(EngineError(
            "E_ENGINE_PROTOCOL",
            "envelope field 'ok' must be a boolean",
            {"exit_code": exit_code},
            exit_code,
        ))

    warnings_raw = obj.get("warnings", [])
    if not isinstance(warnings_raw, list) or not all(isinstance(w, str) for w in warnings_raw):
        return Err(EngineError(
            "E_ENGINE_PROTOCOL",
            "envelope field 'warnings' must be an array of strings",
            {"exit_code": exit_code},
            exit_code,
        ))
    meta_raw = obj.get("meta", {})
    if not isinstance(meta_raw, dict):
        return Err(EngineError(
            "E_ENGINE_PROTOCOL",
            "envelope field 'meta' must be an object",
            {"exit_code": exit_code},
            exit_code,
        ))
    warnings = tuple(warnings_raw)
    meta = dict(meta_raw)

    if ok:
        if "data" not in obj or not isinstance(obj["data"], dict):
            return Err(EngineError(
                "E_ENGINE_PROTOCOL",
                "success envelope must contain object field 'data'",
                {"exit_code": exit_code},
                exit_code,
            ))
        return Ok(EngineResponse(data=dict(obj["data"]), warnings=warnings, meta=meta))

    error_raw = obj.get("error")
    if not isinstance(error_raw, dict):
        return Err(EngineError(
            "E_ENGINE_PROTOCOL",
            "failure envelope must contain object field 'error'",
            {"exit_code": exit_code},
            exit_code,
        ))
    code = error_raw.get("code")
    message = error_raw.get("message")
    details = error_raw.get("details", {})
    if not isinstance(code, str) or not code:
        return Err(EngineError(
            "E_ENGINE_PROTOCOL",
            "error.code must be a non-empty string",
            {"exit_code": exit_code},
            exit_code,
        ))
    if not isinstance(message, str):
        return Err(EngineError(
            "E_ENGINE_PROTOCOL",
            "error.message must be a string",
            {"exit_code": exit_code},
            exit_code,
        ))
    if not isinstance(details, dict):
        return Err(EngineError(
            "E_ENGINE_PROTOCOL",
            "error.details must be an object",
            {"exit_code": exit_code},
            exit_code,
        ))
    return Err(EngineError(
        code=code,
        message=message,
        details=dict(details),
        exit_code=exit_code,
    ))


def run_subprocess(
    argv: Sequence[str],
    stdin_text: str,
    timeout_seconds: float = DEFAULT_TIMEOUT_SECONDS,
) -> RunnerResult:
    """默认 runner：通过子进程调用引擎（不经过 shell）。"""
    completed = subprocess.run(
        list(argv),
        input=stdin_text,
        capture_output=True,
        text=True,
        encoding="utf-8",
        errors="replace",
        timeout=timeout_seconds,
        check=False,
    )
    return RunnerResult(
        returncode=completed.returncode,
        stdout=completed.stdout or "",
        stderr=completed.stderr or "",
    )


# ============================================================
# 服务工厂
# ============================================================

def create_library_service(
    library_root: Optional[Union[str, Path]] = None,
    *,
    engine_path: Optional[Union[str, Path]] = None,
    runner: Optional[RunnerFn] = None,
    timeout_seconds: float = DEFAULT_TIMEOUT_SECONDS,
    on_debug: Optional[DebugCallback] = None,
    log: Optional[LogCallback] = None,
) -> SimpleNamespace:
    """创建 Library 服务门面（Phase 0 仅含 invoke/version/health）。"""
    root = resolve_library_root(library_root)
    engine = resolve_engine_path(engine_path)
    paths = resolve_library_paths(root)

    state: Dict[str, Any] = {
        "library_root": root,
        "engine_path": engine,
        "paths": paths,
        "timeout_seconds": float(timeout_seconds),
        "runner": runner if runner is not None else run_subprocess,
        "on_debug": on_debug,
        "log": log,
        "calls": 0,
    }

    def _debug(action: str, detail: Any) -> None:
        cb = state.get("on_debug")
        if cb is not None:
            cb("library_service", action, detail)

    def _log(action: str, level: str, detail: str) -> None:
        cb = state.get("log")
        if cb is not None:
            cb(action, level, detail)

    def invoke(
        command: str,
        payload: Optional[Mapping[str, Any]] = None,
    ) -> Result[EngineResponse, EngineError]:
        """调用 ebook-core 子命令并解析信封。"""
        if not isinstance(command, str) or not command or command.startswith("-"):
            return Err(EngineError(
                "E_INVALID_INPUT",
                "command must be a non-empty string",
                {"command": command},
            ))
        if payload is not None and not isinstance(payload, Mapping):
            return Err(EngineError(
                "E_INVALID_INPUT",
                "payload must be a JSON object",
                {"type": type(payload).__name__},
            ))
        try:
            stdin_text = encode_payload(payload)
        except (TypeError, ValueError) as exc:
            return Err(EngineError(
                "E_INVALID_INPUT",
                "payload is not JSON serializable",
                {"error": str(exc)},
            ))

        engine_path: Path = state["engine_path"]
        argv = build_argv(engine_path, command, state["library_root"])
        state["calls"] += 1
        _debug("invoke", {"command": command, "argv": argv})

        runner: RunnerFn = state["runner"]
        try:
            result = runner(argv, stdin_text)
        except FileNotFoundError as exc:
            _log("library_service", "ERROR", f"engine missing: {engine_path}")
            return Err(EngineError(
                "E_ENGINE_MISSING",
                f"ebook-core not found: {engine_path}",
                {"engine_path": str(engine_path), "error": str(exc)},
                127,
            ))
        except subprocess.TimeoutExpired as exc:
            _log("library_service", "ERROR", f"engine timeout: {command}")
            return Err(EngineError(
                "E_ENGINE_TIMEOUT",
                f"ebook-core timed out after {state['timeout_seconds']}s",
                {"command": command, "timeout_seconds": state["timeout_seconds"]},
                124,
            ))
        except OSError as exc:
            _log("library_service", "ERROR", f"engine exec failed: {exc}")
            return Err(EngineError(
                "E_ENGINE_EXEC",
                f"failed to start ebook-core: {exc}",
                {"engine_path": str(engine_path), "error": str(exc)},
                126,
            ))

        if not isinstance(result, RunnerResult):
            return Err(EngineError(
                "E_ENGINE_PROTOCOL",
                "runner must return RunnerResult",
                {"type": type(result).__name__},
            ))

        parsed = parse_envelope(result.stdout, exit_code=result.returncode)
        if isinstance(parsed, Ok):
            if result.returncode != 0:
                return Err(EngineError(
                    "E_ENGINE_PROTOCOL",
                    "engine returned success envelope with non-zero exit code",
                    {"exit_code": result.returncode, "stderr": result.stderr[:500]},
                    result.returncode,
                ))
            if parsed.value.warnings:
                _log("library_service", "WARN", "; ".join(parsed.value.warnings))
            return parsed

        error = parsed.error
        if error.code == "E_ENGINE_PROTOCOL" and result.stderr.strip():
            error = replace(
                error,
                details={**error.details, "stderr": result.stderr[:500]},
            )
        _debug("invoke_failed", {"command": command, "error": error.to_dict()})
        return Err(error)

    def version() -> Result[EngineVersion, EngineError]:
        """查询引擎版本与契约版本。"""
        response = invoke("version", {})
        if isinstance(response, Err):
            return response
        data = response.value.data
        engine_version = data.get("engine_version")
        contract_version = data.get("contract_version")
        capabilities = data.get("capabilities", [])
        if not isinstance(engine_version, str) or not engine_version:
            return Err(EngineError(
                "E_ENGINE_PROTOCOL",
                "version response missing engine_version",
                {"data": data},
            ))
        if not isinstance(contract_version, str) or not contract_version:
            return Err(EngineError(
                "E_ENGINE_PROTOCOL",
                "version response missing contract_version",
                {"data": data},
            ))
        if not isinstance(capabilities, list) or not all(isinstance(c, str) for c in capabilities):
            return Err(EngineError(
                "E_ENGINE_PROTOCOL",
                "version response capabilities must be an array of strings",
                {"data": data},
            ))
        return Ok(EngineVersion(
            engine_version=engine_version,
            contract_version=contract_version,
            capabilities=tuple(capabilities),
        ))

    def health() -> Result[Dict[str, Any], EngineError]:
        """版本探活 + 路径信息（不创建目录，不检查书库是否已初始化）。"""
        version_result = version()
        if isinstance(version_result, Err):
            return version_result
        v = version_result.value
        return Ok({
            "engine_path": str(state["engine_path"]),
            "engine_exists": state["engine_path"].exists(),
            "library_root": str(state["library_root"]),
            "engine_version": v.engine_version,
            "contract_version": v.contract_version,
            "capabilities": list(v.capabilities),
            "paths": paths.to_dict(),
        })

    return SimpleNamespace(
        invoke=invoke,
        version=version,
        health=health,
        _state=state,
    )


__all__ = [
    "CONTRACT_VERSION",
    "DEFAULT_TIMEOUT_SECONDS",
    "EngineError",
    "EngineResponse",
    "EngineVersion",
    "Err",
    "LibraryPaths",
    "Ok",
    "Result",
    "RunnerFn",
    "RunnerResult",
    "build_argv",
    "create_library_service",
    "encode_payload",
    "parse_envelope",
    "resolve_engine_path",
    "resolve_library_paths",
    "resolve_library_root",
    "run_subprocess",
]
