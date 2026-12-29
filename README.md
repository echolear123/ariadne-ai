# Ariadne AI

> **循此红线，洞见万卷。**  
> *"Traced by the red thread, escaping the labyrinth of endless text."*

个人知识库工作台：**RAG 问答 · Markdown 笔记 · 画布卡片 · 统一版本历史 · 多模型隐私路由 · 隔离控制台 · 任务提醒**，保持 Fusion Pixel 像素风与本地优先。  

<p align="center">
  <a href="#-the-legend">名字的浪漫</a> •
  <a href="#-visual-gallery">视觉长廊</a> •
  <a href="#-a-day-in-the-life">交互微剧场</a> •
  <a href="#-anatomical-breakdown">模块的生命力</a> •
  <a href="#-architecture">工程脉络</a> •
  <a href="#-quick-start">点亮红线</a>
</p>

---

## 🧭 The Legend | 名字的浪漫

在古希腊神话中，克里特岛（Crete）的迷宫由巨匠代达罗斯（Daedalus）亲手筑造。迷宫里没有任何死胡同，但每一个转角都与成百上千个相似的通道交错。踏入其中者，并不会碰壁，而是在无穷无尽、大同小异的选择中逐渐耗尽气力，最终迷失。

在数字化时代，**知识的困境也是如此**：
我们不缺文档。数以百计的学术 PDF、工作周报、技术白皮书和代码库，交织成了现代人的"代达罗斯迷宫"。在这个迷宫里，你很难找到一堵直接挡住你的"死墙"，但你会在无数个语义相近的段落和数据中打转，迷失方向。

**Ariadne**（阿里阿德涅）正是为了给你递上一根突破迷雾的"红线"而生：
*   **你**，是踏入知识迷宫的行者（Theseus）。
*   **Ariadne**，不在迷宫里凭空创造路标，而是**通过一根由语义、上下文与逻辑编织而成的红线**，一头系在你的问题上，一头探入知识的最深处，带你安全折返。

---

## 🖼️ Visual Gallery | 视觉长廊

Ariadne 采用 **Fusion Pixel 10px Monospaced** 像素字体与复古位图美学，将经典像素游戏的怀旧感与现代化 AI 交互无缝融合。粗边框、硬阴影、Game Boy 调色盘般的绿色系配色，每一处细节都在向黄金像素时代致敬。

### 1. 🌌 登录：麦金塔动态星空 x 像素迷宫 (`login.png`)
*   **动态背景**：向早期 Macintosh (麦金塔) 经典屏保壁纸致敬的 WebGL 动态画布，根据设备时间变幻微光色彩。
*   **红线跟随**：鼠标移动时产生婉约红线拖尾效果——Ariadne 在伸手触碰你。
*   **像素卡片**：白色像素风登录卡片悬浮于动态背景之上，卡片内部暗藏渐变的动态迷宫，呼应"循红线破局"的主题。

<p align="center">
  <img src="login-v2.png" alt="Ariadne Login - Mac Dynamic + Pixel Maze" width="80%" style="border-radius: 8px; box-shadow: 0 4px 20px rgba(0,0,0,0.15);" />
</p>

### 2. 💬 主对话界面 (`main.png`)
*   **像素工作台布局**：常驻左侧导航栏（对话 / 笔记 / 知识库 / 设置），移动端自动变为底部 Dock；窗口尺寸自适应。
*   **对话交互**：居中阅读流 + 浮动输入卡，`Enter` 发送、`Shift+Enter` 换行，中文输入法防误触，支持首字前「思考中」与「停止生成」；侧栏支持搜索对话、行内删除确认。
*   **`@` 快捷引用**：输入 `@` 弹出文档/笔记选择器，支持键盘上下选择；已选引用以芯片显示，可随时移除，后端将其作为高优先级上下文注入。
*   **个人笔记系统**：Markdown 存储、自动保存、历史版本、全文+语义搜索、标签筛选、文件夹归类、图片粘贴、相关笔记推荐、`[[双向链接]]`、问答一键存为笔记。
*   **多模型 / 隐私分流**：顶栏可切换 Agent 角色与「仅本地」开关，回答气泡显示 `🔒 Local` / `🌐 Cloud` 路由徽章。

