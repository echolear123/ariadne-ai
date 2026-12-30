# Ariadne Library 契约（v1，已确认冻结）

> 状态：**已确认冻结（Phase 0.1 补丁）**。本文件作为 Phase 1–4 的实现与验收依据；变更须走版本化（见第 12 节）。
>
> 配套文档：[`docs/calibre_algo_spec.md`](calibre_algo_spec.md)
>
> 参考实现位于 `.ref/calibre/`（只读、不入库、不复制 GPL 源码）。

---

## 1. 范围、术语与写入边界

### 1.1 组件

| 组件 | 位置 | 职责 |
| --- | --- | --- |
| Go 核心引擎 | `engines/ebook-core/` → 编译为 `bin/ebook-core`（Windows `bin/ebook-core.exe`） | 多格式解析/转换、全库扫描、SHA-256 去重、`metadata.db` 与 `full-text-search.db` 的建库/读写/迁移、FTS5 索引、Search DSL 编译、ISBN/刮削 |
| Python 胶水与 AI 层 | `services/library_service.py`、`api/library.py`、`plugins/library/` | 调用 `bin/ebook-core`、阅读进度/划线（`library-user.db`）、RAG 入库、Hook 派发、REST/OPDS、Agent 工具、鉴权与审计 |
| React 前端 | `frontend/src/` → 构建到 `static/` | 书架 `LibraryPage`、内置阅读器 `ReaderPage`、AI 伴读抽屉 |

约束：

- Go 引擎**禁止 cgo/FFI**；SQLite 驱动必须支持 FTS5（例如纯 Go 的 `modernc.org/sqlite`）。编译产物固定输出到项目根 `bin/`（已在 `.gitignore`）。
- 第三方依赖仅允许 MIT/BSD/Apache 等宽松许可的纯 Go 库，禁止 GPL/AGPL 与 cgo 绑定。**PDF 底层解析**（交叉引用/对象流解压、字体与中文 ToUnicode CMap 等）允许选用成熟纯 Go 库，不要求从零手写解码器；Phase 1 选用 `github.com/ledongthuc/pdf`（BSD-3-Clause，fork 自 Go 标准库系 `rsc/pdf`，纯 Go，含 ToUnicode CMap 与 Outline 支持），依赖版本与许可证随 `engines/ebook-core/go.mod` 锁定。
- 引擎与 Python 之间只通过 **CLI 严格 JSON 协议**通信（Phase 1–2 不暴露本地 HTTP；若未来增加 HTTP，输入输出语义仍以本契约为准）。
- 现有模块的工厂风格、依赖注入、`SimpleNamespace` 状态字典、鉴权（`X-User-Id`）与审计（`audit.log`）保持不变。

### 1.2 数据所有权（单向写入矩阵）

| 数据 | 存储 | 唯一写入方 | Python 权限 |
| --- | --- | --- | --- |
| 书目元数据、链接表、自定义列 | `library/metadata.db` | Go 引擎 | **只读** |
| 格式文件、封面、`metadata.opf` | `library/books/...` | Go 引擎 | 只读（上传时写入临时区） |
| 全文文本与 FTS5 索引、脏队列 | `library/full-text-search.db` | Go 引擎 | **只读** |
| 阅读进度、划线批注 | `library-user.db` | Python `library_service` | 读写 |
| 笔记 / 画布 / 向量库 | `notes/`、`canvases/`、`tech_bureau_zvec/` | 既有服务 | 复用，不改变格式 |

- 三个 SQLite 库全部开启 `WAL`（`journal_mode=WAL`）；连接参数需 `foreign_keys=ON`。
- `library/` 目录可整体迁移；`library-user.db` 位于项目根（与 `library/` 同级），不随书库目录迁移，避免用户数据混入便携书库。

### 1.3 目录布局

```
<project>/
├── bin/ebook-core(.exe)              # Go 构建产物（忽略）
├── library/                          # 默认 LIBRARY_DIR，可用 ARIADNE_LIBRARY_ROOT 覆盖
│   ├── metadata.db
│   ├── full-text-search.db
│   └── books/
│       └── <author_dir>/<title_dir> (<id>)/
│           ├── metadata.opf          # OPF2 兼容 XML，双写备份
│           ├── cover.jpg             # 可选，原图/裁剪封面
│           ├── thumb.jpg             # 可选，缩略图（≤ 320px 长边）
│           ├── <slug>.<ext>          # 各格式文件（EPUB/PDF/TXT/MD/MOBI/AZW3/CBZ）
│           └── ...
└── library-user.db                   # Python 用户数据（忽略）
```

路径生成规范（纯函数，入契约）：

1. `author_dir`：取 `author_sort`（缺省取第一作者名），无作者取 `unknown`；
2. `title_dir`：取 `title_sort`（缺省 `title`）；
3. 对 `author_dir`/`title_dir` 分段清洗：Unicode NFKC → 空白折叠为单个空格 → 删除控制字符 → 替换 `/ \ : * ? " < > |` 为 `_` → 去除首尾空格与结尾 `.` → 截断到 80 个 Unicode 字符 → 为空则 `unknown`；
4. `<id>` 为 `books.id`（十进制，零填充不做）；导入目录创建前 `id` 已分配（先占位再移动原子替换，失败回滚）；
5. 文件名为清洗后的 `title_sort` + `.` + 小写扩展名（`epub/pdf/txt/md/mobi/azw3/cbz`）；
6. `books.path` 存相对 `library/books/` 的 POSIX 路径（如 `Kovid Goyal/Calibre (12)`）；
7. `update-metadata` 默认 `reshelve=true`：若作者/标题变化导致路径变化，则移动目录并更新 `books.path` 与 `formats.name`；写操作需同一操作内完成，失败回滚路径与数据库。

---

## 2. SQLite Schema（v1）

> 以下 DDL 为契约冻结内容；Go 迁移实现必须与之等价（列名、类型、唯一约束、索引语义）。`<N>` 为动态自定义列 id。所有时间戳为 ISO-8601 UTC 字符串（`YYYY-MM-DDTHH:MM:SSZ` 或带毫秒）。

### 2.1 `library/metadata.db`

```sql
PRAGMA journal_mode = WAL;
PRAGMA synchronous = NORMAL;
PRAGMA foreign_keys = ON;
PRAGMA user_version = 1;
PRAGMA application_id = 0x41524941; -- 'ARIA'

CREATE TABLE library_info (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
-- 至少写入: library_id (UUID), created_at, engine_version

CREATE TABLE books (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  title         TEXT NOT NULL,
  sort          TEXT NOT NULL DEFAULT '',      -- 归一化标题排序键
  author_sort   TEXT NOT NULL DEFAULT '',      -- 归一化作者排序键
  timestamp     TEXT NOT NULL,                 -- 入库时间 ISO-8601 UTC
  last_modified TEXT NOT NULL,
  pubdate       TEXT,                          -- 出版日期 ISO-8601 UTC，可空
  series_index  REAL NOT NULL DEFAULT 1.0,
  isbn          TEXT,                          -- 归一化后的主 ISBN（与 identifiers 同步）
  path          TEXT NOT NULL,                 -- 相对 library/books/ 的 POSIX 路径
  uuid          TEXT NOT NULL UNIQUE,
  cover         TEXT,                          -- 相对书目录的文件名，如 cover.jpg，可空
  rating        INTEGER NOT NULL DEFAULT 0 CHECK (rating BETWEEN 0 AND 5),
  flags         INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX books_title_idx     ON books(sort);
CREATE INDEX books_timestamp_idx ON books(timestamp);
CREATE INDEX books_isbn_idx      ON books(isbn);

CREATE TABLE authors (
  id   INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL COLLATE NOCASE UNIQUE,
  sort TEXT NOT NULL DEFAULT ''
);
CREATE TABLE books_authors_link (
  book     INTEGER NOT NULL REFERENCES books(id)  ON DELETE CASCADE,
  author   INTEGER NOT NULL REFERENCES authors(id) ON DELETE CASCADE,
  position INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (book, author)
);
CREATE INDEX books_authors_link_author_idx ON books_authors_link(author);

CREATE TABLE tags (
  id   INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL COLLATE NOCASE UNIQUE
);
CREATE TABLE books_tags_link (
  book INTEGER NOT NULL REFERENCES books(id) ON DELETE CASCADE,
  tag  INTEGER NOT NULL REFERENCES tags(id)  ON DELETE CASCADE,
  PRIMARY KEY (book, tag)
);
CREATE INDEX books_tags_link_tag_idx ON books_tags_link(tag);

CREATE TABLE publishers (
  id   INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL COLLATE NOCASE UNIQUE
);
CREATE TABLE books_publishers_link (
  book      INTEGER NOT NULL REFERENCES books(id)      ON DELETE CASCADE,
  publisher INTEGER NOT NULL REFERENCES publishers(id) ON DELETE CASCADE,
  PRIMARY KEY (book, publisher)
);

CREATE TABLE series (
  id   INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL COLLATE NOCASE UNIQUE,
  sort TEXT NOT NULL DEFAULT ''
);
CREATE TABLE books_series_link (
  book   INTEGER PRIMARY KEY REFERENCES books(id) ON DELETE CASCADE,
  series INTEGER NOT NULL REFERENCES series(id) ON DELETE CASCADE
);
CREATE INDEX books_series_link_series_idx ON books_series_link(series);

CREATE TABLE languages (
  id   INTEGER PRIMARY KEY AUTOINCREMENT,
  code TEXT NOT NULL COLLATE NOCASE UNIQUE,  -- 归一化小写，ISO 639-1/639-2 或 'und'
  name TEXT NOT NULL DEFAULT ''
);
CREATE TABLE books_languages_link (
  book     INTEGER NOT NULL REFERENCES books(id)     ON DELETE CASCADE,
  language INTEGER NOT NULL REFERENCES languages(id) ON DELETE CASCADE,
  PRIMARY KEY (book, language)
);

CREATE TABLE identifiers (
  id    INTEGER PRIMARY KEY AUTOINCREMENT,
  book  INTEGER NOT NULL REFERENCES books(id) ON DELETE CASCADE,
  type  TEXT NOT NULL COLLATE NOCASE,        -- isbn / google / goodreads / doi / ...
  value TEXT NOT NULL,
  UNIQUE (book, type, value)
);
CREATE INDEX identifiers_lookup_idx ON identifiers(type, value);

CREATE TABLE comments (
  book INTEGER PRIMARY KEY REFERENCES books(id) ON DELETE CASCADE,
  text TEXT NOT NULL DEFAULT ''
);

CREATE TABLE formats (
  id       INTEGER PRIMARY KEY AUTOINCREMENT,
  book     INTEGER NOT NULL REFERENCES books(id) ON DELETE CASCADE,
  format   TEXT NOT NULL COLLATE NOCASE,   -- 归一化大写: EPUB/PDF/TXT/MD/MOBI/AZW3/CBZ
  name     TEXT NOT NULL,                  -- 相对书目录的文件名
  size     INTEGER NOT NULL DEFAULT 0,     -- 文件字节数
  sha256   TEXT NOT NULL,                  -- 小写 64 位十六进制
  added_at TEXT NOT NULL,
  UNIQUE (book, format)
);
CREATE INDEX formats_sha256_idx ON formats(sha256);

CREATE TABLE custom_columns (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  label       TEXT NOT NULL UNIQUE,        -- 不含 '#'；对外/DSL 以 '#label'
  name        TEXT NOT NULL,
  datatype    TEXT NOT NULL CHECK (datatype IN ('text','comments','int','float','bool','datetime','series','enumeration')),
  display     TEXT NOT NULL DEFAULT '{}',  -- JSON 配置
  is_multiple INTEGER NOT NULL DEFAULT 0 CHECK (is_multiple IN (0,1)),
  normalized  INTEGER NOT NULL DEFAULT 0 CHECK (normalized IN (0,1))
);

-- 每个自定义列动态创建（<N> = custom_columns.id）:
-- CREATE TABLE custom_column_<N> (
--   id    INTEGER PRIMARY KEY AUTOINCREMENT,
--   value TEXT NOT NULL,
--   link  TEXT NOT NULL DEFAULT ''
-- );
-- CREATE TABLE books_custom_column_<N>_link (
--   book  INTEGER NOT NULL REFERENCES books(id) ON DELETE CASCADE,
--   value INTEGER NOT NULL REFERENCES custom_column_<N>(id) ON DELETE CASCADE,
--   PRIMARY KEY (book, value)
-- );
-- CREATE INDEX books_custom_column_<N>_link_value_idx ON books_custom_column_<N>_link(value);
```

