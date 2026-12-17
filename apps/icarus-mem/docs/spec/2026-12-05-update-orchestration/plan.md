# update 更新编排与生命周期维护实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 `apps/icarus-mem` 实现面向 `event`、`rule`、`entity`、`knowledge`、`channel`、`link` 的 12 条直接更新接口（`PATCH /:id` 与 `PATCH /batch`，支持 `knowledge` 单条 `multipart` 换文件及软删恢复，禁止 `PATCH` 设 `status="deleted"`），以及 2 条生命周期规则维护接口（`POST /api/app/memories/usage` 与 `POST /api/app/memories/maintain`），并完成 `main.go` 路由装配与全量 `-race` 测试验证。

**Architecture:** 先在 `internal/apperr` 补齐 `200002`/`200003` 错误码并在 `internal/domain/memory` 增加 `FindDecayCandidatesForUpdate`；随后在 `internal/platform/docstore` 实现两阶段文件替换会话 `BeginReplaceSession`（持写锁校验干净工作区后覆盖提交 Git，失败可从内存备份或 `git checkout` 无损回滚）；接着建设 `internal/app/update/dto`（严格解码、禁止受保护字段、拒绝 `PATCH status="deleted"`、`entity` 互斥校验及 `usage`/`maintain` DTO）与 `internal/app/update/service`（直接更新、`knowledge` 换文件协调、`channel`/`link` 恢复查重及 `LifecyclePolicy` 数学算分）；最后挂载 `internal/app/update/handler` 的 14 条路由到 `cmd/icarus-mem/main.go`。

**Tech Stack:** Go `1.27.4`、Gin `v1.12.0`、GORM `v1.31.2`（`gorm.io/gorm/clause`）、`github.com/google/uuid`、`github.com/pgvector/pgvector-go`、`internal/platform/docstore`、`internal/apperr`、`internal/response`。

**Spec:** [update 更新编排与生命周期维护架构设计](./arch.md)

## Global Constraints

- 全部实现限定在 `apps/icarus-mem` 内，仅使用 Go 标准库与 `apps/icarus-mem/go.mod` 已有依赖，不引入新外部模块，不修改其他应用代码。
- 不修改数据库表结构（不提交 SQL `migrations/`），不接入 FalkorDB 写/更新图，不在后端引入 LLM 调用。
- `app/update` 不反向导入 `app/create` 或 `app/delete`（`UpdateIssue` / `UpdateError` 与辅助逻辑独立位于 `internal/app/update`）；领域层（`internal/domain/*`）保持单表纯净，零跨表依赖。
- 所有 `PATCH` 接口仅允许目标 `status` 为 `active` 或 `archived`，禁止通过 `PATCH` 将 `status` 设为 `deleted`（软删除统一走 `DELETE /api/app/*`）；同时允许处于 `deleted` 状态的记录通过 `PATCH` 恢复为 `active`/`archived`（不自动恢复旧 `link`）。
- 严格遵守并发锁序：`docstore` 写锁（`knowledge` 换文件时）→ PG `memory`（UUID 升序）→ `channel`（UUID 升序）→ `link` / 副表。
- 所有单元测试必须在 `DryRun` / 本地临时目录替身下纯离线通过，并通过 `go test -count=1 -race ./...`、`go vet ./...`、`go build ./...` 与 `git diff --check`。
- 严格遵循 `AGENTS.md`：未经用户明确要求，不得创建分支、提交、amend、rebase 或 push。

## Review Focus

