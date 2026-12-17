# knowledge 创建架构设计

## 1. 定位与证据

### 1.1 为什么从 `knowledge` 开始编写设计文档

此前 `apps/icarus-mem` 已完成 `event`、`rule`、`entity` 的单条与批量创建（`internal/app/create/`），但它们都没有单独编写规格文档；从 `knowledge` 开始补齐 `arch.md` 与 `plan.md`，原因在于复杂度与边界发生了质变：

1. **存储边界从单一 PostgreSQL 扩展到“数据库 + 本地文件 + Git”**
   - `event`、`rule`、`entity` 的正文全部保存在 PostgreSQL 副表列中，事务边界完全被 `internal/app/create/utils/transaction.go` 的 `WriteCreate`（单库事务）覆盖。
   - `knowledge` 在设计上不存正文，只登记 Wiki 文档入口（`internal/domain/knowledge/model.go`：`DocumentPath`、`DocumentRevision`、`ContentHash`）。创建过程必须真实写文件、算指纹、生成 Git 提交版本，跨出了数据库事务边界，因此必须明确加锁范围、冲突策略与失败补偿机制。
2. **需要固化面向 Agent 与前端的 Wiki 目录契约**
   - `knowledge` 创建产生的文件将落在 `$ICARUS_DATA_DIR/wiki` 下，既要承接前端直接上传的基础文件，又要作为后续 Agent 自主维护 LLM Wiki（按领域组织页面、索引与摘要）的统一底座。文件放在哪、重名如何处理、哪些目录受保护，不能靠隐含约定散落在代码里。
3. **请求协议从纯 JSON 变为 `multipart/form-data` 流式文件上传**
   - 现有 `internal/app/create/handler/common.go` 仅接受单个 JSON 对象；`knowledge` 需要同时携带二进制/文本文件与严格校验的元数据字段，流式暂存、大小限制与阶段错误定位都需要统一对齐 `ERROR_CODES.md`。
4. **重大架构取舍需要留痕**
   - 包括“为什么不引入 MinIO”、“为什么不允许 Agent 绕过 `icarus-mem` 直连磁盘”等长期边界决策，记录清楚后，后续第二阶段补齐文件读取、更新、移动整理接口时才有一致的上下文。

### 1.2 现状基线

本文依据以下已检查的源代码与文档编写：

- `apps/icarus-mem/internal/domain/knowledge/{model.go,dto.go,repository.go,service.go,handler.go}`：单表 CRUD 已存在，字段包含 `memory_id`、`title`、`description`、`tags`、`document_path`（规范化相对路径）、`document_revision`（十六进制提交标识）、`content_hash`。领域层明确不触碰文件或 Git。
- `apps/icarus-mem/internal/app/create/{dto,handler,service,utils}`：已实现 `events`、`rules`、`entities` 的编排创建，具备结构化 `CreateError` / `CreateIssue`、`validateCreateMetadata` 和 `WriteCreate`。
- `apps/icarus-mem/internal/platform/config/config.go`：基于 viper 加载配置，前缀为 `ICARUS_MEM`，当前含 `Server`、`Log`、`Database`、`FalkorDB`。
- `apps/icarus-mem/internal/response/response.go` 与 `apps/icarus-mem/ERROR_CODES.md`：统一 HTTP 200 JSON 协议；`900006 DocumentStoreError` 已在文档预留，尚未在 `response.go` 中定义常量。
- `apps/openkb/openkb/{api.py,api_helpers.py,converter.py,locks.py,mutation.py,schema.py}`：参考其在本地文件系统中以 `raw/`、`staging/`、`ingest.lock` 原子落盘和去重命名的工程实践。
- `icarus.toml` 与 `scripts/icarus/main.py`：仓库级运行时通过 `ICARUS_DATA_DIR`（默认 `~/.icarus`）约定数据根目录。

---

## 2. 方案取舍（Approaches）

| 方案 | 做法 | 权衡与结论 |
| --- | --- | --- |
| **方案一：`icarus-mem` 统一托管 `/wiki` 并预留窄存储接口（采用）** | `icarus-mem` 独占读写 `$ICARUS_DATA_DIR/wiki` 与 Git 仓库；对上层通过薄 `DocumentStore` 接口隔离存储细节；对 Agent 与前端只暴露逻辑相对路径 `document_path` 与 HTTP 接口。 | **采用**。天然支持未来 Agent 与 wiki 存储分离部署；文件锁、Git 提交、`content_hash` 与数据库索引始终一致；未来若真需要迁移至共享存储或对象存储，只需替换 `DocumentStore` 实现。 |
| 方案二：同机过渡双通道（上传走 `icarus-mem`，Agent 直连磁盘 `/wiki`） | `icarus-mem` 管上传和前端接口，同机 Agent 直接本地读写 `/wiki` 再调用无文件登记接口同步。 | **淘汰**。一旦按规划将 Agent 与 wiki 存储分离部署，本地直连路径立即失效；过渡期内还存在抢锁与索引脱节风险。 |
| 引入 MinIO 等独立对象存储 | 新增 MinIO 容器，上传对象至 S3 桶并在 DB 记录 object key。 | **淘汰**。引入重型有状态中间件，但 MinIO 本身不提供 Git `document_revision` 与面向 Agent 的本地目录/Markdown Wiki 结构；当前单机或存储服务化场景下属于过度设计。 |