<p align="center">
  <img src="main-v2.png" alt="Ariadne Main Chat - Pixel Art UI" width="80%" style="border-radius: 8px; box-shadow: 0 4px 20px rgba(0,0,0,0.15);" />
</p>

### 3. 🗂️ Markdown 画布与知识卡片 (`knowledge.png`)
*   **像素实体**：知识卡片采用粗边框 + 硬阴影的经典像素风格，卡片间可拖拽连线，构建可视化知识图谱。
*   **卡片即 Markdown**：每张卡片的标题与正文都是标准 Markdown，可预览/编辑源码、复制、导出 `.md`、存为个人笔记。
*   **单卡片 AI**：单击卡片打开右侧卡片面板，可对单张卡片提问，或让 AI 扩写、精简、续写、提炼要点、起标题，结果可替换或追加回卡片。
*   **绘图工具**：内置画笔、矩形、圆形、箭头等标注工具，所有元素共享统一的像素美学体系。

<p align="center">
  <img src="knowledge-v2.png" alt="Ariadne Knowledge Canvas - Pixel Cards" width="80%" style="border-radius: 8px; box-shadow: 0 4px 20px rgba(0,0,0,0.15);" />
</p>

### 4. ⚙ 系统设置与多模型路由
*   **动态热更新**：设置写入 `data/settings.json`，保存后立即生效，无需重启；API Key 自动脱敏，避免覆盖真实密钥。
*   **模型供应商**：支持云端与本地（Ollama/OpenAI 兼容）供应商，在线测试连通性。
*   **多 Agent 角色**：每个角色可绑定供应商、System Prompt 与工具集。
*   **隐私分级**：命中密钥 / 身份证号 / 内网 IP 等敏感内容、开启「仅本地」或指定隐私 Agent 时自动切换本地模型。

### 5. 💻 隔离控制台 & 📌 任务提醒卡
*   **隔离控制台**：基于 Docker 沙箱容器的 PTY 终端，SSE 流式回传，xterm 按需加载；支持清屏、提取日志为笔记，Agent 可通过 `terminal_read` / `terminal_exec` 协作（高危命令需确认）。
*   **任务提醒卡**：像素风优先级任务卡（紧急 / 高优 / 普通 / 低优），支持到期时间与定时提醒，数据保存在本地 `data/tasks.json`。

---

## ✨ Core Capabilities | 核心能力

- **本地优先的 RAG**：文档解析 → 切片 → bge Embedding → ZVec → 语义 + 关键词混合召回 → 上下文组装 → SSE 流式回答；支持角色化技能与插件工具。
- **个人笔记即 Markdown**：`notes/` 为唯一数据源，可直接用 Obsidian / 编辑器管理；笔记在检索结果中优先级最高。
- **画布卡片即 Markdown**：像素卡片可拖拽连线，单击打开单卡片面板，可提问、扩写、精简、续写、起标题，或导出 `.md` / 存为笔记。
- **统一版本历史**：类 Git 内容寻址快照 + 提交链 + diff + 回滚，笔记与画布共用；连续编辑自动合并且不丢历史。
- **Markdown 排版引擎**：对话 / 笔记 / 卡片共用渲染器，支持目录、代码块复制、表格横向滚动、任务列表与安全外链。
- **像素工作台与无障碍**：自定义 16×16 像素图标、统一焦点环、`aria` 语义、`prefers-reduced-motion`、移动端适配；首屏路由懒加载，xterm 仅在打开控制台时下载。

---

## 🎬 A Day in the Life | 交互微剧场

为了让你直观感受 Ariadne 的温度，不妨想象这样一个日常场景：