1. **禁止 `PATCH` 设 `status="deleted"` 但允许恢复历史 `deleted` 记录**：所有 6 组 `PATCH` DTO 传 `"status": "deleted"` 必须返回 `100001`，而库中当前处于 `deleted` 的记录传 `"status": "active"` 或 `"archived"` 必须正常更新并可从 `GetBatchForUpdate` 读回更新后状态（不因 `Get` 只查 `active` 而误报 `200001`/`100004`）。（Task 1、Task 3、Task 4 覆盖）
2. **`knowledge` 仅传 `file` 的 `multipart` 更新与换文件失败无损还原**：`PATCH /api/app/knowledge/:id` 使用 `multipart/form-data` 只上传 `file` 不传 `metadata` 必须合法生效；`ReplaceSession` 拒绝脏工作区文件并保证 PG 事务提交前失败时还原原字节内容与 `HEAD`，PG `Commit` `unknown` 时保留新 Git commit 不回滚。（Task 2、Task 4、Task 5 覆盖）
3. **`link` 禁止改端点/类别与恢复 `active` 的五元组判重排除自身**：向 `PATCH /api/app/links*` 传入 `from_kind`/`from_ref`/`to_kind`/`to_ref`/`category` 必须报 `100003`；保持或恢复 `active` 时对 `FindActiveDuplicates` 查出的同名五元组须排除当前 `link.ID` 本身，避免改 `description` 自踩 `100005` 冲突。（Task 3、Task 4 覆盖）
4. **`entity` 禁止修改 `node_type` 与跨 `node_type` 字段隔离**：`PATCH /api/app/entities*` 传入 `node_type` 返回 `100003`；事务内读出实际 `entity.node_type` 后，向 `entity` 传 `attr_key`/`attr_value` 或向 `attribute` 传 `entity_type`/`name` 必须回滚并返回 `100001`。（Task 3、Task 4 覆盖）
5. **`usage` 晋升不清除有限 `decay_days` 与 `maintain` 软着陆边界**：`usage` 命中非 `active` 记忆整批回滚报 `200002`；`event` 晋升 `long` 时仅上调 `decay_days` 到 `90` 而绝不设为 `nil`；`maintain` 在 `dry_run=true` 时回滚只读事务不落库，且指定 `ids` 时对缺失返回 `200001`、对 `decay_days==nil` 或非 `active` 安全跳过。（Task 1、Task 4 覆盖）

---

### Task 1: 补充错误码常量与 `memory.FindDecayCandidatesForUpdate`

**Files:**
- Modify: `apps/icarus-mem/internal/apperr/apperr.go`, `apps/icarus-mem/internal/apperr/apperr_test.go`
- Modify: `apps/icarus-mem/internal/response/response.go`
- Modify: `apps/icarus-mem/internal/domain/memory/repository.go`, `apps/icarus-mem/internal/domain/memory/service.go`, `apps/icarus-mem/internal/domain/memory/repository_test.go`

**Interfaces:**
- Produces in `internal/apperr` (and re-exported in `internal/response`):
  - `CodeMemoryStateConflict = 200002` (`"当前记忆状态不允许此操作"`)
  - `CodeMemoryKindMismatch = 200003` (`"记忆类型不匹配"`)
- Produces in `internal/domain/memory`:
  - `func (r *MemoryRepository) FindDecayCandidatesForUpdate(ctx context.Context, tx *gorm.DB, ids []uuid.UUID, limit int) ([]Memory, error)`
  - `func (s *MemoryService) FindDecayCandidatesForUpdate(ctx context.Context, tx *gorm.DB, ids []uuid.UUID, limit int) ([]Memory, error)`

- [ ] **Step 1: 在 `apperr_test.go` 与 `memory/repository_test.go` 编写失败测试**

