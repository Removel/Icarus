# channel 与 link 创建编排实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 `apps/icarus-mem/internal/app/create` 下完成 `channel` 与 `link` 的单条与批量创建接口（`POST /api/app/channels{,/batch}` 与 `POST /api/app/links{,/batch}`），补全领域层有序共享锁查询与查重能力，并完成 `main.go` 装配。

**Architecture:** 为不写 `memory` 主表的 `channel` 和 `link` 在 `utils/transaction.go` 新增通用事务助手 `WriteStandalone`；在 `domain/{channel,memory,link}` 保持单表纯净的前提下分别补充 `FindActiveByNames`、`GetBatchActiveForShare`（UUID 升序 + `FOR SHARE`）与 `FindActiveDuplicates`；`app/create` 编排层通过 `response.Wrap` + `*apperr.Error` + `dto.CreateError` 统一校验、防重、防并发悬空边并暴露接口。

**Tech Stack:** Go `1.27.4`、Gin `v1.12.0`、GORM `v1.31.2`（`gorm.io/gorm/clause`）、`github.com/google/uuid`、`internal/apperr`、`internal/response`。

**Spec:** [channel 与 link 创建编排架构设计](./arch.md)

## Global Constraints

- 全部实现仅使用 Go 标准库与 `apps/icarus-mem/go.mod` 已有依赖，不引入新外部模块。
- 所有单元测试必须在 `DryRun` 数据库替身下纯离线通过，且通过 `go test -race ./...` 与 `git diff --check`。
- 领域层（`internal/domain/*`）保持单表纯净，不得跨包导入其他领域或应用层包。
- 本阶段不写入 FalkorDB，不提交数据库 DDL 迁移，不实现 `internal/app/delete`。
- 严格遵循 `AGENTS.md`：未经用户明确要求，不得执行 git commit / push。

## Review Focus

1. **百条批量建边超过 100 个端点 ID**：单批创建 100 条 `link` 最多涉及 200 个不重复端点 ID；`LinkCreateService` 必须对去重排序后的 `memory` / `channel` ID 按每片 ≤100 分片调用 `GetBatchActiveForShare`，避免超过单批查询上限报错（Task 4 覆盖）。
2. **有序共享锁顺序防死锁与防悬空边**：`GetBatchActiveForShare` 内部必须按 UUID 升序排序并在事务内使用 `clause.Locking{Strength: "SHARE"}`，`LinkCreateService` 固定先查 `memory` 再查 `channel`（Task 2 + Task 4 覆盖）。
3. **自环、`uuid.Nil` 与非法输入预拦截**：`from_kind == to_kind && from_ref == to_ref`、空白字段、含 NUL 字符或 `uuid.Nil` 必须在开启事务前被拒绝并返回 `100001`（`tx.begins == 0`）（Task 3 + Task 4 覆盖）。
4. **`active` 作用域防重与历史状态放行**：批内重名/重边在进事务前直接返回 `100005`（`tx.begins == 0`）；事务内查重与数据库唯一索引冲突返回 `100005` 并精确定位；仅查询 `status = 'active'`，不误伤 `archived`/`deleted`（Task 2 + Task 3 + Task 4 覆盖）。
5. **`WriteStandalone` 保留业务错误码及详情**：回调返回带 `*apperr.Error` / `*dto.CreateError` 的业务错误（如 `100005`、`200001`）时，事务必须回滚且保留原始业务码与问题列表，绝不改写为 `900004`；回滚失败时升级 `Outcome = "unknown"`（Task 1 覆盖）。

---

### Task 1: 新增 `WriteStandalone` 事务助手与 `Wrap` 解码辅助

**Files:**
- Modify: `apps/icarus-mem/internal/app/create/utils/transaction.go`
- Modify: `apps/icarus-mem/internal/app/create/utils/transaction_test.go`
- Modify: `apps/icarus-mem/internal/app/create/handler/common.go`

**Interfaces:**
- Consumes: `dto.CreateError`, `dto.CreateIssue`, `apperr.Error`, `response.Wrap`
- Produces in `internal/app/create/utils`:
  - `func WriteStandalone(ctx context.Context, db *gorm.DB, objectType string, batch bool, writeFn func(tx *gorm.DB) error) error`
- Produces in `internal/app/create/handler`:
  - `func bindCreateRequestErr(c *gin.Context, request any, objectType string) error`
  - `func decodeCreateErr(err error, index *int, objectType string) error`

