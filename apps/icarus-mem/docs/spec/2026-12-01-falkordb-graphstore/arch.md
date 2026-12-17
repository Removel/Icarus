# FalkorDB 图存储封装架构设计（`internal/platform/graphstore`）

## 1. 定位与现状基线

### 1.1 目标
为 `apps/icarus-mem` 提供一个业务无关的 FalkorDB 图存储基础设施封装，使上层应用编排（如后续 `link`、`channel`、记忆关系检索与缓存同步）可以直接通过 Go 泛型函数传入结构体完成节点和关系的 CRUD 与图遍历，并在失败时拿到对齐 `ERROR_CODES.md` 的结构化业务错误。

### 1.2 现状证据与驱动实测限制
- `apps/icarus-mem/go.mod`：已引入 `github.com/FalkorDB/falkordb-go/v2 v2.2.1` 与 `github.com/redis/go-redis/v9 v9.23.0`，尚无业务代码引用。
- `apps/icarus-mem/internal/platform/config/config.go`：已定义 `FalkorDB` 配置结构体（`Address`、`Username`、`Password`、`Graph`，默认 `127.0.0.1:16379`、`icarus_mem`），当前未建立连接。
- `apps/icarus-mem/ERROR_CODES.md` 与 `internal/apperr/apperr.go`：已预留 `900005 GraphStoreError`（“关系查询服务异常”），但 `apperr.go` 与 `response.go` 尚未定义 `CodeGraphStoreError` 及图存储相关哨兵错误。
- 通过检查 `falkordb-go/v2@v2.2.1` 源码（`falkordb.go`、`graph.go`、`utils.go`），确认必须由封装层兜底的三个底层限制：
  1. **`Graph.Query` / `ROQuery` 忽略调用方上下文**：`graph.go` 内部固定使用包级 `context.Background()` 调用 `g.Conn.Do(ctx, ...)`，无法响应外部请求的超时或取消；需要改用驱动公开的 `falkordb.BuildParamsHeader` + `Conn.Do(ctx, ...)` + `falkordb.QueryResultNew`（或等价执行器），使 `ctx` 真正生效。
  2. **`falkordb.ToString` 对非枚举类型会 `panic`**：`utils.go` 仅处理 `nil`、`string`、`int`、`int64`、`float64`、`bool`、`[]string`、`[]interface{}`、`map[string]interface{}`，传入 `uuid.UUID`、`time.Time`、`int32`、`float32` 或指针时会直接 `panic`。封装层必须在送入驱动前完成全量参数规范化。
  3. **`FalkorDBNew` 不自动连通校验且无 `Close()`**：需在 `Open` 中主动 `Ping(ctx)`（失败时关闭底层 `Conn` 防止泄漏），并显式提供 `Close()`。

---

## 2. 方案取舍（Approaches）

| 方案 | 做法 | 权衡与结论 |
| --- | --- | --- |
| **方案 A：薄 `Client` + 包级泛型函数（采用）** | `Client` 管连接、超时、标识符安全校验、`apperr` 错误映射与底层 Cypher 执行；对外暴露包级泛型 CRUD/查询函数，通过 struct tag 与可选接口完成结构体到节点/边属性的双向映射；局部更新显式传入 `fields map[string]any`。 | **采用**。规避 Go 方法不支持独立类型参数的语言限制；编排层注入单个 `*Client` 即可直接调用泛型函数操作任意图节点和边，同时用 `fields map` 避免结构体零值覆盖问题。 |
| 方案 B：泛型 Store 对象（`NodeStore[T]` / `EdgeStore[T]`） | 每类节点或关系预先构造并注入泛型 Repository 对象，再调用对象方法。 | **淘汰**。每增加一种图节点或关系都要新实例化和注入对象，不如“传参即用”直接；跨多 Label 遍历时仍要绕回 `Client`。 |
| 方案 C：显式 Spec 写入 + 泛型读取解码 | 写操作仅接受 `NodeSpec{Label, ID, Props map[string]any}`，只在查询返回时做泛型解码。 | **淘汰**。每次写图都要手工组装 map，无法满足上层通过泛型结构直接快速编排写操作的诉求。 |

---

## 3. 模块结构与依赖方向

