"""隔离控制台插件 - 让 AI 读取 / 操作人机共用终端

工具:
- terminal_read(lines): 读取终端最近输出
- terminal_exec(command, confirmed): 向终端输入命令；高危命令需 confirmed=True
"""

from services.sandbox_terminal import SandboxUnavailable, sandbox

DANGEROUS_PREFIXES = ("rm ", "mkfs", "dd ", "chmod 777", "curl ", "wget ")


def tool_call(tool_name: str, arguments: dict) -> dict:
    arguments = arguments or {}
    if tool_name == "terminal_read":
        try:
            lines = int(arguments.get("lines", 80))
        except (TypeError, ValueError):
            lines = 80
        return {
            "output": sandbox.read_recent_output(max(1, min(lines, 300))),
            "status": sandbox.status(),
        }

    if tool_name == "terminal_exec":
        command = str(arguments.get("command") or "").strip()
        if not command:
            return {"error": "command 不能为空"}
        confirmed = bool(arguments.get("confirmed", False))
        if not confirmed and any(command.startswith(p) for p in DANGEROUS_PREFIXES):
            return {
                "need_confirm": True,
                "message": f"[NEED_CONFIRM] 即将执行高危命令: `{command}`，请用户在控制台确认。",
            }
        try:
            sandbox.write(command.rstrip("\n") + "\n")
        except SandboxUnavailable as e:
            return {"error": str(e)}
        return {"status": "ok", "message": f"已发送到终端: {command}"}

    return {"error": f"未知工具: {tool_name}"}