- [ ] **Step 1: 在 `transaction_test.go` 编写失败测试**

补充 `TestWriteStandalone` 覆盖：`db == nil` 返回 `UnavailableCreate`；正常执行提交；回调返回 `*apperr.Error` 包装的 `*dto.CreateError`（如 `100005`）时回滚事务且原样保留 `*apperr.Error` 与 `Outcome = "not_applied"`；回调返回普通 DB 错误时回滚并包装为 `Stage = "write_<objectType>"`, `Outcome = "rolled_back"`；回滚失败或提交失败时升级为 `Outcome = "unknown"`。

- [ ] **Step 2: 运行测试确认失败**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test ./internal/app/create/utils`
Expected: FAIL（`WriteStandalone` 未定义）。

- [ ] **Step 3: 实现 `WriteStandalone` 与 `handler/common.go` 辅助函数**

在 `utils/transaction.go` 实现 `WriteStandalone`（参考 `WriteCreate` 事务生命周期，当回调返回的错误链中已包含 `*dto.CreateError` 时回滚后直接透传并按需升级 `Outcome: "unknown"`）；在 `handler/common.go` 新增返回 `*apperr.Error`（附带 `CreateError` details）的 `bindCreateRequestErr` / `decodeCreateErr` 供 `response.Wrap` 处理器使用，同时保持旧 `bindCreateRequest` / `createDecodeFailure` 兼容不变。

- [ ] **Step 4: 运行测试确认通过**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test -race ./internal/app/create/utils ./internal/app/create/handler`
Expected: PASS。

---

### Task 2: 扩展 `domain/{channel,memory,link}` 的活跃查重与有序 `FOR SHARE` 查询

**Files:**
- Modify: `apps/icarus-mem/internal/domain/channel/{repository.go,service.go,repository_test.go}`
- Modify: `apps/icarus-mem/internal/domain/memory/{repository.go,service.go,repository_test.go}`
- Modify: `apps/icarus-mem/internal/domain/link/{repository.go,service.go,repository_test.go}`

**Interfaces:**
- Produces in `internal/domain/channel`:
  - `func (r *ChannelRepository) FindActiveByNames(ctx context.Context, tx *gorm.DB, names []string) ([]Channel, error)`
  - `func (s *ChannelService) FindActiveByNames(ctx context.Context, tx *gorm.DB, names []string) ([]Channel, error)`
  - `func (r *ChannelRepository) GetBatchActiveForShare(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Channel, error)`
  - `func (s *ChannelService) GetBatchActiveForShare(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Channel, error)`
- Produces in `internal/domain/memory`:
  - `func (r *MemoryRepository) GetBatchActiveForShare(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Memory, error)`
  - `func (s *MemoryService) GetBatchActiveForShare(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Memory, error)`
- Produces in `internal/domain/link`:
  - `type LinkKey struct { FromKind string; FromRef uuid.UUID; ToKind string; ToRef uuid.UUID; Category string }`
  - `func (r *LinkRepository) FindActiveDuplicates(ctx context.Context, tx *gorm.DB, keys []LinkKey) ([]Link, error)`
  - `func (s *LinkService) FindActiveDuplicates(ctx context.Context, tx *gorm.DB, keys []LinkKey) ([]Link, error)`

- [ ] **Step 1: 在 3 个 `repository_test.go` 编写失败测试**

分别测试：
- `channel/repository_test.go`：`FindActiveByNames` 空列表返回空切片不查库、去重并过滤 `status = 'active'`；`GetBatchActiveForShare` 空列表返回空切片、去重并按 UUID 升序排序、在传 `tx` 时生成 `FOR SHARE`、`>100` 条拒绝。
- `memory/repository_test.go`：`GetBatchActiveForShare` 空列表返回空切片、拒绝 `uuid.Nil`、`>100` 条拒绝、UUID 升序排序并生成 `status = 'active'` + `FOR SHARE`。
- `link/repository_test.go`：`FindActiveDuplicates` 空列表返回空切片、`>100` 条拒绝、非法 `LinkKey`（空字段或 `uuid.Nil`）拒绝、合法元组生成 `status = 'active'` 复合参数化查询 SQL。

