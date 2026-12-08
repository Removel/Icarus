# read 读取与检索编排架构设计

## 1. 状态、目标与范围

本文描述当前 `apps/icarus-mem/internal/app/read` 的读取与检索实现，以代码和测试为准。Search 按 `keyword/vector/hybrid` 选择召回与评分；仅 vector/hybrid 和 Recall 的非空 query 调用 embedding。links/evolution 由 FalkorDB 发现关系，再用 PG 批量核验及补齐详情。

**目标**：面向 Agent 浅召回（开场注入与对话中潜意识检索）、Agent 深搜索工具（统一关键词/向量检索、演化链追溯、关系邻居跳转）以及人用户/调用侧按 ID 聚合读取与知识正文获取，提供纯只读、可组合、按生命周期公式复合重排的检索编排接口（共 **6** 条路由）。

### 已确认的业务与架构决策

- **收敛为 6 条应用级只读路由**（挂载于 `/api/app`）：
  1. `POST /api/app/memories/batch-get`：按 `ids` 批量读取完整聚合记忆（`memory` 主表 + 各自副表正文，可选附带直连活跃关系）；
  2. `GET /api/app/knowledge/:id/content`：安全读取 `knowledge` 关联的文档正文（通过 `docstore` 按 `document_path` 读取，不暴露服务器绝对路径）；
  3. `POST /api/app/memories/recall/shallow`：围绕 `channel_id` 执行浅召回（`bootstrap` 开场注入 `long`/`mid`；`turn` 对话中检索 `short` 记忆并按需轻度扩展邻接边）；
  4. `POST /api/app/memories/search`：统一语义/关键词与类型过滤搜索（支持不传 `kinds` 全局搜，或传 `kinds` 单类/多类检索，合并原 `type search` 与 `global search`）；
  5. `POST /api/app/memories/search/evolution`：沿 `evolution` 边向前/向后追溯记忆演化链；
  6. `POST /api/app/memories/search/links`：按 `memory_id` 或 `channel_id` 沿 `link` 做 `1..N` 跳关系邻居检索。
- **PG 内容读取与 FalkorDB 拓扑发现分工**：
  - links/evolution 使用同一个 graphstore.Client 的只读依赖；根节点图检查与有界多跳查询发现关系 ID，再通过已有领域方法批量核验 PG 边/节点、补齐详情，BFS 只在内存快照上运行。
  - BatchGet、浅召回、文字搜索和 channel 归属读取仍直接查 PG；embedding 仅负责生成向量。
  - 图缺投影不会由 PG 遍历补召回；PG 根可见但图缺根时返回 900002。图错误不静默回退，不能宣称图/PG 结果原子一致。
- **不修改持久化数据与使用统计**：
  - 所有 `read` / `search` / `recall` 接口**绝不修改 `use_count`、`last_used_at` 或 `tier`**；“被动召回”与“真正使用”严格隔离，真正使用时由调用侧另行调用 `POST /api/app/memories/usage`。
- **空匹配结果契约**：锚点在 PG 存在且可见、图查询所需起点投影也存在时，未命中记忆或关系成功返回空数组 `[]`；图缺根、图错误不伪装为空结果。
- **分片与可见性边界**：调用 `knowledge.GetBatch` 等单批上限为 100 的领域方法时按 `<= 100` 分片；`search/evolution` BFS 仅沿可见节点向外扩展（`include_archived=false` 时不穿过 `archived` 节点；任何模式均不穿过 `deleted` 节点）。
- **复合打分与无向量优雅退化**：
  - 沿用生命周期设计公式：
    `Score = [ clip(P_type · I · S, 0.05, 1.0) · δ · min(1 + 0.1·ln(1+n), 1.5) ] · (w_vec · cos(q,m) + w_text · text_match(q,m))`
  - 默认融合权重 `w_vec = 0.7`、`w_text = 0.3`（允许调用方显式传值覆盖，需满足有限非负且不全为 `0`，如专有名词较多时传 `0.5 / 0.5`）；
  - hybrid 的历史记录无向量或维度不匹配时，按纯文本相关性 × 生命周期排序；keyword 始终只按文本 × 生命周期，vector 只按向量 × 生命周期且不召回无可用向量的条目。浅召回无 query 时不调用模型，直接按生命周期排序。需要生成向量的操作失败时明确报错，不静默降级。

---

## 2. 备选方案权衡（Approaches）

