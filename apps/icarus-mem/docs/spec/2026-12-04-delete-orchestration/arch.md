# delete 删除编排架构设计

## 1. 状态、目标与范围

本文记录 `apps/icarus-mem/internal/app/delete` 的删除编排架构与已实现设计。现行代码（`domain/*`、`app/create`、`app/delete`、`platform/docstore`、`ERROR_CODES.md`）是事实基线。

**目标**：面向人用户（兼顾少量 Agent 清理场景）提供安全、事务一致、并发受控的删除编排接口，覆盖 `memory`、`channel`、`link` 三类核心资源的单条与批量软删除及硬删除，确保直连 `link` 级联失效/清理、`knowledge` 硬删除留存 Git 审计记录，并与现有 `app/create` 的并发锁序严密咬合。

### 已确认的业务与架构决策

- **路由按核心实体收敛为 3 组（共 12 条）**：
  - `/api/app/memories`：`DELETE /:id`、`DELETE /batch`、`DELETE /:id/hard`、`DELETE /batch/hard`
  - `/api/app/channels`：`DELETE /:id`、`DELETE /batch`、`DELETE /:id/hard`、`DELETE /batch/hard`
  - `/api/app/links`：`DELETE /:id`、`DELETE /batch`、`DELETE /:id/hard`、`DELETE /batch/hard`
- **级联删除直连 `link`**：
  - 软删除节点（`memory`/`channel`）时，在同一 PG 事务内将所有直接相连且 `status != 'deleted'` 的出入边 `link` 级联置为 `deleted`；
  - 硬删除节点（`memory`/`channel`）时，在同一 PG 事务内物理删除所有直接相连的 `link`（含 `membership`、`attribute`、`evolution`、`related`、`identity`）。
- **不跨 `link` 扩散删除对端节点**：
  - 删除 `channel` 绝不删除归属于它的 `memory`；
  - 删除 `entity` 本体不自动删除其关联的 `attribute` 节点；
  - 不自动扩散删除 `evolution` 链或普通关联邻居，也不自动重接 `evolution` 边（断链提示通过出参中的 `broken_evolution_links` 告知调用方，由用户/前端决定是否手动重连或批量删除）。
- **软删除重复幂等**：只要目标记录存在（无论当前 `status` 是 `active`、`archived` 还是 `deleted`），软删除均视为成功，并确保其直连边也被级联置为 `deleted`；仅当记录不存在于库中时整批回滚报错。
- **硬删除不限前置状态并触发 Git 记录**：允许硬删除任何状态的记录（含已在软删除状态的记录）；硬删除 `knowledge` 类型的 `memory` 时，在 `docstore` 写锁内执行 `git rm --ignore-unmatch` 并生成单次 `git commit`。
- **单存储权威边界**：现阶段 `create` 尚未写入 FalkorDB，`delete` 同样以 PostgreSQL（与 `docstore`）为唯一权威存储，不写入或局部删除 FalkorDB。

---

## 2. 备选方案权衡（Approaches）

| 决策点 | 采用方案 | 淘汰方案与权衡理由 |
| --- | --- | --- |
| **路由粒度** | **按 `memories` / `channels` / `links` 3 组收口**（对齐 `domain` 路由风格） | 淘汰按 `events`/`rules`/`entities`/`knowledge` 拆 6 组（24 条路由）：人用户删除记忆时通常只持 `memory_id`，按 `memories` 收口支持跨 `kind` 混合批量删除且零重复路由。 |
| **软删对直连 `link` 的处理** | **级联置 `link.status = 'deleted'`** | 淘汰“保留 `link.status='active'` 由读取端过滤两端”：图语义与后续接入 FalkorDB 一致，且避免 `read` 复合打分检索承担额外的端点活性反查开销。 |
| **演化链断链处理** | **不自动重连、不自动扩删；出参返回被断开的 `evolution` 边摘要** | 淘汰自动合成 `A -> C`（DAG 多前驱多后继会指数爆炸且无法自动生成准确 `description`）及本轮引入 `include_evolution_chain`（复杂度高，待后续确有需求再评估）。 |
| **`knowledge` 硬删除协调** | **`docstore` 写锁内先执行 PG 物理删（未提交）→ `git rm` 提交 → PG `Commit`** | 淘汰“先 PG 提交再异步 `git rm`”（`git rm` 失败无法回滚已删 PG 行）。利用 `HEAD` 之前已存在的历史提交，PG 失败时可通过 `update-ref` + `checkout` 无损恢复文件。 |

---

## 3. 并发锁序与防死锁契约

