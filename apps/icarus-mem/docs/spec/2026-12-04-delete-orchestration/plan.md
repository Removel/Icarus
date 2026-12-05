# delete 删除编排实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 `apps/icarus-mem` 实现面向 `memory`、`channel`、`link` 三类核心资源的单条与批量软/硬删除编排接口（共 12 条 `/api/app/*` 路由），保证直连 `link` 级联失效/清理、`knowledge` 硬删除的两阶段 `docstore` 锁定与 Git 提交/回滚、与 `app/create` 一致的全局防死锁加锁顺序，以及完整的离线单测与全量门禁验证。

**Architecture:** 先在 `internal/domain/{memory,channel,link}` 补充不限 `status` 的 `GetBatchForUpdate`（`FOR UPDATE` + UUID 升序）及无行数上限的 `link.FindIncidentForUpdate`；再在 `internal/platform/docstore` 实现两阶段 `BeginDeleteSession` + `Commit(paths)` / `Rollback`（先拿写锁再开 PG 事务、PG 锁表取到 `document_path` 后执行 `git rm` + `git commit`，实现 `docstore -> PG` 严格单向锁序并消除预读 TOCTOU）；随后构建 `internal/app/delete/{dto,service,handler}` 实现严格解码、缺失 ID 整批回滚、分片删边、`broken_evolution_links` 摘要与协调提交；最后在 `cmd/icarus-mem/main.go` 装配全部路由。（注：实施完成后同步更新 `arch.md` §4.2 中 `BeginDeleteBatch` 为两阶段 `BeginDeleteSession`。）

**Tech Stack:** Go `1.27.4`、Gin `v1.12.0`、GORM `v1.31.2`（`gorm.io/gorm/clause`）、`github.com/google/uuid`、`internal/platform/docstore`、`internal/apperr`、`internal/response`。

**Spec:** [delete 删除编排架构设计](./arch.md)

## Global Constraints

- 全部实现限定在 `apps/icarus-mem` 内，仅使用 Go 标准库与 `apps/icarus-mem/go.mod` 已有依赖，不引入新外部模块，不修改其他应用代码。
- 领域层（`internal/domain/*`）保持单表纯净，不跨包导入其他领域或应用层；`app/delete` 不反向导入 `app/create`（`DeleteIssue` / `DeleteError` 独立定义在 `app/delete/dto`）。
- 严格遵守全局锁序：`docstore` 仓库写锁（若涉及 `knowledge`）→ PG 主体表 `FOR UPDATE`（UUID 升序）→ PG `link` 表 `FOR UPDATE`（`id` 升序）；删 `memory` 不锁/不改 `channel`，删 `channel` 不锁/不改 `memory`。
- 禁止跨 `link` 扩散删除对端节点，禁止自动重接 `evolution` 边（仅在出参 `broken_evolution_links` 返回被断开的 `evolution` 边摘要）。
- 现阶段不写入或删除 FalkorDB，不实现 `archived` 状态流转，不提交 SQL `migrations/`。
- 所有单元测试必须在 `DryRun` / 本地临时目录替身下纯离线通过，并通过 `go test -count=1 -race ./...`、`go vet ./...`、`go build ./...` 与 `git diff --check`。
- 严格遵循 `AGENTS.md`：未经用户明确要求，不得创建分支、提交、amend、rebase 或 push。

## Review Focus

1. **批量 `ids` 省略 vs 显式 `null` vs 空数组 vs `>100` vs 批内重复的精确码与定位**：请求体为空或省略 `ids` 必须返回 `100002`（`CodeMissingArgument`）；显式 `"ids": null`、`[]`、`>100`、非 string/非法/零值 UUID 或批内重复必须返回 `100001`（`CodeInvalidArgument`），且重复 ID 精确定位到后出现的 `ids[i]`。（Task 3 覆盖）
2. **超过 100 条直连 `link` 的无截断锁定与分片级联删除**：`FindIncidentForUpdate` 必须返回全部直连边（如 150 条不被截断），编排层在 `len(linkIDs) > 0` 时按每片 `<= 100`（如 100 + 50）分片调用 `link.DeleteBatch` / `link.HardDeleteBatch`，且 `len == 0` 时跳过调用。（Task 1、Task 4 覆盖）
3. **缺失 ID 整批回滚与 `memory` 专属 `200001` 错误码**：批内部分存在部分缺失时必须定位全部缺失 `ids[i]` 并整批回滚，`memories` 缺失必须显式包装为 `apperr.CodeMemoryNotFound`（`200001`）而非中间件默认的 `100004`；`memories`/`channels` 软删除重复操作已 `deleted` 记录幂等成功。（Task 4 覆盖）
4. **`docstore` 空仓库/未追踪孤儿文件与 `Rollback` 工作区恢复**：`Wiki.Dir` 未 `git init`、尚无 `HEAD` 或 `document_path` 未被 Git 追踪时，`DeleteSession.Commit` 必须安全跳过（不报错、不产生空 commit）；有追踪文件执行 `git rm` 后若 PG 失败，`Rollback` 必须用 `git checkout <parent> -- <tracked...>` 同时恢复 `HEAD`、索引与工作区物理文件。（Task 2、Task 4 覆盖）
5. **`knowledge` 硬删预读复核、`docStore == nil` 与 PG `unknown` 提交边界**：无锁预读未见 `knowledge` 时进入 PG 事务 `FOR UPDATE` 后必须复核 `kind != "knowledge"`；批内含 `knowledge` 且 `docStore == nil` 必须在删库前返回 `900002`；PG `Commit` 返回 `unknown` 时严禁调用 `session.Rollback`，保留 Git 提交并返回 `outcome="unknown"` + 关联 `ids`。（Task 4 覆盖）