1. 在 `apperr_test.go` 为 `CodeMemoryStateConflict`（`200002`）与 `CodeMemoryKindMismatch`（`200003`）补充 `defaultMessage` / `Resolve` 断言；
2. 在 `memory/repository_test.go` 新增 `TestMemoryRepositoryFindDecayCandidatesForUpdate`：
   - 传 `ids` 含 `uuid.Nil` 或 `> 100` 返回 `gorm.ErrInvalidData`；
   - `ids == nil` 且 `limit <= 0` 或 `limit > 100` 返回 `gorm.ErrInvalidData`；
   - 指定 `ids`（乱序含重复）时：SQL 含 `status = $1`（`active`）、`decay_days IS NOT NULL`、`id IN`、`ORDER BY id ASC` 与 `FOR UPDATE`（不含 `SKIP LOCKED`）；
   - `ids == nil` 扫描模式（`limit = 50`）时：SQL 含 `status = $1`（`active`）、`decay_days IS NOT NULL`、`ORDER BY COALESCE(last_used_at, created_at) ASC, id ASC`、`LIMIT 50` 与 `FOR UPDATE SKIP LOCKED`。

- [ ] **Step 2: 运行测试确认失败**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test ./internal/apperr ./internal/domain/memory`
Expected: FAIL（`CodeMemoryStateConflict` / `CodeMemoryKindMismatch` / `FindDecayCandidatesForUpdate` 未定义）。

- [ ] **Step 3: 实现错误码常量与 `FindDecayCandidatesForUpdate`**

1. 在 `internal/apperr/apperr.go` 添加 `CodeMemoryStateConflict = 200002`、`CodeMemoryKindMismatch = 200003` 及对应 `defaultMessage`，并在 `internal/response/response.go` 转发这两个常量（同步更新 `CodeMemoryNotFound` 转发）。
2. 在 `internal/domain/memory/repository.go` 实现 `FindDecayCandidatesForUpdate`（并在 `service.go` 透传）：
   - `len(ids) > 0`：去重校验非零与 `<= 100`，升序排序，挂 `clause.Locking{Strength: "UPDATE"}`，`Where("status = ? AND decay_days IS NOT NULL AND id IN ?", "active", sorted).Order("id ASC")`；
   - `len(ids) == 0`：校验 `1 <= limit <= 100`，挂 `clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}`，`Where("status = ? AND decay_days IS NOT NULL", "active").Order("COALESCE(last_used_at, created_at) ASC").Order("id ASC").Limit(limit)`。

- [ ] **Step 4: 运行测试确认通过**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test -count=1 -race ./internal/apperr ./internal/response ./internal/domain/memory`
Expected: PASS。

---

### Task 2: 扩展 `docstore` 两阶段文件替换会话（`BeginReplaceSession`）

**Files:**
- Modify: `apps/icarus-mem/internal/platform/docstore/store.go`
- Modify: `apps/icarus-mem/internal/platform/docstore/session.go`
- Modify: `apps/icarus-mem/internal/platform/docstore/store_test.go`

**Interfaces:**
- Consumes: `apperr.{ErrDocumentStore, ErrInvalidDocumentPath, ErrCompensationIncomplete}`, `StagedDocument`, `SavedDocument`, `NormalizePath`, `moveDocument`, `LocalGitStore.{acquire, validateExistingRepo, initialize, currentHead, git, removeEmptyParents}`
- Produces in `internal/platform/docstore`:
  - `type ReplaceSession interface { Commit(ctx context.Context, targetRel string, staged *StagedDocument) (SavedDocument, error); Saved() SavedDocument; Rollback(ctx context.Context) error; Close() error }`
  - `DocumentStore` 新增方法：`BeginReplaceSession(ctx context.Context) (ReplaceSession, error)`
  - `func (s *LocalGitStore) BeginReplaceSession(ctx context.Context) (ReplaceSession, error)`

- [ ] **Step 1: 在 `store_test.go` 编写 `BeginReplaceSession` 失败测试**