---

## 3. 目录布局与组件边界

### 3.1 Wiki 根目录结构（`$ICARUS_DATA_DIR/wiki`）

采用“**`raw/` 待整理区 + 按领域分目录 + 根/域两级 `index.md`**”的布局，契合记忆系统按主题/领域沉淀知识的需求；`icarus-mem` 不做 LLM 编译，只提供安全可靠的存储与版本入口，由 Agent 在后续阶段维护结构化内容：

```text
$ICARUS_DATA_DIR/wiki/
├── .git/                              # Git 仓库元数据（提供 document_revision）
├── .gitignore                         # 忽略 .icarus-mem/
├── .icarus-mem/                       # 内部运行时目录（不进 Git）
│   ├── ingest.lock                    # 目录级排他写锁（flock）
│   └── staging/                       # 上传流式暂存区（同文件系统以便原子 Rename）
├── index.md                           # 根索引：记录已整理好的各个领域（初始自动建空骨架）
├── raw/                               # 待整理区域：未指定 document_path 时默认落盘目录
│   ├── 需求文档.pdf
│   └── 需求文档-1.pdf                  # 锁内同名自动顺延
└── <domain>/                          # 按领域划分的子目录（如 icarus-mem/、auth/）
    ├── index.md                       # 该领域的索引
    ├── summaries/                     # 该领域下的文档摘要
    ├── concepts/                      # 该领域下的概念页
    └── entities/                      # 该领域下的实体页
```

**边界约定**：
- `icarus-mem` 不硬编码限制允许的 `<domain>` 名称；只要是通过路径安全校验的相对路径（且不触碰 `.git/` 与 `.icarus-mem/`），即可直接写入。
- 首次初始化 `/wiki` 仓库时（尚无提交），自动创建 `.gitignore`（忽略 `.icarus-mem/`）、`raw/` 目录与初始 `index.md` 骨架并形成初始提交（或在首次创建文档时一起初始化），确保仓库可用且目录结构自洽。

### 3.2 模块划分与依赖方向

```text
cmd/icarus-mem/main.go               (装配 Gin Logger + RecoveryMiddleware + ErrorMiddleware 与路由)
  ├── internal/apperr                (业务码常量、哨兵错误、结构化 Error、纯错误映射 Resolve)
  ├── internal/response              (纯 HTTP JSON 渲染、Wrap 适配器、ErrorMiddleware、RecoveryMiddleware)
  ├── internal/platform/config       (新增 Wiki 配置)
  ├── internal/platform/docstore     (新增 DocumentStore 接口 + LocalGitStore 实现)
  ├── internal/domain/{memory,knowledge}  (保持不变，不感知文件/Git)
  └── internal/app/create
        ├── dto/knowledge.go         (KnowledgeCreateRequest / Response + 校验)
        ├── service/knowledge.go     (编排文件暂存、加锁落盘、Git 提交、DB 事务与补偿)
        └── handler/knowledge.go     (Wrap 风格返回 error，解析 multipart/form-data)
```

关键约束：
1. **领域层保持纯净**：`internal/domain/knowledge` 继续只负责 `knowledge` 表的 CRUD 与基础字段规则，不引入任何文件 I/O、Git 或配置依赖。
2. **依赖倒置与错误解耦**：
   - `internal/apperr` 不依赖 `gin`，集中管理 `ERROR_CODES.md` 业务码常量（含 `CodeDocumentStoreError = 900006`）、通用/文档存储哨兵错误（`ErrDocumentStore`、`ErrDocumentConflict`、`ErrDocumentTooLarge`、`ErrInvalidDocumentPath` 等）、带业务详情的 `*apperr.Error`，以及 `Resolve(err, notFoundCode)` 纯映射函数；
   - `internal/platform/docstore` 与 `internal/app/create/service` 仅依赖 `internal/apperr` 返回标准 `error`，完全不接触 `*gin.Context` 或 `internal/response`；
   - `internal/app/create/service` 仅依赖 `docstore.DocumentStore` 接口，不直接操作文件系统或执行 `git` 命令；
   - `internal/response` 专注于 HTTP/Gin JSON 渲染与中间件兜底：`ServiceFailure*` 内部委托 `apperr.Resolve` 处理（并保留原有 `Code*` 常量转发以兼容既有模块），新增 `Wrap(func(*gin.Context) error)`、`ErrorMiddleware()`（检查 `!c.Writer.Written()` 后将未处理错误统一渲染为协议 JSON 并记录内部错误）与 `RecoveryMiddleware()`（接住未预期 panic 并统一返回 `900001 InternalError` JSON；`NoRoute`/`NoMethod` 暂保持现状不动，以免破坏现有 404 路由测试）。
