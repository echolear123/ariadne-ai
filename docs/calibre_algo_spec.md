# Calibre 核心算法与数据结构提炼笔记

> 用途：为 Ariadne Library（Go 核心引擎 `engines/ebook-core` + Python 胶水层 + React 阅读器）提供算法与结构参考。
>
> 参考来源：`.ref/calibre/`（稀疏克隆的 Calibre 源码，**仅作阅读研究**）。
> 合规约束：`.ref/` 已被 `.gitignore` 忽略；本笔记与后续业务代码均为独立实现，**不复制、不改写搬运任何 GPL 源码片段**，只提炼接口、数据结构、状态机与算法思路。文档中的表结构、流程与伪代码均为本项目重新设计。

---

## 1. 数据库 Schema 与版本演进

参考：`.ref/calibre/src/calibre/db/schema_upgrades.py`

### 1.1 版本迁移机制

- 使用 SQLite 的 `PRAGMA user_version` 作为 schema 版本号；
- `SchemaUpgrade` 按版本号循环调用 `upgrade_version_N`，每次只做一步迁移，完成后 `user_version = N + 1`；
- 迁移过程放在事务里（FTS 库使用 `BEGIN EXCLUSIVE TRANSACTION`），异常整体回滚；
- 数据库文件带 `application_id` 标记，便于识别“这是书库数据库，而不是任意 SQLite 文件”；
- 迁移结束后统一部署触发器/视图等派生对象，保证增量升级与全新安装收敛到同一结构。

**可借鉴结论**：

1. 迁移必须“版本号 + 单步函数 + 事务”三件套，禁止依赖“先 CREATE TABLE IF NOT EXISTS 再猜差异”；
2. 每次启动打开书库时校验 `user_version`，只允许向前迁移，不允许业务代码直接写旧版结构；
3. 全新安装与升级路径最终结构必须一致，用测试造一个空库和旧版本库分别迁移后比对 `sqlite_master`。

### 1.2 元数据核心表结构

Calibre 的元数据模型是“窄主表 + 多对多链接表 + 独立扩展表”：

| 领域 | 表（参考） | 职责 |
| --- | --- | --- |
| 书目主表 | `books` | id、标题与排序标题、时间戳、出版日期、系列序号、作者排序名、isbn、相对路径、flags、uuid |
| 格式文件 | `data` | 书 -> 格式（EPUB/PDF/…）、未压缩大小、库内文件名 |
| 作者 | `authors` + `books_authors_link` | 姓名去重；书与作者多对多 |
| 标签 | `tags` + `books_tags_link` | 同上 |
| 出版社 | `publishers` + `books_publishers_link` | 同上 |
| 系列 | `series` + `books_series_link` | 一本书最多一个系列；序号存在 `books.series_index` |
| 外部标识 | `identifiers` | `(book, type, value)`：ISBN、Google Books ID、Goodreads ID 等 |
| 简介 | `comments` | 每书一条富文本简介 |
| 语言 | `languages` + `books_languages_link` | ISO 语言码 |
| 自定义列 | `custom_columns` + 动态表 | 列元数据表 + 动态 `custom_column_N` 数据表及关联表 |
| 阅读进度 | `last_read_positions` | `(book, format, user, device)` 唯一，存 cfi / epoch / pos_frac |
| 批注 | `annotations` | 每行一个标注对象：`(book, format, user_type, user, annot_id, annot_type)` 唯一，`annot_data` 为 JSON，`searchable_text` 供 FTS 检索 |
| 批注脏标记 | `annotations_dirtied` | 记录哪些书的标注索引需要刷新 |
| 偏好/插件数据 | `preferences`、`books_plugin_data` | 非核心元数据 |

### 1.3 动态自定义列

- `custom_columns` 保存列的“元数据”（label、name、datatype、display 配置、是否多值等）；
- 实际数据放在按主键命名的动态表 `custom_column_<id>`，值表与书通过 `books_custom_column_<id>_link` 关联；
- 好处：不修改核心表结构即可加列；查询时按列 label 找到 id 再拼表名；
- 风险：表名必须由服务端根据白名单 id 生成，绝不能把用户输入直接拼进 SQL；所有值走参数绑定。

