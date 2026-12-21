# channel 与 link 创建编排架构设计

## 1. 定位与现状基线

### 1.1 目标
在 `apps/icarus-mem/internal/app/create` 下补齐 `channel`（主题）与 `link`（关系）的单条及批量应用层创建编排，提供统一请求解码、字段与跨表语义校验、并发安全保障与结构化 `CreateError` 错误定位，同时为后续 `delete` 级联失效（节点失效导致关联出入边同步失效）及未来接入 FalkorDB 缓存预留清晰稳定的边界。

### 1.2 现状基线
- `internal/domain/channel`、`internal/domain/link`、`internal/domain/memory`：均已完成单表 CRUD 与显式 `tx *gorm.DB` 参数传递，主键由领域层应用侧生成 UUIDv7。
- `internal/app/create`：已实现 `event`、`rule`、`entity`（单条 + 批量）与 `knowledge`（单条 multipart 上传），其中：
  - `utils/transaction.go` 的 `WriteCreate` 强绑定“1 条 `memory` 主表 + 1 条副表”双写模式；
  - `dto/common.go` 提供 `CreateError` / `CreateIssue` 与 `validateCreateMetadata`。
- `internal/apperr` & `internal/response`：支持 `*apperr.Error`、`apperr.WithDetails`、`response.Wrap` 与 `response.ErrorMiddleware`（已在 `cmd/icarus-mem/main.go` 全局挂载）。
- `ERROR_CODES.md`：`700001`～`709999` 为 `link` 预留、`800001`～`809999` 为 `channel` 预留；通用冲突 `100005`、通用不存在 `100004`、记忆不存在 `200001`、参数错误 `100001`。
- `migrations/`：当前为空目录，真实表结构 DDL 尚未提交。

---

## 2. 核心架构决策与权衡（Approaches）

| 决策点 | 采用方案 | 淘汰方案与权衡理由 |
| --- | --- | --- |
| **存储与图缓存策略** | **现阶段以 PostgreSQL 为唯一权威存储（不写入 FalkorDB）**，统一在 `utils` 中收口事务边界。 | 避免现在只在 `channel`/`link` 写入 FalkorDB 而导致其他 4 类记忆在图谱缺失、以及更新失效引发缓存脏读的问题。`channel`/`link` 均有 UUIDv7 主键和状态时间戳，后续可在全链路 `create/update/delete/read` 一并接入 Outbox 或同步重建。 |
| **未来 `delete` 联动的并发防线** | **`link` 创建事务内对端点行按有序顺序加 `SELECT ... FOR SHARE` 行级共享锁**。 | 若仅用普通 `SELECT` 查端点，在 PG `READ COMMITTED` 下与并发 `delete`（节点置 `deleted` 并级联软删关联边）存在 TOCTOU 竞态，可能插入“指向已删除节点的悬空活跃边”。`FOR SHARE` 之间互不阻塞并发建边，与未来 `delete` 的行排他锁严格互斥，按 `(kind, id)` 排序加锁防死锁。 |
| **唯一性作用域** | **`channel` 同名查重与 `link` 重复关系查重均限定在 `status = 'active'`**。 | 未来 `delete` 软删节点和边后，应允许重建同名 `channel` 或同五元组 `link`，历史 `deleted`/`archived` 记录不应阻断新建。 |
| **`link` 跨表 `category` 约束** | **本阶段校验两端点真实活跃、禁止自环与同五元组重复；暂不硬编码 5 种 `category` 对 `memory.kind` 的强组合限制**。 | `domain/link` 已限定 `from_kind/to_kind` 为 `memory|channel` 和 `category` 五枚举。先不锁死跨表组合可避免误伤跨类型关系（如 `channel` 间演进或 `knowledge` 关联），后续规则固化时只需在校验阶段追加规则，零返工。 |

---

## 3. 数据库契约与索引预期（防后续迁移返工）

虽然本功能不负责提交全库 DDL 迁移，但以下部分唯一索引与查询索引契约决定并发安全与未来 `delete` 级联性能，后续编写迁移文件时需保持一致：
1. `channel` 表：
   - 活跃同名部分唯一索引：`CREATE UNIQUE INDEX ... ON channel (name) WHERE status = 'active'`（配合应用层查重与 `gorm.ErrDuplicatedKey` 兜底映射为 `100005`）。
2. `link` 表：
   - 活跃关系部分唯一索引：`CREATE UNIQUE INDEX ... ON link (from_kind, from_ref, to_kind, to_ref, category) WHERE status = 'active'`；
   - 未来 `delete` 级联失效双向扫边索引：`(from_kind, from_ref, status)` 与 `(to_kind, to_ref, status)`。
3. 独立关系登记原则：保持 `link` 不在 `memory` 或 `channel` 表冗余计数或状态字段，未来 `delete` 级联只需更新 `link.status`。

---

## 4. 详细设计与边界

