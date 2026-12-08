# update 更新编排与生命周期维护架构设计

## 1. 状态、目标与范围

本文记录 `apps/icarus-mem/internal/app/update` 的更新编排与生命周期维护架构设计（已按做法 A 确认目标状态约束）。现行代码（`domain/*`、`app/create`、`app/delete`、`platform/docstore`、`ERROR_CODES.md`）是事实基线。

**目标**：面向人用户（及整理任务）提供安全、事务一致、并发受控的资源更新接口，并为 Agent 召回后反馈及周期整理提供基于后端数学规则的 `usage`（使用反馈）与 `maintain`（衰减退场维护）编排能力，覆盖 `event`、`rule`、`entity`、`knowledge`、`channel`、`link` 6 类核心资源，并与 `app/create`、`app/delete` 的全局锁序及 `docstore` 补偿契约严密咬合。

### 已确认的业务与架构决策

- **双线接口分工（资源直改 + 规则驱动）**：
  - **直接更新（6 组共 12 条路由）**：`/api/app/{events,rules,entities,knowledge,channels,links}` 各提供单条 `PATCH /:id` 与批量 `PATCH /batch`（`knowledge` 单条支持 `multipart/form-data` 重传文件替换正文，批量仅改元数据）；
  - **生命周期规则接口（2 条路由，零 LLM）**：
    - `POST /api/app/memories/usage`：Agent 只传入真正命中的 `memory_ids`，后端统一计算更新 `use_count`、`last_used_at` 及可控晋升；
    - `POST /api/app/memories/maintain`：供整理任务或定时调度触发，后端纯数学算分执行 `long → mid → archived` 软着陆退场。
- **不改数据库表结构，不耦合 `channel` 使用记录**：`usage` 与 `maintain` 仅操作现有 `memory` 表字段，不新增字段或表，也不修改 `link` 的 `membership` 归属关系。
- **严格区分“被动召回注入（recall）”与“真正使用（used）”**：对话开场注入长/中期记忆不得调用 `usage`，不得刷新 `last_used_at` 或递增 `use_count`。
- **允许人工通过 `update` 恢复软删记录，但软删除本身统一走 `delete`**：
  - 已硬删除（不存在于库中）的记录直接报错（`200001` / `100004`）；
  - `PATCH` 接口允许将处于 `deleted` 状态的记录恢复为 `active` 或 `archived`（鉴权区分留待后续统一补齐），但**禁止通过 `PATCH` 将目标 `status` 设为 `deleted`**（`PATCH` 仅接受 `active`/`archived`，软删除统一走 `DELETE /api/app/*`，避免绕过直连 `link` 级联软删与 `broken_evolution_links` 契约）；
  - `memory` 从 `deleted` 恢复为 `active` 时，**不自动恢复**此前被 `delete` 级联软删的旧 `link`；
  - `usage` 与 `maintain` 仅作用于 `status = 'active'` 的记忆。
- **批量去重与 `knowledge` 单条仅换文件**：
  - 所有 `PATCH /batch` 接口均要求 `items` 长度 `1..100`，且批内不允许出现重复 `id`（重复定位到后出现下标 `items[i].id` 返回 `100001`）；
  - `PATCH /api/app/knowledge/:id` 使用 `multipart/form-data` 时，`file` 与 `metadata` 均各自可选，但至少提供非空 `file` 或 `metadata` 中的至少一个可更新字段（允许只传 `file` 替换正文而不传 `metadata`）。
- **`knowledge` 支持重传文件更新**：重传文件在 `docstore` 写锁内覆盖目标路径并追加一次 Git commit，刷新 `document_revision` 与 `content_hash`（PG 失败时无损恢复旧文件与 `HEAD`）。
- **`link` 禁止改端点与类别**：不允许通过 `update` 修改 `from_kind`/`from_ref`/`to_kind`/`to_ref`/`category`（改端点或类别应走“删除/归档 + 重建”），仅允许修改 `description`/`status`/`source`/`source_ref`。
- **单存储权威边界**：现阶段仍以 PostgreSQL（与 `docstore`）为唯一权威存储，不写入或同步 FalkorDB。

---

## 2. 备选方案权衡（Approaches）