新增测试覆盖：
- `TestBeginReplaceSessionReplacesTrackedFileAndCommits`：先 `BeginCommit` 写入 `guides/doc.md`（内容 `"v1"`），再 `Stage` 新内容 `"v2"` 并通过 `BeginReplaceSession` → `Commit(ctx, "guides/doc.md", staged)`，验证返回新 `DocumentRevision`、`ContentHash`（`"sha256:..."`）、`SizeBytes`，工作区文件内容变为 `"v2"` 且 `git status --porcelain` 为空；
- `TestBeginReplaceSessionRollbackRestoresPreviousContentAndHead`：替换提交后调用 `Rollback(context.Background())`，验证 `HEAD` 退回原 commit、工作区物理文件内容无损还原为 `"v1"`、工作区干净，重复 `Rollback` 幂等返回 `nil`；
- `TestBeginReplaceSessionInitializesOrWritesMissingTargetAndRollbacksCleanly`：
  - Case 1：仓库尚未 `.git` 初始化（如历史孤儿路径）或 `targetRel` 文件不存在时，`Commit` 安全初始化/写入并提交；`Rollback` 能正确删除新建文件（及 undo 初始化或退回 `HEAD`）；
  - Case 2：若目标路径原本就存在**未追踪**或**已修改脏文件**，拒绝替换并返回 `ErrDocumentStore`，保留原本地内容；
- `TestBeginReplaceSessionRejectsUnsafeRepoAndHoldsLock`：软链 `.git`、非法路径（`../x.md`）均拒绝；未 `Close()` 前阻塞并发写入，`Close()` 后释放锁。

- [ ] **Step 2: 运行 `docstore` 测试确认失败**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test ./internal/platform/docstore`
Expected: FAIL（`ReplaceSession` / `BeginReplaceSession` 未定义）。

- [ ] **Step 3: 实现 `ReplaceSession` 与 `LocalGitStore.BeginReplaceSession`**

1. 在 `store.go` 定义 `ReplaceSession` 接口，在 `DocumentStore` 增加 `BeginReplaceSession(ctx context.Context) (ReplaceSession, error)`；在 `LocalGitStore` 实现 `BeginReplaceSession`（调用 `s.acquire(ctx)` 返回 `localReplaceSession`）。
2. 在 `session.go` 实现 `localReplaceSession`：
   - `Commit(ctx, targetRel, staged)`：
     - 校验状态（未 `closed`、未 `committed`、`staged != nil`、暂存文件位于 `.icarus-mem/staging` 且为常规文件）；`NormalizePath(targetRel)`；
     - 调 `validateExistingRepo(ctx)`；若不存在则调 `s.initialize(ctx, &undoInit)`；否则读取 `parent`；
     - 检查目标路径与父路径无 symlink（禁止经由 symlink 写出工作区）；若目标存在未提交变更（`git status --porcelain -z -- <rel>` 非空，含未追踪文件）拒绝替换；
     - 若原文件存在且已追踪，读取原字节与权限位备份（用于失败或 `Rollback` 兜底）；若目标位于已有历史 commit 之后，通过 `update-ref` + `git checkout <parent> -- <rel>`（或无 `parent` 时删除新文件并还原空状态）确保补偿无损；
     - 创建父目录、`moveDocument` 覆盖目标、`git add -- <rel>`、`git commit --only -m "knowledge: update "+rel -- <rel>`，读取新 `HEAD` 构造 `SavedDocument`；
     - 中途失败时在 `defer` 中利用 `context.WithoutCancel(ctx)` 恢复 `HEAD`、索引与原文件字节（失败包装 `compensationError` 返回 `ErrCompensationIncomplete`）。
   - `Rollback(ctx)` 与 `Close()`：与 `localCommitSession` / `localDeleteSession` 对称，CAS 回退 `HEAD` 并恢复原文件或删除新建文件。

- [ ] **Step 4: 运行 `docstore` 测试确认通过**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test -count=1 -race ./internal/platform/docstore`
Expected: PASS。

---

### Task 3: 实现 `app/update` DTO、严格解码与校验模型