- [ ] **Step 2: 运行测试确认失败**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test ./internal/domain/channel ./internal/domain/memory ./internal/domain/link`
Expected: FAIL（新增方法与 `LinkKey` 未定义）。

- [ ] **Step 3: 实现 `domain/{channel,memory,link}` 的 repository 与 service 方法**

使用 `gorm.io/gorm/clause` 在 `tx != nil` 时附加 `clause.Locking{Strength: "SHARE"}`，对 `ids` 去重并按 `uuid.String()` 升序排序；`FindActiveDuplicates` 逐个构建参数化 `(from_kind = ? AND from_ref = ? AND to_kind = ? AND to_ref = ? AND category = ?)` 组合条件并限定 `status = 'active'`。

- [ ] **Step 4: 运行测试确认通过**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test -race ./internal/domain/channel ./internal/domain/memory ./internal/domain/link`
Expected: PASS。

---

### Task 3: 实现 `channel` 创建编排（DTO / Service / Handler）

**Files:**
- Create: `apps/icarus-mem/internal/app/create/dto/channel.go`
- Create: `apps/icarus-mem/internal/app/create/dto/channel_test.go`
- Create: `apps/icarus-mem/internal/app/create/service/channel.go`
- Create: `apps/icarus-mem/internal/app/create/service/channel_test.go`
- Create: `apps/icarus-mem/internal/app/create/handler/channel.go`
- Create: `apps/icarus-mem/internal/app/create/handler/channel_test.go`

**Interfaces:**
- Consumes: `channel.{Channel, ChannelService, ChannelResponse, NewChannelResponse}`, `utils.WriteStandalone`, `handler.{bindCreateRequestErr, decodeCreateRequest, decodeCreateErr}`, `apperr`, `response.Wrap`
- Produces in `dto`: `ChannelCreateRequest`, `ChannelCreateBatchRequest`, `ChannelCreateResponse`, `ChannelCreateBatchResponse`
- Produces in `service`: `ChannelCreateService`, `NewChannelCreateService(db *gorm.DB, channelService *channel.ChannelService) *ChannelCreateService`, `CreateChannel`, `CreateChannelBatch`
- Produces in `handler`: `ChannelCreateHandler`, `NewChannelCreateHandler(service *ChannelCreateService) *ChannelCreateHandler`, `RegisterRoutes`（`/channels` 与 `/channels/batch`）

- [ ] **Step 1: 编写 `dto/channel_test.go`、`service/channel_test.go` 与 `handler/channel_test.go` 失败测试**

覆盖：
- DTO：`name`/`description` 空白与 NUL 字符拦截；`TrimSpace` 规范化；固定 `Status = "active"`。
- Service：单条/批量创建成功（UUIDv7、共享同一事务）；依赖为空返回 `900002`；批量空/`>100` 返回 `100001`；批内同名在开事务前返回 `100005`（`tx.begins == 0`）；事务内 `FindActiveByNames` 命中返回 `100005`（定位 `name`/`items[i].name`）并回滚；底层 DB `ErrDuplicatedKey` 兜底映射 `100005`。
- Handler（挂 `response.ErrorMiddleware()`）：`/api/app/channels` 与 `/api/app/channels/batch` 解码（拒绝未知字段与状态字段、错误类型映射 `100003`、缺请求体 `100002`）、未配置 DB 返回 `900002` 及 `CreateError` 详情结构。

- [ ] **Step 2: 运行测试确认失败**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test ./internal/app/create/...`
Expected: FAIL（`ChannelCreate*` 未定义）。

- [ ] **Step 3: 实现 `dto/channel.go`、`service/channel.go` 与 `handler/channel.go`**

`CreateChannel` 与 `CreateChannelBatch` 先全量前置校验 + 批内去重检查，再通过 `utils.WriteStandalone` 在事务内查重活跃 `name` 并写入 `channel`。

- [ ] **Step 4: 运行测试确认通过**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test -race ./internal/app/create/...`
Expected: PASS。

---

### Task 4: 实现 `link` 创建编排（DTO / Service / Handler）

**Files:**
- Create: `apps/icarus-mem/internal/app/create/dto/link.go`
- Create: `apps/icarus-mem/internal/app/create/dto/link_test.go`
- Create: `apps/icarus-mem/internal/app/create/service/link.go`
- Create: `apps/icarus-mem/internal/app/create/service/link_test.go`
- Create: `apps/icarus-mem/internal/app/create/handler/link.go`
- Create: `apps/icarus-mem/internal/app/create/handler/link_test.go`