```text
apps/icarus-mem/
  ├── internal/apperr/apperr.go          (补充 CodeGraphStoreError=900005 与图存储哨兵错误映射)
  ├── internal/response/response.go      (转发 CodeGraphStoreError 常量)
  └── internal/platform/graphstore/
        ├── client.go                    (Client、Open/Ping/Close、ctx 超时控制、executor 抽象、错误转换)
        ├── cypher.go                    (Cypher 标识符校验、标量/属性编码标准化、节点/边结果解码)
        ├── mapper.go                    (基于 reflect + graph/json tag 的结构体编解码与元数据提取)
        ├── node.go                      (CreateNode/MergeNode/MergeNodes/GetNode/FindNodes/UpdateNode/DeleteNode)
        ├── edge.go                      (CreateEdge/MergeEdge/MergeEdges/GetEdge/UpdateEdge/DeleteEdge)
        └── query.go                     (Neighbors 邻接遍历、QueryRows 自定义泛型查询)
```

### 关键边界约束
1. **业务无关**：`graphstore` 不导入任何 `internal/domain/*` 或 `internal/app/*` 包，不硬编码 `Memory`、`Channel`、`Link` 等领域 Label。
2. **错误隔离**：`graphstore` 仅依赖 `internal/apperr`（不依赖 `gin` 或 `internal/response`）。所有内部诊断细节（连接地址、密码、Cypher 原文、底层驱动错误）保留在 `Cause` 链中，不直接拼入面向调用方的 `Message`。
3. **可测性**：`Client` 内部通过窄 `executor` 接口执行命令（生产默认包装 `redis.UniversalClient` + `*falkordb.Graph`），允许离线单元测试使用轻量假实现验证生成的 Cypher、参数标准化、错误映射与结果解码；同时保留面向真实 FalkorDB 的可选集成冒烟测试。

---

## 4. 接口与核心机制设计

### 4.1 连接与客户端（`client.go`）
- `Open(ctx context.Context, cfg config.FalkorDB, opts ...Option) (*Client, error)`：
  - 校验 `cfg.Address` 与 `cfg.Graph` 非空；
  - 构造 `*falkordb.FalkorDB`（透传 `Username`、`Password`、默认读写超时）；
  - 执行 `Ping(ctx)`，失败则关闭 `Conn` 并映射为 `*apperr.Error`；
  - 支持 `WithDefaultTimeout(d time.Duration)` 等选项。
- `Ping(ctx context.Context) error`：执行轻量只读检查（`GRAPH.RO_QUERY ... "RETURN 1"` 或 `Conn.Ping(ctx)`，优先确认图命令可用）。
- `Close() error`：安全关闭底层 `redis.UniversalClient`。
- `Exec(ctx context.Context, cypher string, params map[string]any) (*falkordb.QueryResult, error)`：执行写 Cypher（`GRAPH.QUERY`）。
- `Read(ctx context.Context, cypher string, params map[string]any) (*falkordb.QueryResult, error)`：执行只读 Cypher（`GRAPH.RO_QUERY`）。
- `EnsureIndex(ctx context.Context, label, prop string) error` 与 `EnsureUniqueConstraint(ctx context.Context, label, prop string) error`：为后续初始化/迁移准备索引或约束能力。
- **上下文与超时传递**：若 `ctx` 未取消且存在 `Deadline`，换算剩余毫秒写入命令 `timeout <ms>`；同时通过 `Conn.Do(ctx, ...)` 执行，使 `ctx` 取消立即生效。

### 4.2 结构体元数据与安全编解码（`mapper.go`、`cypher.go`）
- **Label 解析规则**：
  - 节点结构体实现可选接口 `type GraphNoder interface { GraphLabel() string }` 时自动获取 Label；
  - 若结构体未实现该接口，支持带显式 `label` 参数的 `*WithLabel` 入口，或使用未实现时的明确参数校验失败错误（避免静默猜测类型名引起重构风险）。
- **Tag 与主属性约定**：
  - 优先读取 `graph` tag，未配置时回退 `json` tag，再回退字段名；
  - 支持 `graph:"-"` 忽略、`omitempty` 省略零值、`graph:"<name>,id"` 显式标记主属性（若未标记 `,id`，默认查找名为 `id` 的属性）；
  - 同一结构体中不允许声明多个 `,id` 字段。
