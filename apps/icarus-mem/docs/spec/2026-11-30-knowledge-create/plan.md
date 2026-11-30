# knowledge 创建实施计划

## 目标与设计边界

- **关联设计**：[knowledge 创建架构设计](./arch.md)
- **实施范围**：在 `apps/icarus-mem` 中完成单条 `knowledge` 创建所需的配置、独立错误包 `internal/apperr`、`internal/response` 的错误中间件与自定义 Recovery、本地文件 + Git 文档存储（`docstore`）、`app/create`（DTO / Service / Handler）及启动入口装配与离线测试。
- **不在本计划内**：`/api/app/knowledge/batch`、文件读取/更新/移动整理/删除接口、LLM 编译、数据库表结构变更。

---

## 基线与约束

- **运行时与工具链基线**：
  - Go：`go1.27.4`（`apps/icarus-mem/go.mod`）
  - Git：`git 2.43.0`（用于 `docstore` 本地版本提交与单元测试）
  - 既有测试基线：`cd apps/icarus-mem && go test ./...` 当前全部通过。
- **关键约束**：
  - 全部实现仅使用 Go 标准库与 `apps/icarus-mem/go.mod` 已有依赖，不引入新外部模块（避免触发离线/代理问题及非必要依赖膨胀）。
  - 所有单元测试必须在 `t.TempDir()` 与 GORM `DryRun` 替身下离线通过，绝不读写宿主机真实 `$ICARUS_DATA_DIR`。
  - 严格遵循 `ERROR_CODES.md` 统一 HTTP 200 响应协议与 `CreateError` 阶段/结果语义。
  - 保持 `internal/domain/knowledge` 零文件/零 Git 依赖。

---

## Task 1：Wiki 配置、独立错误包（`internal/apperr`）与响应中间件

### 文件与接口

- 新建 `apps/icarus-mem/internal/apperr/apperr.go` 与 `apps/icarus-mem/internal/apperr/apperr_test.go`
  - 收口 `ERROR_CODES.md` 业务码常量（含 `CodeInternalError = 900001`、`CodeDocumentStoreError = 900006` 等），不依赖 `gin`。
  - 定义通用与文档存储哨兵错误：`ErrDocumentStore`、`ErrDocumentConflict`、`ErrDocumentTooLarge`、`ErrInvalidDocumentPath`。
  - 定义可携带安全详情与内部 `Cause` 的 `*apperr.Error`（实现 `Error()` / `Unwrap()`）及 `Resolve(err, notFoundCode)` 纯映射函数（识别 `*apperr.Error`、GORM 哨兵、上下文超时、文档存储哨兵及默认内部错误，并确保不把 SQL/OS/Git 原始信息放进对外 `Message`）。
- 修改 `apps/icarus-mem/internal/platform/config/config.go` 与 `apps/icarus-mem/internal/platform/config/config_test.go`
  - 新增 `Wiki` 配置结构体：`Dir string`、`MaxFileBytes int64`（默认 50 MiB）、`GitAuthorName string`、`GitAuthorEmail string`。
  - `Wiki.Dir` 按 `ICARUS_MEM_WIKI_DIR` > `wiki.dir` > `ICARUS_DATA_DIR + "/wiki"` > 空 回退解析；校验 `MaxFileBytes > 0` 与 Git 作者字段非空。
- 修改 `apps/icarus-mem/config.example.yaml`（补充 `wiki:` 示例与注释，不写死真实路径）。
- 修改 `apps/icarus-mem/internal/response/response.go` 与 `apps/icarus-mem/internal/response/response_test.go`
  - 原有 `Code*` 常量改为转发 `apperr.Code*` 并补充 `CodeInternalError`、`CodeDocumentStoreError`，保证已有代码零改动兼容。
  - `ServiceFailure` / `ServiceFailureWithDetails` 内部委托 `apperr.Resolve` 处理。
  - 新增 `Wrap(func(*gin.Context) error) gin.HandlerFunc`、`ErrorMiddleware()`（在 `c.Next()` 后若 `!c.Writer.Written()` 且存在 `c.Errors`，取最后错误并统一输出 JSON 协议响应与记录内部错误）和 `RecoveryMiddleware()`（捕获未预期 panic、记录堆栈并返回 `900001` JSON 响应）。