**Interfaces:**
- Consumes: `link.{Link, LinkKey, LinkService, LinkResponse, NewLinkResponse}`, `memory.MemoryService`, `channel.ChannelService`, `utils.WriteStandalone`, `handler.{bindCreateRequestErr, decodeCreateRequest, decodeCreateErr}`, `apperr`, `response.Wrap`
- Produces in `dto`: `LinkCreateRequest`, `LinkCreateBatchRequest`, `LinkCreateResponse`, `LinkCreateBatchResponse`
- Produces in `service`: `LinkCreateService`, `NewLinkCreateService(db *gorm.DB, memoryService *memory.MemoryService, channelService *channel.ChannelService, linkService *link.LinkService) *LinkCreateService`, `CreateLink`, `CreateLinkBatch`
- Produces in `handler`: `LinkCreateHandler`, `NewLinkCreateHandler(service *LinkCreateService) *LinkCreateHandler`, `RegisterRoutes`（`/links` 与 `/links/batch`）

- [ ] **Step 1: 编写 `dto/link_test.go`、`service/link_test.go` 与 `handler/link_test.go` 失败测试**

覆盖：
- DTO：枚举校验（`from_kind`/`to_kind`/`category`）、`from_ref`/`to_ref` 非法/零值 UUID 拦截、**自环拦截（`100001`）**、`description`/`source` 非空白与 NUL 拦截、`source_ref` 可空与 NUL 拦截、固定 `Status = "active"`。
- Service：
  - 单条/批量（跨 `memory` 与 `channel`）创建成功；
  - 批内重复五元组在开事务前返回 `100005`（`tx.begins == 0`）；
  - 事务内固定先调 `memory.GetBatchActiveForShare`（UUID 升序），再调 `channel.GetBatchActiveForShare`（UUID 升序）；
  - **100 条 `link` 含 >100 个端点 ID 自动分片加锁查询**，不触发 100 上限错误；
  - 端点缺失/非活跃定位：`memory` 缺失返回 `200001`、`channel` 缺失返回 `100004`，精确指向 `from_ref` / `to_ref`（及批量 `items[i].from_ref`）；
  - 事务内 `FindActiveDuplicates` 命中（或 DB `ErrDuplicatedKey`）返回 `100005`。
- Handler（挂 `response.ErrorMiddleware()`）：`/api/app/links` 与 `/api/app/links/batch` 严格 JSON 解码（拒绝未知字段 `status`/`id` 等）、错误响应详情与状态码验证。

- [ ] **Step 2: 运行测试确认失败**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test ./internal/app/create/...`
Expected: FAIL（`LinkCreate*` 未定义）。

- [ ] **Step 3: 实现 `dto/link.go`、`service/link.go` 与 `handler/link.go`**

实现去重分片有序端点 `FOR SHARE` 校验（每片 ≤100）、活跃五元组查重以及关系写入。

- [ ] **Step 4: 运行测试确认通过**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test -race ./internal/app/create/...`
Expected: PASS。

---

### Task 5: 接入 `cmd/icarus-mem/main.go` 装配路由并全量验证

**Files:**
- Modify: `apps/icarus-mem/cmd/icarus-mem/main.go`
- Modify: `apps/icarus-mem/cmd/icarus-mem/main_test.go`

**Interfaces:**
- Consumes: `createservice.{NewChannelCreateService, NewLinkCreateService}`, `createhandler.{NewChannelCreateHandler, NewLinkCreateHandler}`

- [ ] **Step 1: 在 `main_test.go` 编写失败测试**

验证注册了 `/api/app/channels`、`/api/app/channels/batch`、`/api/app/links`、`/api/app/links/batch` 路由（未配置 DB 时请求返回 HTTP 200 + `code = 900002`）。

- [ ] **Step 2: 运行测试确认失败**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test ./cmd/icarus-mem`
Expected: FAIL（路由未注册，返回 404）。

- [ ] **Step 3: 更新 `cmd/icarus-mem/main.go` 注册路由**

在 `registerRoutes` 中构造 `channelCreateService`、`linkCreateService`，并在 `appRoutes` 注册 `ChannelCreateHandler` 与 `LinkCreateHandler`。

- [ ] **Step 4: 运行全量离线测试与检查**

Run:
```bash
cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem
go test -count=1 -race ./...
go vet ./...
go build -o /tmp/icarus-mem-check ./cmd/icarus-mem && rm -f /tmp/icarus-mem-check
git diff --check
```
Expected: 全部包测试通过、`go vet` 无告警、`go build` 成功、`git diff --check` 无输出。