### 1.4 排序与级联

- Calibre 用触发器在插入/更新时自动维护排序字段（如标题排序名归一化），并在 `books` 删除时通过 `books_delete_trg` 清理关联表；
- 新设计更推荐：外键 `ON DELETE CASCADE`（连接必须开启 `PRAGMA foreign_keys=ON`）+ 由 Go 引擎在纯函数中先计算 sort 字段，避免触发器里的隐式逻辑难以单测；
- 无论用哪种方式，删除一本书都必须覆盖：链接表、格式记录、简介、标识符、自定义列链接、全文索引记录。

### 1.5 对 Ariadne Library 的取舍

- `metadata.db` 保留核心表：`books`、`authors`/链接、`tags`/链接、`publishers`/链接、`series`/链接、`languages`/链接、`identifiers`、`comments`、`formats`、`custom_columns` + 动态表；
- 在 `formats` 中增加 `sha256` 与 `size`，支撑精确去重与 `library_verify`；
- **用户批注与阅读进度不写入 `metadata.db`**，而是落到独立 `library-user.db`，由 Python 侧写入，满足“书目/全文写入单向收口 Go，Python 只写用户数据”；
- 不在 v1 迁就 Calibre 的历史表名（如 `data`），契约使用语义更清晰的 `formats`，仅在文档中标注映射关系。

---

## 2. SQLite FTS5 全文索引与增量队列

参考：`.ref/calibre/src/calibre/db/fts/`（`connect.py`、`schema_upgrade.py` 等）

### 2.1 独立数据库 + ATTACH

- 全文索引放在独立 SQLite 文件（Calibre 命名为 `full-text-search.db`），连接元数据库时通过 `ATTACH DATABASE ... AS fts_db` 在一个连接内联合查询；
- FTS 库有自己的 `user_version` 迁移流程，与元数据库解耦；
- 好处：全文索引可单独重建/删除，不膨胀主库；迁移只在 FTS 自身结构变化时发生。

**Ariadne 调整**：Go 引擎使用两个独立连接/事务分别管理 `metadata.db` 与 `full-text-search.db`，跨库操作由 Go 编排（不依赖 SQLite 的跨库事务），失败时记录 `dirtied_formats` 补偿。

### 2.2 索引表结构思路

- `books_text`：记录 `(book, format)` 的抽取结果，同时保存格式大小/哈希、文本哈希、错误信息等；
- `books_fts` / 词干化变体：外部内容 FTS 表，`content='books_text'`，`content_rowid='id'`，查询时用 `books_text.id = books_fts.rowid` 回表；
- 通过触发器或写入事务同步外部内容表的增删改；也支持 `INSERT INTO books_fts(books_fts) VALUES('rebuild')` 全量重建；
- 片段展示：`highlight()` / `snippet()` 生成带标记的摘要，并限制摘要长度，防止长段落撑爆响应。

**中文场景决策**：默认 `unicode61` 对连续 CJK 文本不切词，直接 `MATCH` 命中率差。Ariadne 采用 FTS5 `trigram` 分词：
- 支持中英文子串匹配、大小写不敏感；
- 查询词长度不足 3 个字符时，由 Go 侧回退到 `books_text.searchable_text LIKE` 参数化模糊查询；
- 代价是索引体积增大，个人书库可接受。

### 2.3 脏队列状态机（增量索引）

Calibre 的关键设计不是“导入时同步写完所有 FTS”，而是用队列表解耦：

```
           queue_job(book, format, size, hash)
dirtied_formats ───────────────────────────────► in_progress = false
        ▲                                               │
        │ 重新入队（内容/hash 变化）                     │ get_next_fts_job()
        │                                               ▼
        └──────── 失败/重试 ◄── in_progress = true ──► 解析抽取文本
                                                        │
                                     commit_result() ◄──┘
                                     - 计算文本 SHA-1
                                     - 与上次文本哈希相同则复用文本
                                     - 仍写回 format_size / format_hash / err_msg
                                     - 清空队列项
```

