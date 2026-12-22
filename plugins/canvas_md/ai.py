"""画布单卡片 AI 操作 - 卡片正文始终是纯 Markdown"""

CARD_AI_ACTIONS = {
    "ask": "回答用户关于这张卡片的问题，不要重写卡片内容。",
    "edit": "按用户指令修改这张卡片的内容。",
    "expand": "在保留原意的前提下扩写这张卡片，补充概念、细节和例子。",
    "condense": "精简这张卡片，保留关键信息，删掉冗余表述。",
    "continue": "顺着卡片现有内容自然续写，不要重复已有内容。",
    "outline": "把卡片内容重整为层次清晰的 Markdown 要点大纲。",
    "title": "为这张卡片拟一个简短、准确的中文标题。",
}

_CARD_SYSTEM_PROMPT = (
    "你是画布卡片助手，画布上的每张卡片都是纯 Markdown 文本。\n"
    "修改类任务：只输出可以直接写入卡片的 Markdown 原文，"
    "不要用 ``` 包裹整段内容，不要任何解释、前言或结语。\n"
    "提问类任务：用简洁的 Markdown 回答，优先依据卡片已有内容，"
    "信息不足时明确说明缺少哪些信息，不要编造。"
)


def neighbor_context(canvas: dict, node_id: str) -> str:
    """收集与该卡片直接相连的卡片，作为单卡片 AI 的补充上下文"""
    nodes = {n.get("id"): n for n in canvas.get("nodes", [])}
    lines = []
    for edge in canvas.get("edges", []):
        if edge.get("source") != node_id and edge.get("target") != node_id:
            continue
        src = nodes.get(edge.get("source"), {})
        tgt = nodes.get(edge.get("target"), {})
        src_title = (src.get("data") or {}).get("title", edge.get("source", ""))
        tgt_title = (tgt.get("data") or {}).get("title", edge.get("target", ""))
        lines.append(f"- 「{src_title}」→「{tgt_title}」{edge.get('label') or ''}")
    return "\n".join(lines)


def strip_code_fence(text: str) -> str:
    """去掉模型偶尔包在外层的 ```markdown 代码块"""
    text = (text or "").strip()
    if text.startswith("```") and text.endswith("```") and text.count("```") >= 2:
        lines = text.splitlines()
        if len(lines) >= 2:
            return "\n".join(lines[1:-1]).strip()
    return text


def build_messages(canvas: dict, node: dict, action: str, instruction: str = "") -> list:
    card = node.get("data") or {}
    title = card.get("title") or "未命名卡片"
    content = card.get("content") or "(空卡片)"
    neighbors = neighbor_context(canvas, node.get("id", ""))

    parts = [
        f"画布名称: {canvas.get('title') or '未命名'}",
        f"卡片标题: {title}",
        "",
        "卡片当前 Markdown 内容:",
        content,
    ]
    if neighbors:
        parts += ["", "与该卡片相连的其他卡片:", neighbors]
    parts += ["", f"任务: {CARD_AI_ACTIONS[action]}"]
    if instruction:
        parts += ["", f"用户要求: {instruction}"]
    if action == "title":
        parts += ["", "只输出标题文本本身，不要引号、不要标点结尾。"]

    return [
        {"role": "system", "content": _CARD_SYSTEM_PROMPT},
        {"role": "user", "content": "\n".join(parts)},
    ]


def run_card_ai(llm_client, llm_model: str, canvas: dict, node: dict,
                action: str, instruction: str = "") -> str:
    """执行单卡片 AI 操作，返回 Markdown 文本 (不直接改画布)"""
    if action not in CARD_AI_ACTIONS:
        raise ValueError(f"不支持的操作: {action}")
    if action == "edit" and not (instruction or "").strip():
        raise ValueError("缺少修改指令")
    if node.get("type") == "image":
        raise ValueError("图片卡片不支持文本 AI 操作")

    resp = llm_client.chat.completions.create(
        model=llm_model,
        messages=build_messages(canvas, node, action, instruction.strip()),
        temperature=0.4,
    )
    return strip_code_fence(resp.choices[0].message.content)