---

### Task 1: 领域层补充 `GetBatchForUpdate` 与 `FindIncidentForUpdate`

**Files:**
- Modify: `apps/icarus-mem/internal/domain/memory/repository.go`, `apps/icarus-mem/internal/domain/memory/service.go`
- Modify: `apps/icarus-mem/internal/domain/channel/repository.go`, `apps/icarus-mem/internal/domain/channel/service.go`
- Modify: `apps/icarus-mem/internal/domain/link/repository.go`, `apps/icarus-mem/internal/domain/link/service.go`
- Test: `apps/icarus-mem/internal/domain/memory/repository_test.go`, `apps/icarus-mem/internal/domain/channel/repository_test.go`, `apps/icarus-mem/internal/domain/link/repository_test.go`

**Interfaces:**
- Consumes: `gorm.io/gorm`, `gorm.io/gorm/clause`, `github.com/google/uuid`
- Produces:
  - `func (r *MemoryRepository) GetBatchForUpdate(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Memory, error)`
  - `func (s *MemoryService) GetBatchForUpdate(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Memory, error)`
  - `func (r *ChannelRepository) GetBatchForUpdate(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Channel, error)`
  - `func (s *ChannelService) GetBatchForUpdate(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Channel, error)`
  - `func (r *LinkRepository) GetBatchForUpdate(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Link, error)`
  - `func (s *LinkService) GetBatchForUpdate(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Link, error)`
  - `func (r *LinkRepository) FindIncidentForUpdate(ctx context.Context, tx *gorm.DB, endpointKind string, endpointIDs []uuid.UUID, includeDeleted bool) ([]Link, error)`
  - `func (s *LinkService) FindIncidentForUpdate(ctx context.Context, tx *gorm.DB, endpointKind string, endpointIDs []uuid.UUID, includeDeleted bool) ([]Link, error)`

- [ ] **Step 1: 在 `memory`、`channel`、`link` 的 `repository_test.go` 编写失败测试**

在三个 `repository_test.go` 中补充 DryRun SQL 测试：
- `TestMemoryRepositoryGetBatchForUpdate`、`TestChannelRepositoryGetBatchForUpdate`、`TestLinkRepositoryGetBatchForUpdate`：
  - 空切片返回空切片且不发 SQL；
  - 含 `uuid.Nil` 或去重后 `> 100` 返回 `gorm.ErrInvalidData`；
  - 乱序且含重复 ID 传入且 `tx != nil` 时，SQL 包含 `ORDER BY id ASC` 与 `FOR UPDATE`、参数已去重升序、且**不包含 `status =`** 过滤条件；
  - `tx == nil` 时不附加 `FOR UPDATE`（供无锁预读使用）。
- `TestLinkRepositoryFindIncidentForUpdate`：
  - `endpointKind` 非 `"memory"`/`"channel"` 或 `endpointIDs` 含 `uuid.Nil` 返回 `gorm.ErrInvalidData`；
  - `endpointIDs` 为空返回空切片且不发 SQL；
  - `includeDeleted=false` 时 SQL 包含 `(from_kind = $1 AND from_ref IN (...) OR to_kind = $3 AND to_ref IN (...))` 与 `status <> $5`（`"deleted"`）、`ORDER BY id ASC` 与 `FOR UPDATE`；
  - `includeDeleted=true` 时不含 `status <>` 条件；
  - 构造 `150` 个 `endpointIDs` 调用仍正常生成 SQL（不触发 100 条截断或报错）。