细节：

1. `queue_job` 先比对 `(book, format)` 当前记录中的 `format_size`、`format_hash`，相同则跳过入队，避免重复索引；
2. worker 取任务时把 `in_progress` 置真，实现多进程互斥；
3. 抽取成功后 `commit_result` 写入文本、大小、哈希、错误信息；解析失败也要写 `err_msg`，避免死循环重试；
4. 文本哈希一致时复用已有文本（例如格式文件重打包但正文未变），减少写入；
5. 查询支持“限定候选书集合”（Calibre 用临时表传 book id）再与结构化检索结果取交集。

### 2.4 对 Ariadne Library 的 API 影响

- `ebook-core import` 同步完成解析与 FTS 写入；若写入失败则把该格式入 `dirtied_formats` 并返回 warning，允许 `fts-reindex` 修复；
- `ebook-core fts-reindex` 是队列消费者：可指定 `book_ids` 或全量；`force=true` 强制重抽；
- `ebook-core search` 中 `text:` 子句先查 FTS 得到 book id 集合，再回元数据库做结构化过滤与分页；
- `books_text` 与元数据一样只允许 Go 写入；Python 层只通过 CLI 调用。

---

## 3. Search DSL 解析与执行

参考：`.ref/calibre/src/calibre/db/search.py`

### 3.1 结构

- `Parser` 继承通用查询解析器（处理字段前缀、布尔、括号、引号、比较符），再按字段类型分派到不同匹配器；
- 主要匹配器类型：
  - `DateSearch`：日期解析、区间比较；
  - `NumericSearch`：数值（评分、系列序号、id 等）；
  - `BooleanSearch`：布尔（有无封面、已读等）；
  - `KeyPairSearch`：多对多实体或标识符（标签、作者、`identifier:type:value`）；
  - 组合/虚拟字段：如 `marked`、`in_tag_browser`、保存的搜索；
- 解析结果进 LRU 缓存（按查询串缓存 parse tree）；
- 执行时以候选集（`candidates: set[int]`）为输入，每个条件返回匹配集合，逐层做交集收窄；不修改传入的候选集；
- `optimize=True` 时会把能用一次 SQL 解决的条件合并，减少往返。

### 3.2 查询编译的关键原则