> **场景**：你刚刚接手了一个拥有数万行代码和几百页老旧设计文档的庞大开源项目。你需要立刻找出其中 `session` 模块在异常断网时的重连机制。
> 
> *   **传统方式**：你打开搜索，输入 `reconnect`，得到了 200 个匹配结果。你开始一页页点开，在无数个类似的代码块里昏昏欲睡。
> *   **Ariadne 的红线**：
>     1.  你上传了所有的设计文档，并在对话框里敲下：*"帮我看看，当网络断开时，系统是如何尝试重连的？有次数限制吗？"*
>     2.  **Router** 敏锐地捕捉到了你的意图，它明白这不是一个简单的定义查询，而是一个需要"时序推导"的复杂问题。
>     3.  **Long Memory** 在向量空间里瞬间穿梭，顺着红线，在 300 页文档的第 12 页（协议描述）和第 142 页（异常类设计）找到了线索，并将它们拽入 **Fast Memory**。
>     4.  **Reviewer** 在后台静静审视，发现生成的草稿中将"最大重连 3 次"误写成了"5 次"，它立刻对照原文进行纠偏，擦除幻觉。
>     5.  最终，你得到了一个干净、精准、带引用出处的回答：*"系统会在网络断开 5 秒后启动指数退避重连，最大限制为 3 次，详见文档《API设计协议》第 12 页。"*

这一套行云流水的动作，全部在几秒钟内无声完成。

---

## 🧠 Anatomical Breakdown | 模块的生命力

Ariadne 拒绝堆砌无意义的工程复杂性。它的每一个组件都如同身体的器官，有着明确的职责和默契的配合：

### 🚦 意图路由器 (Router) —— 敏锐的耳目
并非所有的提问都需要大海捞针，也并非所有的闲聊都需要调动整座图书馆。
*   **功能描述**：Router 是系统的门卫。它通过极轻量的语义分析，在毫秒级内判断你的输入是简单的日常寒暄、复杂的学术检索，还是需要调用外部工具（比如计算器、统计插件）的特定任务。
*   **生动细节**：当你说 *"你好啊"*，它会温柔地直接回应；当你说 *"帮我算一下这篇报告里第三章的数据总和"*，它会微笑着将任务派发给 **Calculator** 插件，绝不走一丝弯路。

### 🧠 快闪与长效记忆 (Fast & Long Memory) —— 呼吸与烙印
人脑的记忆分为瞬时和长效，Ariadne 亦然。
*   **Fast Memory (会话快闪)**：它就像你摊在书桌上、正拿在手里写写画画的草稿纸。它只负责保存当前对话的上下文、语气和刚刚提到的代词。它转瞬即逝，却保证了对话的流畅和自然。
*   **Long Memory (长效沉淀)**：它是你书架上整齐码放的硬壳书。它通过本地向量化技术（Vector Store），将你上传的所有 PDF 和 Markdown 默默解构成一片拥有无限维度的"知识星空"。

### ⚖️ 结果审校者 (Reviewer) —— 严苛的考证癖
模型的"幻觉"就像迷宫里的海市蜃楼，常常让人信以为真。
*   **功能描述**：Reviewer 是一个静态的后台质检员。在任何答案返回给你之前，它都会拿出一张严格的核对清单（Checklist）：*这句话在原文里有根据吗？数据来源是否对得上？是不是模型自己编造的？*
*   **生动细节**：如果大模型在生成答案时，凭空捏造了一个并不存在的概念，Reviewer 会在后台直接"驳回重写"，直到答案中的每一个字、每一次引用都铁证如山。

### 🧭 多模型路由 (ModelRouter) —— 知进退的守门人
*   根据所选 Agent、内容敏感度与任务类型（对话 / 标题 / 摘要）选择云端或本地模型。
*   支持「仅本地」强制隔离与敏感正则自动降级，回答附带实际路由来源徽章。

### 🕘 统一版本引擎 (VersionStore) —— 时间线上的回溯者
*   内容寻址对象 + 提交链 + HEAD 指针，笔记与画布共享同一套类 Git 历史。
*   支持 amend 合并、diff 查看、回滚（回滚本身生成新提交，不破坏现有历史）。

### 🧱 隔离控制台 (Sandbox Terminal) —— 有边界的实验场
*   Docker 容器限制内存与 CPU，挂载 `workspace/`，通过 PTY + SSE 与前端终端双向同步。
*   Agent 可读取终端输出并发送命令，高危命令必须经过用户确认。

---

## 🏗️ Technical Architecture | 工程脉络

如果你想深入阅读或修改代码，可以顺着以下脉络探索 Ariadne 的身体：