- [ ] **Step 2: 运行领域层测试确认失败**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test ./internal/domain/memory ./internal/domain/channel ./internal/domain/link`
Expected: FAIL（`GetBatchForUpdate` / `FindIncidentForUpdate` 未定义）。

- [ ] **Step 3: 实现 `GetBatchForUpdate` 与 `FindIncidentForUpdate`**

1. 在 `memory`、`channel`、`link` 的 `repository.go` 中实现 `GetBatchForUpdate(ctx, tx, ids)`：
   - 空切片返回 `make([]T, 0), nil`；
   - 校验非 `uuid.Nil`、去重、检查 `len(sorted) > 100` 返回 `gorm.ErrInvalidData`、按 `sorted[i].String() < sorted[j].String()` 升序；
   - 当 `tx != nil` 时挂载 `clause.Locking{Strength: "UPDATE"}`，`Where("id IN ?", sorted).Order("id ASC").Find(&items)`，不加 `status` 过滤；
   - 在对应 `service.go` 透传 `GetBatchForUpdate`。
2. 在 `link/repository.go` 实现 `FindIncidentForUpdate(ctx, tx, endpointKind, endpointIDs, includeDeleted)`：
   - 校验 `endpointKind == "memory" || endpointKind == "channel"`；空 `endpointIDs` 返回空切片；去重并拒绝 `uuid.Nil`（不限数量上限）按 UUID 升序；
   - 构造 `(from_kind = ? AND from_ref IN ?) OR (to_kind = ? AND to_ref IN ?)`（可用 `query.Session(&gorm.Session{NewDB: true})` 括号隔离，确保与外层 `status <> 'deleted'` 正确用 `AND` 组合）；
   - `!includeDeleted` 时附加 `Where("status <> ?", "deleted")`；`tx != nil` 时加 `clause.Locking{Strength: "UPDATE"}`；`Order("id ASC").Find(&items)`；
   - 在 `link/service.go` 透传 `FindIncidentForUpdate`。

- [ ] **Step 4: 运行领域层测试确认通过**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test -race ./internal/domain/memory ./internal/domain/channel ./internal/domain/link`
Expected: PASS。

---

### Task 2: 扩展 `docstore` 两阶段批量删除会话（`BeginDeleteSession`）

**Files:**
- Modify: `apps/icarus-mem/internal/platform/docstore/store.go`
- Modify: `apps/icarus-mem/internal/platform/docstore/session.go`
- Modify: `apps/icarus-mem/internal/platform/docstore/store_test.go`

**Interfaces:**
- Consumes: `apperr.{ErrDocumentStore, ErrInvalidDocumentPath, ErrCompensationIncomplete}`, `NormalizePath`, `LocalGitStore.{acquire, currentHead, git, removeEmptyParents}`
- Produces in `internal/platform/docstore`:
  - `type DeleteSession interface { Commit(ctx context.Context, paths []string) error; DeletedPaths() []string; Revision() string; Rollback(ctx context.Context) error; Close() error }`
  - `DocumentStore` 新增方法：`BeginDeleteSession(ctx context.Context) (DeleteSession, error)`
  - `func (s *LocalGitStore) BeginDeleteSession(ctx context.Context) (DeleteSession, error)`

- [ ] **Step 1: 在 `store_test.go` 编写 `BeginDeleteSession` 失败测试**

在 `store_test.go` 新增测试覆盖：
- `TestBeginDeleteSessionDeletesTrackedAndIgnoresUntracked`：预先 `BeginCommitBatch` 写入 2 篇文档，随后 `BeginDeleteSession` → `Commit(ctx, []string{path1, "raw/missing.md", path1})`（含重复路径和未追踪孤儿路径），验证仅产生 1 次 `git commit`、`DeletedPaths()` 仅含 `path1`、`Revision()` 返回新 `HEAD`、工作区干净且第 2 篇文档完好；
- `TestBeginDeleteSessionEmptyRepoOrNoTrackedProducesNoCommit`：
  - Case 1：刚 `NewLocalGitStore` 的空目录（尚未 `.git` 初始化），`BeginDeleteSession` + `Commit` 不报错、`Revision() == ""`、`DeletedPaths()` 为空、目录仍无 `.git`；
  - Case 2：已有 `HEAD` 但传入路径均未追踪（或传空切片），不产生新 commit（`HEAD` 不变）、`Revision() == ""`、仍持有写锁直到 `Close()` 才允许并发写入继续；