约束与初始化：

- 初始 `library_info` 写入 `library_id`（随机 UUID v4）、`created_at`、`engine_version`；
- 初始化时预置作者 `Unknown`、系列 `Unknown`？**不预置**，由 Go 写入时按需创建，避免无意义数据；
- `isbn` 与 `identifiers(type='isbn')` 保持一致：`import/update-metadata` 写入时同步；`isbn` 存校验后的归一化值（优先 ISBN-13，无则 ISBN-10 大写 X），原值如不同时另存 `identifiers(type='isbn_raw')`；
- 删除书目（`delete` / `metadata_merge` 的源书）时 Go 必须按顺序清理：`metadata.db` 行（级联）、FTS 库 `books_text`/`books_fts`/`dirtied_formats`、以及（若 `purge_files=true`）书目录；
- `books.sort`/`author_sort` 由 Go 纯函数生成（标题：小写、去首尾空白、连续空白折叠、去除首部冠词/标点按 ASCII 规则；作者：`姓, 名` 形态的 `author_sort`，中文保留原名），不依赖 SQLite 触发器。

### 2.2 `library/full-text-search.db`

```sql
PRAGMA journal_mode = WAL;
PRAGMA synchronous = NORMAL;
PRAGMA user_version = 1;

CREATE TABLE books_text (
  id              INTEGER PRIMARY KEY AUTOINCREMENT,
  book            INTEGER NOT NULL,
  format          TEXT NOT NULL COLLATE NOCASE,
  format_size     INTEGER NOT NULL DEFAULT 0,
  format_hash     TEXT NOT NULL DEFAULT '',    -- 格式文件 sha256
  text_hash       TEXT NOT NULL DEFAULT '',    -- 抽取文本 sha256
  searchable_text TEXT NOT NULL DEFAULT '',    -- 纯文本正文（UTF-8，换行分隔章节/段落）
  err_msg         TEXT NOT NULL DEFAULT '',
  updated_at      TEXT NOT NULL,
  UNIQUE (book, format)
);
CREATE INDEX books_text_book_idx ON books_text(book);

CREATE VIRTUAL TABLE books_fts USING fts5(
  searchable_text,
  content = 'books_text',
  content_rowid = 'id',
  tokenize = 'trigram'
);

CREATE TABLE dirtied_formats (
  book        INTEGER NOT NULL,
  format      TEXT NOT NULL COLLATE NOCASE,
  in_progress INTEGER NOT NULL DEFAULT 0 CHECK (in_progress IN (0,1)),
  queued_at   TEXT NOT NULL,
  PRIMARY KEY (book, format)
);

CREATE TRIGGER books_text_ai AFTER INSERT ON books_text BEGIN
  INSERT INTO books_fts(rowid, searchable_text) VALUES (new.id, new.searchable_text);
END;
CREATE TRIGGER books_text_ad AFTER DELETE ON books_text BEGIN
  INSERT INTO books_fts(books_fts, rowid, searchable_text) VALUES ('delete', old.id, old.searchable_text);
END;
CREATE TRIGGER books_text_au AFTER UPDATE ON books_text BEGIN
  INSERT INTO books_fts(books_fts, rowid, searchable_text) VALUES ('delete', old.id, old.searchable_text);
  INSERT INTO books_fts(rowid, searchable_text) VALUES (new.id, new.searchable_text);
END;
```

规则：

- `searchable_text` 只存正文（不含书名/作者等元数据，元数据由 `metadata.db` 查询）；单格式正文超过 8,000,000 字符时截断并在 `err_msg` 记录 `TRUNCATED`；
- 解析失败（如加密 EPUB、无文本层 PDF）仍写 `books_text` 行：`searchable_text=''`、`err_msg=<code:message>`，不进入 FTS 触发内容；
- `fts-reindex` 幂等：以 `(book, format, format_hash)` 判断是否需要重抽；`force=true` 忽略判断；
- 全文查询必须通过参数化 `MATCH ?`；trigram 要求至少 3 个字符，短查询（1–2 字符）由 Go 回退 `searchable_text LIKE '%' || ? || '%' ESCAPE '\'`；
- FTS 清理：删除书目/格式时删 `books_text` 对应行（触发器会从 FTS 索引删除），并清 `dirtied_formats`。

### 2.3 `library-user.db`（Python 写入）

```sql
PRAGMA journal_mode = WAL;
PRAGMA synchronous = NORMAL;
PRAGMA user_version = 1;

CREATE TABLE reading_progress (
  book_id       INTEGER NOT NULL,
  format        TEXT NOT NULL DEFAULT 'EPUB' COLLATE NOCASE,
  user_id       TEXT NOT NULL DEFAULT 'local',
  cfi           TEXT NOT NULL DEFAULT '',
  percent       REAL NOT NULL DEFAULT 0 CHECK (percent BETWEEN 0 AND 1),
  chapter_id    TEXT NOT NULL DEFAULT '',
  chapter_title TEXT NOT NULL DEFAULT '',
  updated_at    TEXT NOT NULL,
  PRIMARY KEY (book_id, format, user_id)
);

CREATE TABLE annotations (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  book_id       INTEGER NOT NULL,
  format        TEXT NOT NULL DEFAULT 'EPUB' COLLATE NOCASE,
  user_id       TEXT NOT NULL DEFAULT 'local',
  cfi           TEXT NOT NULL,
  chapter_id    TEXT NOT NULL DEFAULT '',
  chapter_title TEXT NOT NULL DEFAULT '',
  text_excerpt  TEXT NOT NULL DEFAULT '',
  note          TEXT NOT NULL DEFAULT '',
  color         TEXT NOT NULL DEFAULT 'yellow' CHECK (color IN ('yellow','green','blue','pink','purple')),
  created_at    TEXT NOT NULL,
  updated_at    TEXT NOT NULL
);
CREATE INDEX annotations_book_idx ON annotations(book_id, created_at);
CREATE INDEX annotations_user_idx ON annotations(user_id, book_id);
```

规则：

- 无跨库外键；`book_id` 逻辑引用 `metadata.db.books.id`。`library_service` 在删除书目/创建批注时做存在性校验与补偿清理（提供 `cleanup_book_user_data(book_id)`）；
- 进度与批注的 `cfi` 统一使用“锚点”字符串：EPUB 为 `epubcfi(...)`，其他格式为 `ariadne:<chapter_id>:<char_offset>`（见 4.4）；
- 划线文本 `text_excerpt` 由前端/服务端截断到 2000 字符；`note` 为用户批注 Markdown 纯文本。

---

## 3. 数据模型（JSON）

所有 CLI 输出与 REST 响应使用以下模型（字段缺失表示 null 或未设置；时间均为 ISO-8601 UTC 字符串）。

### 3.1 `BookSummary`

```json
{
  "id": 12,
  "title": "示例书名",
  "title_sort": "示例书名",
  "authors": ["Author A", "Author B"],
  "author_sort": "Author A & Author B",
  "tags": ["科幻", "小说"],
  "series": {"name": "基地", "index": 1.0},
  "publisher": "示例出版社",
  "pubdate": "2024-01-01T00:00:00Z",
  "language": "zh",
  "isbn": "9780000000002",
  "rating": 4,
  "formats": ["EPUB", "PDF"],
  "has_cover": true,
  "path": "Author A/示例书名 (12)",
  "timestamp": "2026-12-29T08:00:00Z",
  "last_modified": "2026-12-29T08:00:00Z",
  "uuid": "7f0c2d0e-...."
}
```