### 步骤

- [ ] 在 `apperr_test.go`、`config_test.go` 与 `response_test.go` 编写失败测试，覆盖：
  - `apperr.Resolve` 对各类哨兵错误（含 `900006`、路径冲突、体积越界、GORM 错误）的映射与消息脱敏；
  - `ICARUS_MEM_WIKI_DIR` > `wiki.dir` > `ICARUS_DATA_DIR/wiki` 优先级及非法 `MaxFileBytes` 拒绝；
  - `response.Wrap` + `ErrorMiddleware` 统一承接 `return err` 输出协议 JSON，且对已调用 `response.Fail*` 写出响应的旧 handler 不重复写入；
  - `response.RecoveryMiddleware` 捕获 panic 返回 HTTP 200 + `code = 900001`。
- [ ] 运行 `cd apps/icarus-mem && go test ./internal/apperr ./internal/platform/config ./internal/response` 确认按预期失败。
- [ ] 实现 `internal/apperr`、`config.Wiki`、更新 `config.example.yaml` 与 `internal/response`。
- [ ] 复跑上述测试及既有 `domain` / `app/create` 测试确认通过且无兼容性破坏。

---

## Task 2：本地文件 + Git 文档存储层（`internal/platform/docstore`）

### 文件与接口

- 新建 `apps/icarus-mem/internal/platform/docstore/store.go`
  - 定义窄接口 `DocumentStore` 与数据结构（例如 `StagedDocument`、`SavedDocument`、`CommitHandle`）：
    - `Stage(ctx, filenameHint, reader) (*StagedDocument, error)`：流式写入 `.icarus-mem/staging/` 临时文件、边写边算 `sha256:` `ContentHash`、校验非空与 `MaxFileBytes`，提供 `Cleanup()`。
    - `Commit(ctx, staged, explicitPath) (*SavedDocument, CommitRollbackFunc, error)`：获取进程内互斥 + `.icarus-mem/ingest.lock` 排他锁（在锁内完成后续操作，注意：为支持跨存储事务，锁设计为由编排层显式控制释放，或提供 `WithLock` / `Transaction` 句柄使 Git 提交与 PG 提交在同一短锁窗口内执行），初始化 Git 仓库（`.gitignore` + `raw/` + 初始 `index.md`）、确定目标相对路径（显式路径查重报冲突；省略时落 `raw/` 并 `-1`/`-2` 去重）、原子 `os.Rename`、`git add -- <path>` + `git commit` 返回 `DocumentRevision`，并返回释放锁及按需回滚该笔提交（含“仓库首个提交”边界）的句柄。