- `TestBeginDeleteSessionRollbackRestoresHeadIndexAndWorktreeFiles`：成功 `Commit` 删除两篇文档后调用 `Rollback(context.Background())`，验证 `HEAD` 恢复到 `parent`、被删除的两个物理文件及内容完整回到工作区、`git status --porcelain` 为空，且不破坏仓库已有其他文件；
- `TestBeginDeleteSessionRejectsInvalidPathAndHoldsLockUntilClose`：传入非法路径（如 `../escape.md`）返回 `ErrInvalidDocumentPath`，且在 `Close()` 前阻塞另一个 `BeginCommit` / `BeginDeleteSession`；`Close()` 后锁释放、重复 `Rollback` 幂等返回 `nil`、`Close` 后调 `Rollback` 返回 `ErrDocumentStore`。

- [ ] **Step 2: 运行 `docstore` 测试确认失败**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test ./internal/platform/docstore`
Expected: FAIL（`DeleteSession` / `BeginDeleteSession` 未定义）。

- [ ] **Step 3: 实现 `DeleteSession` 与 `LocalGitStore.BeginDeleteSession`**

1. 在 `store.go` 定义 `DeleteSession` 接口，在 `DocumentStore` 增加 `BeginDeleteSession(ctx context.Context) (DeleteSession, error)`。
2. 在 `LocalGitStore.BeginDeleteSession(ctx)` 中：
   - 调用 `s.acquire(ctx)` 获取仓库双重写锁；失败包装为 `storeError("acquire write lock", err)`；
   - 返回持有 `store`、`release` 的 `localDeleteSession`（此时不初始化 `.git`，不执行 Git 命令）。
3. 在 `session.go` 实现 `localDeleteSession`：
   - `Commit(ctx, paths)`（加锁保护状态，禁止重复 `Commit` 或 `closed` 后调用）：
     - 先用 `NormalizePath` 校验并按原序去重规范化全部 `paths`；若为空切片直接标记无变更返回 `nil`；
     - 检查 `filepath.Join(s.store.cfg.RootDir, ".git")` 是否存在（`os.Stat`），不存在直接返回 `nil`；
     - 调 `s.store.currentHead(ctx)` 读取 `parent`；若 `parent == ""`（unborn 分支）直接返回 `nil`；
     - 执行 `s.store.git(ctx, append([]string{"ls-files", "-z", "--"}, unique...)...)`，按 `\x00` 分割解析 `tracked` 列表；若 `len(tracked) == 0` 直接返回 `nil`；
     - 设 `cleanCtx := context.WithoutCancel(ctx)`；记录 `rmAttempted` 与 `commitAttempted`，在 `defer` 中若出错则按需 CAS 回退 `HEAD` 并执行 `git checkout parent -- <tracked...>` 恢复索引和工作区；
     - 执行 `git rm -- <tracked...>` 与 `git commit --only -m "knowledge: delete batch" -- <tracked...>`，读取新 `HEAD` 存入 `revision`、`deleted = tracked`、`parent = parent`；调用 `s.store.removeEmptyParents` 清理已空父目录。
   - `Rollback(ctx)`：
     - 加锁校验 `rolledBack` / `closed` / `ctx.Err()`；若 `len(deleted) == 0 || revision == ""` 置 `rolledBack = true` 返回 `nil`；
     - 检查 `currentHead` 等于 `revision`（或 `headMoved` 后等于 `parent`）；
     - `cleanCtx := context.WithoutCancel(ctx)`：若 `!headMoved`，执行 `update-ref HEAD <parent> <revision>` 置 `headMoved = true`；
     - 执行 `git checkout <parent> -- <deleted...>`（同时恢复索引与工作区物理文件及缺失父目录）；置 `rolledBack = true`。
   - `DeletedPaths()` 返回副本；`Revision()` 返回 `revision`；`Close()` 幂等调用 `release()`。

- [ ] **Step 4: 运行 `docstore` 测试确认通过**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test -race ./internal/platform/docstore`
Expected: PASS。

---

### Task 3: 实现 `app/delete` DTO、严格解码与安全错误结构

**Files:**
- Create: `apps/icarus-mem/internal/app/delete/dto/delete.go`
- Create: `apps/icarus-mem/internal/app/delete/dto/delete_test.go`