```text
ariadne/
├── app.py                  # Flask 入口：注册蓝图 + 静态资源 + SPA fallback
├── api/                    # Web API 蓝图 (按领域拆分)
│   ├── deps.py             # Agent 懒加载单例
│   ├── auth.py             # 登录
│   ├── chat.py             # 会话 + SSE 聊天 + @引用透传
│   ├── canvas.py           # 画布 CRUD + 单卡片 AI
│   ├── notes.py            # 个人笔记
│   ├── documents.py        # 文档上传/下载/删除 + 图片上传
│   ├── settings.py         # 动态配置与供应商连通性测试
│   ├── tasks.py            # 优先级任务提醒 CRUD
│   ├── terminal.py         # 隔离控制台 SSE 与输入转发
│   ├── versions.py         # 统一版本历史 API
│   └── system.py           # 插件、审计、向量库管理
├── services/               # 跨模块共享服务
│   ├── canvas_store.py     # 画布唯一读写入口 (原子写 + 锁)
│   ├── config_manager.py   # 运行时配置热更新 (data/settings.json)
│   ├── version_store.py    # 统一版本引擎：内容寻址快照 / 提交链 / diff
│   └── sandbox_terminal.py # Docker 沙箱会话 + 输出环形缓冲
├── core/               
│   ├── agent.py            # 主代理：红线的提灯人，负责协调全局
│   ├── router.py           # 意图路由器：技能匹配 / 引用注入 / 工具循环
│   ├── model_router.py     # 多模型路由 + 敏感内容隐私分流
│   ├── reviewer.py         # 审校机制：后台纠偏与 FAQ 沉淀
│   ├── context_builder.py  # 上下文组装：引用 / 记忆 / 技能 / 历史
│   └── session.py          # 会话与计划：多轮对话、摘要压缩、任务步骤
├── memory/             
│   ├── fast_memory.py      # 短期记忆：schema / index / 纠错 / 实体
│   ├── long_memory.py      # 长期记忆：向量 + 关键词混合召回与优先级排序
│   ├── notes_memory.py     # 个人笔记：Markdown 为唯一数据源，增量写入索引
│   └── vector_store.py     # 向量基座：ZVec + Embedding
├── notes/                  # 个人笔记目录 (Markdown + frontmatter，可直接用编辑器管理)
├── data/                   # 运行时数据 (settings.json / tasks.json，本地忽略)
├── plugins/            
│   ├── calculator/         # 精准计算：涉及数字，绝不用感性的大模型猜测
│   ├── canvas_md/          # 画布白板：卡片 Markdown + 单卡片 AI + 节点工具
│   ├── doc_stats/          # 文档度量：一秒看透上传文档的字数与结构
│   └── sandbox_terminal/   # 终端协作工具：terminal_read / terminal_exec
├── tools/              
│   └── pdf_page_reader.py  # 解析利刃：干净利落地剖开 PDF，提取最纯粹的文本
├── tests/                  # pytest 回归测试 (笔记/画布/FAQ/引用/任务/路由)
└── frontend/           
    └── src/                # 像素风 (Fusion Pixel) 前端面板 (React + Vite)
        ├── components/     # AppShell / PixelIcon / PixelFeedback / MentionPicker
        │                   # VersionPanel / TerminalDrawer / TaskCardPanel ...
        ├── pages/          # Chat / NotesPage / CanvasPage / DocumentManager / SettingsPage
        │   └── canvas/     # 画布样式 / 绘图工具 / 单卡片面板
        ├── markdown/       # Markdown 排版渲染引擎 (chat/note/card 三套变体)
        └── styles/app.css  # 像素工作台布局 / 响应式 / 无障碍样式
```

## 🎨 Design System | 像素设计系统

| 元素 | 规格 |
|------|------|
| 字体 | Fusion Pixel 10px Monospaced (Latin + CJK) |
| 主背景 | `#eaf6f0` / `#f4f9f4` (浅绿) |
| 卡片/面板 | `#ffffff` (白色) |
| 边框 | 3-4px solid `#0f3d2a` (深绿) |
| 阴影 | `4px 4px 0px #0f3d2a` (硬像素阴影) |
| 按钮蓝 | `#476aed` |
| 按钮绿 | `#178351` |
| 强调红 | `#eb7a7a` |
| 图标 | 16×16 `crispEdges` 像素 SVG，统一 currentColor |
| 布局 | 左侧常驻导航栏 + 居中阅读流 + 浮动输入卡；≤900px 底部 Dock |
| 动效 | 120–200ms transform/opacity 反馈，尊重 `prefers-reduced-motion` |
| 登录背景 | macOS WebGL 动态壁纸 + 红色拖尾光标 |