| 决策点 | 采用方案 | 淘汰方案与权衡理由 |
| --- | --- | --- |
| **搜索入口粒度** | **合并为统一 `POST /api/app/memories/search`**（通过 `kinds` 过滤） | 淘汰拆为 `search/type` 与 `search/global` 2 个接口：底层打分重排引擎完全相同，合并后减少冗余 DTO/Handler，支持单类/多类/全局检索，Agent 工具层只需填不同 `kinds` 即可映射不同工具名。 |
| **图关系遍历数据源** | **FalkorDB 发现拓扑，PG 批量核验和补详情** | 不再逐层查 PG；也不从图重新解码整套领域详情。图缺路径仍可能漏召回，历史覆盖和同步修复须单独处理。 |
| **多表聚合与排序实现** | **在 `app/read` 编排层通过聚合查询 + Go 侧复合打分与轻量检索原语协作** | 淘汰在 `domain/*` 内部引入跨表 `JOIN`：遵守 `AGENTS.md` 与现行各领域层“单表纯净、零跨表导入”红线；由 `app/read` 协调筛选候选集并按需补齐 4 张副表详情。 |
| **文档正文读取方式** | **`docstore` 新增只读 `ReadFile(ctx, relPath)`（受路径校验与共享锁保护）** | 淘汰直接从 HTTP 层拼接 `Wiki.Dir` 读盘：避免路径穿越与读取到替换写入中的半成品文件。 |

---

## 3. 路由与接口契约

所有请求体严格 JSON 解码（`DisallowUnknownFields` + 拒绝尾随内容），HTTP 统一返回 `200`（`code = 0` 成功，`code != 0` 时 `data = null` 并附脱敏 `error`）。

### 3.1 聚合详情读取：`POST /api/app/memories/batch-get`
- **请求体**：
  - `ids`（必填，`1..100` 非零非重复 UUID）；
  - `include_archived`（可选布尔，默认 `false`；默认仅返回 `status = 'active'`；设为 `true` 时允许返回 `archived`，仍不返回 `deleted`）；
  - `include_links`（可选布尔，默认 `false`；设为 `true` 时附带各条目直接相连且 `status = 'active'` 的 `link` 摘要）。
- **响应体**：按输入 `ids` 顺序返回 `items`（每项含 `memory` + 对应 `event`/`rule`/`entity`/`knowledge` 详情 + 可选 `links`）；存在缺失或状态不可见的 ID 时整批返回 `200001 MemoryNotFound` 并精准定位 `ids[i]`。

### 3.2 知识正文读取：`GET /api/app/knowledge/:id/content`
- **路径参数**：`:id` 为非零 UUID；可选查询参数 `include_archived`（默认 `false`）。
- **处理**：校验 `memory` 存在（缺失 `200001`）、状态可见（不可见 `200001`）、`kind == "knowledge"`（不匹配 `200003`），取 `knowledge.document_path` 后调 `docstore.ReadFile` 读取正文。
- **响应体**：`{"memory_id": "...", "title": "...", "document_revision": "...", "content_hash": "...", "content": "<文档文本>", "size_bytes": 1234}`（不暴露服务器绝对路径）。若 `docStore == nil` 返回 `900002`；读盘失败返回 `900006`。

### 3.3 浅召回：`POST /api/app/memories/recall/shallow`
- **请求体**：
  - `channel_id`（必填，非零 UUID；要求对应 `channel` 存在且 `status = 'active'`，否则返回 `100004`）；
  - `mode`（必填：`"bootstrap"` 或 `"turn"`）；
  - `query`（可选；非空时后端生成查询向量，允许空仅按权重排序）；
  - `query_embedding` 禁止传入，包括 `null`；
  - `top_k`（可选整数 `1..50`，默认 `bootstrap=20`、`turn=10`）；
  - `expand_hops`（可选整数 `0..1`，默认 `turn=1`、`bootstrap=0`：允许在 `turn` 模式下沿活跃 `link` 扩展 1 跳相关活跃记忆参与重排）；
  - `vec_weight` / `text_weight`（可选有限非负浮点数，默认 `0.7` / `0.3`）。
- **召回范围**：
  - `bootstrap`：通过 `membership` 边锁定 `channel_id` 下活跃的 `tier IN ('long', 'mid')` 记忆，按生命周期权重分降序截断 `top_k`；
  - `turn`：取 `channel_id` 下活跃 `tier = 'short'` 记忆（及 `expand_hops=1` 时从这些种子沿活跃非 `membership` 边扩展 1 跳的活跃邻居记忆），按复合打分公式降序截断 `top_k`。