**Interfaces:**
- Consumes: `github.com/google/uuid`, `gorm.io/gorm`, `github.com/Removel/Icarus/apps/icarus-mem/internal/apperr`
- Produces in `internal/app/delete/dto`:
  - `type DeleteIssue struct { ObjectType string \`json:"object_type"\`; Index *int \`json:"index,omitempty"\`; Path string \`json:"path"\`; Reason string \`json:"reason"\`; Suggestion string \`json:"suggestion,omitempty"\` }`
  - `type DeleteError struct { Stage string \`json:"stage"\`; Outcome string \`json:"outcome"\`; Issues []DeleteIssue \`json:"issues"\`; IDs []uuid.UUID \`json:"ids,omitempty"\`; Cause error \`json:"-"\` }`
  - `type BrokenEvolutionLink struct { ID uuid.UUID \`json:"id"\`; FromRef uuid.UUID \`json:"from_ref"\`; ToRef uuid.UUID \`json:"to_ref"\`; Description string \`json:"description"\` }`
  - `type DeleteResponse struct { DeletedIDs []uuid.UUID \`json:"deleted_ids"\`; CascadedLinkIDs []uuid.UUID \`json:"cascaded_link_ids"\`; BrokenEvolutionLinks []BrokenEvolutionLink \`json:"broken_evolution_links"\`; DocumentRevision string \`json:"document_revision,omitempty"\` }`
  - `func ParseDeleteID(objectType, raw string) (uuid.UUID, error)`
  - `func DecodeDeleteBatchIDs(objectType string, reader io.Reader) ([]uuid.UUID, error)`

- [ ] **Step 1: 在 `dto/delete_test.go` 编写失败测试**

测试覆盖：
- `TestParseDeleteID`：合法 UUIDv4/v7 返回 UUID；空白、非 UUID、零值 UUID 返回带 `*DeleteError` 详情的 `*apperr.Error`（`CodeInvalidArgument = 100001`、`Path = "id"`）。
- `TestDecodeDeleteBatchIDs`：
  - 空请求体（`""`）与省略 `ids`（`{}`）返回 `100002`（`CodeMissingArgument`）；
  - 非法 JSON、`{"ids":[],"extra":1}`、尾随 JSON `{}{}` 返回 `100003`（`CodeInvalidRequestBody`）；
  - `{"ids": null}`、`{"ids": []}`、`{"ids": 101个}`、`{"ids": ["bad"]}`、`{"ids": [123]}`、`{"ids": ["00000000-0000-0000-0000-000000000000"]}` 均返回 `100001`（`CodeInvalidArgument`）；
  - 批内重复 ID `{"ids": [id1, id2, id1]}` 返回 `100001`，且 `DeleteError.Issues[0]` 精确定位 `Index = 2`、`Path = "ids[2]"`；
  - 合法输入返回保序的 `[]uuid.UUID`。
- `TestDeleteResponseJSON`：空 `CascadedLinkIDs` / `BrokenEvolutionLinks` 序列化为 `[]` 而非 `null`，`DocumentRevision == ""` 时省略。