| 决策点 | 采用方案 | 淘汰方案与权衡理由 |
| --- | --- | --- |
| **总体接口组织** | **资源直改（6 组）+ 生命周期规则接口（`usage` / `maintain`）** | 淘汰“仅做直改 + `usage`，无 `maintain`”（退场算分无法落入本期后端）及“元数据收口 `/memories` + 4 类只改正文”（人同时改内容和重要性需跨两次事务）。 |
| **`usage` 晋升与表结构** | **不改表；全 4 类记使用统计，非固定 `long` 记忆按次数+重要性晋升** | 淘汰“新增 `used_channel_ids` 字段”及“自动补 `membership` 边”（避免改表及污染 `channel` 浅召回集合）。 |
| **长期记忆退场机制** | **有限 `decay_days` + 先降级（`long → mid`）再归档（`archived`）软着陆** | 淘汰“晋升 `long` 后将 `decay_days` 清为 `null`”或“不降级直接永久注入”（防止长期记忆只增不减塞爆上下文）；`rule`/`entity`（`decay_days=null`）不靠时间自动贬值，靠演化取代或显式归档。 |
| **`knowledge` 换文件协调** | **`docstore` 两阶段替换写锁内先改 PG（未提交）→ 覆盖提交 Git → PG `Commit`** | 淘汰“直接覆盖工作区文件后再调 `BeginCommit`”（现 `BeginCommit` 拒绝已存在路径，且失败无旧字节备份无法无损还原原文件内容）。 |

---

## 3. 路由与接口契约

### 3.1 路由清单（共 14 条，挂载于 `/api/app`）

1. **直接更新（12 条）**：
   - `PATCH /api/app/events/:id`、`PATCH /api/app/events/batch`
   - `PATCH /api/app/rules/:id`、`PATCH /api/app/rules/batch`
   - `PATCH /api/app/entities/:id`、`PATCH /api/app/entities/batch`
   - `PATCH /api/app/knowledge/:id`（支持 `application/json` 仅改元数据，或 `multipart/form-data` 可选 `file` 重传文件 + `metadata` JSON）、`PATCH /api/app/knowledge/batch`（仅 `application/json` 元数据批量更新）
   - `PATCH /api/app/channels/:id`、`PATCH /api/app/channels/batch`
   - `PATCH /api/app/links/:id`、`PATCH /api/app/links/batch`
2. **生命周期规则维护（2 条）**：
   - `POST /api/app/memories/usage`：请求体 `{"memory_ids": ["..."]}`（`1..100`，非零 UUID，批内不允许重复）。
   - `POST /api/app/memories/maintain`：请求体可选指定 `ids`（`1..100` 非重复）或按扫描模式传 `limit`（`1..100`，默认 `100`）与 `dry_run`（布尔，默认 `false`，仅预览命中动作不落库）。`ids` 与 `limit` 互斥（不可同时传入）；均省略时按默认 `limit=100` 扫描。

### 3.2 可更新字段与约束

所有 JSON 请求体严格解码（`DisallowUnknownFields` + 拒绝尾随内容），禁止传入 `id`/`memory_id`/`kind`/`created_at`/`updated_at`/`use_count`/`last_used_at`/`document_revision`/`content_hash`/`document_path`（其中 `use_count`/`last_used_at` 由 `usage` 专用维护，`document_*` 由 `docstore` 换文件时自动重算；同时 `entity` 禁止原地修改 `node_type`，防止破坏既有 `attribute` 边契约）。

- **4 类记忆通用可改元数据**（全部可选，但单条/批量单项至少传一个可更新字段，包括副表字段）：
  - `status`（仅允许 `active`/`archived`，传 `deleted` 返回 `100001`）、`tier`（`short`/`mid`/`long`）、`importance`（`0..1`）、`source_trust`（`0..1`）、`source`（非空白）、`source_ref`（字符串或 `null`）、`decay_days`（有限正数或 `null`）。