- **类型双向映射**：
  - **编码（Go -> FalkorDB 参数）**：
    - `uuid.UUID` -> 标准 UUID 字符串（零值 `uuid.Nil` 若非 `omitempty` 或作主键时拒绝）；
    - `time.Time` -> UTC `time.RFC3339Nano` 字符串；
    - 指针解引用：`nil` 转为 `nil`，非空解引用递归标准化；
    - `int` / `int8..64` / `uint8..32` -> `int64`（`uint64` 越界拒绝）；`float32` / `float64` -> `float64`（拒绝 `NaN`/`Inf`）；
    - 切片转为 `[]string` 或 `[]any`；禁止含 NUL 字符的字符串；禁止非标量嵌套 struct（防止触发 `falkordb.ToString` panic）。
  - **解码（FalkorDB `*falkordb.Node` / `*falkordb.Edge` -> Go 结构体 `T`）**：
    - 基于目标结构体字段类型将 `Properties` map 反向解析回 `string`、数值类型、`bool`、`uuid.UUID`、`time.Time`、切片及对应指针类型；
    - 同时支持在结果读取后附带节点/边属性，忽略未匹配字段或显式按类型错误返回 `apperr.ErrGraphStore`。
- **Cypher 注入防护**：
  - 所有 Label、关系类型（RelType）、属性名在拼接进 Cypher 前必须通过正则 `^[A-Za-z_][A-Za-z0-9_]*$`；不合法时直接返回 `ErrInvalidGraphIdentifier`（映射 `100001`）。
  - 所有属性值、ID、过滤条件值全部通过 `$params` 传递，绝不做字符串拼接。

### 4.3 泛型 CRUD 与图遍历原语

#### 节点操作（`node.go`）
- `CreateNode[T any](ctx context.Context, c *Client, item T) (T, error)`
- `CreateNodeWithLabel[T any](ctx context.Context, c *Client, label string, item T) (T, error)`
- `MergeNode[T any](ctx context.Context, c *Client, item T) (T, error)` / `MergeNodeWithLabel[T any](...)`：按主属性 `MERGE (n:Label {id: $id}) SET n += $props RETURN n`
- `MergeNodes[T any](ctx context.Context, c *Client, items []T) ([]T, error)` / `MergeNodesWithLabel[T any](...)`：校验非空与单批上限（100），通过 `UNWIND $items AS row MERGE ...` 批量幂等写入
- `GetNode[T any](ctx context.Context, c *Client, id any) (T, error)` / `GetNodeWithLabel[T any](ctx, c, label, id)`：未命中时返回 `ErrGraphNotFound`
- `FindNodes[T any](ctx context.Context, c *Client, filter map[string]any, limit int) ([]T, error)` / `FindNodesWithLabel[T any](...)`
- `UpdateNode(ctx context.Context, c *Client, label string, id any, fields map[string]any) error` / `UpdateNodeRef(ctx context.Context, c *Client, ref NodeRef, fields map[string]any) error`：局部属性更新（保留显式零值；`fields[k] == nil` 在 Cypher 中按 `SET n += $props` 处理删除该属性；`UpdateNodeRef` 支持非 `"id"` 的自定义主键属性名；若目标节点不存在返回 `ErrGraphNotFound`）
- `DeleteNode(ctx context.Context, c *Client, label string, id any, detach bool) error` / `DeleteNodeRef(ctx context.Context, c *Client, ref NodeRef, detach bool) error`：支持普通 `DELETE` 与 `DETACH DELETE`（支持通过 `NodeRef` 指定自定义主键属性名），未命中返回 `ErrGraphNotFound`

#### 关系操作（`edge.go`）
- 统一节点引用与方向类型：
  - `type NodeRef struct { Label string; IDProp string; ID any }`（`IDProp` 为空时默认 `"id"`）
  - `type Direction string`：`DirectionOut`、`DirectionIn`、`DirectionBoth`
  - `type EdgeInput[T any] struct { From NodeRef; To NodeRef; Props T }`