- [ ] **Step 2: 运行 `app/delete/dto` 测试确认失败**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test ./internal/app/delete/dto`
Expected: FAIL（包不存在）。

- [ ] **Step 3: 实现 `internal/app/delete/dto/delete.go`**

1. 定义 `DeleteIssue`、`DeleteError`（实现 `Error() string` 与 `Unwrap() error`）、`BrokenEvolutionLink`、`DeleteResponse`。
2. `ParseDeleteID(objectType, raw)`：校验非空白、无 NUL、`uuid.Parse(strings.TrimSpace(raw))` 且 `!= uuid.Nil`，失败返回 `apperr.WithDetails(apperr.New(apperr.CodeInvalidArgument, ...), &DeleteError{Stage: "validate", Outcome: "not_applied", ...})`。
3. `DecodeDeleteBatchIDs(objectType, reader)`：
   - 用 `json.NewDecoder(reader)` + `DisallowUnknownFields()` 解码入 `struct { IDs json.RawMessage \`json:"ids"\` }`，检查尾随内容（`decoder.Decode(&extra)` 必须 `io.EOF`）；`io.EOF` 返回 `100002`，JSON 语法/未知字段/尾随返回 `100003`；
   - `trimmed := bytes.TrimSpace(raw.IDs)`：若 `len(trimmed) == 0`（缺失 `ids` 字段）返回 `100002`；若为 `null` 返回 `100001`；
   - 反序列化为 `[]json.RawMessage`（非数组返回 `100001`）；校验 `1 <= len <= 100`；
   - 逐元素检查是否为 JSON 字符串且可解析为非零 UUID，并检测批内重复，收集全部或首个定位到 `ids[i]` 的 `100001` 错误。

- [ ] **Step 4: 运行 `app/delete/dto` 测试确认通过**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test -race ./internal/app/delete/dto`
Expected: PASS。

---

### Task 4: 实现 `app/delete` 编排服务（`memory` / `channel` / `link`）

**Files:**
- Create: `apps/icarus-mem/internal/app/delete/service/common.go`
- Create: `apps/icarus-mem/internal/app/delete/service/memory.go`
- Create: `apps/icarus-mem/internal/app/delete/service/channel.go`
- Create: `apps/icarus-mem/internal/app/delete/service/link.go`
- Create: `apps/icarus-mem/internal/app/delete/service/delete_test.go`

**Interfaces:**
- Consumes: `domain/{memory,channel,link,event,rule,entity,knowledge}`, `docstore.{DocumentStore, DeleteSession}`, `dto.{DeleteIssue, DeleteError, BrokenEvolutionLink, DeleteResponse}`, `apperr`
- Produces in `internal/app/delete/service`:
  - `MemoryDeleteService`: `NewMemoryDeleteService(db *gorm.DB, memorySvc *memory.MemoryService, eventSvc *event.EventService, ruleSvc *rule.RuleService, entitySvc *entity.EntityService, knowledgeSvc *knowledge.KnowledgeService, linkSvc *link.LinkService, docStore docstore.DocumentStore) *MemoryDeleteService`
    - `SoftDelete(ctx context.Context, ids []uuid.UUID) (*dto.DeleteResponse, error)`
    - `HardDelete(ctx context.Context, ids []uuid.UUID) (*dto.DeleteResponse, error)`
  - `ChannelDeleteService`: `NewChannelDeleteService(db *gorm.DB, channelSvc *channel.ChannelService, linkSvc *link.LinkService) *ChannelDeleteService`
    - `SoftDelete(ctx context.Context, ids []uuid.UUID) (*dto.DeleteResponse, error)`
    - `HardDelete(ctx context.Context, ids []uuid.UUID) (*dto.DeleteResponse, error)`
  - `LinkDeleteService`: `NewLinkDeleteService(db *gorm.DB, linkSvc *link.LinkService) *LinkDeleteService`
    - `SoftDelete(ctx context.Context, ids []uuid.UUID) (*dto.DeleteResponse, error)`
    - `HardDelete(ctx context.Context, ids []uuid.UUID) (*dto.DeleteResponse, error)`

- [ ] **Step 1: 在 `service/delete_test.go` 编写失败测试**

使用 `DryRun` + GORM Callback 替身 + 本地 `docstore.NewLocalGitStore`（及可注入失败的 `DeleteSession` 包装器）覆盖以下场景：
- `TestMemorySoftDelete`：
  - 单条与批量软删除（含批内已有 `status="deleted"` 的记录），校验锁序为 `memory FOR UPDATE` → `link FOR UPDATE (status <> 'deleted')` → `link.DeleteBatch` → `memory.DeleteBatch`；
  - 提取 `category == "evolution"` 边到 `BrokenEvolutionLinks`，普通边仅在 `CascadedLinkIDs`；
  - 超过 100 条直连边（150 条）分两片（100 + 50）调用 `link.DeleteBatch`；0 条直连边不调用 `link.DeleteBatch`；
  - 批内缺失部分 ID 时精准定位全部缺失 `ids[i]`，事务回滚，错误码为 **`200001`**（`apperr.CodeMemoryNotFound`）。
- `TestMemoryHardDeleteNonKnowledge`：
  - 混合 `event`/`rule`/`entity`（含已 `deleted` 状态）跨状态硬删：先无锁预读确认不含 `knowledge` → 无需拿 `docstore` 锁（即使 `docStore == nil` 也能成功）→ PG 事务内 `GetBatchForUpdate` 复核不含 `knowledge` → `FindIncidentForUpdate(includeDeleted=true)` → 分片 `link.HardDeleteBatch` → 按 `kind` 调 `event`/`rule`/`entity.DeleteBatch` → `memory.HardDeleteBatch` → `Commit`；
  - 模拟预读未见 `knowledge` 但事务内 `GetBatchForUpdate` 查出 `knowledge`（并发写入冲突窗口）且未持 `docstore` 锁时的兜底：回滚 PG 事务，不绕过锁序直接删库。
- `TestMemoryHardDeleteWithKnowledge`：
  - `docStore == nil` 且批内存在 `knowledge` 时在开启写事务前返回 `900002`（`CodeServiceUnavailable`）；
  - 正常硬删 `knowledge`：先 `BeginDeleteSession` 拿锁 → 再开 PG 事务删边/副表/主表 → `session.Commit(paths)` 执行 `git rm` 提交并返回 `DocumentRevision` → `tx.Commit()`；
  - `session.Commit` 失败返回 `900006` 并回滚 PG（`outcome="rolled_back"`）；
  - `tx.Commit()` 返回 `unknown` 错误时**不调用 `session.Rollback`**（保留 Git 提交），返回 `outcome="unknown"` 与关联 `IDs`；
  - 提交前失败（例如 `memory.HardDeleteBatch` 失败）回滚 PG 并调 `session.Rollback` 恢复 Git 与物理文件（若 `session.Rollback` 也失败则返回 `900006` + `outcome="unknown"`）。
- `TestChannelAndLinkSoftAndHardDelete`：
  - `ChannelDeleteService` 软/硬删：先锁 `channel` 再锁直连 `link`（绝不查/锁/改 `memory`），缺失 ID 返回 `100004`；
  - `LinkDeleteService` 软/硬删：仅锁并删 `link` 自身，`CascadedLinkIDs` 和 `BrokenEvolutionLinks` 为空切片 `[]`，缺失 ID 返回 `100004`。

- [ ] **Step 2: 运行 `app/delete/service` 测试确认失败**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test ./internal/app/delete/service`
Expected: FAIL（服务未定义）。

- [ ] **Step 3: 实现 `service/{common,memory,channel,link}.go`**

1. **`service/common.go`**：
   - `chunkUUIDs(ids []uuid.UUID, size int) [][]uuid.UUID`；
   - `missingIDIssues(objectType string, ids []uuid.UUID, found map[uuid.UUID]bool) []dto.DeleteIssue`：按输入顺序标出缺失下标与 `ids[i]`；
   - `extractEvolutionLinks(links []link.Link) ([]uuid.UUID, []dto.BrokenEvolutionLink)`：返回全部直连边 ID 切片与 `category == "evolution"` 摘要切片；
   - `newNotFoundError(objectType string, code int, issues []dto.DeleteIssue)`：为 `memory` 传入 `apperr.CodeMemoryNotFound`（`200001`），`channel`/`link` 传入 `apperr.CodeResourceNotFound`（`100004`），包裹 `gorm.ErrRecordNotFound` 与 `*dto.DeleteError`（`Stage: "validate", Outcome: "not_applied"` 或事务回滚后 `"rolled_back"`）。
   - `runDeleteTx`：统一管理 `db.WithContext(ctx).Begin()`、错误时安全 `tx.Rollback()`、区分 `rolled_back` 与 `unknown`（附带 `IDs`）。
2. **`service/memory.go`**：
   - `SoftDelete`：依赖检查（`db`/`memory`/`link` 非 nil，否则 `900002`）→ 事务内 `GetBatchForUpdate` → 缺失定位 `200001` 回滚 → `FindIncidentForUpdate(..., false)` → 分片 `link.DeleteBatch` → `memory.DeleteBatch` → `Commit`。
   - `HardDelete`：
     - 依赖检查（`db`/`memory`/`event`/`rule`/`entity`/`knowledge`/`link` 非 nil）；
     - 无锁预读 `s.memory.GetBatchForUpdate(ctx, nil, ids)` 判断是否含 `kind == "knowledge"`：若预读返回任何库异常直接透传；若含 `knowledge` 且 `s.docStore == nil` 返回 `900002`；
     - 若含 `knowledge`：先调 `session, err := s.docStore.BeginDeleteSession(ctx)` 并挂 `defer session.Close()`；
     - 开启 PG 事务：`GetBatchForUpdate` 锁住全部目标并检查缺失（`200001`）；若未拿 `session` 但锁定结果竟包含 `knowledge`（极窄并发窗口），回滚事务并按是否配置 `docStore` 返回 `900002` 或重试 `BeginDeleteSession`（先回滚再走拿锁路径一次，彻底保证 `docstore -> PG` 锁序）；
     - `FindIncidentForUpdate(..., true)` → 分片 `link.HardDeleteBatch` → 按 `kind` 分组调 `event`/`rule`/`entity`/`knowledge.DeleteBatch`（`knowledge` 组额外在删除前通过 `s.knowledge.GetBatch(ctx, tx, knowledgeIDs)` 取出全部 `DocumentPath`；若任一行缺少对应副表导致 `ErrRecordNotFound`，将其包装为内部数据不一致错误而非 `200001`）→ `memory.HardDeleteBatch`；
     - 若有 `knowledge` 且 `session != nil`：调 `session.Commit(ctx, docPaths)`；失败则回滚 PG 并返回 `900006`（`Stage: "delete_document"`）；
     - `tx.Commit()`：若 `Commit` 失败，**保留已提交 Git 变更**返回 `outcome="unknown"` + `IDs`；若提交前进入失败分支且 `session != nil`，在 PG 回滚成功后调 `session.Rollback(context.WithoutCancel(ctx))`（补偿失败升级为 `900006` + `outcome="unknown"`）。
3. **`service/{channel,link}.go`**：按 §6.1 / §6.3 实现对应软/硬删流程与错误封装。

- [ ] **Step 4: 运行 `app/delete/service` 测试确认通过**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test -race ./internal/app/delete/service`
Expected: PASS。

---

### Task 5: 实现 `app/delete` HTTP Handler、`main.go` 装配与全量验证

**Files:**
- Create: `apps/icarus-mem/internal/app/delete/handler/memory.go`
- Create: `apps/icarus-mem/internal/app/delete/handler/channel.go`
- Create: `apps/icarus-mem/internal/app/delete/handler/link.go`
- Create: `apps/icarus-mem/internal/app/delete/handler/handler_test.go`
- Modify: `apps/icarus-mem/cmd/icarus-mem/main.go`
- Modify: `apps/icarus-mem/cmd/icarus-mem/main_test.go`

**Interfaces:**
- Consumes: `gin.IRouter`, `response.{Success, Wrap, ErrorMiddleware, RecoveryMiddleware}`, `dto.{ParseDeleteID, DecodeDeleteBatchIDs}`, `service.{MemoryDeleteService, ChannelDeleteService, LinkDeleteService}`
- Produces:
  - `NewMemoryDeleteHandler(*service.MemoryDeleteService) *MemoryDeleteHandler` (`RegisterRoutes` 挂载 `/memories` 4 条路由)
  - `NewChannelDeleteHandler(*service.ChannelDeleteService) *ChannelDeleteHandler` (`RegisterRoutes` 挂载 `/channels` 4 条路由)
  - `NewLinkDeleteHandler(*service.LinkDeleteService) *LinkDeleteHandler` (`RegisterRoutes` 挂载 `/links` 4 条路由)
  - `cmd/icarus-mem/main.go` `registerRoutes` 注入上述 3 个 Handler 到 `/api/app`

- [ ] **Step 1: 在 `handler/handler_test.go` 与 `cmd/icarus-mem/main_test.go` 编写失败测试**

- `handler/handler_test.go`：
  - 验证全部 12 条路由分发正确（`DELETE /api/app/{memories,channels,links}/{:id,:id/hard,batch,batch/hard}`），路径 `:id` 与 `/batch` 互不冲突；
  - 验证非法 UUID 返回 `100001`、缺 `ids` 返回 `100002`、未知字段/尾随 JSON 返回 `100003`、缺失 `memory` 返回 `200001`、缺失 `channel`/`link` 返回 `100004`；
  - 验证成功响应 JSON 格式符合 §5.2（`code=0`、`deleted_ids`、`cascaded_link_ids: []`、`broken_evolution_links: []`、`document_revision`）。
- `cmd/icarus-mem/main_test.go`：
  - 新增 `TestDeleteRoutesUnavailable`：在 `connection == nil` 时请求 `DELETE /api/app/memories/:id`、`DELETE /api/app/channels/batch`、`DELETE /api/app/links/:id/hard` 均返回 HTTP 200 + `code == 900002` + `error.stage == "begin"`。

- [ ] **Step 2: 运行测试确认失败**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test ./internal/app/delete/handler ./cmd/icarus-mem`
Expected: FAIL（Handler 未定义）。

- [ ] **Step 3: 实现 Handler 并在 `cmd/icarus-mem/main.go` 装配**

1. 在 `handler/{memory,channel,link}.go` 实现各自 Handler，使用 `response.Wrap` 与 `dto.ParseDeleteID` / `dto.DecodeDeleteBatchIDs` 解析入参后调用 service 并 `response.Success(c, resp)`。
2. 在 `cmd/icarus-mem/main.go` 的 `registerRoutes` 中构造 `MemoryDeleteService`、`ChannelDeleteService`、`LinkDeleteService`（注意 `MemoryDeleteService` 需在 `if connection != nil` 外或正确传入 `docStore` 使其在 `connection == nil` 时仍挂载路由并在请求时优雅返回 `900002`），并在 `appRoutes` 上调用三者 `RegisterRoutes(appRoutes)`。

- [ ] **Step 4: 运行全量验证与检查**

Run:
```bash
cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test -count=1 -race ./... && go vet ./... && go build ./...
cd /home/removel-ubuntu/projects/Icarus && git diff --check
```
Expected: 全部 PASS，无 race、无 vet 告警、构建成功、`git diff --check` 无空白或冲突标记错误。