- **响应体**：`{"channel_id": "...", "mode": "...", "items": [{"memory": ..., "detail": ..., "score": 0.62, "score_breakdown": {"lifecycle": 0.78, "vector": 0.85, "text": 0.40}, "hop": 0}]}`。

### 3.4 统一搜索：`POST /api/app/memories/search`
- **请求体**：
  - `mode`（可选 `keyword/vector/hybrid`，省略默认 hybrid；显式空值、null 或未知值报参数错误）；
  - `query`（必填非空白字符串，无 NUL；仅 vector/hybrid 后端生成查询向量）；
  - `query_embedding` 禁止传入，包括 `null`；
  - `kinds`（可选非空字符串数组，元素限定 `event`/`rule`/`entity`/`knowledge`，不允许重复；省略或未传表示跨全库 4 类搜索）；
  - `channel_id`（可选非零 UUID；传入时校验 `channel` 存在且活跃，仅搜索归属于该 `channel` 的记忆）；
  - `tiers`（可选数组，元素限定 `short`/`mid`/`long`，不允许重复）；
  - `tags`（可选字符串数组；仅在包含 `knowledge` 时参与过滤，作为过滤条件要求 `knowledge.tags` 匹配，**注意**：若显式传 `tags` 但 `kinds` 完全不含 `knowledge`，返回 `100001`）；
  - `include_archived`（可选布尔，默认 `false`）；
  - `top_k`（可选整数 `1..100`，默认 `20`）；
  - `vec_weight` / `text_weight`（可选非负有限浮点数，默认 `0.7` / `0.3`）。
- **响应体**：`{"total_candidates": 45, "items": [{"memory": ..., "detail": ..., "score": 0.71, "score_breakdown": ...}]}`。

### 3.5 演化链追踪：`POST /api/app/memories/search/evolution`
- **请求体**：
  - `memory_id`（必填非零 UUID；缺失或不可见返回 `200001`）；
  - `direction`（可选：`"both"` 默认 / `"backward"` 溯源前驱 / `"forward"` 追踪后继）；
  - `max_depth`（可选整数 `1..10`，默认 `5`）；
  - `include_archived`（可选布尔，默认 `false`，是否包含已 `archived` 的历史版本节点；`deleted` 节点始终跳过）。
- **处理**：FalkorDB 使用 `LINK.category='evolution'` 且 active 的有界路径发现关系（不是独立的 EVOLUTION 关系类型），路径内节点均需可见；PG 按 ID 批量核验节点和边后，原 BFS 在内存拓扑上执行，用 visited 防环，最多返回 100 节点，超限标记 `truncated: true`。
- **响应体**：`{"root_id": "...", "truncated": false, "nodes": [{"memory": ..., "detail": ..., "depth": -1}], "edges": [{"id": "...", "from_ref": "...", "to_ref": "...", "description": "..."}]}`。

### 3.6 关系邻居查询：`POST /api/app/memories/search/links`
- **请求体**：
  - `anchor_kind`（可选 `"memory"` 或 `"channel"`，默认 `"memory"`）；
  - `anchor_id`（必填非零 UUID；校验对应活跃节点存在，缺失分别报 `200001` / `100004`）；
  - `categories`（可选数组，元素限定 `related`/`identity`/`attribute`/`evolution`/`membership`，默认全部）；
  - `direction`（可选 `"both"` 默认 / `"out"` / `"in"`）；
  - `depth`（可选整数 `1..3`，默认 `1`）；
  - `limit`（可选整数 `1..100`，默认 `50`）。
- **处理**：`graph_query.go` 共用 loadGraph，查询根投影和有界方向路径，收集不同关系 IDs；10000 边是单次拓扑预算，超过返回 900002，不返回任意截断子图。PG 批量 GetBatch 核验 active 边、可见 memory/channel；图和批量核验共用图阶段超时。图错误 900005，取消/超时 900003。随后仅对内存拓扑分层遍历及截断，不逐层访问 PG。
- **响应体**：`{"anchor_kind": "memory", "anchor_id": "...", "truncated": false, "neighbors": [{"kind": "memory", "memory": ..., "detail": ..., "channel": ..., "depth": 1}], "edges": [...]}`（当邻居为 `channel` 时填充 `channel` 摘要，为 `memory` 时填充 `memory` + `detail`）。

---

## 4. 复合打分与文本/向量检索细节