`series` 无则为 `null`；`language` 为主语言码；`rating` 0–5（0 = 未评分）；`formats` 排序按固定优先级 `EPUB,PDF,MOBI,AZW3,CBZ,TXT,MD` 后接字母序。

### 3.2 `BookDetail`（在 Summary 基础上追加）

```json
{
  "identifiers": {"isbn": "9780000000002", "google": "abc123"},
  "comments": "简介文本",
  "custom": {"#edition": "精装", "#shelf": ["A1", "B2"]},
  "format_files": [
    {"format": "EPUB", "name": "示例书名.epub", "size": 123456, "sha256": "…", "added_at": "2026-12-29T08:00:00Z"}
  ],
  "cover_file": "cover.jpg"
}
```

`comments` 为纯文本/有限 HTML 字符串；`custom` 中单值列为字符串，`is_multiple=1` 列为字符串数组。

### 3.3 `OEBBook`（引擎中间表示）

```json
{
  "metadata": {
    "title": "示例书名",
    "title_sort": "示例书名",
    "authors": [{"name": "Author A", "sort": "Author A"}],
    "publisher": "示例出版社",
    "pubdate": "2024-01-01T00:00:00Z",
    "language": "zh",
    "isbn": "9780000000002",
    "tags": ["科幻"],
    "series": {"name": "基地", "index": 1.0},
    "rating": 0,
    "identifiers": {"isbn": "9780000000002"},
    "comments": "简介",
    "custom": {}
  },
  "manifest": [
    {"id": "nav", "href": "nav.xhtml", "media_type": "application/xhtml+xml", "properties": ["nav"]},
    {"id": "c1", "href": "text/ch1.xhtml", "media_type": "application/xhtml+xml", "properties": []}
  ],
  "spine": [{"idref": "c1", "linear": true}],
  "toc": [
    {"id": "nav_1", "title": "第一章", "href": "text/ch1.xhtml#p1", "children": []}
  ],
  "guide": [{"type": "cover", "title": "Cover", "href": "cover.xhtml"}],
  "resources": [
    {"href": "text/ch1.xhtml", "media_type": "application/xhtml+xml", "size": 1024, "sha256": "…"}
  ],
  "source_format": "EPUB",
  "cover": {"href": "cover.jpg", "media_type": "image/jpeg"}
}
```

约束：`manifest` 的 `id` 唯一；`spine[].idref` 必须存在于 `manifest`；`toc` 为树，节点 `children` 恒为数组；`resources` 列出参与可读内容/落盘的全部非 OPF 资源（不含 OPF 自身）；`cover` 可空。解码器可返回部分字段缺省（如 `manifest` 为空），但 `metadata` 必须存在。

### 3.4 `ChapterDoc`（阅读器章节）

```json
{
  "book_id": 12,
  "format": "EPUB",
  "chapter_id": "c1",
  "title": "第一章",
  "href": "text/ch1.xhtml",
  "cfi_base": "epubcfi(/6/4[c1]!/4)",
  "content": "<section>…清洗后的 HTML…</section>",
  "text": "纯文本正文",
  "char_count": 2345,
  "prev_chapter_id": null,
  "next_chapter_id": "c2"
}
```

- `chapter_id` 为稳定 ID：EPUB 取 spine 项 `idref`（保证跨请求稳定）；其他格式按顺序 `c0`、`c1`…；若 manifest id 含非法字符，使用 `c_<manifest_index>` 并保持映射稳定；
- `content` 为消毒后的 HTML（移除脚本/事件属性/外部危险 URL，允许基础排版标签与站内资源 URL 重写到 `/api/library/books/<id>/resources/...`）；TXT/MD 由 Go 输出段落化 HTML；
- 非 EPUB `cfi_base` 为 `ariadne:<chapter_id>:0`。

### 3.5 `ScrapeCandidate`

```json
{
  "provider": "openlibrary",
  "title": "…",
  "authors": ["…"],
  "publisher": "…",
  "pubdate": "2024-01-01T00:00:00Z",
  "isbn": "978…",
  "tags": ["…"],
  "language": "en",
  "rating": 0,
  "cover_url": "https://…",
  "source_url": "https://…",
  "score": 0.87
}
```

### 3.6 `Progress` / `Annotation`

```json
{
  "book_id": 12, "format": "EPUB", "user_id": "admin",
  "cfi": "epubcfi(/6/4[c1]!/4/2,/1:0,/1:120)",
  "percent": 0.42, "chapter_id": "c1", "chapter_title": "第一章",
  "updated_at": "2026-12-29T08:00:00Z"
}
```

```json
{
  "id": 3, "book_id": 12, "format": "EPUB", "user_id": "admin",
  "cfi": "epubcfi(...)", "chapter_id": "c1", "chapter_title": "第一章",
  "text_excerpt": "被划线的文字", "note": "我的想法", "color": "yellow",
  "created_at": "…", "updated_at": "…"
}
```

---

## 4. 锚点与 CFI 约定

### 4.1 EPUB CFI

- 使用标准 EPUB CFI 字符串：`epubcfi(parent,start,end)` 或单点 `epubcfi(path)`；
- v1 支持：step 序号 + 可选 `[id]` 断言、文本偏移 `:n`、区间起止、`!` 重定向；空间/时间偏移仅解析保留，不用于阅读定位；
- Go 提供纯函数：`ParseCFI(string) (CFI, error)`、`ValidateCFI(string) bool`、`CompareCFI(a, b) int`；
- 章节 `cfi_base` 形如 `epubcfi(/6/<spine_step>[<idref>]!/4)`；段落定位追加 `/<step>` 与 `:<offset>`。

### 4.2 非 EPUB 锚点

`ariadne:<chapter_id>:<char_offset>`，`char_offset` 为该章节 `text` 中 0 起始的 Unicode 码点偏移（UTF-16 不对齐，按 rune 计）。`percent` 由全书章节字符数加权计算。

### 4.3 引用格式

- 统一引用 URI：`calibre://{book_id}#{anchor}`；
- 示例：`calibre://12#epubcfi(/6/4[c1]!/4/2/2:0)`、`calibre://12#ariadne:c1:128`；
- 前端解析该 URI 直接跳转到 `ReaderPage` 对应书与位置。

### 4.4 进度同步语义

- 客户端节流（建议 ≥ 1s 或翻页/章节切换时）上报 `PUT /api/library/books/<id>/progress`，服务端覆盖写入 `reading_progress`（按 `(book_id, format, user_id)`）；
- `GET` 返回最新进度；无记录时返回 `{"book_id": id, "format": fmt, "user_id": uid, "cfi": "", "percent": 0, ...}`；
- 跨端（Web/未来的移动端）以服务端记录为准，`updated_at` 仅做展示，不做冲突合并。

---

## 5. `ebook-core` CLI 协议

### 5.1 调用约定

```text
bin/ebook-core [--library-root <dir>] <command>
```

- 库根目录解析优先级：`--library-root`（支持 `--library-root=<dir>`）> stdin JSON 的 `library_root` > 环境变量 `ARIADNE_LIBRARY_ROOT` > 当前工作目录的 `library/`；
- **stdin**：`version` 可空；其他命令必须为**单个 JSON 对象**（UTF-8，≤ 1 MiB）。空输入等价于 `{}`。命令参数位于该对象顶层；不得带注释/尾随逗号（严格 JSON）；
- **stdout**：**有且仅有一个** JSON 对象（UTF-8，以 `\n` 结束）。禁止在 stdout 输出日志、进度条或调试信息；
- **stderr**：仅用于诊断日志（可选，非结构化）；
- 退出码（成功 0；失败按错误码映射，见 5.4）。

成功信封：

```json
{
  "ok": true,
  "data": {},
  "warnings": [],
  "meta": {"engine_version": "0.1.0", "contract_version": "1", "elapsed_ms": 12}
}
```

失败信封：

```json
{
  "ok": false,
  "error": {"code": "E_INVALID_INPUT", "message": "unknown command: foo", "details": {}},
  "warnings": [],
  "meta": {"engine_version": "0.1.0", "contract_version": "1", "elapsed_ms": 1}
}
```

- `warnings` 恒为数组（可为空）；`meta` 恒存在；
- 已冻结但当前构建尚未实现的命令返回 `E_NOT_IMPLEMENTED`（退出码 9）；未知命令返回 `E_INVALID_INPUT`（退出码 2）。各构建实际支持的命令/格式可通过 `version` 的 `capabilities` 查询（如 `"command:import"`、`"format:EPUB"`）。

### 5.2 命令清单

以下 `params` 为 stdin JSON 顶层字段（除特别说明均非必填，标 `*` 为必填）。所有 `book_id` 为整数；`format` 取值 `EPUB|PDF|TXT|MD|MOBI|AZW3|CBZ`（大小写不敏感，输出归一化大写）。

#### `version`

- 请求：`{}`（stdin 可空）
- 响应 `data`：

```json
{
  "engine_version": "0.1.0-dev",
  "contract_version": "1",
  "capabilities": []
}
```

`capabilities` 为已实现能力的字符串数组（Phase 1 起加入如 `"format:EPUB"`、`"search-dsl"`、`"fts5-trigram"` 等，排序稳定）。

#### `init`

- 请求：`{}`（不覆盖已存在的库）
- 响应：`{"library_root": "...", "metadata_db": "...", "fts_db": "...", "schema_version": 1, "created": true}`；已初始化则 `created:false` 且不改动数据。

#### `import`

- 请求：

```json
{
  "path": "/abs/path/book.epub",
  "format": "EPUB",
  "metadata": {"title": "覆盖书名", "authors": ["A"]},
  "dedupe": "sha256",
  "on_conflict": "error",
  "reshelve": true
}
```

