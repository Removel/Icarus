# 关系查询接入 FalkorDB 任务计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. 使用复选框跟踪任务；未经明确授权，不创建分支、提交或推送。

**Goal:** 已知记忆或主题 ID 时，直接使用 FalkorDB 查询关系、展开邻域和追踪演化，不依赖 embedding，不再由应用逐跳查询 PG。

**Architecture:** 复用现有 `links` / `evolution` 接口，由 FalkorDB 执行有界多跳关系发现；PG 按关系和端点 ID 批量核验状态，沿用详情加载。原 BFS 只在内存拓扑上执行，不逐层访问 PG。

**Tech Stack:** 复用应用现有 Go、Gin、FalkorDB 客户端与测试设施，不新增外部依赖。

**Spec:** 本文「需求与边界」；现状参考 [读取架构](../2026-12-05-read-orchestration/arch.md) 和 [PG/FalkorDB 写同步架构](../2026-12-08-pg-falkordb-write-sync/arch.md)。

**状态：** 后端已实现并通过离线、隔离实库及全应用检查；未提交。历史数据回填和运行环境切换未执行，不能视为存量环境已经具备完整图覆盖。

## 需求与边界

### 已确定的范围

- 保留 `POST /api/app/memories/search/links` 和 `/search/evolution`，不新增平行接口。
- `links` 保留 memory/channel 起点、category、方向、1～3 跳、1～100 个邻居及 `truncated`。
- `evolution` 保留正向/反向/双向、1～10 层、最多 100 个节点及 `include_archived`。
- 返回现有节点、边、详情及深度字段；不把响应改成必须经过语义评分的列表。
- 图模型沿用 `Memory`、`Channel` 和 `LINK`；关系类别是 `LINK.category` 属性。
- 不实现起终点路径查询、任意 Cypher 接口、自动图增强搜索或复杂图算法。
- 本期不迁移 `BatchGet(include_links)`、浅召回和搜索内的 channel 成员查询；这些现有 PG 读取不应被误认为仍在使用旧的图遍历实现。
- 搜索模式拆分独立实施，见 [搜索模式计划](../2026-12-08-search-modes/plan.md)。

### 读取契约与方案选择

用户允许查询继续访问 PG，并要求优先复用已有实现，因此采用「图遍历 + PG 批量核验/详情加载」，不重写图属性到完整业务详情的转换。

| 方案 | 行为 | 代价 |
| --- | --- | --- |
| 纯图读取（未采用） | 节点、边、状态和已投影详情直接来自 FalkorDB | 允许结果暂时落后于 PG；图中缺失不能解释为 PG 不存在 |
| 图遍历 + PG 批量核验 | 图负责遍历，PG 核验返回路径的节点、边并补齐详情 | 增加有界批量查询；仍不能补回图中缺失路径；旧路径失效后的替代路径完整性不能自动保证 |

**已落地的结果边界：** PG 根缺失/不可见保留 not-found；PG 根存在但图缺根投影返回 900002；图缺边不从 PG 补召回；图失败不回退。拓扑超过 10000 条不同关系时返回 900002 要求缩小范围，不对任意截断子图执行 BFS 后冒充完整结果。节点数量截断仍沿用原 `truncated`。不承诺跨库快照一致性。

若要求严格保持 PG 当前拓扑与遍历结果完整性，须先解决同步与数据覆盖，不能仅靠最终回查宣称等价。

### 原实现与迁移前提

- 改动前 `graph.go` 通过 `FindActiveIncident` 在 PG 上逐层 BFS；目前改为 `graph_query.go` 先加载图关系 ID 和 PG 批量快照，原 BFS 复用到内存。
- `main.go` 使用组合读写依赖保留同一个客户端，写入仍只依赖 Writer；读取注入 Reader 和阶段预算。
- 新增 `ReadRows` 只读薄入口，与现有 `QueryRows` 共用扫描；原 `QueryRows(false)` 仍走 Exec。
- 复用 link.GetBatch、fetchMemoriesByStatuses、channel.GetBatch、hydrateDetails 和原响应构造，不在通用 graphstore 增加业务规则。
- 写入侧已有投影，但没有历史自动回填或失败自动修复；历史补齐和核对仍是存量环境切换前提，不在启动或读取时执行。