- **向量维护**：外部 `embedding`（包括 `null`）明确拒绝。业务在既有事务内锁主表、读取完整副表并合并补丁，生成文本变化时在业务 UPDATE 前批量重算；与内容同事务保存。只改元数据、值未变或只换知识附件不调用模型。业务共用文本与转换位于 `app/util/embedding.go`，HTTP 协议在 `platform/embedding`。
- **各副表可改字段**：
  - `event`：`content`、`time_text`（字符串或 `null`）、`time_range`（合法 `tstzrange` 或 `null`）；
  - `rule`：`content`、`condition`（字符串或 `null`）；
  - `entity`：`entity_type`、`name`（仅 `node_type='entity'` 允许非空白）、`attr_key`、`attr_value`（仅 `node_type='attribute'` 允许）；主副表不一致（如给 `attribute` 传 `name`）返回 `100001`；
  - `knowledge`：`title`、`description`、`tags`（非 `null` 字符串数组）；单条 `multipart` 可附带非空 `file` 替换正文（沿用 `docStore.MaxFileBytes()` 大小限制）；
  - `channel`：`name`、`description`、`status`（仅允许 `active`/`archived`）；
  - `link`：`description`、`status`（仅允许 `active`/`archived`）、`source`、`source_ref`（拒绝传入 `from_kind`/`from_ref`/`to_kind`/`to_ref`/`category`）。
- **类型校验（`200003`）**：通过 `/events*`、`/rules*`、`/entities*`、`/knowledge*` 更新记忆时，若目标 `memory.kind` 与接口类型不匹配，整批回滚并返回 `200003 MemoryKindMismatch`。

### 3.3 响应与业务码

沿用 HTTP 200 统一响应（`code = 0` 成功；`code != 0` 时 `data = null`，`error` 为脱敏后的 `stage`/`outcome`/`issues`/`ids`）：
- **直接更新成功响应**：
  - 4 类记忆返回 `memory`（`MemoryResponse`）+ 各自副表摘要（不返回文件正文或绝对路径；批量包在 `{"items": [...]}` 中，按输入顺序返回）；
  - `channels` / `links` 返回对应 `ChannelResponse` / `LinkResponse`（批量返回 `{"items": [...]}`）。
- **`usage` 成功响应**：`{"items": [{"memory_id": "...", "use_count": 3, "last_used_at": "...", "previous_tier": "short", "tier": "mid", "promoted": true, "decay_days": 30}]}`。
- **`maintain` 成功响应**：`{"dry_run": false, "evaluated": 42, "demoted": [{"memory_id": "...", "from_tier": "long", "to_tier": "mid", "score": 0.21}], "archived": [{"memory_id": "...", "from_tier": "mid", "score": 0.08}]}`。
- **典型错误码**（对齐 `ERROR_CODES.md`）：
  - `100001`：UUID 非法、数组空/超 100/批内重复/显式 `null`、空更新、字段值范围错、试图修改 `node_type` 或 `entity` 跨 `node_type` 传错字段、文档超限；
  - `100002`：缺少请求体、缺失必填字段（如 `items`、`memory_ids`）；
  - `100003`：JSON 语法错、未知字段（如试图传 `kind`/`use_count`/`from_ref` 等）、尾随内容；
  - `100004`：`channel` 或 `link` 不存在（含 `link` 恢复 `active` 时所属 `channel` 不存在）；
  - `100005`：唯一性冲突（`channel` 在/恢复 `active` 时与现有活跃或批内重名；`link` 在/恢复 `active` 时与现有活跃或批内五元组重复）；
  - `200001`：`memory` 不存在（或 `link` 恢复 `active` 时 `memory` 端点不存在）；
  - `200002`：状态冲突（`usage` 命中非 `active` 记忆；`link` 恢复 `active` 时端点存在但非 `active`）；
  - `200003`：`memory.kind` 与所调类型接口不匹配；
  - `900002`：DB 不可用、需要重算时 embedding 未配置/上游失败，或 `knowledge` 换文件时 `docStore` 未配置；
  - `900004` / `900006`：数据库异常 / `docstore` 替换提交或回滚补偿失败。

---

## 4. 生命周期规则与并发一致性

### 4.1 `usage` 计算策略（`POST /api/app/memories/usage`）
1. 在 PG 事务内 `memory.GetBatchForUpdate` 锁定全部 `memory_ids`：若缺失返回 `200001`；若任一记录 `status != 'active'` 返回 `200002`（整批回滚）。
2. 对每条记录：
   - `use_count = m.UseCount + 1`；
   - `last_used_at = now`（同批共用统一 UTC 时间戳）。