- `path`*：存在的文件路径（引擎复制入库，不移动原件）；`format` 缺省按扩展名；
- `metadata`：可选覆盖字段，键集合同 `update-metadata` 的 `patch`；未给字段以解析结果为准；
- `dedupe`: `"sha256"`（默认）或 `"none"`；`on_conflict`: `"error"`（默认）/`"replace_format"`/`"new_book"`，仅针对“元数据归一化命中同一本书且目标格式已存在但哈希不同”的情形；
- 去重顺序：
  1. `dedupe="sha256"` 且存在相同 `sha256` 的格式 → 直接返回 `status:"duplicate"`、`duplicate_of` 为该格式所属书 id、`book_id` 为同一 id；
  2. 归一化 `(title_sort, author_sort)` 命中且目标格式不存在 → `status:"merged"`，把新格式挂到该书（合并缺失元数据，不覆盖已有非空字段）；
  3. 归一化命中且目标格式已存在：按 `on_conflict` 处理——`error` 返回 `E_CONFLICT`（`details.existing_book_id`）；`replace_format` 替换格式文件、`size`/`sha256`/`added_at`，重写 OPF 并入队 FTS；`new_book` 跳过元数据合并，强制新建书目；
  4. 否则新建书目 → `status:"imported"`；
- 响应：

```json
{
  "book_id": 12,
  "status": "imported",
  "duplicate_of": null,
  "formats": ["EPUB"],
  "book": {"...": "BookDetail"},
  "warnings": []
}
```

- 副作用：写 `metadata.db`、书目录文件、`metadata.opf`、封面/缩略图、写 `full-text-search.db`（失败则入 `dirtied_formats` 并追加 warning）；Phase 3 Python 层在成功后派发 `on_book_imported`。

#### `parse`

- 请求：`{"path": "/abs/book.mobi", "format": "MOBI"}`（不写库）
- 响应：`{"book": {"...": "OEBBook"}, "cover": {"media_type": "image/jpeg", "bytes": 12345}}`（`cover` 可为 `null`；不返回二进制内容）
- 限制：文件 > 512 MiB 返回 `E_INVALID_INPUT`；解析失败返回 `E_PARSE_FAILED` 或 `E_UNSUPPORTED_FORMAT`。

#### `list`

- 请求：`{"limit": 50, "offset": 0, "sort": "title", "order": "asc"}`
- `limit` 1–500（默认 50）；`sort` ∈ `title|authors|timestamp|pubdate|rating|series_index|id`（默认 `title`）；`order` ∈ `asc|desc`（默认 `asc`）
- 响应：`{"total": 123, "items": [BookSummary, ...]}`

#### `get`

- 请求：`{"book_id": 12}`
- 响应：`{"book": BookDetail}`；不存在返回 `E_NOT_FOUND`。

#### `manifest`（只读）

- 请求：`{"book_id": 12, "format": "EPUB"}`（`format` 缺省按优先级 `EPUB > PDF > AZW3 > MOBI > CBZ > TXT > MD` 选择该书已有格式）
- 行为：Go 引擎从书库内原始格式文件解包/解析（多格式解包 100% 收口 Go），返回阅读器所需的清单；不写库、不改文件。
- 响应：

```json
{
  "book_id": 12,
  "format": "EPUB",
  "spine": [{"idref": "c1", "linear": true}],
  "toc": [{"id": "nav_1", "title": "第一章", "href": "text/ch1.xhtml", "children": []}],
  "resources": [{"href": "text/ch1.xhtml", "media_type": "application/xhtml+xml", "size": 1024, "sha256": "…"}],
  "chapters": [
    {"id": "c1", "title": "第一章", "href": "text/ch1.xhtml", "cfi_base": "epubcfi(/6/4[c1]!/4)"}
  ]
}
```

- `chapters` 顺序与阅读顺序一致；`toc[].href` 指向章节 `href`（可带锚点）；`resources` 为可被阅读器请求的资源列表（`extract-resource` 的合法 `href` 白名单来源）。
- 书不存在 → `E_NOT_FOUND`；格式不存在 → `E_NOT_FOUND`（`details.format`）。

#### `chapter`（只读）

- 请求：`{"book_id": 12, "format": "EPUB", "chapter_id": "c1"}`（`format` 缺省同 `manifest`；`chapter_id` 缺省取第一章）
- 行为：Go 引擎解析原格式文件，返回 `ChapterDoc`（见 §3.4）；`content` 为消毒后的 HTML，非 EPUB 由引擎按段落/标记渲染为 HTML；`text` 为对应纯文本；不写库。
- 响应：`data` 直接为 §3.4 的 `ChapterDoc` 对象（无外层 `chapter` 键，便于 `GET /chapters/<chapter_id>` 直接透传）。
- `chapter_id` 不存在 → `E_NOT_FOUND`（`details.chapter_id`）。

#### `extract-resource`（只读）

- 请求：`{"book_id": 12, "format": "EPUB", "href": "images/cover.jpg", "mode": "base64", "output_path": null}`
- 行为：校验 `href` 必须属于该书该格式的 `manifest.resources`（防路径穿越/越权读取），从原始格式文件（EPUB ZIP 条目、CBZ 页图等）解出资源。
- `mode`：`"base64"`（默认）或 `"file"`；
  - `base64`：返回 `{"href", "media_type", "size", "sha256", "content_base64"}`；资源原始大小 > 8 MiB 且未使用 `file` 模式时返回 `E_INVALID_INPUT`（`details.limit_bytes=8388608`）；
  - `file`：必须提供 `output_path`（引擎写文件，要求父目录存在），返回 `{"href", "media_type", "size", "sha256", "output_path"}`。
- `href` 不在白名单 → `E_NOT_FOUND`（`details.href`）；`format` 不存在 → `E_NOT_FOUND`。
- 书封面（`cover.jpg/thumb.jpg`）不经由本命令：书目录顶层文件由 API 直接按路径流式返回。

#### `update-metadata`

- 请求：

```json
{
  "book_id": 12,
  "reshelve": true,
  "patch": {
    "title": "新书名",
    "title_sort": "新书名",
    "authors": ["Author A"],
    "author_sort": "Author A",
    "tags": ["科幻", "新标签"],
    "series": {"name": "基地", "index": 2.0},
    "publisher": "出版社",
    "pubdate": "2024-01-01T00:00:00Z",
    "language": "zh",
    "languages": ["zh", "en"],
    "isbn": "9780000000002",
    "rating": 4,
    "comments": "简介",
    "identifiers": {"isbn": "9780000000002", "google": "abc"},
    "custom": {"#edition": "精装", "#shelf": ["A1", "B2"]}
  }
}
```

- `patch` 为 JSON Merge Patch 语义：缺省键不变；`null` 清除可空字段（`pubdate/series/isbn/cover` 或列表字段置空）；列表字段（`authors/tags/languages`）与 `identifiers` 整体替换；
- `language` 与 `languages` 二选一（`languages` 存在时以它为准，`language` 取首项）；
- `custom` 的键必须带 `#` 且列已存在，否则 `E_INVALID_INPUT`；值类型需匹配 datatype（`int` 数字、`bool` 布尔、`datetime` ISO 字符串、`is_multiple=1` 为数组）；
- 响应：`{"book": BookDetail, "changed_fields": ["title", "tags"], "reshelved": false, "formats": ["EPUB"]}`
- 副作用：更新 DB、重写 `metadata.opf`、必要时移动目录；全文索引不需要重建（除非正文变化，本命令不改格式文件）。

#### `delete`

- 请求：`{"book_id": 12, "purge_files": true}`（`purge_files` 默认 `true`）
- 响应：`{"book_id": 12, "deleted": true}`；书不存在返回 `E_NOT_FOUND`；`purge_files=true` 时删除 `books.path` 目录（递归）与 FTS 行。

#### `search`

- 请求：`{"query": "author:刘慈欣 and tag:科幻 and text:\"三体\"", "limit": 50, "offset": 0, "sort": "title", "order": "asc"}`
- `sort` 允许同上及 `rank`（仅当查询含 `text:` 时生效，默认短语境下不指定则按 rank 升序：bm25 越小越相关）；`limit/offset` 同上；
- 响应：

```json
{
  "total": 3,
  "items": [
    {"book": {"...": "BookSummary"}, "snippet": "…匹配片段…", "rank": 1.234}
  ]
}
```

- `snippet` 仅当查询含 `text:` 且命中全文时返回（纯文本、≤ 240 字符、不含 HTML 标记）；`rank` 可选；
- 语法/限额见第 6 节；违规返回 `E_INVALID_INPUT`（`details.position` 指出出错位置，若可定位）。

#### `fts-reindex`

- 请求：`{"book_ids": [12, 13], "force": false}`（`book_ids` 省略 = 全部书）
- 响应：`{"indexed": 2, "skipped": 1, "failed": [{"book_id": 12, "format": "PDF", "code": "E_PARSE_FAILED", "message": "…"}]}`
- 单个书/格式失败不使整条命令失败（仍 `ok:true`，进 `failed` + 对应 `warnings`）。

#### `rebuild`

- 请求：`{"from_opf": true}`
- 行为：扫描 `library/books/` 下每本书目录：
  1. 优先读取 `metadata.opf` 还原文元数据、uuid、格式清单（缺失字段用格式解析补齐）；
  2. 目录名末尾 `(<id>)` 解析出 id；无 OPF 时保留该 id 或按新书分配（id 冲突则警告并重新分配）；
  3. 校验格式文件存在后重建 `metadata.db` 与 `full-text-search.db`；
  4. 产出孤儿文件清单（未被任何书目录记录的散落文件）到 `warnings`/`untracked`，不自动删除。
- 响应：`{"books_found": 10, "books_restored": 10, "formats_indexed": 14, "untracked": [], "warnings": []}`
- 注意：重建会清空并重写两个库（保留同一 `library_id`，若 `library_info` 不可恢复则新生成）。

#### `verify`

- 请求：`{"check_hashes": true, "check_fts": true}`
- 响应：