## Global Constraints

- 所有实现、测试和工具限定在 `apps/icarus-mem`；domain 不反向依赖 app，通用 graphstore 不理解 memory/category 等业务含义。
- 只读接口不得修改 usage、tier、节点或关系，也不得调用 embedding。
- 遍历不得经过当前读取契约下不可见的中间节点；不能只过滤终点。只遍历 active 边，保留方向与演化深度语义。
- 查询使用参数化值；跳数等结构参数只允许使用已校验的有限整数。禁止调用方提交任意 Cypher。
- 保持有界深度、去重、防环、超时与结果截断；结果 LIMIT 不等于计算成本上限，必须验证高分支查询能被预算中止。
- 图不可用时明确返回错误，不静默切回 PG BFS；不新增业务层重试循环。
- 历史补写、清理、切换运行中服务或修改线上数据须另行确认目标和授权。

## Review Focus

1. 不可见中间节点不能成为通道，包括 archived/deleted 和 inactive Channel（Task 3）。
2. 环路、平行边和双向遍历不得重复节点、丢失有效边或错误标记深度（Task 3）。
3. 超过节点上限时截断准确；高分支图受查询 deadline 约束（Task 2、3）。
4. 根节点不存在与根存在但无邻居必须区分；图缺历史数据不能伪报为 PG 不存在（Task 1、3）。
5. 图取消、超时、未装配不得返回成功空集或触发 PG 遍历回退（Task 2、3、4）。

## 文件分工

以下路径均相对 `apps/icarus-mem/`。

| 文件 | 任务 |
| --- | --- |
| `internal/platform/graphstore/client.go`、`query.go`、对应测试 | 必要的通用只读调用与结果映射支持，不加入业务规则 |
| `internal/app/read/service/graph.go`、`graph_test.go`、`common_test.go` | 图业务编排、详情映射、遍历结果与替身测试 |
| `internal/app/read/handler/graph_test.go` | 现有 HTTP 契约回归 |
| `cmd/icarus-mem/main.go`、`main_test.go` | 注入同一个图客户端及读取预算，更新图替身 |
| `docs/API.md`、本计划、现有读取架构 | 实现完成后更新行为、限制和验收记录 |

## Task 1：确认读取契约和历史数据切换范围

**接口：** 保留现有 `dto.LinkSearchRequest/Response`、`dto.EvolutionSearchRequest/Response`；不在确认前冻结新的一致性承诺。

- [x] 确认采用上表哪一种读取契约，明确根节点缺失、状态来源和详情来源，并更新本文。
- [ ] 存量环境的数据库/图、历史范围及数据操作尚未授权；未执行历史回填、服务重启或切换。同步失败不自动修复。
- [ ] 存量切换前制定有界、可重跑补写方案并核对：memory/channel 节点身份与状态、LINK 身份/方向/category/状态、真实端点和投影覆盖；复用现有投影规则，不另复制字段映射。
- [x] 将契约落实为 Task 3 的根缺失、空邻域、陈旧节点/边、缺边测试断言；未满足覆盖条件的存量环境不得标记为可切换。

## Task 2：打通可测试的只读图依赖

**接口：** 复用 `Client.Read(ctx context.Context, cypher string, params map[string]any) (*falkordb.QueryResult, error)`。`GraphReadService` 构造器增加只读图依赖及阶段预算；若需要小接口替身，方法签名与 `Client.Read` 一致，不创建新的查询框架。