1. **生命周期权重分（`lifecycle_score`）**：
   - `Base = clip(P_type * importance * source_trust, 0.05, 1.0)`（`entity=0.70`、`event=0.50`、`knowledge=0.60`、`rule=0.85`）；
   - `Decay = 1.0`（当 `decay_days == nil`）或 `math.Pow(0.5, days / float64(*decay_days))`（`days = max(0, now - coalesce(last_used_at, created_at))`）；
   - `Boost = min(1.0 + 0.1 * math.Log1p(float64(use_count)), 1.5)`；
   - `lifecycle_score = Base * Decay * Boost`。
2. **向量相似度（`vector_score`）**：
   - 若后端已从 query 生成查询向量，且目标记忆存在维度匹配的 `embedding`，使用余弦相似度并截断归一至 `[0, 1]`（`max(0, cos(q, m))`；若维度不匹配，若单条明确非法或全部不匹配，单记录记 `0` 或按需保护，向量维度一致时由 `pgvector` `<=>` 加速初筛 + 精排）；
   - 若浅召回没有 query（因此未生成查询向量），`vector_score = 0`，且融合项仅使用 `text_score`（不因未传向量而被 `0.7 * 0` 稀释为 0.3 倍）。
3. **文本匹配分（`text_score`）**：
   - 对 `query` 进行标准化分词（兼容中英文：按空白/标点切分 + 中文连续字符 bigram/子串命中加权），覆盖各记忆类型核心文本字段（`event.content`/`time_text`、`rule.content`/`condition`、`entity.name`/`entity_type`/`attr_key`/`attr_value`、`knowledge.title`/`description`/`tags`），归一化到 `[0, 1]`；
   - 初筛阶段在 PostgreSQL 利用 `ILIKE` / 词元条件（以及 `pgvector` `<=>` 排序合并候选集，单次候选上限如 `500`）拉取候选后，在 Go 侧统一完成精确打分与重排（确保离线 `DryRun` 单测也能完整测试全部打分与排序算法）。

---

## 5. 领域层与平台层最小补充

### 5.1 `internal/platform/docstore`
- `DocumentStore` 新增只读方法：`ReadFile(ctx context.Context, relPath string) ([]byte, error)`
- `LocalGitStore.ReadFile`：校验 `NormalizePath(relPath)`、加短时共享/互斥锁防止读到并发覆盖半成品、逐级 `os.Lstat` 拒绝符号链接、读取字节并限制不超过 `MaxFileBytes()`（缺失返回 `ErrDocumentStore` 包装或明确缺失错误）。

### 5.2 `internal/domain`（保持单表纯净，零跨表导入）
- `internal/domain/memory`：新增只读候选检索辅助（例如按 `status`/`kinds`/`tiers`/可选 `ids` 过滤并支持可选 `query_embedding` 余弦排序的只读查询方法 `SearchCandidates`），以及不限 `status='active'` 但按需过滤 `status IN ?` 的批量读取 `GetBatchByStatuses`（供 `include_archived=true` 聚合与演化链读取）。
- `internal/domain/link`：`FindActiveIncident` 继续供 BatchGet 和浅召回等 PG 读取使用；图关系与演化接口改为按图返回的 ID 调用既有 `GetBatch` 核验，不新增反向依赖。
- `internal/domain/{event,rule,entity,knowledge}`：按需补充基于子串关键字初筛的 `SearchMemoryIDs`（或在 `app/read` 通过干净的只读 Repository/Query 组合实现——优先在各 domain 暴露单表只读候选匹配方法，保持跨表隔离红线）。

---

## 6. 错误码与不做事项

- **错误码**：沿用 `100001`（参数错误/weights 全 0/Search 的空 query 或外部向量输入/tags 与 kinds 冲突）、`100002`（缺必填参数）、`100003`（JSON 格式/未知字段）、`100004`（`channel` 不存在或非活跃）、`200001`（`memory` 不存在或不可见）、`200003`（`knowledge/:id/content` 目标非 `knowledge`）、`900002`（DB、`docStore` 或所需 embedding 服务不可用）、`900003`（模型请求超时或取消）、`900004` / `900006`（PG / `docstore` 读取异常）。
- **不做事项**：不自动回填或修复历史图；不在 `read` 中自动更新 `use_count`/`last_used_at`；不调用 LLM Rerank；查询 Embedding 由 `platform/embedding` 的通用 HTTP 客户端提供，文本及向量转换辅助位于 `app/util/embedding.go`；不返回被 `deleted` 的记录；不暴露服务器本地绝对路径。

来源无关配置、历史向量与模型切换限制见 [后端 Embedding](../2026-12-08-backend-embedding/plan.md)。
