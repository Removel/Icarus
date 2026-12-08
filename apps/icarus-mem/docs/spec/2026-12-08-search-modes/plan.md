# 关键词、向量与混合搜索分离任务计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. 使用复选框跟踪任务；未经明确授权，不创建分支、提交或推送。

**Goal:** 通过 `mode` 独立选择关键词查询、向量召回或混合搜索，不再让关键词查询依赖 embedding 服务。

**Architecture:** 保留一个搜索入口和现有 `SearchService`，按模式控制召回分支与评分输入，共用过滤、候选去重、详情读取和排序。图查询保持独立，不加入文字搜索的 mode。

**Tech Stack:** 复用应用现有 Go、Gin、GORM、pgvector、embedding 客户端和评分器，不新增依赖。

**Spec:** 本文「需求与接口契约」；现状参考 [读取架构](../2026-12-05-read-orchestration/arch.md) 和 [后端 embedding 计划](../2026-12-08-backend-embedding/plan.md)。

**状态：** 已实现并通过 DTO/服务/HTTP 测试、隔离 PG 实测及全应用竞态、静态和编译检查；未提交，未部署。

## 需求与接口契约

继续使用 `POST /api/app/memories/search`，增加可选字符串字段 `mode`：

| mode | embedding 调用 | 关键词候选召回 | 向量候选召回 | 评分 |
| --- | --- | --- | --- | --- |
| `keyword` | 不调用 | 执行 | 不执行 | lifecycle × text |
| `vector` | 后端生成一次 | 不执行 | 执行 | lifecycle × vector |
| `hybrid` | 后端生成一次 | 执行 | 执行 | 沿用现有混合评分及无向量文本回退 |

请求示例：`{"query":"部署配置","mode":"keyword","top_k":10}`。

- 省略 `mode` 默认 `hybrid`，兼容旧请求；显式空字符串、`null`、未知枚举和非字符串均拒绝。
- `SearchRequest` 增加 `Mode string`；直接调用 service 时零值视为 `hybrid`，未知非空值在访问 embedding/数据库之前报参数错误。
- 所有模式继续要求非空 query，继续禁止传入 `query_embedding`，包括显式 `null`。
- `kinds`、`channel_id`、`tiers`、`tags`、`include_archived`、`top_k` 的原有语义和范围不变。
- `vec_weight` / `text_weight` 保留原有数值校验，默认 0.7 / 0.3；仅在 `hybrid` 下影响评分。单模式不乘这两个权重，不因权重为零跳过某个召回阶段。
- `keyword` 在未配置 embedding 或 embedding 服务故障时仍可执行；`vector` / `hybrid` 生成向量失败仍明确报错，不静默降级。
- `vector` 候选继续排除无向量和维度不一致的记录，不在评分阶段回退文本匹配。
- `SearchResponse`、`ScoreBreakdown`、候选计数、TopK 和稳定排序保持原结构；单模式未使用的相关性分量为 0。
- 关键词搜索沿用现有分词及 `ILIKE`，不引入新全文搜索引擎；知识正文仍不参与检索。
- 不改变浅召回的 `bootstrap` / `turn`，不修改写入向量生成，不自动展开图。
- 图读取独立实施，见 [关系查询计划](../2026-12-08-graph-read/plan.md)。两份计划可独立验收。

## Global Constraints

- 仅修改 `apps/icarus-mem`；复用已有领域查询，不在 handler 或 scorer 中访问数据库或远程模型。
- 召回模式、评分模式必须一致；不能只是把某个权重设为 0，却仍执行对应查询。
- 共用过滤、详情补齐和排序，不复制三份完整 Search 编排，不新增搜索策略注册框架。
- 所有查询保持只读，不修改 use_count、last_used_at 或 tier。
- tags 筛选和详情读取可能需要副表查询；「不做关键词召回」不等于「禁止访问副表」。
- 现有 hybrid 的候选分页补齐、去重、无向量文本回退与错误契约不得退化。

## Review Focus

1. 省略 mode 的旧请求与显式 hybrid 行为一致，非法 mode 在任何外部调用前失败（Task 1、2）。
2. keyword 的 embedding 调用次数与向量召回次数均为 0，包括 embedder 未配置和服务故障（Task 2）。
3. vector 不执行文本匹配召回/文本评分，但仍应用 tags、channel 等筛选（Task 2、3）。
4. 历史无向量或维度不一致记录仅能通过允许的召回途径出现，不向 vector 泄漏（Task 2、3）。
5. 直接 service 调用不得复用外部传入的 QueryEmbedding 绕过模式，单模式权重不改变分数（Task 2、3）。

## 文件分工

以下路径均相对 `apps/icarus-mem/`。

| 文件 | 任务 |
| --- | --- |
| `internal/app/read/dto/search.go`、`search_test.go` | mode 字段、默认值与严格解码 |
| `internal/app/read/service/search.go`、`search_test.go`、`common_test.go` | 模式验证、召回分支、评分输入和测试替身 |
| `internal/app/read/scorer/scorer_test.go` | 现有评分器的纯文本/纯向量/混合契约回归 |
| `internal/app/read/handler/search_test.go` | HTTP 模式透传与错误返回测试 |
| `docs/API.md`、本计划、读取架构与 embedding 计划 | 实现后更新 mode 使用和 embedding 调用条件 |

## Task 1：增加 mode 请求契约

**接口：** `dto.SearchRequest.Mode string`；保持 `DecodeSearchRequest(io.Reader) (SearchRequest, error)` 不变。