3. **晋升检查**（仅当 `m.Kind == "event"` 或 `m.Kind == "entity"` 且当前 `m.Tier != "long"` 时）：
   - `use_count >= PromoteLongUses`（默认 `8`）且 `m.Importance >= PromoteLongImportance`（默认 `0.6`）→ `tier = "long"`；若 `m.Kind == "event"` 且 `m.DecayDays != nil` 且 `*m.DecayDays < LongDecayDays`（默认 `90`），将 `decay_days` 上调为 `LongDecayDays`（**保留有限正数，不清成 `null`**）；
   - 否则若 `m.Tier == "short"` 且 `use_count >= PromoteMidUses`（默认 `3`）→ `tier = "mid"`；若 `m.Kind == "event"` 且 `m.DecayDays != nil` 且 `*m.DecayDays < MidDecayDays`（默认 `30`），将 `decay_days` 上调为 `MidDecayDays`。
4. 通过 `memory.UpdateBatch` 写回更新并提交事务。

### 4.2 `maintain` 退场计算策略（`POST /api/app/memories/maintain`）
1. 在 PG 事务内锁定候选集：
   - 若指定 `ids`：先用 `memory.GetBatchForUpdate` 锁定全部 `ids`，若有缺失 ID 返回 `200001`；随后仅对其中 `status == 'active' && decay_days != nil` 的条目执行打分与退场判定（`rule`/`entity` 无半衰期或已 `archived`/`deleted` 的条目安全跳过，不报错）；
   - 若未指定 `ids`：按 `COALESCE(last_used_at, created_at) ASC, id ASC` 过滤 `status = 'active' AND decay_days IS NOT NULL` 取前 `limit` 条 `FOR UPDATE SKIP LOCKED`（避免后台扫描阻塞前台写）。
   - 阈值策略收敛为 `app/update/service` 内的 `LifecyclePolicy` 结构体（含默认值，支持测试或调用配置注入，不强制新增 `config.yaml` 必填项）。
2. 对每条候选记录计算评分（与检索打分公式一致）：
   - `Base = clip(P_type * importance * source_trust, 0.05, 1.0)`（`P_type`：`entity=0.70`、`event=0.50`、`knowledge=0.60`、`rule=0.85`）；
   - `days = max(0, now.Sub(coalesce(last_used_at, created_at)).Hours() / 24)`；
   - `Decay = math.Pow(0.5, days / float64(*decay_days))`；
   - `Boost = min(1.0 + 0.1 * math.Log1p(float64(use_count)), 1.5)`；
   - `Score = Base * Decay * Boost`。
3. 按以下先后顺序判定状态转换：
   - 若 `Score < ArchiveScoreThreshold`（默认 `0.10`）：置 `status = 'archived'`；
   - 否则若 `tier == "long"` 且 `Score < DemoteScoreThreshold`（默认 `0.25`）：降级 `tier = 'mid'`（若为 `event` 且当前 `decay_days > MidDecayDays`，按配置回落到 `MidDecayDays`；`knowledge` 保持原 `decay_days`）；
   - 若 `dry_run == true`：不执行写回，回滚只读事务并返回计算摘要；否则写回变更并提交。

### 4.3 并发锁序与状态恢复校验

- **`channel` 批量更新**：
  - 事务内先 `channel.GetBatchForUpdate` 锁目标 ID；
  - 对涉及修改 `name` 或最终状态为 `active` 的条目，检查批内重复 `name` 与库内 `channel.FindActiveByNames`（排除本批内不再保持 `active` 或正在改名的同 ID 记录），冲突定位到具体下标返回 `100005`。
- **`link` 批量更新**：
  - 事务内先收集待恢复为 `active` 的边端点，严格按全局锁序：**`memory.GetBatchActiveForShare`（UUID 升序）→ `channel.GetBatchActiveForShare`（UUID 升序）→ `link.GetBatchForUpdate`（UUID 升序）**；
  - 对由非 `active` 转为 `active` 的边，核实两端均活跃（缺失返回 `200001`/`100004`，非 `active` 返回 `200002`）并调 `link.FindActiveDuplicates`（排除自身 `ID`）及批内判重防五元组重边（`100005`）。
