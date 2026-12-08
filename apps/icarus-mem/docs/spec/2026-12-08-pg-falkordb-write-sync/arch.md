# PG 与 FalkorDB 写同步架构

> 核对日期：2026-12-08。本文描述去重修正后的当前源码。原版本已在 Docker Desktop 隔离测试库/图中完成主要功能联调；最近的库复用与函数去重修正以离线回归为验证依据，未重启运行中的旧后端。实施与验证记录见 [plan.md](./plan.md)。

## 1. 范围与来源

原始需求：[Icarus-mem：PG 与 FalkorDB 写同步讨论决策](https://tcnyvm7vds2s.feishu.cn/wiki/HoJSw9CuHiCuZek5pj8cmhqOnQh)，讨论日期 2026-12-07，读取日期 2026-12-08，revision 3。后续用户澄清优先：

- 在已有各对象 CRUD 编排中增加图写，不新建独立应用同步模块。
- 网络重试复用底层 go-redis，不在业务层叠加重试。
- 本期不实现历史导入、清理、重建脚本，也不加专用扫描查询。
- 只测试真实业务风险与关键失败分支，不为低概率极端场景增加大量防御。
- 不处理读取业务，不改 PG 七表或跨应用代码。

## 2. 依赖与运行装配

```text
cmd/icarus-mem/main.go
  ├── PG 连接
  ├── 可选 docstore
  ├── 一个 graphstore.Client → go-redis → FalkorDB
  └── 路由
       ├── /api/app → 现有 create/update/delete 对象 service
       │                ├── domain service → repository → PG
       │                └── PG 成功后，util 对象图写函数 → graphstore
       └── /api/domain → domain handler
                          └── 注入的对应 CRUD 对象方法
                               ├── 原单表写调用，不增加 PG 事务
                               └── 核对结果后写图
```

配置 `database.dsn` 时连接 PG，并在 HTTP 服务启动前初始化图客户端和 Memory/Channel 的 id 索引。图初始化失败退出，不启动一个悄悄漏写图的 PG-only 服务。未配置 PG 时保留无数据库的 HTTP 骨架模式，不连接图。关闭时释放客户端与 PG 连接。

组合根为 `cmd/icarus-mem/main.go`；PG 提交、图写时机、错误反馈及文件补偿仍由 `internal/app/{create,update,delete}/service/` 对应对象负责。三个 CRUD 共同调用 `internal/app/util/write.go` 的 `WriteMemoryNodes`、`WriteChannelNodes`、`WriteLinkEdges`，每个函数只保留一份。它们复用已有 graphstore CRUD，不管理 PG 事务、不建立统一同步 service、不持有后台状态、不执行网络重试。对象构造器接收 `graphstore.Writer` 和图阶段预算；生产共用一个客户端。

## 3. PG 提交与图写位置

PG-first 的执行顺序：

1. 原有校验、文件协调和 PG 写入。
2. 只有 PG 明确提交成功，才进入图阶段。
3. 通过领域 service 读回本次对象最终状态，构建完整属性。
4. 写目标节点、关系或幂等删除；两边成功才返回原成功响应。
5. 图失败返回 PG 已保存的安全详情，不回滚 PG、文件或 Git，不重放整个 CRUD。

现有四个 PG helper 和五条独立事务均保留：

| PG 生命周期位置 | 图接入位置 |
| --- | --- |
| create/utils/transaction.go 的 WriteCreate | event/rule/entity/knowledge 对象在 helper 成功返回后 |
| 同文件 WriteStandalone | channel/link 对象在 helper 成功返回后 |
| create/service/record.go | records 的自身 Commit 成功后，覆盖显式 link 和自动 membership |
| create/service/record_knowledge.go | 知识 records 的自身 Commit 成功后，位于文档补偿分支之外 |
| update/service/common.go 的 runUpdateTx | 各更新对象、RecordUsage 成功返回后 |
| update/service/knowledge.go 带文件更新 | 自身 Commit 成功后，不回退已提交文件 |
| update/service/lifecycle.go 的 Maintain | 实际更新 Commit 成功后；dry-run 和无变化不写图 |
| delete/service/common.go 的 runDeleteTx | 软删、channel/link 硬删成功返回后 |
| delete/service/memory.go 的 hardDeleteOnce | 外层确认成功后，图错误不进入原 PG/docstore 锁重试循环 |

PG Commit 返回错误仍是 unknown，不读回改判、不重试 Commit、不写图。写后 PG 读取使用普通连接，不复用已结束的 tx，不增加行锁，不改变原有 docstore→PG 锁序。

## 4. 模型映射

现有七表定义在 `migrations/0001_init.sql`，持久化模型位于 `internal/domain/*/model.go`。未增加 PG 表或字段。

| PG 对象 | 图表示 |
| --- | --- |
| memory + 对应 event/rule/entity/knowledge 副表 | 一个 `Memory` 节点，沿用 memory.id，不为副表单独建节点 |
| channel | 一个 `Channel` 节点，沿用 channel.id，不是 Memory 的子类 |
| link | 一条有向 `LINK`，沿用 link.id，category 为属性 |

Memory 公共属性：id、kind、status、tier、importance、source_trust、source/source_ref、decay_days、last_used_at、use_count、created_at/updated_at、可选 embedding。

按 kind 合并：

- event：content、time_text、time_range。
- rule：content、condition。
- entity：node_type、entity_type、name、attr_key、attr_value，保留该行真实适用字段。
- knowledge：title、description、tags、document_path/document_revision/content_hash；不读取或保存正文。

Channel 属性：id、name、description、status、created_at、updated_at，不添加记忆的 tier、衰减或计数。

LINK 属性：id、from_kind/from_ref、to_kind/to_ref、category、description、status、source/source_ref、created_at/updated_at。方向与 PG 一致，端点只能是 Memory 或 Channel。

## 5. 读回、编码与幂等

### 5.1 读回

memory/channel/link 新增 `GetBatchAnyStatus`，仅按目标 ID 只读查询，覆盖 active/archived/deleted；不改变原普通 Get/GetBatch 的 active-only 行为。副表复用已有 GetBatch。`util/read.go` 通过当前 db 构造对应单表领域读取服务，不绕过 repository，不在 domain service 内做跨表图编排。各模型的 `GraphProperties()` 仅提供本表字段映射，不读其他表或写图。

图阶段只处理本次目标和 link 所需端点，不扫描全库；逐目标使用小型有界查询，关联边集合不以 100 条截断。PG 中已有但尚未入图的真实端点会补写为完整节点，不生成假端点。

### 5.2 编码

- UUID 为标准字符串，时间由 graphstore 归一为 UTC RFC3339Nano。
- time_range 保留 PG 读回的规范范围文本。
- attr_value 保存 JSON 文本，JSON null 是字符串 `"null"`，与 SQL NULL 区分。
- tags 为字符串数组，embedding 为浮点数组，不改检索路径或建向量索引。
- 整型/浮点沿用 graphstore 规范化；SQL NULL 删除属性。

已有 graphstore 写原语只做两项兼容调整：写客户端参数接收 `Writer` 接口（生产仍为 `*Client`），映射器接受并返回 `map[string]any`。原结构体调用继续支持，未新增 Replace 操作，也未改变 Merge 的增量语义。

### 5.3 写图与删除

`util.WriteMemoryNodes/WriteChannelNodes` 调用现有 `graphstore.MergeNodeWithLabel`。库保持 `SET n += $props` 增量合并语义；业务映射提供所有适用字段，SQL NULL、向量清空以及副表删除后的字段显式传 nil，由库删除旧属性。副表不存在但 memory 存在时，保留真实主表元数据，清除相应副表字段，不删除 memory。这里不是完整属性替换，不会清除投影未列出的任意手工附加图属性。

`util.WriteLinkEdges` 先补齐真实端点，再调用现有 `graphstore.MergeEdge`，以 link.id 为匹配键、以完整适用字段加显式 nil 增量合并边属性。端点匹配、参数校验和结果检查由 graphstore 完成，业务层不拼 Cypher。PG 正常操作禁止修改关系端点，本期不自动修复人为写坏的旧图端点。

图删除复用现有 `graphstore.DeleteNode/DeleteEdge`，util 只把删除时的 `ErrGraphNotFound` 视为幂等成功。节点 detach 删除仅移除目标及附着边，不删除对端；原应用删除事务中收集的关联 link IDs 用于清理，删除后不再依赖已经消失的 PG 行找身份。没有 TTL。

## 6. `/api/domain` 的直接写语义

七类 handler 保留原参数绑定、校验、响应与单表 service 调用，但写入通过构造器注入的 runCreate/runUpdate/runDelete 函数执行。这些普通函数绑定到已有 CRUD 对象的 RunDomain* 方法，domain 不导入 app。

- 创建绑定各对象 CreateService；memory 单表创建绑定 RecordCreateService。
- 更新绑定对应 UpdateService；event/rule/entity/memory 绑定 MemoryUpdateService。
- 删除绑定对应 DeleteService；四种副表和 memory 绑定 MemoryDeleteService。
- 单表 knowledge 操作不触碰 docstore，不要求配置文件存储。

直接批量操作原本允许部分成功，甚至 SQL 已执行后因匹配数量不足返回错误。因此复用 `util/direct.go` 中唯一的 `RunDomainWrite` 函数：

1. 读本次 ID 的前态，失败不执行原写；创建可在原调用后取得生成 ID。
2. 原 nil-tx 写调用执行一次，不额外开启 PG 事务。
3. 读回后态；成功写同步最终状态，失败写只同步能够核对到差异的对象。
4. 无确认变化保留原错误、不写图；部分变化保留原非零 PG 业务码并说明部分落库。
5. 后态读回失败如实报告；原写成功时 PG 仍是 committed，原写错误且无法核对时为 unknown。取消后的有限只读核对不重放原写，也不继续发出取消后的图写。

这不是并发排序或事务提交确认框架；显式 app Commit unknown 不经过这种核对。

单表 memory/channel 硬删除可能留下 PG link。删除编排清除对应图节点和附着边后，检查仍引用目标的 PG link 并返回这些悬空 link IDs，不造幽灵节点、不自动删除 PG 关系、不声称完全同步。

## 7. 网络重试与错误契约

`graphstore.Open` 透传现有 FalkorDB 配置到 go-redis；底层已有命令级重试，CRUD 不再设置尝试循环、退避等待或网络错误分类。

| 配置 | 默认 |
| --- | --- |
| max_retries | 3，重试次数不含首次；0 使用驱动默认，-1 禁用 |
| min_retry_backoff / max_retry_backoff | 10ms / 1s |
| dial_timeout / read_timeout / write_timeout | 均 5s |
| operation_timeout | 每次图阶段 5s，受请求剩余 deadline 约束 |

operation_timeout 只用于派生一次图阶段 deadline，不重跑 PG。参数不保证一定用满尝试次数；服务端查询超时也不等同于底层必定重试的网络超时。底层重放可能发生在“命令已执行但回复丢失”之后，所以业务图写必须幂等。

沿用 HTTP 200 和 code/message/data/error?。PG 提交前原 DTO 与错误码不改义。`internal/apperr.WriteResultDetails` 表示提交后的结果，包含 stage/outcome、pg_outcome、graph_outcome、memory_ids/channel_ids/link_ids 和 suggestion；Cause 不序列化。

- PG committed、图错误：900005，提示已保存、不要重复提交，图结果保守标 unknown。
- domain 部分成功：保留 PG 非零业务码，pg_outcome=partial，图结果 synced 或 unknown。
- PG 成功但后态未读回：verify_pg、PG committed、图 not_applied。
- 直接写失败且后态未知：PG unknown，不把未确认状态写图。

知识创建、知识 records、换文件、知识硬删的图错误发生在原事务与补偿判断之后，不回滚文件或 Git。

## 8. 不做的内容与验证状态

- 不改 read/search、PG BFS、召回、评分或 docstore 正文管理；没有业务图查询切换。
- 不做历史导入、修复脚本、启动回填、后台持续重试、自动对账或新基础设施。
- 既有 PG 历史数据不会自动完整入图；图写失败后可能持续不一致，需要后续人工处理。本期不承诺跨库原子性、自动最终一致或多实例乱序保护。

当前离线验证覆盖领域不限状态读取、CRUD 提交顺序、主副表最终投影、Merge 显式 nil 清字段、图失败不重做 PG、maintain dry-run、domain 部分成功、副表删除和悬空关系反馈，以及原有应用测试。业务测试归入对应对象的测试文件，共用替身位于各包 common_test.go。独立 retry_config_test.go 已删除；配置读取断言在 config_test.go，客户端参数透传及 context deadline 断言复用 client_test.go 的既有本地 TCP 测试，不再单独模拟驱动重试算法。

已运行 `go test -count=1 -race ./...`、`go vet ./...`、`go build ./...`；最终结果见 plan 验证记录。原版本的在线联调使用独立 `icarus_mem_console_20261208` 数据库和图，覆盖普通/混合 CRUD、知识正文替换、usage/maintain、检索和关键 PG/图状态核对；这些结果不冒充最近修正版的在线验收。本次去重不重启服务，不执行历史导入或清图。
