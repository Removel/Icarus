# PG 提交后写 FalkorDB：实施计划与当前状态

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在原 PG 写流程中增加 FalkorDB 写入，覆盖应用编排及 `/api/domain` 写入口，不改变读取业务。

**Architecture:** 各对象 service 保留 PG 事务、文档协调、提交后图写时机和错误反馈。三个 CRUD 复用 `internal/app/util` 的三类对象图写函数、PG 读回与直接写核对函数；实际图操作全部调用已有 `graphstore` CRUD。每个对象模型只维护一份 `GraphProperties()`，Merge 保持增量语义，通过显式 nil 清除旧属性，不增加独立同步 service 或业务网络重试。

**Tech Stack:** 应用已有 Go `1.27.4`、Gin、GORM、FalkorDB Go 驱动、go-redis、UUID、pgx、pgvector、graphstore、apperr；不增加外部依赖。

**Spec:** [当前写同步架构](./arch.md)；原始需求来源为 [PG 与 FalkorDB 写同步讨论决策](https://tcnyvm7vds2s.feishu.cn/wiki/HoJSw9CuHiCuZek5pj8cmhqOnQh)，讨论日期 2026-12-07，读取日期 2026-12-08，revision 3。后续用户要求优先：CRUD 原流程增加图写，复用现有库，不做业务重试，历史脚本暂不实现，避免过度防御和测试。

**Status:** 2026-12-08，功能实现后按用户反馈完成库复用与去重修正。本文已将旧的三份重复图写方案改为当前实现。原版本做过隔离环境联调；最近修正版的验证范围是离线回归，运行中的旧后端没有重启。具体结果见末节。

## Global Constraints

- 实现、测试、配置及依赖只归属 `apps/icarus-mem`，不改其他应用、根目录 go.mod 或 IDE 文件。
- PG 七张业务表及字段不变，不加迁移、操作记录、版本字段或同步任务表。
- 显式 PG Commit 成功后才进入图阶段；Commit unknown 不改判、不重试、不写图。
- 图失败不回滚已提交的 PG，不触发知识文件/Git 补偿，不重放整个 CRUD。
- domain service/repository 保持单表职责，不反向导入 app；graphstore 不导入业务领域类型。
- 共享对象函数是普通应用函数，不接管 PG 生命周期，不提供统一 Sync 入口，不创建后台状态或调度框架。
- 复用 graphstore 的 Merge/Update/Delete；不新增 Replace 操作，不在 service 或 util 中拼 Cypher。
- 网络重试只由 go-redis 按配置执行，应用不增加重试循环或退避等待。
- 保留 domain nil-tx 部分成功、单表删除与原 HTTP envelope；详情不泄露凭据、连接地址或查询文本。
- 不改读取、召回、排序、生命周期规则和 docstore 实现；不做历史导入、修复脚本、启动回填、Outbox、CDC、消息队列或后台补偿。
- 本期面向单实例低并发，不承诺跨库原子性、自动最终一致或任意并发乱序保护。
- 不自动创建分支、提交、amend、rebase、push 或 PR；最近修正不擅自重启测试服务。

## Review Focus

1. PG 已提交、图失败时文件和 PG 均不回退；Commit unknown 零图调用。
2. Merge 按 PG ID 幂等，显式 nil 清空属性；副表删除不删除仍存在的 memory。
3. domain 原写返回错误可能已有部分落库，保留原非零 PG 码及正确的图结果和核对 ID。
4. memory/channel 硬删只移除目标及关联边，不删除对端；PG 悬空 link 的身份和修复提示不被覆盖。
5. driver 配置透传与 context deadline 正确，业务不叠加重试，不单独实现驱动测试框架。

---

## 1. 当前职责与接口

### 1.1 对象 service

`internal/app/{create,update,delete}/service/` 各文件保留原业务逻辑，在原 helper 成功返回或自身 Commit 成功后执行：

```text
派生一次图阶段 deadline
  → 按本次对象调用 util.WriteMemoryNodes / WriteChannelNodes / WriteLinkEdges
  → 取消该作用域
  → 失败时用 apperr.GraphWriteFailure 返回 PG 已保存及相关 ID
```

混合 records 明确先写节点再写关系；删除沿用原事务内已经收集的关联 link IDs。maintain 仅处理实际变化，dry-run 不写图。知识创建、换文件和硬删的图错误位于原补偿判断之后。

构造器注入 `graphstore.Writer` 与 `graphTimeout time.Duration`；生产由同一个 `*graphstore.Client` 提供写能力。原 PG 事务辅助函数不因去重而改写。

### 1.2 `internal/app/util`

| 文件 | 职责 |
| --- | --- |
| `write.go` | 三类对象图写函数，读取最终对象后调用已有 graphstore CRUD；每类只一份 |
| `read.go` | 通过已有 domain service/repository 读取 PG 最终状态，合并 memory 与对应副表字段 |
| `direct.go` | 直接 domain 请求的写前/写后核对、部分成功反馈及唯一 ID 集合；图操作由 service 传入的回调执行 |

三类共享函数统一接收明确参数并返回 error：

```go
func WriteMemoryNodes(ctx context.Context, db *gorm.DB, graph graphstore.Writer, ids []uuid.UUID) error
func WriteChannelNodes(ctx context.Context, db *gorm.DB, graph graphstore.Writer, ids []uuid.UUID) error
func WriteLinkEdges(ctx context.Context, db *gorm.DB, graph graphstore.Writer, ids []uuid.UUID) error
```

service 决定调用哪几个函数、处理哪些 ID，util 不接收一个涵盖全部对象类型的统一同步任务，也不管理 PG 提交或文件补偿。

直接写入口的核对复用：

```go
func RunDomainWrite(
    ctx context.Context, db *gorm.DB, timeout time.Duration, kind string,
    ids func() []uuid.UUID, write func() error,
    apply func(context.Context, []uuid.UUID) error, checkDangling bool,
) error
```

原单表写调用仅执行一次，不新增 PG 事务。原写失败时只将已确认变化交给 apply；无变化保留原错误，无法核对后态则诚实返回 unknown。delete 对象启用悬空关系检查，成功图写后仍发现 PG link 引用已删端点时返回这些关系 ID，不擅自删 PG link。

### 1.3 字段与图操作

- 各领域模型的 `GraphProperties()` 只转换本表字段，不读取其他表、不依赖 graphstore。
- memory 与对应副表组成一个 `Memory` 节点；channel 是独立 `Channel` 节点；link 是有向 `LINK`，category 保留为属性，均沿用 PG 身份。
- 使用已有 `MergeNodeWithLabel`、`MergeEdge`、`DeleteNode`、`DeleteEdge`；端点校验与结果检查由库执行。
- **Merge 仍是 `SET +=` 增量合并，不是完整属性替换。** 所有适用字段均提供；SQL NULL、embedding 清空、缺失副表的字段显式传 nil，从而移除旧属性。
- 不清理投影未列出的任意手工附加图属性，不自动修复人为损坏的旧端点。
- 删除不存在的图目标视为幂等成功；不能将 Merge 的缺失端点错误吞为成功。
- JSONB 保存为 JSON 文本、范围保留 PG 规范文本、时间/UUID/数值交由 graphstore 规范化；知识正文不进入图。

### 1.4 graphstore 的兼容调整

原图 CRUD 入口和增量语义保留，仅做实际调用所需的兼容：

1. 写原语的客户端参数接收 `Writer`，实际 Client 与测试执行器都可实现；读取原语不因此改造。
2. 原映射器接受并返回 `map[string]any`，供主副表组合属性使用；原结构体映射继续支持。
3. Open 向 go-redis 透传连接、重试和读写超时配置。

配置默认：max_retries=3（首次之外的重试次数，0 使用默认，-1 禁用）、退避 10ms..1s、连接/读写超时均 5s、图阶段预算 5s。所有尝试受请求剩余 deadline 限制；不保证服务端查询超时会被驱动重试。

### 1.5 错误契约

保留既有 HTTP 200 和业务 code。PG 已提交、图错误使用 900005 和安全消息；`WriteResultDetails` 提供 stage/outcome、pg_outcome、graph_outcome、分类 IDs 和 suggestion。

- PG 成功但图失败：committed / unknown，不声称回滚，也不提示重复创建。
- domain 部分成功：保留 PG 原非零码，partial / synced 或 unknown。
- 原写成功但后态读取失败：PG committed，图 not_applied。
- 原写失败且后态无法核对：PG unknown，不写未确认状态。

---

## 2. 任务状态与验证落点

以下按当前代码列出任务结果，不再保留不存在的拟议函数或未实现的测试名称。

### Task 1：不限状态读回

- [x] memory/channel/link repository 与 service 提供 `GetBatchAnyStatus`。
- [x] 对应 `repository_test.go` 的 `TestGetBatchAnyStatus` 验证不限状态、不加锁及空输入行为。
- [x] 保留原 Get/GetBatch 的 active-only 语义，不增加脚本游标扫描。

### Task 2：库兼容、配置和安全详情

- [x] graphstore 使用 Writer，映射器支持属性集合，Merge 语义不变。
- [x] `node_test.go` 的 `TestMergePropertyMapPreservesExplicitNull` 覆盖属性集合与显式 nil。
- [x] `config_test.go` 的 `TestFalkorDBRetryConfiguration` 验证配置覆盖及预算校验。
- [x] `client_test.go` 的 `TestRealExecutorConfigurationAndContextDeadline` 复用既有本地 TCP 测试，核对实际客户端选项和 deadline。
- [x] `apperr_test.go` 的 `TestCommittedGraphFailure` 验证已提交错误详情与安全序列化。
- [x] 删除独立的 retry_config_test.go，不再另建 RESP 服务重测驱动重试算法。

### Task 3：创建接入

- [x] 普通、批量、混合 records 和自动 membership 在 PG 提交后写图。
- [x] `event_test.go` 的 `TestEventCreateServiceGraphResultAfterCommit`、`TestEventCreateServiceCommitUnknownSkipsGraph` 覆盖提交顺序、图失败和 unknown。
- [x] `knowledge_test.go` 的 `TestKnowledgeGraphFailureKeepsCommittedFile` 与原 records/文件测试保留回归。

### Task 4：更新和生命周期

- [x] 主副表、知识换文件、usage、maintain、归档和恢复复用对象图写函数。
- [x] `memory_test.go` 的 `TestMemoryUpdateServiceGraphFailureAfterCommit` 覆盖最终状态和字段清空。
- [x] `lifecycle_test.go` 的 `TestMaintainDemoteArchiveAndDryRun`、`TestMaintainDryRunSkipsGraph` 及原 usage 测试保留。
- [x] 知识换文件图失败不回退新文件和 revision。

### Task 5：删除

- [x] 软删同步状态；硬删处理目标和原事务收集的关系，不删对端。
- [x] `memory_test.go` 的 `TestMemoryDeleteServiceGraphFailureDoesNotRepeatPG` 及原 channel/link 删除、知识文件测试保留。
- [x] 图错误不进入原硬删除锁重试或文档补偿分支。

### Task 6：domain 直接写

- [x] handler 的三个操作函数绑定已有对象 service，领域层不反向依赖 app。
- [x] RunDomainWrite 只保留一份，单表写语义和批量部分成功行为不变。
- [x] update/memory_test.go 的 `TestMemoryUpdateServiceDomainPartialWrite`、`TestMemoryUpdateServiceDomainFailureWithoutChanges` 覆盖核对。
- [x] delete/memory_test.go 的三个 Domain 测试覆盖副表删除、悬空关系及部分成功详情保留。
- [x] 业务测试归回对象文件，公共替身归入 common_test.go，不新增零散业务 graph_test.go。

### Task 7：装配、文档与回归

- [x] main 连接图、确保 id 索引、注入对象依赖及 domain 回调，无启动扫描或回填。
- [x] `TestDomainWriteGraphRouteWiring`、`TestNoDatabaseDoesNotOpenGraph` 及原路由测试保留。
- [x] arch.md 与本计划更新为 util 对象函数和现有库 CRUD 的实际关系。
- [x] 本轮最终验证：受影响测试、全应用 race、vet/build、diff/文档一致性检查均通过；结果见下节。
- [ ] 最近修正版在线验证：本轮不重启已有服务，不将旧二进制的联调结果视为当前版本验收。

## 3. 历史记录与当前验证边界

- 2026-12-08，初版：基于 `05ecf1b` 接入 PG-first 图写，离线测试通过。初版曾在三个 CRUD 目录复制 graph.go，并采用完整属性替换；**该方案已撤销，不代表当前实现**。
- 初版独立审查发现批量部分硬删时悬空关系详情被覆盖，已用失败测试复现并修复；相关回归仍保留。
- 初版曾新增独立 RESP 重试测试，故意去掉配置透传能使测试失败；**该独立测试现已删除**，必要配置断言合并到既有 client_test.go，未新增业务重试。
- 同日，原版本在 Docker Desktop 的独立 `icarus_mem_console_20261208` PG 库和图中完成主要 CRUD、知识替换、usage/maintain、读取检索、软删恢复及硬删联调，并只读核对关键 PG/图结果。原 `icarus_mem` 库未修改，不代表已做压力或全面故障测试。
- 同日，按用户要求改为复用现有 graphstore；字段映射归入模型，PG 读回和 domain 核对合入 util；删除三份 service/graph.go。Merge 使用完整适用字段和显式 nil，不新增 Replace 操作。
- 同日，测试整理后全应用为 28 个有测试包、589 个测试/子测试通过，vet/build/diff 检查通过。该数字是本轮对象函数去重前的记录。
- 当前修正：三组相同对象辅助函数由九份合并为 util/write.go 的三份；PG 提交与图阶段 deadline 仍在原 service，函数体与原实现一致，未修改测试断言或图写语义。
- 本轮验证：全应用 race 为 28 个有测试包、589 个测试/子测试通过，无测试失败或测试用例跳过；util 包无独立测试文件，在 Go JSON 输出中单独标记为 package skip，其行为仍由 CRUD 回归覆盖。`go vet ./...`、`go build ./...`、`git diff --check` 及文档本地链接/代码围栏检查通过；全部原 `_test.go` 文件指纹保持不变，三个对象写函数各只有一处定义，service 中没有自写 Cypher/Exec。
- 当前边界：运行中的旧后端未重启，未新增历史脚本、后台补偿、PG 表/字段或读取业务改造；未创建分支、commit、push 或 PR。