```json
{
  "ok": false,
  "checked_books": 10,
  "checked_formats": 14,
  "issues": [
    {"code": "HASH_MISMATCH", "severity": "error", "book_id": 12, "path": "Author/Title (12)/Title.epub", "message": "sha256 differs"},
    {"code": "FTS_MISSING", "severity": "warning", "book_id": 12, "format": "EPUB", "message": "no books_text row"}
  ]
}
```

- issue 码 v1：`MISSING_FORMAT_FILE`、`HASH_MISMATCH`、`SIZE_MISMATCH`、`MISSING_OPF`、`PATH_MISMATCH`、`ORPHAN_FILE`、`FTS_MISSING`、`FTS_ERROR`、`COVER_MISSING`；
- `ok` 当且仅当无 `severity:"error"` 项。

#### `convert`

- 请求：`{"book_id": 12, "format": "EPUB", "to": "md", "output_path": "/abs/out/book.md"}` 或 `{"source_path": "/abs/a.txt", "from": "TXT", "to": "epub", "output_path": "..."}`
- `to` ∈ `epub|md|txt`；`book_id` 与 `source_path` 必须二选一；`book_id` 时 `format` 缺省按优先级 `EPUB > AZW3 > MOBI > PDF > TXT > MD > CBZ` 选择；`source_path` 时 `from` 缺省按扩展名；
- 响应：`{"output_path": "...", "format": "MD", "bytes": 4567, "warnings": []}`。

#### `export`

- 请求：`{"book_ids": [12], "dest_dir": "/abs/export", "formats": ["EPUB", "PDF"]}`（`book_ids` 省略导出全部；`formats` 省略导出全部格式）
- 行为：复制选定格式文件到 `dest_dir/<author_dir>/<title_dir> (<id>)/`，并复制/生成 `metadata.opf`；不覆盖目标已存在的不同内容文件（重名则追加 `~2` 并在 `warnings` 记录）。
- 响应：`{"exported_books": 1, "exported_files": 2, "dest_dir": "...", "skipped": []}`。

#### `scrape`

- 请求：`{"isbn": "978…", "providers": ["openlibrary", "google_books"]}` 或 `{"book_id": 12}` 或 `{"title": "…", "authors": ["…"]}`
- 响应：`{"candidates": [ScrapeCandidate, ...], "provider_errors": [{"provider": "google_books", "code": "E_IO", "message": "timeout"}]}`
- 单源失败不使命令失败（`ok:true`）；请求无任何检索条件返回 `E_INVALID_INPUT`；所有源都失败且无候选时仍 `ok:true`，由调用方决定。

#### `column-list` / `column-create`（**v1.1 扩展占位**）

- 本节仅冻结命令名与最小语义，Phase 1–2 构建调用这两个命令返回 `E_NOT_IMPLEMENTED`（退出码 9）；v1.1 实现后写入 `metadata.db.custom_columns` 并创建/校验动态 `custom_column_<N>` 表。
- `column-list`：请求 `{}`；响应 `{"columns": [{"id": int, "label": "#edition", "name": "版本", "datatype": "text", "display": {}, "is_multiple": false, "normalized": false}]}`。
- `column-create`：请求 `{"label": "#edition", "name": "版本", "datatype": "text", "display": {}, "is_multiple": false, "normalized": false}`；`datatype` ∈ `text|comments|int|float|bool|datetime|series|enumeration`；`label` 必须以 `#` 开头且唯一；成功返回 `{"column": {...}}`，冲突返回 `E_CONFLICT`，非法输入 `E_INVALID_INPUT`。
- 说明：列结构变更属于破坏性/运维操作，不经由 Agent 工具暴露，仅管理员 CLI/接口调用；v1.1 之前 `custom` 字段的写入只接受已存在的 `custom_columns` 行（当前默认无列，写入未知自定义列返回 `E_INVALID_INPUT`）。

### 5.3 stdio 大字段约定

- 下载/导出文件内容不放进 JSON；CLI 只返回路径（`parse` 的 cover 仅返回元信息；`extract-resource` 默认用 base64 且限制 ≤ 8 MiB，超过时使用 `mode:"file"` 落盘）。二进制内容由 Python/HTTP 层读文件流式返回。

### 5.4 错误码与退出码

| 错误码 | 退出码 | 含义 |
| --- | --- | --- |
| `E_INVALID_INPUT` | 2 | JSON 非法、必填缺失、参数越界、DSL 语法错误、未知命令 |
| `E_NOT_FOUND` | 3 | `book_id` / 文件 / 章节不存在 |
| `E_DUPLICATE` | 4 | 不变量冲突（如 UUID 重复；一般导入去重返回 `duplicate` 不算错误） |
| `E_CONFLICT` | 4 | 元数据/格式冲突（同书同格式不同哈希且 `on_conflict="error"`、路径占用等） |
| `E_UNSUPPORTED_FORMAT` | 5 | 未注册的格式、DRM/加密文件、不支持的转换方向 |
| `E_PARSE_FAILED` | 6 | 格式已识别但解析失败（损坏文件、结构非法） |
| `E_DB` | 7 | SQLite 迁移/查询/事务失败 |
| `E_IO` | 8 | 文件系统读写、权限、磁盘空间、外部抓取失败 |
| `E_NOT_IMPLEMENTED` | 9 | 契约已冻结但当前版本尚未实现的命令/能力 |
| `E_INTERNAL` | 1 | 未分类内部错误（应附 `details` 便于排查） |

Python 调用层另有本地错误码（不来自 CLI 退出码）：

| 错误码 | 含义 |
| --- | --- |
| `E_ENGINE_MISSING` | 找不到可执行的 `bin/ebook-core` |
| `E_ENGINE_EXEC` | 引擎进程无法启动（非缺失原因） |
| `E_ENGINE_TIMEOUT` | 调用超时（默认 60s，可通过配置覆盖） |
| `E_ENGINE_PROTOCOL` | stdout 非合法 JSON / 信封结构非法 / 成功信封却非零退出 |

映射规则：REST 层依据错误码返回 HTTP 状态（`E_INVALID_INPUT`→400，`E_NOT_FOUND`→404，`E_DUPLICATE/E_CONFLICT`→409，`E_UNSUPPORTED_FORMAT`→415，`E_PARSE_FAILED`→422，`E_ENGINE_MISSING/E_ENGINE_EXEC/E_ENGINE_TIMEOUT`→503，其余→500）。

### 5.5 常驻 HTTP RPC 模式（`serve`）与阅读缓存（性能扩展）

为消除 Windows 子进程冷启动开销，`ebook-core` 提供与 CLI 完全同契约的常驻模式：

- **启动**：`bin/ebook-core [--library-root <dir>] serve --addr 127.0.0.1:0`（`--addr` 仅 `serve` 支持，缺省 `127.0.0.1:0` 由系统分配端口）。启动成功后向 **stdout 首行** 输出实际监听地址 `host:port`（如 `127.0.0.1:53123`），之后 stdout 不再输出 CLI 信封；诊断日志仍只写 stderr。
- **RPC 调用**：`POST /rpc/<command>`，请求体为该命令的 JSON 参数对象（≤ 1 MiB，空体等价 `{}`），响应体为与 5.1/5.2 **完全一致** 的 JSON 信封（HTTP 200；命令级错误仍以 `ok:false` 信封返回，`meta.elapsed_ms` 记录 Go 内部执行耗时）。仅支持 `POST`，其他方法返回 405 错误信封。
- **常驻生命周期**：`serve` 启动时打开 `metadata.db` 与 `full-text-search.db` 并执行一次 schema 迁移；进程内复用 SQLite 连接池；所有写入仍统一收口 Go 引擎（Python 侧只读规则不变）。
- **阅读缓存**：进程内维护最近 8 本书的已解析 `OEBBook` LRU（键为 `book_id + format + sha256`），用于加速 `manifest` / `chapter` / `extract-resource`；文件哈希变化时 key 自然失效，旧条目按 LRU 逐出。
- **Python 客户端**：`services/library_service.py` 优先通过持久化 HTTP/1.1 Keep-Alive 连接常驻 `serve`；进程异常退出或连接断开时自动重启并重试一次，启动失败时降级回原有 CLI 调用；主进程退出（`atexit` / `SIGTERM` / `SIGINT` / `SIGBREAK`）负责回收常驻子进程，避免留下孤儿进程。

---

## 6. Search DSL（冻结 v1）

### 6.1 语法

```ebnf
query      = or_expr ;
or_expr    = and_expr { "or" and_expr } ;          (* or / OR *)
and_expr   = not_expr { [ "and" ] not_expr } ;     (* and / AND；相邻项默认 and *)
not_expr   = [ "not" | "-" ] primary ;             (* not / NOT / 前缀 - *)
primary    = "(" query ")" | term ;
term       = bare_value | field ":" field_value ;
bare_value = quoted | word ;
field_value= quoted | comparison? value ;
comparison = ">=" | "<=" | "!=" | ">" | "<" | "=" ;
value      = word | quoted ;                       (* 引号内支持 \" 与 \\ 转义 *)
word       = 除空白、括号、引号、":"、比较符首字符外的连续字符 ;
```

- 关键字与布尔词大小写不敏感；`and`/`or` 作为普通词时用引号包裹；
- 空查询或纯空白返回 `total:0, items:[]`；
- 长度限制：查询串 ≤ 2048 UTF-8 字节；词法单元 ≤ 128；嵌套括号深度 ≤ 8；超限返回 `E_INVALID_INPUT`。

### 6.2 字段与语义