1. **解析与执行分离**：解析生成 AST（纯函数、可缓存、可测试），编译生成 SQL 片段 + 参数列表；
2. **白名单**：字段名 → SQL 表/列映射是静态表，排序字段同样白名单，拒绝任何拼接用户输入的表名/列名；
3. **全部参数化**：值必须作为绑定参数传入；`LIKE` 模式由 Go 生成并转义 `%`、`_`、`\`；
4. **错误早发现**：非法比较符、非法日期、未知字段在编译阶段返回明确错误，不落到 SQLite 运行时报错；
5. **候选集优先**：全文条件先得到候选 book id，再与结构化条件组合，避免对全表做 FTS 后再大结果集过滤。

### 3.3 Ariadne 冻结子集（详见 `docs/ebook_contract.md`）

- 支持字段：`title`、`author(s)`、`tag(s)`、`series`、`series_index`、`publisher`、`language/lang`、`isbn`、`format`、`identifier:<type>:<value>`、`id`、`rating`、`pubdate`、`has:cover`、`text`/`fts`；
- 布尔：`and`/`or`/`not`（大小写不敏感）、相邻词默认 `and`、括号分组、引号保留空格；
- 比较：文本默认包含；数值/日期支持 `= != > >= < <=`；
- 排序与分页不写进 DSL，由 CLI 请求的 `sort/order/limit/offset` 控制，降低解析歧义。

---

## 4. OEB 中间表示与转换管线

参考：`.ref/calibre/src/calibre/ebooks/oeb/base.py`、`.ref/calibre/src/calibre/ebooks/conversion/plumber.py`

### 4.1 OEB 对象模型

Calibre 用一套与输入格式解耦的 OEB 中间模型承接所有电子书：

- **Metadata**：`term/item` 列表，支持 OPF1/OPF2 互转，承载标题、作者、语言、标识符、自定义元数据等；
- **Manifest**：资源清单，每个 `Item` 有 `id`、`href`、媒体类型、属性等，支持生成唯一 id、去重、定位主样式表；
- **Spine**：有序阅读顺序，每项引用 manifest 的 id，可标记 `linear`，支持插入/删除/查找下标；
- **Guide**：语义定位（封面页、目录页、正文起点等）；
- **TOC / PageList**：层级目录与分页列表；
- **Container 抽象**：`NullContainer`（纯内存）、`DirContainer`（目录存储）等，把“资源从哪读”与“书怎么表示”解耦；
- **OEBError**：统一解析/结构错误类型。

核心思想：**解析器只负责把格式变成 OEBBook，输出器只负责把 OEBBook 变成目标格式，排版变换放在中间 transforms**。任何格式插件不直接互相调用。

### 4.2 Plumber 转换管线

Calibre 的 `Plumber` 大致阶段：

1. 识别输入格式，取对应的输入插件，生成 `OEBBook`；
2. 合并元数据（选项覆盖、刮削结果等）；
3. 结构探测与规范化（章节识别、标题层级、编码清洗）；
4. 中间 transforms（CSS 扁平化、字体处理、封面/插图处理、无障碍属性、目录补全等）；
5. 输出插件把 OEB 写成目标格式；
6. 输入/输出插件各自声明 options，管线负责合并成 `input_options` / `output_options` / `pipeline_options`。

**对 Ariadne 的映射**：

- Go 引擎实现不可变 `OEBBook` 模型与纯函数 transforms；
- 每个格式插件实现 `DecodeFn`（格式 → OEBBook）与 `EncodeFn`（OEBBook → 字节）；
- Phase 2 转换仅支持高价值目标：TXT/MD/MOBI/AZW3/PDF → EPUB，EPUB → MD/TXT；不引入 Calibre 的完整排版/CSS 重写复杂度；
- 文件/网络 I/O 不进入编解码函数：解码从 `Source`（字节读取器）取数据，编码返回 `[]byte`，由外层 adapter 负责落盘与覆盖。

---

## 5. EPUB / OPF / CFI

### 5.1 EPUB 容器与元数据

参考：`.ref/calibre/src/calibre/ebooks/metadata/epub.py`

- EPUB 本质是 ZIP（OCF 容器）：先读 `META-INF/container.xml` 找到 OPF 路径，再解析 OPF；
- 元数据来源以 OPF 为准，必要时回退到 OPF 内嵌的 `<metadata>`；
- 封面策略：优先 OPF 声明的封面图/封面页，其次渲染首个 spine 项的视觉封面（Calibre 支持渲染），再其次生成缩略图；
- 写回元数据：修改 OPF 入口文件后用新内容替换 ZIP 中对应条目（保留其他条目）；
- 加密/目录型 EPUB 有独立读取分支（`OCFReader`/`OCFZipReader`），加密文件通常无法解析正文，应明确报错。

### 5.2 OPF 2 / OPF 3

参考：`.ref/calibre/src/calibre/ebooks/metadata/opf2.py`、`opf3.py`

- OPF2：`<metadata>` 下直接放 dc 元素 + `meta name/content`，manifest/spine/guide 结构；
- OPF3：支持 `prefix`/`prefixes`、`refines` 细化（rating、title-type、file-as 等）、属性化元数据；
- 标识符解析需将 `urn:isbn:`、`isbn:` 等前缀归一化，保留原始 type → value 映射到 `identifiers`；
- 自定义元数据：Calibre 约定 `#label`，在 OPF 中通过 meta 元素持久化，用于 `metadata.opf` 双写与重建。

**双写策略**：`metadata.db` 是运行时数据源；每本书目录里的 `metadata.opf` 是便携元数据备份。`import`/`update-metadata` 同一操作内更新 DB 与 OPF；`library_rebuild` 从目录 + OPF 重建 DB。