3. **环境变量与配置（`internal/platform/config`）**：
   - 新增 `Wiki` 配置段：`Dir`（wiki 根目录）、`MaxFileBytes`（单文件上限，默认 50 MiB，允许按配置调整）、`GitAuthorName` / `GitAuthorEmail`（默认值如 `icarus-mem` / `icarus-mem@local`，避免依赖宿主机全局 `~/.gitconfig`）。
   - `Wiki.Dir` 解析优先级：`ICARUS_MEM_WIKI_DIR`（应用环境变量） > `config.yaml` 的 `wiki.dir`（应用显式配置） > `ICARUS_DATA_DIR + "/wiki"`（仓库级环境变量回退） > 留空（留空时不阻断服务启动，但在调用 `knowledge` 创建接口时返回 `900002 ServiceUnavailable`，与现有 `Database.DSN` 留空策略一致）。
   - 其余小配置（`max_file_bytes`、`git_author_name`、`git_author_email`）遵循 `ICARUS_MEM_WIKI_*` 环境变量覆盖配置文件的规则。

---

## 4. 数据流、放置规则与错误处理

### 4.1 单条创建接口契约（`POST /api/app/knowledge`）

本轮仅实现单条创建（不含 `/batch`），采用 `multipart/form-data`：
- `file`（必需）：上传的文件二进制或文本流。禁止缺失、空文件名或 0 字节文件（或允许 0 字节？**明确约定：拒绝空文件或缺失文件**，保证每个知识条目都有实际内容）。
- `metadata`（必需）：JSON 字符串，复用严格解码（`DisallowUnknownFields`，拒绝多段尾随内容），字段包括：
  - `title`（string，必填，非空白，无 NUL）
  - `description`（string，必填，非空白，无 NUL）
  - `tags`（`[]string`，可选，去空白去重，无 NUL）
  - `document_path`（可选；省略或传 null 走默认 raw/ 放置规则，显式传空或空白字符串则按参数校验失败拒绝）
  - `importance`（`*float32`，必填，0..1）
  - `source_trust`（`*float32`，必填，0..1）
  - `source`（string，必填，非空白，无 NUL）
  - `source_ref`（`*string`，可选，无 NUL）
  - `decay_days`（`json.RawMessage`，必填，有限正数或显式 `null`）
  - `embedding` 不接受外部输入（包括 `null`）；由后端基于 title、description、tags 生成，不读取附件全文。
- **类型策略**：`Kind = "knowledge"`、`Tier = "long"`、`Status = "active"` 由后端固定，不接受调用方传入。

### 4.2 文件放置规则

1. **未传 `document_path`（默认进入 `raw/` 待整理区）**
   - 从上传文件名提取 `filepath.Base`（同时兼容 `/` 和 `\` 剥离客户端路径前缀），过滤控制字符与不安全字符；若清洗后为空，兜底命名为 `document` + 原扩展名。
   - 目标基础路径为 `raw/<安全文件名>`。
   - 进入写锁后检查文件是否已存在：若 `raw/<stem><ext>` 已存在，按 `raw/<stem>-1<ext>`、`raw/<stem>-2<ext>` 递增尝试，直到找到空闲路径。
2. **显式传了 `document_path`（按领域或精确路径归档）**
   - 复用并增强 `domain/knowledge` 路径规则：必须为合法相对路径（规范化 `path.Clean`，禁止空值、`.`、`..`、绝对路径、`\`、`:`、NUL），并额外禁止以 `.git` 或 `.icarus-mem` 作为第一级目录段。
   - 进入写锁后检查目标路径：若文件已存在，**不静默覆盖**，直接返回 `100005 ResourceConflict`（`Stage: "write_document", Outcome: "not_applied"`）。

### 4.3 写入与跨存储事务流程

```text
[1. 依赖检查] ─未配置DB或DocStore─▶ 900002 (begin, not_applied)
      │
[2. 解析 multipart (decode)] ─缺file/metadata/未知JSON字段/超总大小─▶ 100002/100003 (decode, not_applied)
      │
[3. 校验 metadata 与路径 (validate)] ─字段或路径非法─▶ 100001 (validate, not_applied)
      │
[3.1 按知识元数据生成 embedding] ─上游失败/超时─▶ 900002/900003 (embedding, not_applied)
      │