- **`knowledge` 单条换文件更新**：
  1. 无锁 `docstore.Stage` 暂存上传文件（读流限流、计算 `sha256`）。
  2. 先调 `docstore.BeginReplaceSession(ctx)` 获取仓库写锁（遵循 `docstore -> PG` 全局锁序）。
  3. 开启 PG 事务：`memory.GetBatchForUpdate` 锁住主表（缺失报 `200001`，非 `knowledge` 报 `200003`）→ `knowledge.Get` 读取当前 `document_path`。
  4. 在 Git 提交前完成必要的元数据文本向量重算（知识使用 title、description、tags，不使用附件正文）；生成失败回滚 PG，不提交文档。之后调用 `session.Commit(ctx, currentPath, staged)` 在写锁内：校验 `.git` 安全布局、校验目标文件无未提交本地修改、备份原文件内容与模式、覆盖写入新文件并执行 `git add` + `git commit --only` 获取新 `DocumentRevision`；失败回滚 PG 并返回 `900006`（若含 `ErrCompensationIncomplete` 保留 `outcome="unknown"`）。
  5. 将新的 `document_revision`、`content_hash` 与本次传入的其他元/副表更新写入 PG，执行 `tx.Commit()`：若提交前失败则回滚 PG 并调用 `session.Rollback` 无损恢复原文件内容与 `HEAD`；若 PG `Commit` 结果 `unknown` 则**保留 Git 提交**并返回 `outcome="unknown"` + `IDs`。

---

## 5. 领域层与平台层最小补充

### 5.1 `internal/domain/memory`
- 新增 `FindDecayCandidatesForUpdate(ctx context.Context, tx *gorm.DB, ids []uuid.UUID, limit int) ([]Memory, error)`：
  - 仅查询 `status = 'active' AND decay_days IS NOT NULL`；
  - 若指定 `ids`（`1..100` 非重复非零）：按 UUID 升序加 `FOR UPDATE`；
  - 若 `ids` 为空：校验 `1 <= limit <= 100`，按 `COALESCE(last_used_at, created_at) ASC, id ASC` 加 `FOR UPDATE SKIP LOCKED`（`clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}`）。

### 5.2 `internal/platform/docstore`
- 新增两阶段文件替换会话：
  - `type ReplaceSession interface { Commit(ctx context.Context, targetRel string, staged *StagedDocument) (SavedDocument, error); Saved() SavedDocument; Rollback(ctx context.Context) error; Close() error }`
  - `DocumentStore` 新增方法：`BeginReplaceSession(ctx context.Context) (ReplaceSession, error)`
  - `Commit` 处理逻辑：先持仓库写锁，调用 `NormalizePath(targetRel)` 与 `validateExistingRepo`（若 `.git` 尚未存在则安全初始化），通过 `git status --porcelain` 拒绝存在未提交脏改的目标路径，备份原文件字节与权限（若原文件不存在则记录为新建替换并在回滚时删除），移动 `staged` 覆盖写入并执行 `git add` + `git commit --only -m "knowledge: update <rel>" -- <rel>`；`Rollback` 使用 `context.WithoutCancel(ctx)` 先 CAS 回退 `HEAD` 再通过 `git checkout <parent> -- <rel>` 或原备份恢复文件与索引。

---

## 6. 不做事项与验证范围

- **不做事项**：不接入 FalkorDB 写/更新图；不在 `update` 中引入 LLM 调用（如语义去重、自动总结）；不修改数据库表结构或 `migrations/`；不实现用户/Agent 鉴权隔离（后续统一补）；不允许 `link` 修改 `from`/`to`/`category`；不允许 `entity` 修改 `node_type`。
- **验证范围**：
  - `domain/memory.FindDecayCandidatesForUpdate`（指定 ID 升序 `FOR UPDATE` 与扫描模式 `FOR UPDATE SKIP LOCKED`）；
  - `docstore.BeginReplaceSession`（替换已有追踪文件并生成新 revision、拒绝脏文件与软链 `.git`、`Rollback` 精确恢复原文件内容与 `HEAD`）；
  - `app/update` 全部 14 条路由：单条与批量部分更新、零值/`null` 显式清空、类型不匹配 `200003`、软删恢复 `active`（含 `channel` 重名 `100005`、`link` 重边 `100005`/端点非活跃 `200002`）、`link` 禁止改端点/类别、`entity` 禁止改 `node_type`、`knowledge` 换文件成功/PG 失败还原旧文件/`unknown` 保留 Git 提交、`usage` 计数与晋升、`maintain` 降级（`long -> mid`）与归档（`archived`）及 `dry_run`。

向量服务请求有配置超时并受请求 deadline 限制；更新重算期间持有原 PG 锁，不引入事务外旧值覆盖。配置和实施记录见 [后端 Embedding](../2026-12-08-backend-embedding/plan.md)。