### 5.3 CFI 语法与定位

参考：`.ref/calibre/src/calibre/ebooks/epub/cfi/epubcfi.ebnf`、`parse.py`

EPUB CFI 的公开语法要点：

```
epubcfi( parent_path [ "," start_path "," end_path ] )
path      = step+ [ "!" redirect_path | offset ]
step      = "/" integer [ "[" id_assertion "]" ]
offset    = text_offset | spatial_offset | temporal_offset | spatio-temporal
text_offset = ":" char_offset [ "[" before "," after [ ";" params ] "]" ]
```

- 解析后得到父路径、起点路径、终点路径（区间选择）；
- 每个 step 由序号 + 可选 id 断言组成；offset 支持文本字符偏移、`@x:y` 空间偏移、`~t` 时间偏移；
- Calibre 用排序键函数比较两个 CFI 的先后，用解码函数沿 DOM 树定位到实际节点；
- 文本断言里的 `^` 是转义符，需按规范处理特殊字符。

**Ariadne 简化约定**：

- EPUB 采用标准 CFI 字符串，支持“单点 + 文本区间”两种形态；
- 非 EPUB 格式（TXT/MD/PDF/MOBI/AZW3/CBZ）统一用内部锚点 `ariadne:<chapter_id>:<char_offset>`，保证同一套进度/批注模型可用；
- Go 侧提供纯函数：`ParseCFI`、`ValidateCFI`、`CompareCFI`、`SpanCFI`，不依赖 DOM 即可完成解析、校验与进度排序；
- 章节级 CFI 由解析 EPUB spine 时生成稳定的 `cfi_base`（spine step + 章节 id 断言），阅读器用 `cfi_base + 段落/字符偏移` 定位。

---

## 6. MOBI / AZW3（PalmDB、PalmDOC、HUFF/CDIC、KF8）

参考：`.ref/calibre/src/calibre/ebooks/mobi/`

### 6.1 容器层

- MOBI/AZW3 外层是 Palm Database（PalmDB）：文件头 + 记录偏移表，每条记录独立；
- 记录 0 是 PalmDOC 头 + MOBI 头 + EXTH 扩展头（作者、出版社、ISBN、语言、封面偏移等）；
- 解析必须先验证记录偏移单调合法，再按记录读取，不能信任文件内偏移直接无限读取。

### 6.2 文本压缩

- **PalmDOC 压缩**：纯字节级 LZ77 变体，逐字节流解码，无需字典；常见于早期 MOBI；
- **HUFF/CDIC 压缩**：先读 HUFF 记录构造 Huffman 码表，再读 CDIC 记录构造字典，最后用位流解码；
- AZW3/KF8 通常使用无压缩或 PalmDOC，但文字存储在 KF8 的文本区段，由 MOBI header 中的边界标记（KF8 boundary）与 EXTH 标记区分新旧版本；
- 一本 AZW3 可能同时包含 KF8 主版本与旧 MOBI 兼容部分，需要按 header 标记选取对应记录范围，不能把两份拼接。

### 6.3 结构还原

- MOBI 文本是带流式控制字节的“标记语言”，需转换为 HTML 片段；
- 结合 NCX/INDX 索引还原目录与章节；
- 图片/字体在记录流中按偏移引用，需提取为独立资源并重写引用；
- Calibre 在写回时同时生成 MOBI6 与 KF8 两套变体，复杂度高。

**Ariadne 取舍**：

- Phase 2 只做**解析**：MOBI6 + KF8 → 文本/章节/图片/元数据 → `OEBBook`；
- 不做 MOBI/KF8 编码输出；转换目标走 EPUB（`OEBBook → EPUB`）；
- 优先实现 PalmDOC + HUFF/CDIC + KF8 文本/资源抽取；对加密（DRM）文件直接返回 `E_UNSUPPORTED_FORMAT` 并给出明确 info。

---

## 7. PDF

参考：`.ref/calibre/src/calibre/ebooks/pdf/`

### 7.1 Calibre 的路线