**Files:**
- Create: `apps/icarus-mem/internal/app/update/dto/common.go`
- Create: `apps/icarus-mem/internal/app/update/dto/event.go`
- Create: `apps/icarus-mem/internal/app/update/dto/rule.go`
- Create: `apps/icarus-mem/internal/app/update/dto/entity.go`
- Create: `apps/icarus-mem/internal/app/update/dto/knowledge.go`
- Create: `apps/icarus-mem/internal/app/update/dto/channel.go`
- Create: `apps/icarus-mem/internal/app/update/dto/link.go`
- Create: `apps/icarus-mem/internal/app/update/dto/lifecycle.go`
- Create: `apps/icarus-mem/internal/app/update/dto/{common,event,rule,entity,knowledge,channel,link,lifecycle}_test.go`

**Interfaces:**
- Consumes: `apperr`, `domain/{memory,event,rule,entity,knowledge,channel,link}`, `event.ValidateTimeRange`, `memory.{ValidateDecayDays, ValidateEmbedding}`
- Produces in `internal/app/update/dto`:
  - `UpdateIssue`、`UpdateError`、`ParseUpdateID(objectType, raw string) (uuid.UUID, error)`
  - `DecodeBatchItems(objectType string, reader io.Reader) ([]json.RawMessage, error)`（要求 `items` 非 null 数组、`1..100`）
  - 6 组更新计划结构与请求解码器：
    - `EventUpdatePlan`（`ID`, `MemoryFields`, `DetailFields`）及 `DecodeEventUpdate` / `DecodeEventBatchUpdate`
    - `RuleUpdatePlan`、`DecodeRuleUpdate` / `DecodeRuleBatchUpdate`
    - `EntityUpdatePlan`（`ID`, `MemoryFields`, `DetailFields`, `ValidateAgainstNodeType(nodeType string) error`）、`DecodeEntityUpdate` / `DecodeEntityBatchUpdate`
    - `KnowledgeUpdatePlan`（`ID`, `MemoryFields`, `DetailFields`）、`DecodeKnowledgeUpdate` / `DecodeKnowledgeBatchUpdate`（允许单条仅传 `file` 时 `MemoryFields`/`DetailFields` 均为空）
    - `ChannelUpdatePlan`（`ID`, `Fields`, `Name *string`, `Status *string`）、`DecodeChannelUpdate` / `DecodeChannelBatchUpdate`
    - `LinkUpdatePlan`（`ID`, `Fields`, `Status *string`）、`DecodeLinkUpdate` / `DecodeLinkBatchUpdate`
  - 响应类型：`{Event,Rule,Entity,Knowledge,Channel,Link}UpdateResponse` 及对应 `BatchUpdateResponse`
  - 生命周期 DTO：`UsageFeedbackRequest` / `UsageFeedbackItemResponse` / `UsageFeedbackResponse`、`MaintainRequest` / `MaintainActionItem` / `MaintainResponse`

- [ ] **Step 1: 为公共解码、6 类直改 DTO 与生命周期 DTO 编写失败测试**

分别在 `*_test.go` 覆盖：
- `common_test.go`：空体 / 缺字段 `100002`、未知字段 / 语法错 / 尾随 JSON `100003`、`items: null` / `[]` / `>100` `100001`、批内重复 `id` 定位 `items[i].id` 返回 `100001`、空更新（无任何可更新字段）返回 `100001`、传 `status: "deleted"` 返回 `100001`、传 `kind`/`use_count`/`last_used_at`/`created_at`/`updated_at` 返回 `100003`；
- `event_test.go` / `rule_test.go`：支持 `memory` 元数据与副表混合局部更新、`time_text: null` / `time_range: null` / `condition: null` / `decay_days: null` / `embedding: null` 显式清空、非法 `time_range` 定位返回 `100001`；
- `entity_test.go`：传入 `node_type` 返回 `100003`；`ValidateAgainstNodeType("entity")` 拒绝 `attr_key`/`attr_value`（返回 `100001`）、`ValidateAgainstNodeType("attribute")` 拒绝 `entity_type`/`name`（返回 `100001`）并允许 `attr_value: null`（合法 JSON null）；
- `knowledge_test.go`：传 `document_path`/`document_revision`/`content_hash` 返回 `100003`；`tags: null` 返回 `100001`、`tags: []` 合法并去重清洗；单条支持空 JSON（仅当外部携带 `file` 时放行）；
- `channel_test.go`：`status: "deleted"` 返回 `100001`，`status: "active"/"archived"` 放行，空白 `name`/`description` 返回 `100001`；
- `link_test.go`：传入 `from_kind`/`from_ref`/`to_kind`/`to_ref`/`category` 返回 `100003`；`status: "deleted"` 返回 `100001`；
- `lifecycle_test.go`：`UsageFeedbackRequest` 校验 `memory_ids`（`1..100`，非零，批内重复定位 `memory_ids[i]`）；`MaintainRequest` 校验 `ids` 与 `limit` 互斥、`ids` 去重 `1..100`、`limit` 范围 `1..100`、默认 `limit=100` 与 `dry_run=false`。

