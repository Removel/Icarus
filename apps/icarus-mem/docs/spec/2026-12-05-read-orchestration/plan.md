# read 读取与检索编排（含数据库迁移与实库联调）实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 `apps/icarus-mem` 实现 6 条纯只读 `read / search` 编排接口（`batch-get`、`knowledge/:id/content`、`recall/shallow`、`search`、`search/evolution`、`search/links`），补充领域层只读检索与 `docstore.ReadFile`，编写 7 表 SQL 迁移 `migrations/0001_init.sql`，并启动测试 PostgreSQL（+ FalkorDB）与本地 Ollama embedding (`mxbai-embed-large:latest`) 完成全链路实库端到端验证。

**Architecture:** 先在 `internal/platform/docstore` 增加带路径/软链校验的只读 `ReadFile`，并在 `internal/domain/{memory,link,event,rule,entity,knowledge}` 补充单表只读检索辅助；再建设 `internal/app/read/{dto,service,handler}` 实现严格解码、聚合拼装、中英文词元打分 + `pgvector` 余弦重排（无向量优雅退化）、有界 BFS 演化链与邻居遍历；随后在 `cmd/icarus-mem/main.go` 装配路由；最后落地 `migrations/0001_init.sql`、启动 Docker 测试库并运行集成脚本结合本地 Ollama 实测 C/R/U/D 全能力。

**Tech Stack:** Go `1.27.4`、Gin `v1.12.0`、GORM `v1.31.2`、`github.com/google/uuid`、`github.com/pgvector/pgvector-go`、PostgreSQL 17 (`pgvector`)、Ollama (`mxbai-embed-large:latest`)。

**Spec:** [read 读取与检索编排架构设计](./arch.md)

## Global Constraints

- 全部应用代码限定在 `apps/icarus-mem` 内，仅使用已有依赖（不新增 Go 模块依赖）；`domain/*` 保持单表纯净，零跨表导入；`app/read` 不反向导入 `app/create` / `app/update` / `app/delete`。
- 所有 `read` / `search` / `recall` 接口严格只读，绝不修改 `use_count`、`last_used_at` 或 `tier`。
- 现阶段不接入 FalkorDB 读写；图遍历与成员归属直接查 PostgreSQL `link` 表。
- 所有单元测试在 `DryRun` / 本地临时目录替身下纯离线通过，并通过 `go test -count=1 -race ./...`、`go vet ./...`、`go build ./...` 与 `git diff --check`。
- 严格遵循 `AGENTS.md`：未经用户明确要求，不得创建分支、提交、amend、rebase 或 push。

## Review Focus

1. **只读无副作用与空匹配返回 `[]`**：任何 `read` / `recall` / `search` 均不得修改 `use_count`/`last_used_at`；只要 `channel_id`/`anchor_id`/`memory_id` 存在且可见，未命中记忆或边时必须返回 `200` + `[]` 而非 `200001`/`100004`。（Task 4、Task 5 覆盖）
2. **复合打分与无向量优雅退化**：未传 `query_embedding` 或记录 `embedding == nil`（如 `knowledge`）时，融合权重不得被 `0.7 * 0` 稀释为 0.3 倍；`query` 与 `query_embedding` 共存时，初筛候选必须同时保留纯文本命中与纯向量命中。（Task 3、Task 4 覆盖）
3. **`recall/shallow` `turn` 模式 `expand_hops=1` 隔离 `membership` 扩散**：扩展 1 跳邻接时必须排除 `category == 'membership'`，避免通过 `channel` 反向拉入无关记忆。（Task 4 覆盖）
4. **演化链与关系邻居的可见性、防环与截断**：`search/evolution` BFS 不穿过 `deleted`（及 `include_archived=false` 时的 `archived`）节点，环路不死循环，超 `100` 节点返回 `truncated=true`。（Task 4 覆盖）
5. **`knowledge/:id/content` 类型守卫与安全读盘**：目标非 `knowledge` 返回 `200003`；`docStore == nil` 返回 `900002`；不泄露绝对路径并拒绝软链越界。（Task 1、Task 4、Task 5 覆盖）

---

### Task 1: 补充 `docstore.ReadFile` 与领域层只读检索原语

**Files:**
- Modify: `apps/icarus-mem/internal/platform/docstore/{store.go,session.go,store_test.go}`
- Modify: `apps/icarus-mem/internal/domain/memory/{repository.go,service.go,repository_test.go}`
- Modify: `apps/icarus-mem/internal/domain/link/{repository.go,service.go,repository_test.go}`
- Modify: `apps/icarus-mem/internal/domain/{event,rule,entity,knowledge}/{repository.go,service.go,repository_test.go}`

**Interfaces:**
- Produces in `docstore`: `ReadFile(ctx context.Context, relPath string) ([]byte, error)`
- Produces in `memory`:
  - `type CandidateFilter struct { IDs []uuid.UUID; Kinds []string; Tiers []string; Statuses []string; QueryEmbedding *pgvector.Vector; OrderByVector bool; Limit int }`
  - `GetBatchByStatuses(ctx context.Context, tx *gorm.DB, ids []uuid.UUID, statuses []string) ([]Memory, error)`
  - `SearchCandidates(ctx context.Context, tx *gorm.DB, filter CandidateFilter) ([]Memory, error)`
- Produces in `link`:
  - `FindActiveIncident(ctx context.Context, tx *gorm.DB, endpointKind string, endpointIDs []uuid.UUID, categories []string, direction string) ([]Link, error)`