| 字段（别名） | 默认匹配 | 可用比较符 | 说明 |
| --- | --- | --- | --- |
| `title` | 包含（ASCII 不区分大小写） | `=` | 对 `books.title`（默认包含）或精确 `=`（`title="X"` 精确匹配，不区分大小写） |
| `author` / `authors` | 任一作者名包含 | — | `books_authors_link` + `authors.name` |
| `tag` / `tags` | 任一标签包含 | — | 标签名包含 |
| `series` | 系列名包含 | `=` | `=` 精确匹配系列名 |
| `series_index` | 数值相等 | `= != > >= < <=` | 数值比较 |
| `publisher` | 出版社名包含 | `=` | — |
| `language` / `lang` | 语言码精确（不区分大小写）或名称包含 | — | 单值 `zh`/`en` 等 |
| `isbn` | 归一化精确匹配（忽略连字符/空格） | — | 匹配 `books.isbn` 或 `identifiers(type='isbn')` |
| `format` | 存在该格式（精确，大小写不敏感） | — | `format:EPUB` |
| `identifier:<type>:<value>` | 精确匹配 | — | 如 `identifier:google:abc123`；type/value 支持引号 |
| `id` | 数值 | `= != > >= < <=` | 书目 id |
| `rating` | 数值 | `= != > >= < <=` | 0–5 |
| `pubdate` | 日期前缀/比较 | `= != > >= < <=` | `pubdate:2024` 匹配该年；`pubdate:>=2024-01-01` 比较 |
| `has:cover` | 布尔 | — | `has:cover` 表示有封面；`not has:cover` 取反 |
| `text` / `fts` | FTS5 全文 | — | 值按 FTS5 查询串处理（见 6.3）；可与结构化条件自由组合 |
| 裸词/裸短语 | 元数据跨字段包含（OR） | — | 匹配 title、authors、tags、series、publisher、identifiers、isbn；**不含全文** |

- 未知字段视为裸词？**否**：`foo:bar` 中 `foo` 不是已知字段时，整个视为普通裸词 `"foo:bar"`（按空白/布尔切分后的原词）？为避免歧义，冻结为：未知字段前缀返回 `E_INVALID_INPUT`（`details.field`），除非 `foo:bar` 被引号包裹。`has:` 仅允许 `cover`，其他值返回 `E_INVALID_INPUT`。
- 日期值格式：`YYYY`、`YYYY-MM`、`YYYY-MM-DD` 或完整 ISO-8601 UTC；非法日期 → `E_INVALID_INPUT`。
- 数值字段非法数字 → `E_INVALID_INPUT`；比较符用于非数值/日期字段 → `E_INVALID_INPUT`（`=` 仅在表允许时可用）。
- 所有文本包含匹配通过绑定参数 `LIKE '%' || ? || '%' ESCAPE '\'` 实现，`%`/`_`/`\` 转义；ASCII 大小写由 SQLite `LIKE`/`COLLATE NOCASE` 保证，Unicode 大小写不做额外归一化（中文无影响）。
- `not` 语义：对可空关系使用 `NOT EXISTS`/`IS NULL` 安全的负条件，不能简单 `NOT (col LIKE ...)` 导致 NULL 漏判。

### 6.3 `text:` 全文子句

- `text:关键词` / `text:"多个 词"`：Go 将值按空白拆词，每个词构造 FTS5 查询；长度 ≥ 3 的词走 `books_fts MATCH ?`，长度 < 3 的词走 `books_text.searchable_text LIKE` 回退；两者取交集（同一本书任意格式命中即可）；
- 词内不允许 FTS 语法操作符（`AND/OR/NOT/NEAR`、`*`、`^` 等）直接注入：Go 词法化后按字面词逐个加双引号转义再拼 FTS 查询；`"` 转义为 `""`；
- `text:"exact phrase"` 中的引号在协议层已被 DSL 解析消耗，词序列仍按 AND 连接（v1 不支持邻近/短语操作符，后续版本可扩展）；
- 结果 Book 去重：同一书多格式命中只返回一条，`snippet` 取 rank 最优的格式；
- 排序：未显式指定 `sort` 且含 `text:` 时按 FTS `rank`（bm25）升序；`total` 为去重后的书数。

### 6.4 编译与执行保证

- 解析 → AST → 参数化 SQL（字段/排序白名单表驱动）；单元测试必须覆盖注入尝试（引号、分号、`--`、`%`、`_`、`\`、超长输入）；
- FTS 条件与结构化条件均为候选集收窄；分页在最终集合上执行 `LIMIT ? OFFSET ?`；
- 纯函数接口（Go）：`ParseDSL(string) (Query, error)`、`CompileSearch(Query, SearchOptions) (SQL, Args, error)`，入参不修改，返回全新值。

---

## 7. 插件与 Hook 接口

### 7.1 格式编解码插件（Go）

```go
package plugin // internal/plugin（Phase 1 落地）

type FormatCodec struct {
    Ext    string // 归一化大写: "EPUB","PDF","TXT","MD","MOBI","AZW3","CBZ"
    Decode DecodeFunc
    Encode EncodeFunc // 为 nil 表示只读格式
}

// Source 是只读字节源抽象；解码函数不得做文件写入/网络/DB 访问。
type Source interface {
    io.ReaderAt
    Size() int64
    Name() string
}

type DecodeFunc func(ctx context.Context, src Source) (oeb.Book, error)
type EncodeFunc func(ctx context.Context, book oeb.Book, opts EncodeOptions) ([]byte, error)

// 注册在 init() 中完成；重复注册同一 Ext 以最后一次为准并记录 warning（仅测试可重复）。
func RegisterFormat(ext string, decode DecodeFunc, encode EncodeFunc) error
func LookupFormat(ext string) (FormatCodec, bool)
```

- 注册表在启动完成后只读；插件不得在 Decode/Encode 内修改 `Book` 入参（值传递约定 + 深拷贝返回）；
- `ctx` 仅用于取消/超时，不得把 DB/网络/回调塞进 ctx；
- `RegisterScraper(name string, scrape ScrapeFunc)`：

```go
type ScrapeQuery struct {
    ISBN    string
    Title   string
    Authors []string
}
type FetchFunc func(ctx context.Context, method, url string, headers map[string]string) (status int, body []byte, err error)
type ScrapeFunc func(ctx context.Context, q ScrapeQuery, fetch FetchFunc) ([]ScrapeCandidate, error)
```

- 解析响应必须是纯函数（可独立表驱动测试）；`fetch` 由外层 HTTP 适配器注入；单源超时默认 10s。

### 7.2 Python 插件接口（`services/library_service.py`）

```python
from typing import Callable, Protocol

def register_scraper(name: str, scrape_fn: ScrapeFn) -> None: ...
def register_hook(event: str, fn: HookFn) -> None: ...
def register_format(ext: str, decode_fn: DecodeFn, encode_fn: EncodeFn | None) -> None: ...
```

- Python 侧的 `register_format` 用于未来“用户脚本自定义格式预览/导出”，核心解析仍走 Go；Phase 3 只冻结接口不实现额外编解码；
- `ScrapeFn = Callable[[ScrapeQuery, FetchFn], Result[list[ScrapeCandidate], LibraryError]]`；
- `HookFn = Callable[[HookEvent], Result[None, LibraryError]]`；
- 重复注册同名 scraper/hook：后者覆盖前者并记录 warning；hook 允许同一事件注册多个（按注册顺序执行）。

### 7.3 Result 与错误

```python
@dataclass(frozen=True)
class Ok(Generic[T]):
    value: T

@dataclass(frozen=True)
class Err(Generic[E]):
    error: E