`app/create` 已固定全局加锁顺序为：**`docstore` 仓库写锁（若涉及文档） → PG `memory`（UUID 升序 `FOR SHARE`） → PG `channel`（UUID 升序 `FOR SHARE`）**。

为彻底杜绝与并发 `create`（`POST /api/app/links{,/batch}`、`POST /api/app/records{,/knowledge}`）发生 AB-BA 死锁及 TOCTOU 悬空边，`app/delete` 严格遵守同向锁序：

1. **文档锁最外层**：若硬删除 `memories` 且系统已配置 `docStore`，先获取 `docstore` 写锁（或先无锁只读查询确认批内是否包含 `kind='knowledge'`；由于 `memory.kind` 不可变，无 `knowledge` 时可免持 `docstore` 锁，一旦包含 `knowledge` 则必须先取 `docstore` 锁再开启 PG 事务；若 `docStore == nil` 且批内存在 `knowledge` 则在删库前返回 `900002`）。
2. **PG 事务内排他锁序**：
   - `DELETE /api/app/memories*`：先对去重排序后的 `memory.id` 升序加 `FOR UPDATE`（`GetBatchForUpdate`） → 再按 `link.id` 升序对直连 `link` 加 `FOR UPDATE`（`FindIncidentForUpdate`） → 执行更新/删除；
   - `DELETE /api/app/channels*`：先对去重排序后的 `channel.id` 升序加 `FOR UPDATE` → 再按 `link.id` 升序对直连 `link` 加 `FOR UPDATE` → 执行更新/删除；
   - `DELETE /api/app/links*`：按去重排序后的 `link.id` 升序加 `FOR UPDATE` → 执行更新/删除。
3. **无跨节点传播**：删 `memory` 时不锁/不改 `channel`；删 `channel` 时不锁/不改 `memory`，从而永远不会与 `create` 的 `memory -> channel` 锁序形成环路。

---

## 4. 领域层与平台层最小补充

### 4.1 `internal/domain`（保持单表纯净，零跨表依赖）

1. `internal/domain/memory`（`repository.go` + `service.go`）：
   - `GetBatchForUpdate(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Memory, error)`：去重、拒绝 `uuid.Nil`、上限 100 条、按 UUID 升序加 `clause.Locking{Strength: "UPDATE"}`（当 `tx != nil`），**不过滤 `status`**。
2. `internal/domain/channel`（`repository.go` + `service.go`）：
   - `GetBatchForUpdate(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Channel, error)`：同上，按 UUID 升序加 `FOR UPDATE`，**不过滤 `status`**。
3. `internal/domain/link`（`repository.go` + `service.go`）：
   - `GetBatchForUpdate(ctx context.Context, tx *gorm.DB, ids []uuid.UUID) ([]Link, error)`：去重、上限 100 条、UUID 升序 `FOR UPDATE`，**不过滤 `status`**。
   - `FindIncidentForUpdate(ctx context.Context, tx *gorm.DB, endpointKind string, endpointIDs []uuid.UUID, includeDeleted bool) ([]Link, error)`：按 `(from_kind = ? AND from_ref IN ?) OR (to_kind = ? AND to_ref IN ?)`（当 `!includeDeleted` 时附加 `status <> 'deleted'`）查询直连边，按 `id ASC` 排序并在 `tx != nil` 时加 `FOR UPDATE`。**不限制结果行数上限**（支持单节点关联超过 100 条边）。
   - 注意：现有 `link.DeleteBatch` / `link.HardDeleteBatch` 单批上限为 100 条，编排层级联删直连边时若总数超过 100 条，必须按每片 `<= 100` 分片调用。

### 4.2 `internal/platform/docstore`

新增两阶段批量删除会话能力，复用 `LocalGitStore` 双重写锁与超时隔离，保证外层加锁先于 PG 事务且在 PG 锁表读取 `document_path` 后再提交 Git 删除：