[4. 无锁流式写入 .icarus-mem/staging 临时文件 + 边写边算 sha256 + 检查字节数上限]
      │   └─读流/写盘失败─▶ 删临时文件，900006 (stage_document, not_applied)
      │   └─超限/空文件─▶ 删临时文件，100001 (validate, not_applied)
      │
[5. 获取 /wiki 排他写锁（进程内互斥 + .icarus-mem/ingest.lock flock）]
      │
      ├─ 确保 Git 仓库已初始化（含 .gitignore 与初始 index.md 骨架）
      ├─ 决定最终相对路径（默认 raw/ 去重名，或显式路径冲突检查 ─冲突─▶ 删临时文件，100005）
      ├─ 原子 Rename 临时文件至目标路径（同文件系统 O(1)）
      ├─ git add -- <document_path> && git commit -m "knowledge: add <document_path>"
      │   └─失败─▶ 删除新文件 & 还原暂存区，放锁，900006 (write_document, rolled_back)
      ├─ 读取 HEAD SHA 作为 document_revision
      │
[6. 仍在写锁内执行 WriteCreate（PG 单事务写入 memory + knowledge + Commit）]
      │   ├─ DB 明确失败并回滚 (rolled_back)
      │   │     └─ 持锁还原 Git HEAD（回退刚产生的提交/清空工作区新文件），放锁，
      │   │        返回对应 DB 错误码（Stage: write_memory/write_knowledge, Outcome: rolled_back）
      │   └─ DB Commit 结果不确定 (unknown)
      │         └─ 绝不删除文件、绝不回退 Git！放锁，返回 Outcome: "unknown" 与 IDs 供人工/调用方核对
      │
[7. 成功] ─▶ 放锁，返回 code=0, data={memory, knowledge}
```

**锁范围说明**：慢速的网络读取与大文件落临时盘在锁外执行；持锁窗口仅覆盖 `Rename` + 单文件 `git commit` + 单条 PostgreSQL 插入，耗时在毫秒级，同时确保不会有并发提交插队到本次 Git 提交与 DB 提交之间，从而使 DB 回滚时的 Git 补偿完全安全。

---

## 5. 验证与兼容性

- **单元测试（纯离线，不依赖真实 PostgreSQL 或 MinIO）**：
  - `config_test.go`：验证 `ICARUS_MEM_WIKI_DIR`、`ICARUS_DATA_DIR` 回退、`MaxFileBytes` 默认值与合法性校验。
  - `docstore` 测试：使用 `t.TempDir()` 与本机 `git` 可执行程序，验证仓库懒初始化、`.gitignore` 与初始 `index.md`、`raw/` 自动去重命名、显式路径冲突拒绝、路径穿越/保留目录拦截、`sha256:` 指纹正确性、Commit 产生合法十六进制 `document_revision`、补偿回滚干净性（含首次提交回滚边界）以及并发写入锁序列化。
  - `app/create/dto` 测试：验证必填字段、`decay_days` 显式 `null` 与外部 `embedding` 拒绝、固定 `Tier="long"`、路径规范化与 NUL 拦截。
  - `app/create/service` 测试：沿用 `event_test.go` 的 GORM `DryRun` 事务替身 + `docstore` 测试替身/临时目录，验证成功双写、预检不落盘、`write_memory`/`write_knowledge` 失败时触发文件与 Git 回滚、以及 `commit` 返回 `unknown` 时保留文件与 Git 提交。
  - `app/create/handler` 与 `cmd/icarus-mem/main_test.go`：验证 `POST /api/app/knowledge` 的 `multipart/form-data` 解析、缺参/未知字段/无效文件返回对应业务码和 `CreateError` 详情、路由仅注册单条 `/api/app/knowledge`。
- **数据迁移与兼容性**：
  - 不修改现有 `memory` 与 `knowledge` 数据库表结构及 `internal/domain/knowledge` API。
  - `/api/app/events`、`/api/app/rules`、`/api/app/entities` 同样在业务创建前生成向量，不再接受外部 embedding。

---

## 6. 非目标

- 本轮不实现 `POST /api/app/knowledge/batch` 批量创建接口。
- 不内置生成式 LLM 调用、PDF/Office 文本提取或自动生成 `summaries/`、`concepts/`、`entities/`。
- 本轮不实现文件读取/下载、知识页面更新、文件从 `raw/` 移动整理到领域目录以及级联删除接口（将在后续阶段单独设计）。
- 不引入 MinIO 或其他外部对象存储组件。

Embedding HTTP 调用由 `platform/embedding` 实现，文本规则与转换放在 `app/util/embedding.go`；配置和实施记录见 [后端 Embedding](../2026-12-08-backend-embedding/plan.md)。