- Calibre 的 PDF 输入重度依赖外部渲染：Qt WebEngine 渲染页面、poppler/pdftohtml 辅助抽取，再做重排；
- 优点：版式还原好；缺点：依赖重（Qt、浏览器内核、外部进程），与“Go 单二进制、无 cgo”的目标冲突。

### 7.2 Ariadne 的纯 Go 路线（要点）

不追求原始排版，聚焦“可读文本 + 目录 + 封面”：

1. 解析文件尾部的 `startxref`、交叉引用表/流、对象流，定位 Catalog/Pages 树；
2. 处理常见过滤器（FlateDecode、ASCIIHex、ASCII85、RunLength 等）；
3. 解析页面内容流中的文本操作符（文本矩阵、`Tj/TJ/'/"`、字体编码）与 `ToUnicode` CMap，输出阅读顺序文本；
4. 用 `TOC/Outlines` 生成章节树；无目录时按页分章；
5. 封面取第一页；如需缩略图，优先在导入阶段生成静态图（可后置）；
6. 扫描版 PDF（无文本层）不假装解析成功：正文为空时记录 `err_msg`，但保留书目与格式，供后续 OCR 扩展。

**API 映射**：PDF 插件输出 `OEBBook`，每个 PDF 页面文本映射为一个逻辑章节（或按大纲合并），CFI 使用 `ariadne:<chapter_id>:<offset>`。

---

## 8. 元数据刮削插件

参考：`.ref/calibre/src/calibre/ebooks/metadata/sources/`

- 每个数据源是一个插件（`Source`），声明能力（是否支持按 ISBN/标题检索、是否需要 key、封面 URL 获取等）与选项（`Option`）；
- 源内逻辑分两层：请求构造/HTTP 调用 + 响应解析为候选 `Metadata`；
- 有封面 URL 缓存（以免重复请求），有 worker 队列并发执行多源查询，失败按源隔离；
- 识别流程：以已有元数据（ISBN/标题/作者）构造查询 → 多源并发 → 候选去重/排序 → 用户确认后合并覆盖；
- 常见源：OpenLibrary、Google Books、Amazon 等。

**Ariadne 设计**：

- Go 注册表 `RegisterScraper(name, ScrapeFn)`；`ScrapeFn` 的网络读取通过注入的 `FetchFunc`，响应解析是无状态纯函数；
- 候选结构统一为 `ScrapeCandidate`（provider/title/authors/isbn/publisher/pubdate/tags/language/cover_url/source_url/score）；
- 单源失败不影响其他源：CLI 返回 `provider_errors`，Python 层把候选与错误一起交给 Agent/前端；
- 支持 ISBN 提取与校验（ISBN-10/13、`978/979` 前缀、校验位、连字符归一化）；
- Phase 2 先内置 OpenLibrary、Google Books 两个源，可后续新增。

---

## 9. OPDS 1.2

参考：`.ref/calibre/src/calibre/srv/opds.py`

- OPDS 1.2 基于 Atom XML：根是 navigation feed（分类导航），书目列表是 acquisition feed；
- 核心 Feed 类型：`Feed`（基础）、`TopLevel`（带 id/updated/self link）、`NavFeed`、`AcquisitionFeed`、`CategoryFeed`、`CategoryGroupFeed`；
- 书目 `entry` 字段：
  - `title`、`author`（含 `uri`）、`id`（常用 `urn:uuid:...`）、`updated`、`published`（dc:date）、`content`（简介）、`category`（标签）；
  - acquisition links：每格式一条，`rel="http://opds-spec.org/acquisition"`，带 `type`、`length`、`href`（文件流地址）；
  - 图片 links：封面/缩略图，`rel="http://opds-spec.org/image"` 与 `.../thumbnail"`；
  - 可选 `opds:price` 等；
- 导航 feed 的 entry 用 `rel="subsection"` 指向子 feed；
- 分页：`rel="first"/"last"/"next"/"previous"` 链接，带 `opds:page` 计数；
- 搜索：`rel="search"` 的 OpenSearch 模板链接（`/opds/search?q={searchTerms}`）；
- Calibre 还提供 OPDS2（JSON）辅助，本项目 **只冻结 OPDS 1.2**（XML），满足主流阅读器。