- 函数清单：
  - `CreateEdge[T any](ctx context.Context, c *Client, from, to NodeRef, relType string, item T) (T, error)`：先匹配端点并建边，若任意端点不存在返回 `ErrGraphNotFound`（避免静默 `0 rows` 成功假象）
  - `MergeEdge[T any](ctx context.Context, c *Client, from, to NodeRef, relType string, matchKey string, item T) (T, error)`：若 `matchKey` 非空按主属性（如 `id`）`MERGE` 边，否则按 `(from)-[r:RelType]->(to)` 幂等 `MERGE`；端点不存在时返回 `ErrGraphNotFound`
  - `MergeEdges[T any](ctx context.Context, c *Client, relType string, matchKey string, items []EdgeInput[T]) error`：基于 `UNWIND` 批量建边；若校验匹配建边条数与请求一致时发现缺失端点，明确报错
  - `GetEdge[T any](ctx context.Context, c *Client, relType string, idProp string, edgeID any) (T, error)`
  - `UpdateEdge(ctx context.Context, c *Client, relType string, idProp string, edgeID any, fields map[string]any) error`
  - `DeleteEdge(ctx context.Context, c *Client, from, to NodeRef, relType string, idProp string, edgeID any) error`：支持按端点+边类型删除或按边主属性删除，未命中返回 `ErrGraphNotFound`

#### 遍历与自定义查询（`query.go`）
- `type Neighbor[T any] struct { Node T; RelType string; Direction Direction; EdgeProps map[string]any }`
- `Neighbors[T any](ctx context.Context, c *Client, start NodeRef, relType string, dir Direction, targetLabel string, limit int) ([]Neighbor[T], error)`：`relType` 和 `targetLabel` 为空时匹配任意关系或任意目标节点标签
- `QueryRows[T any](ctx context.Context, c *Client, readOnly bool, cypher string, params map[string]any, scan func(*falkordb.Record) (T, error)) ([]T, error)`：自定义 Cypher 扫描入口

### 4.4 错误映射（`internal/apperr` & `internal/response`）
在 `internal/apperr/apperr.go` 新增：
- 业务码常量：`CodeGraphStoreError = 900005`（同步在 `response.go` 导出转发）
- 哨兵错误：
  - `ErrGraphStore` -> `900005`（`"关系查询服务异常"`, `internal = true`）
  - `ErrGraphNotFound` -> `notFoundCode`（`"资源不存在"`, `internal = false`）
  - `ErrGraphConflict` -> `100005`（`"资源冲突"`, `internal = false`）
  - `ErrInvalidGraphIdentifier` -> `100001`（`"参数错误"`, `internal = false`）
- 底层错误分类规则（在 `graphstore` 中转换，不泄露底层地址/密码/Cypher）：
  - `Client == nil` 或未连接：`*apperr.Error{Code: CodeServiceUnavailable, ...}`（`900002`）
  - `context.DeadlineExceeded` / `context.Canceled`（含 `errors.Is`）：直接透传给 `apperr`（映射 `900003`）
  - FalkorDB 唯一约束 / 重复冲突错误（识别 `unique` / `already exists` 等服务端错误文本）：包装 `ErrGraphConflict`
  - 网络断开 / 认证失败 / 未知 Cypher 执行错误：包装 `ErrGraphStore`

---

## 5. 验证策略与非目标

- **验证方式**：
  - `internal/apperr`、`internal/response`：补充 `CodeGraphStoreError` 与图存储哨兵错误映射单测。
  - `internal/platform/graphstore`：使用模拟 `executor` + 构造真实 `*falkordb.QueryResult`（或标准 compact 响应包）完成**100% 离线单元测试**（覆盖 `-race`），验证：
    - `Open` 校验配置、失败时关闭连接、`ctx` 取消与超时转换；
    - 标识符防注入拦截；
    - 参数标准化对 `uuid.UUID`、`time.Time`、`int32`、`float32`、指针、`nil`、非法 `NaN`/NUL 的处理且绝不 panic；
    - `CreateNode`/`MergeNode`/`MergeNodes`/`GetNode`/`FindNodes`/`UpdateNode`/`DeleteNode` 的 Cypher 生成、结果解码、未命中与冲突语义；
    - `CreateEdge`/`MergeEdge`/`MergeEdges`/`GetEdge`/`UpdateEdge`/`DeleteEdge` 与端点不存在报错；
    - `Neighbors` 与 `QueryRows` 遍历和扫描。
- **非目标**：
  - 本次不修改 `cmd/icarus-mem/main.go` 装配或启用 FalkorDB 连接；
  - 本次不实现 `internal/app/create` 下的 `link` 或 `channel` 业务编排用例；
  - 不在没有测试实例的情况下强依赖在线 FalkorDB 容器运行单测。