### 4.1 公共独立事务工具（`internal/app/create/utils/transaction.go`）
由于 `channel` 和 `link` 不写 `memory` 主表，无法复用 `WriteCreate`，在 `utils/transaction.go` 新增：
- `WriteStandalone(ctx context.Context, db *gorm.DB, objectType string, batch bool, writeFn func(tx *gorm.DB) error) error`
  - 若 `db == nil`，返回 `UnavailableCreate(objectType)`（`900002`）。
  - 开启事务（失败返回 `Stage: "begin", Outcome: "not_applied"`）；
  - 执行 `writeFn(tx)`：若返回 `*dto.CreateError`（如业务校验/查重/端点缺失）则在安全回滚后保留其业务错误（若回滚失败则升级为 `Outcome: "unknown"`）；若返回普通错误（如 DB 约束冲突或驱动故障）则回滚并包装为 `Stage: "write_" + objectType, Outcome: "rolled_back"`（回滚失败同样升级 `Outcome: "unknown"`）；
  - 提交失败返回 `Stage: "commit", Outcome: "unknown"`（不返回未确认的 ID 伪成功）。

### 4.2 领域层最小补充（保持零跨表依赖与纯净度）
所有补充方法均严格只读/写各自单表，不引入跨模块导入：
1. `internal/domain/channel`（`repository.go` + `service.go`）：
   - `FindActiveByNames(ctx context.Context, tx *gorm.DB, names []string) ([]Channel, error)`：空列表返回空数组；去重后 `WHERE name IN ? AND status = 'active'`，供 `channel` 事务内查重。
   - `GetBatchActiveForShare(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Channel, error)`：校验 `validateIDs` 并按 UUID 升序排序（防多端加锁死锁）；当 `tx != nil` 时附加 `clause.Locking{Strength: "SHARE"}`，过滤 `WHERE id IN ? AND status = 'active'`。
2. `internal/domain/memory`（`repository.go` + `service.go`）：
   - `GetBatchActiveForShare(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Memory, error)`：空列表返回空数组；去重并校验非 `uuid.Nil`、上限 100 条、按 UUID 升序排序；当 `tx != nil` 时附加 `clause.Locking{Strength: "SHARE"}`，过滤 `WHERE id IN ? AND status = 'active'`。
3. `internal/domain/link`（`repository.go` + `service.go`）：
   - `type LinkKey struct { FromKind string; FromRef uuid.UUID; ToKind string; ToRef uuid.UUID; Category string }`
   - `FindActiveDuplicates(ctx context.Context, tx *gorm.DB, keys []LinkKey) ([]Link, error)`：空列表返回空数组；上限 100 条；使用参数化 `WHERE status = 'active' AND ((from_kind = ? AND from_ref = ? AND to_kind = ? AND to_ref = ? AND category = ?) OR ...)` 批量查询冲突活跃边。

### 4.3 `channel` 创建编排（`POST /api/app/channels` 与 `/api/app/channels/batch`）
- **DTO（`internal/app/create/dto/channel.go`）**：
  - `ChannelCreateRequest`：`Name string`、`Description string`（不声明 `id`/`status`/`created_at`/`updated_at`，由严格 JSON 解码器 `DisallowUnknownFields` 拒绝未知字段）。
  - `ChannelCreateBatchRequest`、`ChannelCreateResponse`（`Channel channel.ChannelResponse`）、`ChannelCreateBatchResponse`。
  - `(r ChannelCreateRequest) Model() (*channel.Channel, error)`：
    - `name`、`description` 经 `strings.TrimSpace` 后均必须非空、且原文本不含 NUL 字符；
    - 构造 `&channel.Channel{Name: strings.TrimSpace(r.Name), Description: strings.TrimSpace(r.Description), Status: "active"}`。
- **Service（`internal/app/create/service/channel.go`）**：
  - `ChannelCreateService`（依赖 `db *gorm.DB`、`channel *channel.ChannelService`）：
  - `CreateChannel(ctx, request)` & `CreateChannelBatch(ctx, requests)`：
    1. 校验依赖就绪（`db == nil || channel == nil` 返回 `UnavailableCreate("channel")`）；
    2. 全量前置字段校验（批量 1～100 条）；
    3. 批内同名检测（按规范化后 `Name` 检查重复，发现重复则定位到具体 `items[i].name` 返回 `100005` / `Stage: "validate", Outcome: "not_applied"`）；
    4. 进入 `utils.WriteStandalone` 事务：
       - 调用 `channel.FindActiveByNames(ctx, tx, names)` 检查数据库中是否已有 `active` 同名记录；若存在则定位具体条目的 `name` 返回 `*apperr.Error{Code: apperr.CodeResourceConflict, ...}`（附带 `CreateError{Stage: "validate", Outcome: "not_applied"}`，回滚空事务）；
       - 执行 `channel.Create`（单条）或 `channel.CreateBatch`（批量）；若撞上数据库唯一索引（`ErrDuplicatedKey`），经 `apperr.Resolve` 映射为 `100005`。
- **Handler（`internal/app/create/handler/channel.go`）**：
  - 通过 `response.Wrap` 注册 `POST /channels` 与 `POST /channels/batch`，复用严格解码（单对象 + 批量逐元素 `DisallowUnknownFields`）。