- [x] 在 `search_test.go` 增加 `TestSearchModeDecode`：省略得到 hybrid；三个合法值原样保留；显式 `""`、`null`、`"bad"`、数字报参数错误；各模式仍拒绝外部 query_embedding。
- [x] 应用目录内运行 `go test -count=1 ./internal/app/read/dto`，确认新增断言在旧实现上失败。
- [x] 在 `search.go` 中增加字段及严格解码；保留已有 query、筛选和权重校验，不修改浅召回的 Mode。
- [x] 重跑 DTO 测试，确认通过。

## Task 2：按模式选择召回分支

**接口：** 保持 `Search(ctx context.Context, req dto.SearchRequest, now time.Time) (*dto.SearchResponse, error)` 和构造器签名不变，复用已有 `util.Embedder` 与领域查询。

- [x] 在 `search_test.go` 增加模式矩阵测试，分别统计 embedding、带 ILIKE 的文本候选查询、带向量距离的候选查询次数。
- [x] 添加断言：keyword 在 nil/报错 embedder 下成功，且不发向量查询；vector 不发文本匹配查询；hybrid 两类召回都执行；省略 Mode 与 hybrid 一致。
- [x] 添加断言：非法非空 Mode 不调用模型/数据库；vector/hybrid 的 embedding 失败保持原错误；keyword 清除内部请求携带的 QueryEmbedding，vector/hybrid 始终使用后端新生成向量。
- [x] 运行 `go test -count=1 ./internal/app/read/service`，确认旧实现因强制混合召回而失败。
- [x] 在 Search 入口规范化/校验 mode，按需生成向量；只对 keyword/hybrid 计算文本召回词元并执行文本候选分支，只对 vector/hybrid 执行向量分支。
- [x] 保留 tags 候选资格筛选、channel 成员读取等共用逻辑；vector 的 tags 查询使用筛选条件而非 query 文本匹配，防止意外收窄召回。
- [x] 重跑 service 测试，确认通过；既有分页补齐和 hybrid 文本/向量合并测试继续通过。

## Task 3：按模式评分并验证筛选一致性

**接口：** 复用现有 `scorer.ScoreMemory(m memory.Memory, textDoc, query string, tokens []string, queryVec *pgvector.Vector, vecWeight, textWeight float64, now time.Time) (float64, dto.ScoreBreakdown)`，不新增重复评分器。

- [x] 添加 `TestSearchModeScoring`：相同记忆的 keyword 总分为 lifecycle × text，vector 为 lifecycle × cosine；单模式修改合法的两个权重不改变结果；未使用的 breakdown 分量为 0。
- [x] 添加筛选矩阵：三模式均不越过 kinds、channel、tiers、tags 和状态边界；vector 排除无向量/错误维度记录；hybrid 继续保留无向量文本命中。
- [x] 保留/补充 scorer 测试证明：有文本而 queryVec=nil 时仅文本评分；query=""、tokens=nil 而向量有效时仅向量评分；混合模式沿用原公式。
- [x] 运行 `go test -count=1 ./internal/app/read/scorer ./internal/app/read/service`，确认新模式评分断言失败。
- [x] 在调用评分器处控制输入：keyword 传 nil 查询向量；vector 传空 query、nil tokens 和生成向量；hybrid 保留原输入。不要改变原请求文本或影响浅召回的评分行为。
- [x] 重跑测试，确认分数、TopK、候选去重、空数组和同分排序符合契约。

## Task 4：HTTP 验收和文档更新

- [x] 在组合入口 `cmd/icarus-mem/main_test.go` 补充 HTTP 模式响应测试：keyword 无模型成功，vector/hybrid 无模型失败，非法 mode 参数错误；沿用原 handler 测试验证有模型请求。
- [x] 运行 `go test -count=1 ./internal/app/read/...`，确认读取层整体通过。
- [x] 更新 `docs/API.md` 搜索章节、[读取架构](../2026-12-05-read-orchestration/arch.md) 和 [embedding 计划](../2026-12-08-backend-embedding/plan.md) 的检索调用条件，避免仍宣称全部 Search 必须生成向量。
- [x] 使用隔离 pgvector/pgvector:pg17 运行三模式真实 SQL 筛选和排序测试；未配置 embedding 时 keyword 成功、vector/hybrid 错误的 HTTP 测试通过。
- [ ] 未调用真实外部模型；集成测试使用固定向量替身，不能视为真实 embedding 服务联调。
- [x] 应用目录内运行 `go test -count=1 -race ./...`、`go vet ./...`、`go build ./...`，最后运行 `git diff --check`。
- [x] 更新本计划状态并记录实际验证结果；缺少真实服务时明确写明跳过的联调，不冒充实测完成。

## 验证记录（2026-12-08）

- `Mode` 未实现时 DTO 测试编译失败；旧 Search 的 keyword/vector 同时调用两类召回、keyword 无模型失败、非法 mode 调用模型的测试均先失败，实现后通过。
- `TestSearchModesRecallAndScoring` 验证召回分支和单模式评分，纯文本/纯向量分不受混合权重影响；评分器实现未修改。
- `TestSearchModesIntegration` 在独立 PG 容器的随机 schema 中加载既有迁移，验证 tags/channel/tier/status 复合过滤、归档开关，以及 vector 排除无向量/维度错误条目；固定查询向量由测试替身提供。
- 集成命令：`ICARUS_MEM_TEST_PG_DSN=<隔离测试库 DSN> go test -count=1 ./internal/app/read/service -run TestSearchModesIntegration -v`，通过；未设置环境变量时该测试明确跳过，默认离线测试不连接实库。
- 全应用设置隔离 PG/图地址后运行 `go test -count=1 -race ./...`、`go vet ./...`、`go build ./...`，并运行 `git diff --check`，均通过。
- 仅后端改动；不接 Agent Tool，不迁移数据，不修改模型配置，不启动或重启现有业务服务，不提交或推送。