- [x] 先添加测试：只发只读图命令；参数正确传入；图未配置、结果解析失败和 deadline/取消传播为错误。
- [x] 运行 `go test -count=1 ./internal/platform/graphstore ./internal/app/read/service`，确认新增能力缺失导致预期失败。
- [x] 复用已有 `Read`、结果映射和错误处理；仅在具体调用需要时调整通用辅助，不复制连接、超时或重试逻辑。
- [x] 在 `registerRoutes` 的图参数中补齐读取能力，更新现有测试替身，不影响 CRUD 的 `Exec` 使用。
- [x] 重跑上述测试及 `go test -count=1 ./cmd/icarus-mem`，确认通过。

## Task 3：迁移 links / evolution 遍历

**接口：** 保持 `SearchLinks(context.Context, dto.LinkSearchRequest) (*dto.LinkSearchResponse, error)` 与 `SearchEvolution(context.Context, dto.EvolutionSearchRequest) (*dto.EvolutionSearchResponse, error)` 不变。

- [x] 先在 `graph_test.go` 添加/迁移测试：方向、category、memory/channel 起点、根缺失、空邻域、环路、平行边、最短跳数、演化有符号深度、100 节点截断及已选一致性契约。
- [x] 增加不可见中间节点断路测试；用 PG 查询计数证明不再逐层调用 `FindActiveIncident`，纯图契约下整个接口不查 PG。
- [x] 运行 `go test -count=1 ./internal/app/read/service ./internal/app/read/handler`，确认新增断言在旧实现上失败。
- [x] 用有界多跳图查询替换两个方法的 PG BFS，保留结果形态；在路径内部约束状态和 category，应用层做结果去重与响应组装，而非重新逐跳查库。
- [x] 复用 PG 批量读取和既有响应转换补齐各 kind 详情，不新增 UUID、UTC 时间、实体 JSON 或向量的图反序列化；知识正文仍走现有正文接口。
- [x] 节点上限与边结果均须受控，不因先截断原始路径而丢失更近节点；真实 FalkorDB 验证查询语法、最短深度、截断和高分支超时行为。
- [x] 重跑读取测试；图出错必须返回错误，不能静默回退 PG 或变成空结果。

## Task 4：联调、文档与切换验收

- [ ] 未通过完整业务创建接口做跨库端到端验收；本次使用独立、无挂载测试容器，通过既有 graphstore CRUD 构造图样例，PG 图读取部分使用批量查询替身。
- [x] 验证 HTTP 响应兼容、无 embedding 调用、无逐跳 PG 查询；仅有离线替身测试不能代替真实图查询验收。
- [ ] 历史图补齐和核对未执行，无目标环境数据操作授权。
- [x] 应用目录内运行 `go test -count=1 -race ./...`、`go vet ./...`、`go build ./...`；最后运行 `git diff --check`。
- [x] 更新 `docs/API.md`、[读取架构](../2026-12-05-read-orchestration/arch.md) 和本计划状态；记录命令、结果、未执行项与一致性限制，不把计划写成已完成。

## 验证记录（2026-12-08）

- 基线：`01409d2`；已 fetch `origin/feature` 并确认其为当前 HEAD 祖先；未创建分支、提交或推送。
- TDD：图依赖/ReadRows 缺失时测试失败；实现后读取层、图存储层、组合入口测试通过。保留 QueryRows 写模式回归、100 节点截断、桥接过滤、图缺根/异常和预算错误用例。
- 隔离 `falkordb/falkordb:v4.22.1`：`ICARUS_MEM_TEST_GRAPH_ADDRESS=<临时本地地址> go test -count=1 ./internal/app/read/service -run TestGraphReadIntegration -v` 通过。覆盖正向、反向、双向、Channel 入向、空 category、路径内 deleted 阻断及高分支 50ms 预算中止。
- 全应用：设置隔离图和 PG 测试地址后，`go test -count=1 -race ./...`、`go vet ./...`、`go build ./...`、`git diff --check` 均通过。测试没有真实模型请求。
- 一次独立代码审查未发现需要修复的缺陷；高分支超时和真实 PG 搜索矩阵在审查后由主线程补测通过。
- 不覆盖：生产数据完整度、真实 PG/图并发写快照一致性、历史回填、全业务跨库存储端到端流程及服务部署。