- [ ] **Step 2: 运行 `app/update/dto` 测试确认失败**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test ./internal/app/update/dto`
Expected: FAIL（包与符号未定义）。

- [ ] **Step 3: 实现 `internal/app/update/dto/*.go`**

按上述测试与契约实现各文件：
- `common.go` 集中处理严格 JSON 对象解码（`DisallowUnknownFields` + 尾随检测）、公共 `memory` 元数据局部更新解码与校验（`status` 仅接受 `"active"`/`"archived"`、`importance`/`source_trust` `0..1`、`source` 非空白无 NUL、`source_ref`/`decay_days`/`embedding` 区分省略与显式 `null`）、`ParseUpdateID`、`DecodeBatchItems` 及批内 `id` 去重检查。
- 各资源文件仅声明允许修改的字段，未知或只读字段由 `DisallowUnknownFields` 直接报 `100003`（`items[i].<field>`）。

- [ ] **Step 4: 运行 `app/update/dto` 测试确认通过**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test -count=1 -race ./internal/app/update/dto`
Expected: PASS。

---

### Task 4: 实现 `app/update` 编排服务与 `LifecyclePolicy`

**Files:**
- Create: `apps/icarus-mem/internal/app/update/service/common.go`
- Create: `apps/icarus-mem/internal/app/update/service/memory.go`
- Create: `apps/icarus-mem/internal/app/update/service/knowledge.go`
- Create: `apps/icarus-mem/internal/app/update/service/channel.go`
- Create: `apps/icarus-mem/internal/app/update/service/link.go`
- Create: `apps/icarus-mem/internal/app/update/service/lifecycle.go`
- Create: `apps/icarus-mem/internal/app/update/service/{common_test,memory_test,knowledge_test,channel_test,link_test,lifecycle_test}.go`

**Interfaces:**
- Consumes: `domain/{memory,event,rule,entity,knowledge,channel,link}`, `docstore.{DocumentStore, ReplaceSession, StagedDocument}`, `dto.*`, `apperr`
- Produces in `internal/app/update/service`:
  - `LifecyclePolicy` + `DefaultLifecyclePolicy() LifecyclePolicy`
  - `MemoryUpdateService`: `UpdateEvents`, `UpdateRules`, `UpdateEntities`
  - `KnowledgeUpdateService`: `UpdateOne(ctx, id, plan, uploadedFile)`、`UpdateBatch(ctx, plans)`
  - `ChannelUpdateService`: `Update(ctx, plans)`
  - `LinkUpdateService`: `Update(ctx, plans)`
  - `LifecycleService`: `RecordUsage(ctx, ids, now)`、`Maintain(ctx, req, now)`

- [ ] **Step 1: 为 `memory`、`knowledge`、`channel`、`link` 与 `lifecycle` 服务编写失败测试**

在对应 `*_test.go` 中使用 `DryRun` + GORM Callback 替身 + 本地 `docstore.NewLocalGitStore` 覆盖：
- `memory_test.go`：
  - `event`/`rule`/`entity` 单条与批量混合更新（包括恢复 `status='deleted'` 为 `active`/`archived` 并读回更新后记录）；
  - 缺失 ID 返回 `200001` 且事务回滚；`kind` 不匹配返回 `200003` 且事务回滚；
  - `entity` 事务内校验 `node_type`：给 `attribute` 传 `name` 或给 `entity` 传 `attr_key` 返回 `100001` 并回滚。
- `knowledge_test.go`：
  - 纯元数据单条/批量更新无需 `docStore`（`docStore == nil` 也能成功）；
  - 单条带文件替换：先 `docStore.Stage`（不持锁）→ `BeginReplaceSession` 持写锁 → PG `GetBatchForUpdate` + `knowledge.Get` 校验存在及 `kind=="knowledge"`（非 `knowledge` 报 `200003`）→ `ReplaceSession.Commit` → 写回 `document_revision` / `content_hash` 及元/副表字段 → `tx.Commit()`；
  - PG 提交前失败触发 `ReplaceSession.Rollback` 无损还原旧文件内容与 `HEAD`；PG `Commit` 返回 `unknown` 时保留新 Git commit 并返回 `outcome="unknown"` + `IDs`；`docStore == nil` 换文件报 `900002`；`ReplaceSession.Commit` 失败报 `900006`（含 `ErrCompensationIncomplete` 时 `outcome="unknown"`）。
- `channel_test.go`：
  - 恢复 `deleted -> active` 或改 `name` 时检查批内重名与 `FindActiveByNames` 冲突（排除自身同 ID 或本批即将离开 `active` 的记录），冲突返回 `100005` 并定位下标；缺失返回 `100004`。
- `link_test.go`：
  - 恢复 `deleted -> active` 时严格按 `memory FOR SHARE` → `channel FOR SHARE` → `link FOR UPDATE` 加锁；端点缺失返回 `200001`/`100004`、端点非活跃返回 `200002`、`FindActiveDuplicates` 查重（排除自身 ID）及批内重边返回 `100005`；
  - 保持 `active` 且仅改 `description` 时不被自身五元组误判为冲突。
- `lifecycle_test.go`：
  - `RecordUsage`：锁定 `memory`，缺失报 `200001`，非 `active` 报 `200002`；4 类记忆均更新 `use_count+1` 和 `last_used_at`；`event` `use_count=2->3` 晋升 `mid` 且 `decay_days` `14->30`；`event` `use_count=7->8 && importance>=0.6` 晋升 `long` 且 `decay_days` 升至 `90`（绝不为 `nil`）；`importance<0.6` 时 `use_count>=8` 停留在 `mid`；`entity` 按条件晋升但保持 `decay_days=nil`；`rule`/`knowledge` 不改 `tier`；
  - `Maintain`：精准复现打分公式（`Base * Decay * Boost`）；长期未用 `long` 记忆先降级 `long -> mid`（`event` `decay_days` 同步调为 `MidDecayDays`），更低分者置 `status="archived"`；`dry_run=true` 回滚不落库但返回预览列表；指定 `ids` 缺失报 `200001`，存在但 `decay_days==nil` 或非 `active` 安全跳过。

- [ ] **Step 2: 运行 `app/update/service` 测试确认失败**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test ./internal/app/update/service`
Expected: FAIL（服务未定义）。

- [ ] **Step 3: 实现 `internal/app/update/service/*.go`**

按全局锁序、事务封装（`runUpdateTx`，区分 `not_applied`/`rolled_back`/`unknown`）、上述校验与 `LifecyclePolicy` 逻辑实现各个服务文件，完成后在事务内使用 `GetBatchForUpdate` + 副表 `GetBatch` 读回更新后实体以按输入顺序构造响应。

- [ ] **Step 4: 运行 `app/update/service` 测试确认通过**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test -count=1 -race ./internal/app/update/service`
Expected: PASS。

---

### Task 5: 实现 `app/update` HTTP Handler、`main.go` 装配与全量验证

**Files:**
- Create: `apps/icarus-mem/internal/app/update/handler/common.go`
- Create: `apps/icarus-mem/internal/app/update/handler/memory.go`
- Create: `apps/icarus-mem/internal/app/update/handler/knowledge.go`
- Create: `apps/icarus-mem/internal/app/update/handler/channel.go`
- Create: `apps/icarus-mem/internal/app/update/handler/link.go`
- Create: `apps/icarus-mem/internal/app/update/handler/lifecycle.go`
- Create: `apps/icarus-mem/internal/app/update/handler/{memory_test,knowledge_test,channel_test,link_test,lifecycle_test}.go`
- Modify: `apps/icarus-mem/cmd/icarus-mem/main.go`, `apps/icarus-mem/cmd/icarus-mem/main_test.go`

**Interfaces:**
- Consumes: `gin.IRouter`, `response.{Success, Wrap}`, `dto.*`, `service.*`, `apperr`
- Produces:
  - `NewMemoryUpdateHandler(*service.MemoryUpdateService)`（挂载 `/events/:id`, `/events/batch`, `/rules/:id`, `/rules/batch`, `/entities/:id`, `/entities/batch`）
  - `NewKnowledgeUpdateHandler(*service.KnowledgeUpdateService)`（挂载 `/knowledge/:id`, `/knowledge/batch`）
  - `NewChannelUpdateHandler(*service.ChannelUpdateService)`（挂载 `/channels/:id`, `/channels/batch`）
  - `NewLinkUpdateHandler(*service.LinkUpdateService)`（挂载 `/links/:id`, `/links/batch`）
  - `NewLifecycleHandler(*service.LifecycleService)`（挂载 `/memories/usage`, `/memories/maintain`）
  - `cmd/icarus-mem/main.go` `registerRoutes` 装配上述 5 个 Handler 到 `/api/app`

- [ ] **Step 1: 编写 Handler 与 `main_test.go` 失败测试**

1. 在 `handler/*_test.go` 覆盖全部 14 条路由的成功响应、`100001`～`100005`、`200001`～`200003`、`900002`、`900006`、`knowledge` 单条 `application/json` 与 `multipart/form-data`（含仅传 `file`、未知表单字段拒绝、超限流清理临时文件、`MaxBytesReader` 兜底）；
2. 在 `cmd/icarus-mem/main_test.go` 扩充 `TestRouteGroups` 与 `TestUpdateRoutesUnavailable`（`connection == nil` 时请求各 `update` 路由返回 HTTP 200 + `900002` + `error.stage=="begin"`）。

- [ ] **Step 2: 运行测试确认失败**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test ./internal/app/update/handler ./cmd/icarus-mem`
Expected: FAIL（Handler 未定义 / 404）。

- [ ] **Step 3: 实现 Handler 与 `main.go` 装配**

1. 实现 `handler/{common,memory,knowledge,channel,link,lifecycle}.go`（`knowledge/:id` 根据 `Content-Type` 自动分支 `application/json` 与 `multipart/form-data`，复用受控流式落盘至临时文件并在 `defer` 清理）。
2. 在 `cmd/icarus-mem/main.go` 构造并挂载 5 个 update Handler（确保 `connection == nil` 或 `docStore == nil` 时路由照常注册并在请求时优雅返回 `900002`）。

- [ ] **Step 4: 运行全量验证门禁**

Run:
```bash
cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test -count=1 -race ./... && go vet ./... && go build ./...
cd /home/removel-ubuntu/projects/Icarus && git diff --check
```
Expected: 全部 PASS，无 race、无 vet 告警、构建成功、`git diff --check` 无异常。