- 新建 `apps/icarus-mem/internal/platform/docstore/path.go`
  - 相对路径校验与清洗：清洗 `raw/` 文件名、规范化 `explicitPath`、拒绝绝对路径、`..`、`\`、`:`、NUL、空路径以及 `.git` / `.icarus-mem` 保留目录前缀。
- 新建 `apps/icarus-mem/internal/platform/docstore/store_test.go` 与 `path_test.go`。

### 步骤

- [ ] 编写失败测试，覆盖：
  - 路径安全校验（越界、`\`、`:`、NUL、`.git/`、`.icarus-mem/` 全部拒绝）；
  - 未传 `explicitPath` 落盘 `raw/` 及同名自动 `-1`、`-2` 顺延；
  - 显式传入 `explicitPath`（如 `icarus-mem/summaries/a.md`）成功落盘，重复路径返回冲突且不覆盖旧文件；
  - 首次使用自动 `git init`、写入 `.gitignore` 与 `index.md` 初始提交，产生合法十六进制 `DocumentRevision` 与准确的 `sha256:` `ContentHash`；
  - 回滚句柄在“首个提交”和“非首个提交”两种状态下均能干净恢复工作区与 `HEAD`；
  - 多 goroutine 并发提交同一默认文件名时串行落盘、互不覆盖。
- [ ] 运行 `cd apps/icarus-mem && go test ./internal/platform/docstore` 确认按预期失败。
- [ ] 实现 `path.go` 与 `store.go`（使用 stdlib `os/exec` 调用 `git`、`crypto/sha256`、`sync.Mutex` + `syscall.Flock`）。
- [ ] 复跑 `go test -race ./internal/platform/docstore` 验证并发与全部场景通过。

---

## Task 3：`app/create` Knowledge DTO 与严格校验

### 文件与接口

- 新建 `apps/icarus-mem/internal/app/create/dto/knowledge.go`
  - `KnowledgeCreateRequest`：`Title`、`Description`、`Tags`、`DocumentPath`（`*string`）、`Importance`、`SourceTrust`、`Source`、`SourceRef`、`DecayDays`、`Embedding`。
  - `KnowledgeCreateResponse`：`Memory memory.MemoryResponse` + `Knowledge knowledge.KnowledgeResponse`。
  - `(r KnowledgeCreateRequest) Models() (*memory.Memory, *knowledge.Knowledge, *string, error)`（或拆分准备模型）：
    - 校验 `title`、`description` 非空白且无 NUL；
    - 校验 `tags` 无 NUL 且去空白去重；
    - 校验可选 `document_path`（非 nil 且非空白时校验相对路径合法性与保留目录限制；空白视作未传或明确报错——按设计：若显式传空/空白字符串报参数错误 `validate`，省略或传 `null` 才走默认 `raw/`，避免语义混淆）；
    - 复用 `validateCreateMetadata` 构造 `Kind="knowledge"`、`Tier="long"`、`Status="active"` 的 `memory.Memory`。
- 新建 `apps/icarus-mem/internal/app/create/dto/knowledge_test.go`。

### 步骤

- [ ] 编写 `knowledge_test.go` 失败测试，覆盖必填项、NUL 字符、`decay_days` 漏传拦截与显式 `null` 放行、`Tier="long"` 策略、合法领域 `document_path` 与越界/保留路径拦截。
- [ ] 运行 `cd apps/icarus-mem && go test ./internal/app/create/dto` 确认按预期失败。
- [ ] 实现 `dto/knowledge.go`。
- [ ] 复跑测试确认通过。

---

## Task 4：`app/create` Knowledge 编排服务与跨存储补偿

### 文件与接口

- 新建 `apps/icarus-mem/internal/app/create/service/knowledge.go`
  - `KnowledgeCreateService`：依赖 `*gorm.DB`、`*memory.MemoryService`、`*knowledge.KnowledgeService`、`docstore.DocumentStore`。
  - `CreateKnowledge(ctx, request dto.KnowledgeCreateRequest, filename string, file io.Reader) (*dto.KnowledgeCreateResponse, error)`：
    1. 前置检查依赖是否完备（含 `docStore == nil` 时返回 `UnavailableCreate("knowledge")`）；
    2. `request.Models()` 校验元数据与路径（不触碰文件与 DB）；
    3. `docStore.Stage` 流式暂存与算哈希（失败清理临时文件并返回对应 `CreateError`）；
    4. `docStore` 短锁内完成落盘与 Git 提交拿到 `DocumentPath`、`DocumentRevision`、`ContentHash`；
    5. 同锁内调用 `utils.WriteCreate` 写入 `memory` 与 `knowledge`；
    6. 若 `WriteCreate` 返回 `rolled_back` 则触发 `docStore` 补偿回滚；若返回 `unknown` 则保留文件与 Git 提交，直接返回 `Outcome: "unknown"` 与 `IDs` 供核对；成功后释放锁并返回响应。
- 新建 `apps/icarus-mem/internal/app/create/service/knowledge_test.go`。

### 步骤

- [ ] 编写 `knowledge_test.go` 失败测试（使用 DryRun GORM tx + 真实 temp `docstore`），覆盖：
  - 正常上传（默认 `raw/` 与指定 `<domain>/...`）双写成功、`memory_id` 为 UUIDv7、`Tier="long"`、磁盘文件与 Git commit 一致；
  - 元数据校验失败时既不开启 DB 事务也不产生磁盘/Git 改动；
  - 文件冲突（显式路径已存在）时返回冲突错误且不开启 DB 事务；
  - `write_memory` / `write_knowledge` 失败时触发 DB 回滚 **并且** 清理落盘文件、回退 Git 提交；
  - `commit` 返回 `unknown` 时 **保留** 磁盘文件与 Git 提交，并返回 `Outcome == "unknown"` 与待核对 `IDs`。
- [ ] 运行 `cd apps/icarus-mem && go test ./internal/app/create/service` 确认按预期失败。
- [ ] 实现 `service/knowledge.go`。
- [ ] 复跑测试确认通过。

---

## Task 5：Multipart HTTP 处理器与路由装配

### 文件与接口

- 新建 `apps/icarus-mem/internal/app/create/handler/knowledge.go`
  - `KnowledgeCreateHandler` 通过 `response.Wrap(...)` 注册 `POST /knowledge`（不注册 `/batch`）。
  - 限制总请求体上限（`http.MaxBytesReader` 基于 `MaxFileBytes` + 元数据缓冲），校验 `multipart/form-data`：
    - 读取 `metadata` 字段并用 `decodeCreateRequest` 严格解码（拒绝未知字段与尾随内容）；
    - 读取 `file` 文件字段（检查存在性与非空文件名）；
    - 校验或解码失败时返回带 `CreateError{Stage: "decode", Outcome: "not_applied"}` 的 `*apperr.Error`，调用 `service.CreateKnowledge` 失败时直接 `return err`，交由 `ErrorMiddleware` 统一响应。
- 修改 `apps/icarus-mem/cmd/icarus-mem/main.go`
  - 使用 `gin.New()` + `gin.Logger()` + `response.RecoveryMiddleware()` + `response.ErrorMiddleware()`（保持未匹配路由 404 不变）。
  - 根据 `cfg.Wiki` 初始化 `docstore.LocalGitStore`（当 `cfg.Wiki.Dir != ""` 时装配；否则保留 `nil`，`POST /api/app/knowledge` 返回 `900002`），注入 `KnowledgeCreateService` 并注册 `KnowledgeCreateHandler`。
- 新建 `apps/icarus-mem/internal/app/create/handler/knowledge_test.go`；更新 `apps/icarus-mem/cmd/icarus-mem/main_test.go` 校验 `/api/app/knowledge` 路由已注册、`/api/app/knowledge/batch` 为 404、以及路由panic 返回 `900001` JSON。

### 步骤

- [ ] 编写 `handler/knowledge_test.go` 与 `main_test.go` 失败测试，覆盖未配置返回 `900002`、缺少 `file`/`metadata` 返回 `100002`、未知 JSON 字段返回 `100003`、非法路径/字段返回 `100001`、路由存在性校验。
- [ ] 运行 `cd apps/icarus-mem && go test ./internal/app/create/handler ./cmd/icarus-mem` 确认按预期失败。
- [ ] 实现 `handler/knowledge.go` 并更新 `cmd/icarus-mem/main.go`。
- [ ] 复跑聚焦测试与全量测试。

---

## 验收与回滚

### 验收命令与预期结果

在仓库 `apps/icarus-mem` 目录下依次执行：

```bash
cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem
go test -race ./...
go build ./cmd/icarus-mem
git diff --check
```

预期：
- 所有包测试（含 `-race` 竞态检测）均以退出码 `0` 通过；
- `icarus-mem` 二进制编译成功（记得清理临时编译产物或构建到 `/tmp`）；
- `git diff --check` 无空白或冲突标记问题。
- 如本机有可用 PostgreSQL 临时库且获得授权，可补充一次真实库 + 临时 `ICARUS_MEM_WIKI_DIR` 的冒烟验证（不触碰真实用户 `$ICARUS_DATA_DIR`）。

### 回滚策略

- 代码层：如发现问题，直接回退本功能涉及的新增/修改源文件即可，既有 `event`/`rule`/`entity` 与 `domain/knowledge` 接口不受影响。
- 数据层：不涉及数据库迁移；测试均运行在 `t.TempDir()`，不删除、不迁移任何真实 `$ICARUS_DATA_DIR` 中的已有数据。