- `type DeleteSession interface { Commit(ctx context.Context, paths []string) error; DeletedPaths() []string; Revision() string; Rollback(ctx context.Context) error; Close() error }`
- `DocumentStore` 新增方法：`BeginDeleteSession(ctx context.Context) (DeleteSession, error)`
- **处理逻辑**：
  1. `BeginDeleteSession(ctx)` 获取仓库写锁，不初始化空仓库也不执行 Git 命令；
  2. `Commit(ctx, paths)`：
     - 校验与去重规范化路径（`NormalizePath`），若为空直接返回；
     - 非侵入式校验现有仓库布局（`validateExistingRepo`：`os.Lstat` 拒绝 `.git` 软链，校验 `core.bare` 与 `core.worktree`）；若 `.git` 尚未创建或尚无 `HEAD`（unborn 分支），不产生空 commit，保留写锁直到 PG 提交完成；
     - 通过 `git ls-files -z -- <paths...>` 筛选出真正在 Git 追踪中的路径 `tracked`；若 `len(tracked) == 0`（如孤儿 DB 记录），同样不产生空 commit 并保留写锁；
     - 通过 `git status --porcelain -z -- <tracked...>` 拒绝存在未提交/已暂存修改的目标路径，防止失败补偿破坏已有编辑；
     - 执行 `git rm --ignore-unmatch -- <tracked...>` 与 `git commit --only -m "knowledge: delete batch" -- <tracked...>`，记录 `parent`、`tracked` 与新 `HEAD`；若中途失败且补偿未完成，返回包含 `ErrCompensationIncomplete` 的错误并保留状态供上层识别 `unknown`；
  3. `Rollback(ctx)`（使用 `context.WithoutCancel(ctx)`）：仅当产生过新 commit 时，CAS 回退 `HEAD` 至 `parent`，再执行 `git checkout <parent> -- <tracked...>` 恢复索引及工作区文件。

---

## 5. 接口契约

### 5.1 请求格式

- **单条**：`DELETE /api/app/{memories|channels|links}/:id` 与 `DELETE /api/app/{memories|channels|links}/:id/hard`，路径参数 `id` 为非零 UUIDv4/v7（按现有 `uuid_rfc4122` / `uuid.Parse` 校验）。
- **批量**：`DELETE /api/app/{memories|channels|links}/batch` 与 `DELETE /api/app/{memories|channels|links}/batch/hard`，请求体 `Content-Type: application/json`，严格解码（`DisallowUnknownFields` + 拒绝尾随内容）：

```json
{
  "ids": [
    "019b6fc0-0000-7000-8000-000000000011",
    "019b6fc0-0000-7000-8000-000000000012"
  ]
}
```

- `ids` 必填数组（不能为 `null`），长度 `1..100`，元素均为非零 UUID；**批内不允许重复 ID**（重复定位到后出现下标返回 `100001`）。

### 5.2 成功响应（HTTP 200，`code = 0`）

单条与批量统一返回安全摘要，不回传正文、向量或服务器绝对路径：

```json
{
  "code": 0,
  "message": "success",
  "data": {
    "deleted_ids": ["019b6fc0-0000-7000-8000-000000000011"],
    "cascaded_link_ids": ["019b6fc0-0000-7000-8000-000000000021"],
    "broken_evolution_links": [
      {
        "id": "019b6fc0-0000-7000-8000-000000000021",
        "from_ref": "019b6fc0-0000-7000-8000-000000000010",
        "to_ref": "019b6fc0-0000-7000-8000-000000000011",
        "description": "补充说明"
      }
    ],
    "document_revision": "硬删 knowledge 且触发 Git 提交时返回新 commit ID，否则省略"
  }
}
```

- `deleted_ids` 按输入顺序返回；`cascaded_link_ids` 与 `broken_evolution_links` 无数据时返回空数组 `[]`（`link` 自身删除入口无级联边，均返回 `[]`）。

### 5.3 错误协议与业务码

沿用 HTTP 200 统一响应（`code != 0`，`data = null`）及脱敏详情结构（`stage`、`outcome`: `not_applied`/`rolled_back`/`unknown`、`issues`、`ids`）：

| `code` | 典型场景 |
| --- | --- |
| `100001` | 路径/body UUID 非法、零值 UUID、`ids` 为 `null`/空/`>100`/批内重复 |
| `100002` | 缺少请求体或 `ids` 字段 |
| `100003` | JSON 语法错误、未知字段、尾随内容 |
| `100004` | `channel` 或 `link` 不存在（批量时整批回滚，精准定位缺失 `ids[i]`） |
| `200001` | `memory` 不存在（批量时整批回滚，精准定位缺失 `ids[i]`） |
| `900002` | DB 不可用，或硬删包含 `knowledge` 时 `docStore` 未配置 |
| `900004` | 数据库异常 |
| `900006` | `docstore` 删除提交或回滚补偿失败 |

---

## 6. 核心处理流程