- Produces in `event`/`rule`/`entity`:
  - `SearchMemoryIDs(ctx context.Context, tx *gorm.DB, tokens []string, limit int) ([]uuid.UUID, error)`
- Produces in `knowledge`:
  - `SearchMemoryIDs(ctx context.Context, tx *gorm.DB, tokens []string, tags []string, limit int) ([]uuid.UUID, error)`

- [ ] **Step 1: 为 `docstore.ReadFile` 与各领域新只读方法编写失败测试**
- [ ] **Step 2: 运行测试确认 RED 失败**
- [ ] **Step 3: 实现 `docstore.ReadFile` 与各领域只读方法**
- [ ] **Step 4: 运行 `-race` 确认 GREEN 通过**

---

### Task 2: 实现 `app/read` DTO 与复合打分器（`Scorer`）

**Files:**
- Create: `apps/icarus-mem/internal/app/read/dto/{common,read,search,graph}.go`
- Create: `apps/icarus-mem/internal/app/read/dto/{common,read,search,graph}_test.go`
- Create: `apps/icarus-mem/internal/app/read/scorer/{scorer,scorer_test}.go`

**Interfaces:**
- Produces in `dto`:
  - `ReadIssue` / `ReadError`、`ParseReadID`、`DecodeStrictJSONObject`
  - `BatchGetRequest` / `BatchGetResponse` / `AggregatedMemoryItem` / `KnowledgeContentResponse`
  - `ShallowRecallRequest` / `ShallowRecallResponse` / `SearchRequest` / `SearchResponse` / `ScoredMemoryItem` / `ScoreBreakdown`
  - `EvolutionSearchRequest` / `EvolutionSearchResponse` / `LinkSearchRequest` / `LinkSearchResponse`
- Produces in `scorer`:
  - `TokenizeQuery(query string) []string`（中英文分词：空白/标点分词 + 中文连续字 bigram）
  - `ScoreMemory(m memory.Memory, textDoc string, queryTokens []string, queryVec *pgvector.Vector, vecWeight, textWeight float64, now time.Time) (total float64, breakdown ScoreBreakdown)`

- [ ] **Step 1: 为 DTO 严格解码/校验与 `scorer` 分词/权重/余弦/退化编写失败测试**
- [ ] **Step 2: 运行测试确认 RED 失败**
- [ ] **Step 3: 实现 `app/read/dto` 与 `app/read/scorer`**
- [ ] **Step 4: 运行 `-race` 确认 GREEN 通过**

---

### Task 3: 实现 `app/read` 编排服务（详情、正文、浅召回、统一搜索、演化链与关系查询）

**Files:**
- Create: `apps/icarus-mem/internal/app/read/service/{common,read,search,graph}.go`
- Create: `apps/icarus-mem/internal/app/read/service/{common_test,read_test,search_test,graph_test}.go`

**Interfaces:**
- Produces in `service`:
  - `ReadService`：`BatchGet`、`GetKnowledgeContent`
  - `SearchService`：`ShallowRecall`、`Search`
  - `GraphReadService`：`SearchEvolution`、`SearchLinks`

- [ ] **Step 1: 为 6 个服务方法编写 DryRun + 本地 `docstore` 失败测试（含空结果 `[]`、并发 100 分片、`turn` 不经 `membership` 扩散、BFS 环路与 `truncated`、`knowledge` 类型校验 `200003`）**
- [ ] **Step 2: 运行测试确认 RED 失败**
- [ ] **Step 3: 实现 `service/{common,read,search,graph}.go`**
- [ ] **Step 4: 运行 `-race` 确认 GREEN 通过**

---

### Task 4: 实现 `app/read` HTTP Handler、`main.go` 装配与全量门禁验证

**Files:**
- Create: `apps/icarus-mem/internal/app/read/handler/{common,read,search,graph}.go`
- Create: `apps/icarus-mem/internal/app/read/handler/{read,search,graph}_test.go`
- Modify: `apps/icarus-mem/cmd/icarus-mem/{main.go,main_test.go}`

- [ ] **Step 1: 编写 6 条路由 Handler 测试与 `main_test.go` 不可用/路由检查测试**
- [ ] **Step 2: 运行测试确认 RED 失败**
- [ ] **Step 3: 实现 Handler 并在 `cmd/icarus-mem/main.go` 装配**
- [ ] **Step 4: 运行 `go test -count=1 -race ./... && go vet ./... && go build ./...` 与 `git diff --check`**

---

### Task 5: 补充 `migrations/0001_init.sql`、拉起测试库与本地 Ollama 实库端到端验证

**Files:**
- Create: `apps/icarus-mem/migrations/0001_init.sql`

- [ ] **Step 1: 编写完整 7 表建表迁移 SQL `migrations/0001_init.sql`**
- [ ] **Step 2: 启动 `icarus-mem-test-pg` 与 `icarus-mem-test-falkordb`，导入 `0001_init.sql` 并验证表结构、索引与约束**
- [ ] **Step 3: 启动 `icarus-mem` 服务连接测试 PG 与临时 `wiki` 目录，编写一次性验证脚本结合本地 Ollama (`http://127.0.0.1:11434/api/embed`, `mxbai-embed-large:latest`) 实测 `create`（含多条记忆、关系、knowledge 文件）→ `read/search`（`batch-get`、`content`、`shallow`、`search`、`evolution`、`links`）→ `update`（`PATCH`、`usage`、`maintain`）→ `delete`（软删/硬删/Git）全流程并清理临时数据/进程**
