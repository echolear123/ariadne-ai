"""人机共用隔离控制台 - Docker 沙箱会话

- 容器内 /bin/bash PTY，工作目录挂载到项目 workspace/
- 环形缓冲区保留最近输出，供 AI 工具读取
- 支持多订阅者广播 (Flask SSE)
- Docker SDK / Docker daemon 不可用时优雅降级为明确的错误提示
"""

import collections
import queue
import threading
from pathlib import Path

import config

try:
    import docker
    from docker.errors import ImageNotFound, NotFound
    HAS_DOCKER = True
except Exception:  # pragma: no cover - 环境未安装 docker SDK
    docker = None
    ImageNotFound = Exception
    NotFound = Exception
    HAS_DOCKER = False


class SandboxUnavailable(RuntimeError):
    """Docker 沙箱不可用"""


class SandboxSession:
    def __init__(self, container_name=None, image=None, workspace_dir=None):
        self.container_name = container_name or config.SANDBOX_CONTAINER
        self.image = image or config.SANDBOX_IMAGE
        self.workspace_dir = Path(workspace_dir or config.SANDBOX_WORKSPACE)
        self.buffer = collections.deque(maxlen=300)

        self._listeners = set()
        self._lock = threading.RLock()
        self._client = None
        self._container = None
        self._exec_id = None
        self._raw_sock = None
        self._reader = None
        self._error = None
        self._started = False
        self._closed = False

    # ---- 容器与 PTY ----

    def _run_container(self):
        kwargs = dict(
            command="sleep infinity",
            name=self.container_name,
            detach=True,
            tty=True,
            mem_limit="512m",
            nano_cpus=1_000_000_000,
            volumes={
                str(self.workspace_dir.resolve()): {"bind": "/workspace", "mode": "rw"}
            },
            working_dir="/workspace",
        )
        try:
            return self._client.containers.run(self.image, **kwargs)
        except ImageNotFound:
            self._client.images.pull(self.image)
            return self._client.containers.run(self.image, **kwargs)

    def _ensure_runtime(self):
        if not HAS_DOCKER:
            raise SandboxUnavailable("未安装 Docker Python SDK，请先执行 pip install docker")
        with self._lock:
            try:
                if self._client is None:
                    self._client = docker.from_env()
                    self._client.ping()
                if self._container is None:
                    self.workspace_dir.mkdir(parents=True, exist_ok=True)
                    try:
                        container = self._client.containers.get(self.container_name)
                        if container.status != "running":
                            container.start()
                        self._container = container
                    except NotFound:
                        self._container = self._run_container()
                self._error = None
                return self._container
            except SandboxUnavailable:
                raise
            except Exception as e:
                self._error = str(e)
                raise SandboxUnavailable(f"Docker 沙箱不可用: {e}")

    def _ensure_pty(self):
        if self._started and self._raw_sock is not None:
            return
        with self._lock:
            if self._started and self._raw_sock is not None:
                return
            container = self._ensure_runtime()
            self._closed = False
            exec_id = self._client.api.exec_create(
                container.id, "/bin/bash", stdin=True, tty=True
            )["Id"]
            sock_obj = self._client.api.exec_start(
                exec_id, detach=False, tty=True, socket=True
            )
            raw = getattr(sock_obj, "_sock", None) or getattr(sock_obj, "sock", None) or sock_obj
            self._exec_id = exec_id
            self._raw_sock = raw
            self._started = True
            self._reader = threading.Thread(target=self._read_loop, args=(raw,), daemon=True)
            self._reader.start()

    def _read_loop(self, raw):
        try:
            while not self._closed:
                try:
                    chunk = raw.recv(4096)
                except OSError:
                    break
                if not chunk:
                    break
                text = chunk.decode("utf-8", errors="replace")
                if not text:
                    continue
                with self._lock:
                    self.buffer.append(text)
                    listeners = list(self._listeners)
                for q in listeners:
                    try:
                        q.put_nowait(text)
                    except Exception:
                        pass
        finally:
            with self._lock:
                self._started = False
                self._raw_sock = None
                listeners = list(self._listeners)
            for q in listeners:
                try:
                    q.put_nowait(None)
                except Exception:
                    pass

    # ---- 对外能力 ----

    def ensure_started(self):
        self._ensure_pty()

    def write(self, data: str):
        if not data:
            return
        self._ensure_pty()
        with self._lock:
            raw = self._raw_sock
        if raw is None:
            raise SandboxUnavailable("终端会话未就绪")
        try:
            raw.sendall(data.encode("utf-8"))
        except Exception as e:
            self._error = str(e)
            raise SandboxUnavailable(f"发送终端输入失败: {e}")

    def read_recent_output(self, lines: int = 80) -> str:
        with self._lock:
            text = "".join(self.buffer)
        if not text:
            return ""
        parts = text.splitlines()
        if lines <= 0:
            lines = 80
        return "\n".join(parts[-lines:]) + ("\n" if parts else "")

    def subscribe(self) -> queue.Queue:
        q = queue.Queue(maxsize=500)
        with self._lock:
            self._listeners.add(q)
        return q

    def unsubscribe(self, q: queue.Queue):
        with self._lock:
            self._listeners.discard(q)

    def status(self) -> dict:
        running = False
        try:
            running = bool(self._container and self._container.status == "running")
        except Exception:
            pass
        return {
            "available": bool(HAS_DOCKER and self._error is None),
            "docker_sdk": HAS_DOCKER,
            "container": self.container_name,
            "image": self.image,
            "running": running,
            "error": self._error,
        }


sandbox = SandboxSession()