---

## 🛠️ Quick Start | 点亮红线

### 方式一：快速部署（推荐，生产模式）

```bash
git clone https://github.com/echolear123/ariadne-ai.git
cd ariadne-ai

# 1. 安装依赖
pip install -r requirements.txt

# 2. 配置环境变量
cp .env.example .env              # 填入你的 SiliconFlow API Key

# 3. 启动（单命令，含前端）
python run.py
```

打开浏览器访问 **http://localhost:7860**，使用默认账号 `admin` / `admin123` 登录。如需增删用户，编辑 `config.py` 中的 `USERS` 字典即可。
> **提示**：如果你修改了 `config.py`，在执行 `git pull` 更新前建议先 `git stash` 暂存本地修改，更新后再 `git stash pop` 恢复。`config.example.py` 保留为默认配置参考。

### 方式二：开发模式（前后端分离）

```bash
# 终端 1：启动后端
python app.py

# 终端 2：启动前端开发服务器
cd frontend
npm install
npm run dev
```

前端开发服务器默认运行在 **http://localhost:3000**，会自动代理 API 请求到后端 7860 端口。

### 内置 Ariadne Library（电子书库 + AI 伴读）

书库核心引擎是独立的 Go 二进制，首次使用前需要先构建，再启动 Python 服务：

```bash
# 在项目根目录执行（Windows 输出文件名改为 ebook-core.exe）
cd engines/ebook-core
CGO_ENABLED=0 go build -trimpath -o ../../bin/ebook-core ./cmd/ebook-core
cd ../..
python run.py
```

启动后在左侧导航进入「书库」（`/library`），支持拖拽导入 EPUB / PDF / TXT / MD / MOBI / AZW3 / CBZ、Calibre 风格 DSL 搜索与筛选、元数据刮削、内置阅读器（分页/滚动、主题与字体、划线批注、AI 伴读）以及 OPDS 1.2 订阅（`http://localhost:7860/api/library/opds`，需携带 `X-User-Id` 请求头）。书库数据位于 `library/`，阅读进度与批注位于 `library-user.db`，构建产物位于 `bin/`，均已加入 `.gitignore`。

### .env 配置说明

```bash
# 必填：SiliconFlow API Key（在 https://siliconflow.cn 注册获取）
SF_API_KEY=sk-xxxxxxxxxxxxxxxx

# 以下为可选配置，保持默认即可正常使用
SF_BASE_URL=https://api.siliconflow.cn/v1
LLM_MODEL=Qwen/Qwen3-8B
EMBEDDING_MODEL=BAAI/bge-large-zh-v1.5
WEB_HOST=0.0.0.0
WEB_PORT=7860

# 本地隐私模型 (可选，启动 Ollama 后使用)
OLLAMA_BASE_URL=http://localhost:11434/v1
OLLAMA_MODEL=qwen2.5:7b
```

> **注意**：配置值不要加引号或反引号，直接写即可。例如 `SF_API_KEY=sk-xxx` 而不是 `SF_API_KEY="sk-xxx"`。  
> 模型供应商、多 Agent 角色与隐私路由可在页面的「设置」中热修改，保存到 `data/settings.json` 后立即生效，无需重启。使用隔离控制台需额外安装 Docker 与 `docker` Python SDK（见 `requirements.txt`）。

### 方式三：Docker 部署

```bash
docker build -t ariadne-ai .
docker run -p 7860:7860 -e SF_API_KEY=sk-xxx ariadne-ai
```

---

## 🤝 Contribution & License | 协力与许可

Ariadne 采用 Apache-2.0 许可证开源。

我们不希望 Ariadne 成为一个冷冰冰的、被大公司垄断的代码堆。它属于每一个讨厌在文档堆里浪费生命的开发者。如果你有更好的解析算法、更聪明的检索思路、或者发现了一个小 Bug，请毫不犹豫地向我们提交 Pull Request。

让我们共同编织这根能够穿透迷雾的红线。