**Ariadne 实现位置**：OPDS 由 Python `api/library.py` 生成（读取 SQLite 书目与文件路径，复用鉴权/审计），不放进 Go CLI；输出必须是合法 Atom + Dublin Core 命名空间，`Content-Type: application/atom+xml;profile=opds-catalog;kind=navigation|acquisition`。

---

## 10. 算法到实现的映射与取舍

| 领域 | Calibre 机制 | Ariadne 决策 | 原因 |
| --- | --- | --- | --- |
| Schema 迁移 | `PRAGMA user_version` + 单步升级函数 + 事务 | 复用同一思路；三库独立版本 | 可预测、可回滚、可测试 |
| 双写备份 | `metadata.db` + 每书 `metadata.opf` | 复用；重建时以目录/OPF 为输入 | 可迁移、可灾备 |
| 全文索引 | 独立 `full-text-search.db` + 外部内容表 + `dirtied_formats` | 保留独立库与队列；分词改为 `trigram` + 短词 LIKE 兜底 | 适配中文；个人库规模可接受 |
| Search DSL | 通用解析器 + 类型匹配器 + 候选集收窄 | 冻结子集；纯函数编译为参数化 SQL | 安全（防注入）、可单测 |
| OEB/转换 | `OEBBook` + `Plumber` 多阶段 | 不可变 `OEBBook` + 编解码插件 + 少量纯函数 transforms | 职责清晰、无 cgo |
| EPUB | OCF 定位 OPF；封面多级回退；ZIP 替换写回 | 复用结构思路；自研纯 Go 实现 | 标准成熟、风险低 |
| CFI | 完整 CFI 解析/排序/DOM 解码 | EPUB 用标准 CFI 解析+排序；非 EPUB 用 `ariadne:<chapter>:<offset>` | 简化实现同时覆盖全格式 |
| OPF2/OPF3 | 双向读写、refines/prefix | 双写 OPF2 兼容格式；读取兼容 OPF2/3 | 兼容已有工具与阅读器 |
| MOBI/AZW3 | PalmDOC/HUFF-CDIC/KF8 全套读写 | 只解析（MOBI6 + KF8），不写 MOBI | 控制复杂度，转换统一走 EPUB |
| PDF | Qt/poppler 重排 | 纯 Go 抽文本/目录/封面，按页或大纲分章 | 无重型依赖，符合单二进制 |
| 刮削 | `Source` 插件 + 缓存 + worker | `RegisterScraper`；解析纯函数 + 注入 HTTP fetch | 可测、可插拔、失败隔离 |
| OPDS | Atom Feed 类族 | 仅 OPDS 1.2，Python 侧生成 | 覆盖主流阅读器，复用现有鉴权 |
| 批注读取 | 存于 `metadata.db.annotations` | 存于 `library-user.db`（Python 写） | 满足单向写入边界 |

---

## 11. 风险与注意事项

1. **GPL 合规**：参考源码只用于理解协议/结构/算法；实现时禁止逐行对照翻译。命名、注释与代码组织保持独立。
2. **中文分词**：FTS5 trigram 对 1–2 字查询不可用，必须保留回退路径并测试；索引体积需在契约中预留重建命令。
3. **大文件**：MOBI/PDF/EPUB 解析需设置大小上限与上下文超时；CLI 输出 `parse` 可能很大，需在调用侧限制使用场景。
4. **编码**：TXT 需检测 BOM/GB18030/UTF-8；EPUB XHTML 需按 XML 编码声明解析；统一归一化为 UTF-8。
5. **写入边界**：FTS 与元数据只允许 Go 写；Python 的 `library-user.db` 不承载任何书目元数据，避免双写冲突。
6. **测试样书**：`testdata/` 仅使用自生成或公有领域文件，禁止提交 Calibre 源码或 GPL 示例文件。