Result = Union[Ok[T], Err[E]]
```

- 所有纯函数式服务方法返回 `Result`；错误值统一为 `EngineError(code, message, details, exit_code=0)`（不抛异常传递业务错误；进程/编程错误可抛出）；
- `EngineError` 冻结不可变；`details` 为普通字典（调用方不得原地修改约定）。

### 7.4 Hook 事件与载荷

Hook 由 Python `library_service` 在主操作提交成功后**同步**派发；单个 hook 失败（返回 `Err` 或抛异常）仅写日志/审计，不影响主操作结果，不自动重试；单 hook 默认超时 10s（线程/进程级实现留待 Phase 3）。

| 事件 | 触发时机 | 载荷（`HookEvent` 的 `payload`） |
| --- | --- | --- |
| `on_book_imported` | `import` 成功（非 duplicate 也会触发；duplicate 不触发） | `{"book_id": int, "status": "imported"|"merged", "formats": [str], "metadata": {…BookDetail 元数据子集…}, "source_path": str, "occurred_at": iso}` |
| `on_metadata_updated` | `update-metadata` 成功且 `changed_fields` 非空 | `{"book_id": int, "changed_fields": [str], "before": {…}, "after": {…}, "occurred_at": iso}` |
| `on_highlight_created` | 新建划线批注成功 | `{"annotation_id": int, "book_id": int, "format": str, "user_id": str, "cfi": str, "text_excerpt": str, "note": str, "color": str, "occurred_at": iso}` |
| `on_chapter_read` | 阅读器请求章节内容成功（可按 `(user_id, book_id, chapter_id)` 在服务层节流/去重，避免重复触发；去重规则由 Phase 3 实现固定为 5 分钟内一次） | `{"book_id": int, "format": str, "user_id": str, "chapter_id": str, "chapter_title": str, "cfi": str, "percent": float, "occurred_at": iso}` |

`HookEvent` 形状：`{"event": str, "payload": dict, "emitted_at": iso}`。

---

## 8. REST API 契约（Phase 3）

### 8.1 通用约定

- 前缀：`/api/library`；蓝图注册进 `app.py`，统一 `before_request` 鉴权：读请求允许匿名？**冻结**：所有 `/api/library` 请求必须带有效 `X-User-Id`（与现有 `auth.py` 登录态一致；`X-User-Id` 缺失→401 JSON，未知用户→401）；`user_id` 用于 `library-user.db` 的进度/批注隔离；
- 响应：成功直接返回 CLI `data` 对应的 JSON；失败返回 `{"error": {"code": "...", "message": "...", "details": {...}}}`，HTTP 状态按 5.4 映射；
- 审计：调用 `audit/logger` 记录 `library.*` 动作（`import`、`update_metadata`、`delete`、`read_chapter`、`create_annotation`、`update_annotation`、`delete_annotation`、`update_progress`、`ingest_rag`、`rebuild`、`verify`、`convert`、`export`），detail 含 `user_id`、`book_id`、结果摘要（不记录全文正文）；
- 书库导入上传大小上限默认 **256 MB**（支持环境变量/配置 `LIBRARY_MAX_UPLOAD_MB` 覆盖，取值为正整数 MB；对应 `config.LIBRARY_MAX_UPLOAD_MB` 与 `app.config['MAX_CONTENT_LENGTH']`，并在库上传路由单独校验）；超限返回 413 JSON 错误 `E_INVALID_INPUT`（`details.max_upload_mb`）。非书库上传路径不受此放宽影响（或由各自路由单独限制）。

### 8.2 路由清单

| 方法与路径 | 请求 | 响应（`data` 语义） |
| --- | --- | --- |
| `GET /api/library/status` | — | `{"engine_version": str, "contract_version": "1", "library_root": str, "books": int, "formats": int}` |
| `GET /api/library/books` | query: `q`(DSL), `limit`, `offset`, `sort`, `order` | `{"total": int, "items": [BookSummary]}`；`q` 为空时等价 `list` |
| `GET /api/library/search` | 同 `/books` 的 `q` 等 query | 同 `/books`；为显式搜索别名 |
| `GET /api/library/books/<int:book_id>` | — | `{"book": BookDetail}` |
| `POST /api/library/books/import` | `multipart/form-data`，字段 `file`（单文件），可选 `metadata`（JSON 字符串） | `import` 响应；临时文件写 `uploads/library/`，成功/失败后清理 |
| `PATCH /api/library/books/<int:book_id>` | JSON `{"patch": {...}, "reshelve": true}` | `{"book": BookDetail, "changed_fields": [...], "reshelved": bool, "formats": [...]}` |
| `DELETE /api/library/books/<int:book_id>` | query `purge_files` 默认 `true` | `{"book_id": int, "deleted": true}`；同时清理 `library-user.db` |
| `GET /api/library/books/<int:book_id>/cover` | query `size` ∈ `full|thumb`（默认 `full`） | `image/jpeg` 文件流，`Cache-Control: private, max-age=86400`，`ETag: "<sha256>"`；无封面 404 |
| `GET /api/library/books/<int:book_id>/file/<format>` | — | 原格式文件流，`Content-Disposition: attachment`；`format` 不在该书 → 404 |
| `GET /api/library/books/<int:book_id>/manifest` | query `format`（缺省按优先级选） | 阅读器清单：`{"book": BookDetail, "format": str, "spine": [...], "toc": [...], "resources": [...], "chapters": [{"id","title","href","cfi_base"}]}`（Python 组合 `get` + CLI `manifest`） |
| `GET /api/library/books/<int:book_id>/chapters/<chapter_id>` | query `format` | `ChapterDoc`（直通 CLI `chapter`）；同时派发 `on_chapter_read`（节流） |
| `GET /api/library/books/<int:book_id>/resources/<path:relpath>` | query `format` | 图片/CSS/字体等阅读资源流（Python 校验白名单后调用 CLI `extract-resource` 落临时文件或解码 base64 输出；`Cache-Control: private, max-age=86400`） |
| `GET /api/library/books/<int:book_id>/progress` | query `format` 默认 `EPUB` | `Progress` |
| `PUT /api/library/books/<int:book_id>/progress` | JSON `{format?, cfi, percent, chapter_id?, chapter_title?}` | `Progress` |
| `GET /api/library/books/<int:book_id>/annotations` | query `format?` | `{"items": [Annotation]}` 按 `created_at` 升序 |
| `POST /api/library/books/<int:book_id>/annotations` | JSON `{format?, cfi*, text_excerpt*, note?, color?, chapter_id?, chapter_title?}` | `Annotation`；成功后派发 `on_highlight_created` |
| `PATCH /api/library/annotations/<int:annotation_id>` | JSON `{text_excerpt?, note?, color?, cfi?}` | `Annotation` |
| `DELETE /api/library/annotations/<int:annotation_id>` | — | `{"id": int, "deleted": true}` |
| `POST /api/library/scrape` | JSON `{book_id?: int, isbn?: str, title?: str, authors?: [str], providers?: [str]}`（至少提供 book_id/isbn/title/authors 之一；`providers` 缺省 `["openlibrary","google_books"]`） | 元数据刮削候选：`{"candidates": [ScrapeCandidate], "provider_errors": [{"provider", "code", "message"}]}`；按书刮削时先读取已存元数据，显式字段覆盖；单源失败隔离，命令仍返回 200；非法参数/无可检索条件返回 400 `E_INVALID_INPUT`；审计 `library.scrape` |
| `POST /api/library/books/<int:book_id>/ingest-rag` | JSON `{format?, chapter_ids?: [str], force?: bool}` | `{"book_id": int, "format": str, "chunks_added": int, "chunks_deleted": int, "chapters": int}` |
| `POST /api/library/reindex` | JSON `{book_ids?: [int], force?: bool}` | `fts-reindex` 响应 |
| `POST /api/library/rebuild` | JSON `{from_opf?: bool}` | `rebuild` 响应（高危，仅管理员；审计记录） |
| `POST /api/library/verify` | JSON `{check_hashes?: bool, check_fts?: bool}` | `verify` 响应（仅管理员） |
| `POST /api/library/books/merge` | JSON `{target_book_id: int, source_book_ids: [int], move_formats?: bool=true}` | 管理员专用（不暴露为 Agent 工具）：把源书格式/标识符/标签合并进目标书后删除源书；格式槽冲突返回 409 `E_CONFLICT` |
| `GET /api/library/opds` | — | OPDS 1.2 Navigation Feed（Atom XML） |
| `GET /api/library/opds/books` | query `q?`, `page=1`, `size=50`（≤100），`tag?`, `author?`, `series?` | OPDS Acquisition Feed；分页链接 `first/last/next/previous`；含 search 链接 |
| `GET /api/library/opds/search` | query `q`（DSL 或普通词），`page`, `size` | OPDS Acquisition Feed |
| `GET /api/library/opds/books/<int:book_id>/<format>` | — | 文件流；`rel="http://opds-spec.org/acquisition"` 的 href 目标 |

OPDS 细节：

- `Content-Type: application/atom+xml;profile=opds-catalog;kind=navigation`（导航）或 `kind=acquisition`（书目）；
- 命名空间：Atom `http://www.w3.org/2005/Atom`、Dublin Core `http://purl.org/dc/terms/`、OPDS `http://opds-spec.org/2010/catalog`、`xml:lang` 按请求/书目语言；
- 每个书目 entry 必须含：`id`（`urn:uuid:<books.uuid>`）、`title`、`author`（`<name>`+ `uri` 可省略）、`updated`（`last_modified`）、`published`（`pubdate`，缺省用 `timestamp`）、`dc:language`、`dc:identifier`（`urn:isbn:...`，有 ISBN 时）、`summary`/`content`（简介，截断 ≤ 2000 字符）、`category`（标签）、按格式的 acquisition link（`type`、`length`、`href`）、封面/缩略图 link（`rel="http://opds-spec.org/image"`/`.../thumbnail"`，走 `/cover?size=full|thumb`）；
- 每页 `size` 默认 50、最大 100；总数为 0 时仍返回合法空 feed。

### 8.3 上传与导入流程

1. 前端 `POST /api/library/books/import`（multipart `file`）；
2. `api/library.py` 保存到 `uploads/library/<uuid>.<ext>`（保留原扩展名小写；文件名仅用于扩展名判定与清理）；
3. 调 `library_service.import_file(temp_path, metadata=...)` → `ebook-core import`；
4. 无论成功失败，`finally` 删除临时文件；
5. 成功返回 `book_id` 等；失败按错误码映射 HTTP 状态。

---

## 9. Agent 工具契约（`plugins/library/`）

插件目录：`plugins/library/plugin.json` + `main.py`（`tool_call(tool_name, args) -> dict`，符合 `plugins/loader.py` 的 MCP 风格协议）。所有工具返回普通 dict；失败返回 `{"error": {"code": ..., "message": ...}}`（与现有插件一致）。

| 工具名 | 输入（JSON Schema 要点） | 输出 |
| --- | --- | --- |
| `library_search` | `{"query": str, "limit": int=5}`（query 为 DSL，支持 `text:` 全文） | `{"total": int, "items": [{"book_id", "title", "authors", "formats", "has_cover", "snippet"?}]}` |
| `library_get_book` | `{"book_id": int}` | `{"book": BookDetail}` |
| `library_read_chapter` | `{"book_id": int, "chapter_id"?: str, "format"?: str, "max_chars"?: int=4000}` | `{"book_id", "format", "chapter_id", "title", "cfi_base", "text", "truncated": bool, "prev_chapter_id", "next_chapter_id"}`；未给 `chapter_id` 时：优先按当前用户进度章节，否则第一章 |
| `library_update_metadata` | `{"book_id": int, "patch": {…update-metadata patch…}}` | `{"book": BookDetail, "changed_fields": [...]}` |
| `library_ingest_rag` | `{"book_id": int, "format"?: str, "chapter_ids"?: [str], "force"?: bool}` | `{"book_id", "format", "chunks_added", "chunks_deleted", "chapters"}` |
| `library_create_note` | `{"book_id": int, "title"?: str, "content": str, "chapter_id"?: str, "cfi"?: str}` | `{"note_id": str, "title": str, "citation": "calibre://<book_id>#<anchor>"}`；调用既有 notes 记忆服务写入 `notes/` |
| `library_send_to_canvas` | `{"book_id": int, "title"?: str, "content": str, "chapter_id"?: str, "cfi"?: str, "canvas_id"?: str}` | `{"canvas_id": str, "node_id": str}`；`canvas_id` 缺省时创建新画布，复用 `services/canvas_store` / `canvas_md` |
| `library_scrape_candidates` | `{"book_id"?: int, "isbn"?: str, "title"?: str, "authors"?: [str], "providers"?: [str]}` | `{"candidates": [ScrapeCandidate], "provider_errors": [...]}` |