### 6.1 软删除（`memories` / `channels`）
1. 依赖检查与严格解码校验（`ids` 数量、格式与批内去重）。
2. 开启 PG 事务：`GetBatchForUpdate` 锁定目标全部 ID；若存在缺失 ID，定位全部缺失项返回 `200001`（`memory`）或 `100004`（`channel`）并回滚。
3. （仅 `memories` / `channels`）`FindIncidentForUpdate(..., includeDeleted=false)` 查出所有关联的非 `deleted` 边；提取 `broken_evolution_links` 摘要。
4. 先按每片 `<= 100` 调 `link.DeleteBatch` 级联软删关联边，再调 `memory.DeleteBatch` / `channel.DeleteBatch` 将目标本身置为 `deleted`（即使目标此前已是 `deleted` 亦幂等成功）。
5. 提交 PG 事务并返回摘要；失败回滚，`Commit`/`Rollback` 失败上报 `outcome="unknown"` + `IDs`。

### 6.2 硬删除（`memories`）
1. 依赖检查与输入校验。
2. 先无锁预读目标 `memory` 行（`memory.GetBatchForUpdate(ctx, nil, ids)`，不过滤 `status`）：若包含 `knowledge` 且 `docStore == nil` 直接返回 `900002`；若包含 `knowledge`，在开启 PG 事务前先调 `docStore.BeginDeleteSession(ctx)` 获取仓库写锁；若未发现 `knowledge` 则免持 `docstore` 锁直接开 PG 事务，并在加 `FOR UPDATE` 锁后复核（若并发窗口发现 `knowledge` 且 `docStore != nil`，回滚首事务后按先持 `docstore` 锁的路径重试一次）。
3. 开启 PG 事务：`GetBatchForUpdate` 核实全部 ID 存在（不限 `status`）并按 `kind` 分组；`FindIncidentForUpdate(..., includeDeleted=true)` 锁出全部关联边并记录 `broken_evolution_links`。
4. 在 PG 事务内执行物理删除（未 `Commit`）：
   - 按每片 `<= 100` 调 `link.HardDeleteBatch` 删关联边；
   - 若含 `knowledge`，先通过 `knowledge.GetBatch(ctx, tx, knowledgeIDs)` 收集全部 `document_path`；
   - 按 `kind` 分组调用 `event`/`rule`/`entity`/`knowledge.DeleteBatch`（各表单次最多 100 行，无需分片；若主表存在而副表行意外缺失，映射为 `900004` 而非 `200001`）删副表；
   - 调用 `memory.HardDeleteBatch` 删主表。
5. 若批内包含 `knowledge`：调用 `session.Commit(ctx, docPaths)` 在已持写锁内对收集到的 `document_path` 执行 `git rm` + 单次 `git commit`；若 `session.Commit` 失败，回滚 PG 事务并返回 `900006`（若包含 `ErrCompensationIncomplete` 则保留 `outcome="unknown"` 与 `IDs`，否则 `outcome="rolled_back"`）。
6. 提交 PG 事务：
   - 若提交前失败或主动回滚：触发 `session.Rollback` 补偿回退 `HEAD` 与文件（返回 `rolled_back`，补偿失败升级 `900006` + `unknown`）；
   - 若 PG 提交结果 `unknown`：保留已执行的 `git rm` 提交不回滚，返回 `outcome="unknown"` + `IDs`。

### 6.3 软/硬删除（`links`）
1. 校验 `ids`（`1..100`，非零且不重复）。
2. 开启 PG 事务：`link.GetBatchForUpdate` 核实全部 ID 存在（不限 `status`；若缺失返回 `100004`）。
3. 软删调用 `link.DeleteBatch`，硬删调用 `link.HardDeleteBatch`，提交返回（无级联扩散，不修改两端 `memory` 或 `channel`）。

---

## 7. 不做事项与验证范围

- **不做事项**：不接入 FalkorDB 写/删图；不实现 `archived` 归档流转（归 `app/update`）；不自动扩散删除 `attribute`/`evolution` 对端节点或自动重连 `evolution` 边；不彻底抹除历史 Git commit（仅追加 `git rm` 提交）；不提交 SQL `migrations/`。
- **验证范围**：
  - `domain/{memory,channel,link}` 新增方法（含 `FOR UPDATE`、不限 `status`、`FindIncidentForUpdate` 无 100 行截断）；
  - `docstore.BeginDeleteSession`（先拿写锁再按路径删、追踪文件 `git rm`、未追踪文件/空仓库不报错不产生空 commit、拒绝未提交脏文件与软链 `.git`、`Rollback` 无损恢复索引与工作区文件、`ErrCompensationIncomplete` 状态保留）；
  - `app/delete` 全部单条/批量软硬删：幂等重删、跨状态硬删（含已 `deleted`）、百条上限与 >100 条级联边分片删除、`broken_evolution_links` 摘要、缺失 ID 整批回滚、`knowledge` 硬删 `git rm` 与回滚恢复、`unknown` 保留 Git 提交，以及路由与 `ERROR_CODES.md` 兼容。