### 4.4 `link` 创建编排（`POST /api/app/links` 与 `/api/app/links/batch`）
- **DTO（`internal/app/create/dto/link.go`）**：
  - `LinkCreateRequest`：`FromKind`、`FromRef`、`ToKind`、`ToRef`、`Category`、`Description`、`Source`、`SourceRef`。
  - `LinkCreateBatchRequest`、`LinkCreateResponse`（`Link link.LinkResponse`）、`LinkCreateBatchResponse`。
  - `(r LinkCreateRequest) Model() (*link.Link, error)`：
    - 校验 `from_kind`/`to_kind` ∈ `{memory, channel}`；
    - 校验 `from_ref`/`to_ref` 为合法且非 `uuid.Nil` 的 UUID；
    - 校验 **非自环**：禁止 `from_kind == to_kind && from_ref == to_ref`（定位到 `to_ref` 返回 `100001`）；
    - 校验 `category` ∈ `{related, identity, attribute, evolution, membership}`；
    - 校验 `description`、`source` 非空白、无 NUL；`source_ref` 无 NUL；
    - 构造 `&link.Link{..., Description: strings.TrimSpace(r.Description), Source: strings.TrimSpace(r.Source), Status: "active"}`。
- **Service（`internal/app/create/service/link.go`）**：
  - `LinkCreateService`（依赖 `db *gorm.DB`、`memory *memory.MemoryService`、`channel *channel.ChannelService`、`link *link.LinkService`）：
  - `CreateLink(ctx, request)` & `CreateLinkBatch(ctx, requests)`：
    1. 校验依赖完备（缺任意依赖返回 `UnavailableCreate("link")`）；
    2. 全量前置 DTO 校验（批量 1～100 条）；
    3. 批内重复关系检测：按 `(from_kind, from_ref, to_kind, to_ref, category)` 查重，批内重复则返回 `100005 ResourceConflict`（定位到后出现的 `items[i]`）；
    4. 进入 `utils.WriteStandalone` 事务：
       - **有序加锁并校验两端点活跃存在**：
         - 分别收集全部不重复的 `memory` UUID 和 `channel` UUID，均按 UUID 字符串升序排序；
         - 固定先锁 `channel` 再锁 `memory`（或固定先 `memory` 再 `channel`——**统一约定：先 `memory`（按 UUID 升序分批 ≤100 调 `GetBatchActiveForShare`），再 `channel`（按 UUID 升序分批 ≤100 调 `GetBatchActiveForShare`）**）；
         - 对比返回集合，收集所有缺失/非 `active` 的端点（标明 `items[i].from_ref` / `to_ref`）；若全部缺失端点均为 `memory` 使用 `apperr.CodeMemoryNotFound` (`200001`)，若全部或包含 `channel` 缺失按首个/主要语义使用 `CodeResourceNotFound` (`100004`)（单条缺 `memory` -> `200001`，单条缺 `channel` -> `100004`；所有详情写入 `CreateError.Issues`）；
       - **事务内查重活跃关系**：
         - 调用 `link.FindActiveDuplicates(ctx, tx, keys)`，若命中已有 `active` 五元组，定位对应条目返回 `100005 ResourceConflict`；
       - **写入关系**：调用 `link.Create` 或 `link.CreateBatch`。
- **Handler（`internal/app/create/handler/link.go`）**：
  - 通过 `response.Wrap` 注册 `POST /links` 与 `POST /links/batch`。

### 4.5 路由装配（`cmd/icarus-mem/main.go`）
- 在 `registerRoutes` 中构造 `channelCreateService`、`linkCreateService`，并在 `appRoutes`（`/api/app`）挂载 `NewChannelCreateHandler` 与 `NewLinkCreateHandler`。

---

## 5. 验证与非目标

- **离线测试覆盖（不依赖真实 PostgreSQL）**：
  - `utils/transaction_test.go`：验证 `WriteStandalone` 的 `nil db`、`CreateError` 穿透不改写业务码、普通错误回滚、回滚失败升级 `unknown`、提交失败升级 `unknown`。
  - `domain/{channel,memory,link}`：使用 `DryRun` 验证 `FindActiveByNames`、`GetBatchActiveForShare`（包含 `FOR SHARE` 与 UUID 升序、空输入返回空数组）、`FindActiveDuplicates` 生成参数化 SQL 且不退化为全表查。
  - `app/create/{dto,service,handler}` 与 `cmd/icarus-mem/main_test.go`：覆盖字段校验、批内查重、事务内同名/重复关系冲突（`100005`）、端点缺失（`memory` `200001` / `channel` `100004`）、跨百条端点（>100 个端点 ID 自动分批查询）、自环拒绝（`100001`）、严格 JSON 解码及路由装配。
- **非目标**：
  - 本阶段不接入 FalkorDB 写入或 Outbox；
  - 本阶段不实现 `internal/app/delete` 级联失效接口及数据库 DDL 迁移文件；
  - 不在 `app/create/link` 硬编码 5 种 `category` 与 `memory.kind` 的跨表组合限制。