说明：

- 冻结为以上 **8 个核心工具**；`rebuild`、`verify`、`metadata_merge` **不暴露给 Agent**（防止误操作），仅通过 `api/library.py` 管理员 REST 接口（`POST /api/library/rebuild`、`POST /api/library/verify` 及管理员专用的 `POST /api/library/books/merge`）调用；
- `library_send_to_canvas` 的卡片内容默认由 `title`、`citation`、用户提供的 `content` 组成 Markdown；不自动生成未请求的内容；
- 每个工具成功后可写审计 `plugin.library.<tool>`；`library_update_metadata` 需在 `tool_call` 结果中附 `audit_hint` 或直接调用 audit logger（Phase 3 统一实现）。

---

## 10. RAG 集成与溯源

### 10.1 切片规则（纯函数）

- 输入：章节 `ChapterDoc.text`（纯文本）与章节元数据；
- 参数：`LIBRARY_CHUNK_SIZE = 800` 字符、`LIBRARY_CHUNK_OVERLAP = 120` 字符（按 Unicode 码点计）；
- 优先在段落边界（`\n\n`）、其次句末标点断句，保证 chunk 尽量不切在句子中间；过短章节（≤ 800）作为单一 chunk；
- 每个 chunk 生成稳定 ID：`lib{book_id}_{fmt_lower}_{blake2b(chapter_id)[:8]}_c{index}`（仅 ASCII，总长 ≤ 64）；重复执行相同内容 ID 相同（幂等）；
- chunk 必须包含字段：

```json
{
  "id": "lib12_epub_1a2b3c4d_c0",
  "text": "切片正文",
  "source": "library/12/EPUB#c1",
  "chunk_index": 0,
  "book_id": 12,
  "format": "EPUB",
  "chapter_id": "c1",
  "chapter_title": "第一章",
  "cfi": "epubcfi(/6/4[c1]!/4/2/2,/1:0,/1:120)",
  "citation": "calibre://12#epubcfi(/6/4[c1]!/4/2/2,/1:0,/1:120)"
}
```

- 兼容性：`memory/vector_store.py` 的 `add_chunks` 读取 `id/text/source/chunk_index`，扩展字段写入 `text_store.json` 时需保留（Phase 3 调整 `_text_store` 存储结构或单独 sidecar，不破坏现有 `search`/`keyword_search` 返回字段）；
- `source` 形如 `library/{book_id}/{FORMAT}#{chapter_id}`；`source/source_manifest.py` 的清单扩展为可列出该 source（Markdown 记录 `book_id`、章节、citation 前缀），不改变现有 `source/` 与 `knowledge_base/` 的扫描逻辑。

### 10.2 入库语义

- `POST /api/library/books/<id>/ingest-rag` 或工具 `library_ingest_rag`：
  1. 从 Go 获取所选章节（缺省全书章节，按 `spine` 顺序）；
  2. 经纯函数切片 → `vector_store.add_chunks(chunks)`；
  3. 入库前按 `source` 清理旧切片（`vector_store.delete_by_source(source)`），若 `force=true` 则即使 chunk id 已存在也重写；否则按 chunk id 跳过已存在项；
  4. 返回统计；
- 召回结果中携带 `citation`/`cfi` 的条目，Agent 回答时以 `calibre://{book_id}#{anchor}` 标注引用；前端解析该 URI 打开阅读器；
- 仅按需入库（用户/Agent 显式触发），不做全书自动向量化；`library` 前缀的 source 在 `long_memory` 融合检索中与 `notes/`、`source/` 同权参与，按现有排序规则。

### 10.3 三路检索融合（Phase 3 契约）

- 结构化/全文：`library_search`（DSL）→ 元数据+FTS5；
- 语义：`vector_store.search(query, top_k)`（含已入库的 library chunks）；
- 关键词兜底：`vector_store.keyword_search`（若启用）；
- 融合策略由 Phase 3 实现固定在 `services/library_service.py` 的 `hybrid_search(query, top_k)`：先 DSL 精确命中（若有），再语义补充去重；不修改现有 `memory` 模块的接口签名。

---

## 11. 测试与质量门禁

### 11.1 Go 引擎

- 目录：

```
engines/ebook-core/
├── go.mod
├── cmd/ebook-core/main.go
├── internal/
│   ├── protocol/        # JSON 信封 & 退出码
│   ├── model/           # OEBBook / 数据模型（无 IO）
│   ├── plugin/          # 注册表（Phase 1）
│   ├── codec/           # EPUB/PDF/TXT/MD/MOBI/AZW3/CBZ 编解码（Phase 1–2）
│   ├── store/           # SQLite DAO / 迁移 / OPF 双写（Phase 1）
│   ├── search/          # DSL 解析/编译 + FTS（Phase 2）
│   └── scrape/          # ISBN 提取与刮削器（Phase 2）
├── testdata/            # 自生成/公有领域样书（不入库二进制可脚本生成）
└── bin/                 # 构建产物（忽略）
```

- 门禁：`gofmt -l .` 为空；`go vet ./...`；`go test -race ./...`；所有纯函数表驱动测试；CLI 集成测试用 `os/exec` 运行编译产物或直接调用 `run()`；
- `testdata/` 样书：自写脚本生成最小 EPUB/MOBI/PDF，或使用明确公有领域文本；禁止放入 Calibre 文件或带 DRM 文件；
- 禁止 cgo：`CGO_ENABLED=0` 可完成构建与（非 race 的）测试；若本地环境没有 C 编译器导致 `-race` 不可用，需在汇报中明确说明并至少运行 `go test ./...` + `go vet`。

### 11.2 Python

- 目录与命名：`tests/test_library_service.py`（Phase 3 扩展）、`tests/test_library_api.py`、`tests/test_library_plugin.py`；Phase 0 现有骨架 `tests/test_library_service_skeleton.py`（可合并/重命名）；
- 门禁：`python -m pytest tests -q` 全绿；新增公共函数带 Type Hints；纯函数（envelope 解析、错误映射、chunk 切片等）表驱动；
- 单测不得依赖真实 `bin/ebook-core` 或联网：通过注入 fake runner / fake fetch / 临时目录（`tmp_path`）隔离。

### 11.3 前端（Phase 4）

- 仅使用现有像素风组件与 CSS 变量（`MacPatternBackground`、`AppShell`、`Sidebar`、`PixelIcon`、`PixelFeedback`、`styles/app.css`）；不引入 AntD/MUI/Bootstrap；
- 字体：界面沿用 `fusion-pixel-10px`；阅读正文可选 `sans`/`serif`/`pixel`，并提供主题变量（纸白/护眼/夜间）；
- 读者状态用纯函数 reducer 管理（`loading → ready → error`、分页/滚动模式、当前章节/CFI、高亮列表、抽屉开合）；
- 构建产物同步到 `static/`，验收路由 `/library` 与 `/library/read/:bookId`（或 `/reader/:bookId`，Phase 4 实现前在 PR 说明中确认；契约先占位 `/library` 与 `/library/read/:bookId`）。

---

## 12. 版本与变更策略

- 本文档版本：`contract_version = "1"`，与 `ebook-core version` 返回的 `contract_version` 一致；
- 兼容性规则：
  - 新增可选字段、新增命令、新增错误码、新增 DSL 字段属于**向后兼容**，在本文档追加并记录变更条目，`contract_version` 保持 `"1"`；
  - 删除/重命名字段、收紧语义、改变错误码含义、改变 Schema 列属于**破坏性变更**，需升级 `contract_version` 与数据库 `user_version` 并编写迁移；
- 数据库迁移：`metadata.db` 与 `full-text-search.db` 各自使用 `PRAGMA user_version` 单调递增，Go 启动时自动迁移并拒绝打开高于当前引擎支持版本的库（返回 `E_DB`，`details.supported_version` / `details.found_version`）；
- API 与前端：REST 路径在 v1 内保持稳定；`static/` 构建产物与后端版本同仓发布。

---

## 13. 已确认决策与 Phase 0.1 补丁记录（2026-12-29）

以下事项已由产品/需求方确认，作为 v1 冻结内容：

1. **FTS 分词**：采用 `trigram` + 短词（1–2 字符）`LIKE` 回退。
2. **`library-user.db` 位置**：项目根（与 `library/` 同级），不随 `library/` 迁移。
3. **`reshelve`**：`update-metadata` 默认 `true`（元数据导致路径变化时移动书目录并更新 `books.path`）。
4. **Hook 派发**：Phase 3 同步派发 + 单 hook 失败隔离（失败仅日志/审计，不影响主操作）。
5. **Agent 工具集**：仅保留 8 个核心工具（见 §9）；`rebuild`、`verify`、`metadata_merge` 仅作为 REST 管理员接口，不暴露给 Agent。

Phase 0.1 契约补丁（保持 `contract_version = "1"`，向后兼容）：

- §5.2 新增只读命令 `manifest`、`chapter`、`extract-resource`，确保 EPUB/CBZ 等多格式解包与章节读取全部收口 Go 引擎；
- §5.2 新增 `column-list` / `column-create` 作为 v1.1 扩展占位（当前构建返回 `E_NOT_IMPLEMENTED`）；
- §8.1 书库上传上限调整为默认 256 MB，支持 `LIBRARY_MAX_UPLOAD_MB` 覆盖；
- §1.1 明确允许使用 MIT/BSD/Apache 许可的纯 Go 第三方库处理 PDF 流解压与中文 CMap（Phase 1 选定 `github.com/ledongthuc/pdf`，BSD-3-Clause）；
- §8.2 / §9 移除 Agent 侧 `library_rebuild`、`library_verify`、`library_metadata_merge`，改由管理员 REST 接口提供（新增 `POST /api/library/books/merge`）。

> 已确认并冻结，Phase 1 起直接按本契约实施。
