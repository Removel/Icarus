# FalkorDB 图存储封装实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 `apps/icarus-mem/internal/platform/graphstore` 中封装 FalkorDB 官方 Go 客户端（`falkordb-go/v2`），提供连接生命周期管理、防注入与防 panic 参数编解码、包级泛型节点/关系 CRUD 与图遍历函数，并统一接入 `internal/apperr` 错误映射。

**Architecture:** 采用“薄 `Client` + 包级泛型函数”设计。`Client` 通过窄 `executor` 接口包装 `redis.UniversalClient` 与 `falkordb.QueryResultNew`，使调用方 `context.Context` 的取消与超时真正生效；编解码层在进入 `falkordb.BuildParamsHeader` 前统一将 `uuid.UUID`、`time.Time`、`int32`/`float32`、指针等转换为驱动白名单类型；节点与关系 CRUD 通过参数化 Cypher 与 `graph`/`json` struct tag 完成双向映射，局部更新显式使用 `fields map[string]any`。

**Tech Stack:** Go `1.27.4`、`github.com/FalkorDB/falkordb-go/v2 v2.2.1`、`github.com/redis/go-redis/v9 v9.23.0`、`github.com/google/uuid v1.6.0`、`internal/apperr`。

**Spec:** [FalkorDB 图存储封装架构设计](./arch.md)

## Global Constraints

- 所有代码只使用 Go 标准库与 `apps/icarus-mem/go.mod` 已有依赖，不引入新外部模块。
- 所有单元测试必须纯离线运行（不依赖在线 FalkorDB 容器），并通过 `go test -race ./...` 与 `git diff --check`。
- `internal/platform/graphstore` 保持业务无关，不得导入 `internal/domain/*`、`internal/app/*`、`gin` 或 `internal/response`，仅依赖 `internal/apperr`、`internal/platform/config` 及基础标准库/驱动包。
- 不得暴露连接地址、密码、Cypher 原文或底层驱动错误信息到对外安全消息中；`Cause` 保留原始错误链。
- 严格遵循 `AGENTS.md`：未经用户明确要求，不得自行执行 git commit / push。

## Review Focus

1. **驱动 `ToString` panic 防护**：传入 `uuid.UUID`、`time.Time`、`int32`/`float32`、指针、`NaN`/`Inf`、NUL 字符、越界 `uint64` 或嵌套非标量 struct 时，必须在进入驱动前被标准化或拒绝为参数错误，绝不触发 `falkordb.ToString` panic（Task 3 覆盖）。
2. **`context.Context` 取消与超时透传**：`Client.Exec`/`Read` 必须检查 `ctx.Err()`、向 `Conn.Do` 传递 `ctx` 并在存在 `ctx.Deadline()` 时附带 `timeout <ms>`，且返回 `context.Canceled`/`DeadlineExceeded`（`900003`）（Task 2 覆盖）。
3. **Cypher 标识符注入与缺省 Label 防护**：传入含空格、分号、括号等非法字符的 Label、RelType、属性名，或结构体未实现 `GraphNoder` 且未显式传 Label 时，必须拒绝执行并返回 `ErrInvalidGraphIdentifier`（`100001`）（Task 3 / Task 4 覆盖）。
4. **建边端点缺失不可静默成功**：`CreateEdge` / `MergeEdge` / `MergeEdges` 在起点或终点不存在时，不能把 Cypher `MATCH` 返回 0 行当作成功，必须检测并明确返回 `ErrGraphNotFound`（Task 5 覆盖）。
5. **局部更新零值/删属性与空更新防护**：`UpdateNode` / `UpdateEdge` 传入空 `fields` 必须返回参数错误；传入 `0`/`false`/`""`/`nil` 时必须保留零值与 `null` 删属性语义；目标不存在时返回 `ErrGraphNotFound`（Task 4 / Task 5 覆盖）。

---

### Task 1: 扩展 `internal/apperr` 与 `internal/response` 图存储业务码与哨兵错误

**Files:**
- Modify: `apps/icarus-mem/internal/apperr/apperr.go`
- Modify: `apps/icarus-mem/internal/apperr/apperr_test.go`
- Modify: `apps/icarus-mem/internal/response/response.go`
- Modify: `apps/icarus-mem/internal/response/response_test.go`

**Interfaces:**
- Produces in `internal/apperr`:
  - `const CodeGraphStoreError = 900005`
  - `var ErrGraphStore`, `ErrGraphNotFound`, `ErrGraphConflict`, `ErrInvalidGraphIdentifier`
  - `Resolve(err error, notFoundCode int) (code int, message string, details any, internal bool)` 支持映射上述错误
- Produces in `internal/response`:
  - `const CodeGraphStoreError = apperr.CodeGraphStoreError`

- [ ] **Step 1: 在 `apperr_test.go` 与 `response_test.go` 编写失败测试**

在 `TestResolveSentinels` 和 `TestResolveSafeDefaultMessages` 补充 `ErrGraphStore`（`900005`, `"关系查询服务异常"`, `internal=true`）、`ErrGraphNotFound`（使用传入 `notFoundCode`, `"资源不存在"`, `internal=false`）、`ErrGraphConflict`（`100005`, `"资源冲突"`, `internal=false`）、`ErrInvalidGraphIdentifier`（`100001`, `"参数错误"`, `internal=false`）及 `CodeGraphStoreError` 用例；在 `response_test.go` 增加 `CodeGraphStoreError` 与 `ErrGraphStore` 渲染测试。

- [ ] **Step 2: 运行测试确认按预期失败**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test ./internal/apperr ./internal/response`
Expected: FAIL（`CodeGraphStoreError` / `ErrGraphStore` 等未定义）。

- [ ] **Step 3: 实现 `internal/apperr/apperr.go` 与 `internal/response/response.go` 扩展**

在 `apperr.go` 新增 `CodeGraphStoreError = 900005` 及 4 个图存储哨兵错误，更新 `Resolve` 的 `internal` 判断（包含 `CodeGraphStoreError`）与 `switch` 分支、`defaultMessage`；在 `response.go` 补充 `CodeGraphStoreError = apperr.CodeGraphStoreError`。

- [ ] **Step 4: 运行测试确认通过**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test -race ./internal/apperr ./internal/response`
Expected: PASS。

---

### Task 2: 实现 `Client`、连接生命周期、`ctx` 透传、标识符校验与参数标准化

**Files:**
- Create: `apps/icarus-mem/internal/platform/graphstore/client.go`
- Create: `apps/icarus-mem/internal/platform/graphstore/cypher.go`
- Test: `apps/icarus-mem/internal/platform/graphstore/client_test.go`

**Interfaces:**
- Consumes: `config.FalkorDB`, `apperr.{CodeGraphStoreError, CodeServiceUnavailable, ErrGraphStore, ErrGraphConflict, ErrGraphNotFound, ErrInvalidGraphIdentifier, New}`
- Produces in `internal/platform/graphstore`:
  - `type Option func(*Client)`
  - `func WithDefaultTimeout(d time.Duration) Option`
  - `func Open(ctx context.Context, cfg config.FalkorDB, opts ...Option) (*Client, error)`
  - `func (c *Client) Ping(ctx context.Context) error`
  - `func (c *Client) Close() error`
  - `func (c *Client) GraphName() string`
  - `func (c *Client) Exec(ctx context.Context, cypher string, params map[string]any) (*falkordb.QueryResult, error)`
  - `func (c *Client) Read(ctx context.Context, cypher string, params map[string]any) (*falkordb.QueryResult, error)`
  - `func (c *Client) EnsureIndex(ctx context.Context, label, prop string) error`
  - `func (c *Client) EnsureUniqueConstraint(ctx context.Context, label, prop string) error`
  - `func ValidateIdentifier(ident string) error`
  - `func NormalizeValue(value any) (any, error)`
  - `func NormalizeParams(params map[string]any) (map[string]any, error)`
  - 包内复用辅助：`newClientWithExecutor(graphName string, exec executor, opts ...Option) *Client`、`classifyError(err error) error`、`ensureClient(c *Client) error`

- [ ] **Step 1: 在 `client_test.go` 编写失败测试**

覆盖以下测试函数：
- `TestOpenValidationAndPingFailureClosesConn`：空 `Address`/`Graph` 返回 `100001`；`Ping` 失败时关闭底层连接并返回 `900005`（不泄露地址与密码）。
- `TestClientNilAndContextTimeout`：`(*Client)(nil)` 调用 `Ping`/`Exec`/`Read` 返回 `900002`；已取消 `ctx` 返回 `900003`；带 `Deadline` 的 `ctx` 在底层命令参数中附带 `"timeout", <ms>`，且将 `ctx` 传至执行器。
- `TestClientExecReadAndErrorClassification`：`Exec` 走 `GRAPH.QUERY`、`Read` 走 `GRAPH.RO_QUERY`；识别 `unique`/`already exists` 错误映射为 `ErrGraphConflict`（`100005`），底层网络/服务端错误映射为 `ErrGraphStore`（`900005`），且安全消息不包含 Cypher 或地址。
- `TestEnsureIndexAndConstraintValidation`：合法 `label`/`prop` 生成对应 Cypher / 约束命令，非法标识符被拦截返回 `ErrInvalidGraphIdentifier`（`100001`）。
- `TestValidateIdentifier`：合法标识符（`Memory`, `LINK_TO`, `_id_1`）放行；空串、数字开头、含空格/引号/分号/括号/`$param` 返回 `ErrInvalidGraphIdentifier`。
- `TestNormalizeValuePreventsDriverPanic`：验证 `uuid.UUID` -> 字符串、`time.Time` -> UTC RFC3339Nano、`int32`/`uint16`/`float32` -> `int64`/`float64`、`*string`/`nil` 指针处理、`[]uuid.UUID`/`[]int32` 切片转换；验证 `NaN`/`Inf`、含 NUL 字符的字符串、越界 `uint64`、嵌套自定义 struct 均返回明确错误，且将转换后的 map 送入 `falkordb.BuildParamsHeader` 时**绝不 panic**。

- [ ] **Step 2: 运行测试确认失败**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test ./internal/platform/graphstore`
Expected: FAIL（包不存在或符号未定义）。

- [ ] **Step 3: 实现 `internal/platform/graphstore/cypher.go` 与 `client.go`**

在 `cypher.go` 实现 `ValidateIdentifier`、`NormalizeValue`、`NormalizeParams`；在 `client.go` 实现窄 `executor` 接口（含 `Do(ctx context.Context, args ...any) (any, error)`、`Ping(ctx context.Context) error`、`Close() error` 及 `ParseResult(raw any) (*falkordb.QueryResult, error)`），默认实现包装 `redis.UniversalClient` 与 `falkordb.FalkorDB`，在 `Exec`/`Read` 中统一调用 `NormalizeParams` 后再交由 `falkordb.BuildParamsHeader` 构造命令并执行。

- [ ] **Step 4: 运行测试确认通过**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test -race ./internal/platform/graphstore`
Expected: PASS。

---

### Task 3: 实现结构体反射与 Tag/接口双向映射

**Files:**
- Create: `apps/icarus-mem/internal/platform/graphstore/mapper.go`
- Test: `apps/icarus-mem/internal/platform/graphstore/mapper_test.go`

**Interfaces:**
- Consumes: `ValidateIdentifier`, `NormalizeValue`, `apperr.ErrInvalidGraphIdentifier`, `apperr.ErrGraphStore`, `gorm.ErrInvalidData`
- Produces in `internal/platform/graphstore`:
  - `type GraphNoder interface { GraphLabel() string }`
  - 包内函数：`resolveNodeLabel[T any](explicit string) (string, error)`、`encodeNodeProps[T any](item T, requireID bool) (idProp string, idVal any, props map[string]any, err error)`、`encodePropsOnly[T any](item T) (map[string]any, error)`、`decodeNode[T any](node *falkordb.Node) (T, error)`、`decodeEdge[T any](edge *falkordb.Edge) (T, error)`、`decodePropsMap[T any](props map[string]any) (T, error)`

- [ ] **Step 1: 在 `mapper_test.go` 编写失败测试**

覆盖以下测试：
- `TestEncodeDecodeNodeRoundTrip`：包含 `graph:"<name>,id"`、`json` 回退、`graph:"-"`、`omitempty`、`uuid.UUID`、`time.Time`、`*string`、`int32`、`float64`、`[]string` 的结构体双向编码与从 `*falkordb.Node` 解码；包含多个 `,id` 字段或 `uuid.Nil` 作主键时报错；未实现 `GraphNoder` 且未传 label 时报错。
- `TestDecodeEdgeRoundTrip`：验证 `*falkordb.Edge`（含 `uuid.UUID`、`time.Time`、可选指针属性）解码为结构体 `T`，类型不兼容时返回可定位的安全错误而非 panic。

- [ ] **Step 2: 运行测试确认失败**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test ./internal/platform/graphstore`
Expected: FAIL。

- [ ] **Step 3: 实现 `internal/platform/graphstore/mapper.go`**

实现结构体字段元信息缓存（`sync.Map`）、`GraphNoder` 标签解析以及 `Node`/`Edge` 属性双向映射（编码调用 `NormalizeValue` 保证标量合规，解码支持 `uuid.UUID`、`time.Time`、数值、布尔、切片及指针字段）。

- [ ] **Step 4: 运行测试确认通过**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test -race ./internal/platform/graphstore`
Expected: PASS。

---

### Task 4: 实现包级泛型节点 CRUD（单条、批量、条件查询、局部更新、删除）

**Files:**
- Create: `apps/icarus-mem/internal/platform/graphstore/node.go`
- Test: `apps/icarus-mem/internal/platform/graphstore/node_test.go`

**Interfaces:**
- Consumes: `Client`, `GraphNoder`, `ValidateIdentifier`, `NormalizeParams`, `encodeNodeProps`, `decodeNode`, `apperr.{ErrGraphNotFound, ErrInvalidGraphIdentifier}`
- Produces in `internal/platform/graphstore`:
  - `func CreateNode[T any](ctx context.Context, c *Client, item T) (T, error)`
  - `func CreateNodeWithLabel[T any](ctx context.Context, c *Client, label string, item T) (T, error)`
  - `func MergeNode[T any](ctx context.Context, c *Client, item T) (T, error)`
  - `func MergeNodeWithLabel[T any](ctx context.Context, c *Client, label string, item T) (T, error)`
  - `func MergeNodes[T any](ctx context.Context, c *Client, items []T) ([]T, error)`
  - `func MergeNodesWithLabel[T any](ctx context.Context, c *Client, label string, items []T) ([]T, error)`
  - `func GetNode[T any](ctx context.Context, c *Client, id any) (T, error)`
  - `func GetNodeWithLabel[T any](ctx context.Context, c *Client, label string, id any) (T, error)`
  - `func FindNodes[T any](ctx context.Context, c *Client, filter map[string]any, limit int) ([]T, error)`
  - `func FindNodesWithLabel[T any](ctx context.Context, c *Client, label string, filter map[string]any, limit int) ([]T, error)`
  - `func UpdateNode(ctx context.Context, c *Client, label string, id any, fields map[string]any) error`
  - `func DeleteNode(ctx context.Context, c *Client, label string, id any, detach bool) error`

- [ ] **Step 1: 在 `node_test.go` 编写失败测试**

覆盖以下测试：
- `TestCreateAndMergeNode`：验证生成的参数化 `CREATE (n:Label $props) RETURN n` 与 `MERGE (n:Label {id: $id}) SET n += $props RETURN n` 及返回结构体解码；未实现 `GraphNoder` 走 `WithLabel` 成功，未传 label 报错 `100001`。
- `TestMergeNodesBatchGuards`：空切片、`>100` 条均拒绝返回 `100001`；合法批量生成 `UNWIND $items AS row MERGE ...` 并返回解码切片。
- `TestGetAndFindNodes`：`GetNode` 走只读查询，0 行返回 `ErrGraphNotFound`（`100004`）；`FindNodes` 为空结果返回非 nil 空切片 `[]T{}`，校验 `filter` 属性键防注入和默认/上限 `limit`。
- `TestUpdateAndDeleteNode`：`UpdateNode` 拒绝空 `fields`、拒绝更新空/非法键名，保留 `0`/`false`/`""`/`nil` 语义，未命中返回 `ErrGraphNotFound`；`DeleteNode` 分别验证 `DELETE n` 与 `DETACH DELETE n` 及未命中返回 `ErrGraphNotFound`。

- [ ] **Step 2: 运行测试确认失败**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test ./internal/platform/graphstore`
Expected: FAIL。

- [ ] **Step 3: 实现 `internal/platform/graphstore/node.go`**

按上述接口签名实现全部节点单条/批量/检索/更新/删除泛型与非泛型函数，复用 `Read`（查询）与 `Exec`（写操作）以及 `QueryResult` 解析。

- [ ] **Step 4: 运行测试确认通过**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test -race ./internal/platform/graphstore`
Expected: PASS。

---

### Task 5: 实现包级泛型关系 CRUD、邻接遍历与自定义查询扫描

**Files:**
- Create: `apps/icarus-mem/internal/platform/graphstore/edge.go`
- Create: `apps/icarus-mem/internal/platform/graphstore/query.go`
- Test: `apps/icarus-mem/internal/platform/graphstore/edge_query_test.go`
- Modify: `apps/icarus-mem/go.mod`（通过 `go mod tidy` 将 `falkordb-go/v2` 与 `go-redis/v9` 升为直接依赖）

**Interfaces:**
- Consumes: `Client`, `ValidateIdentifier`, `NormalizeValue`, `NormalizeParams`, `encodePropsOnly`, `decodeNode`, `decodeEdge`, `apperr.ErrGraphNotFound`
- Produces in `internal/platform/graphstore`:
  - `type NodeRef struct { Label string; IDProp string; ID any }`
  - `type Direction string` (`DirectionOut = "out"`, `DirectionIn = "in"`, `DirectionBoth = "both"`)
  - `type EdgeInput[T any] struct { From NodeRef; To NodeRef; Props T }`
  - `type Neighbor[T any] struct { Node T; RelType string; Direction Direction; EdgeProps map[string]any }`
  - `func CreateEdge[T any](ctx context.Context, c *Client, from, to NodeRef, relType string, item T) (T, error)`
  - `func MergeEdge[T any](ctx context.Context, c *Client, from, to NodeRef, relType string, matchKey string, item T) (T, error)`
  - `func MergeEdges[T any](ctx context.Context, c *Client, relType string, matchKey string, items []EdgeInput[T]) error`
  - `func GetEdge[T any](ctx context.Context, c *Client, relType string, idProp string, edgeID any) (T, error)`
  - `func UpdateEdge(ctx context.Context, c *Client, relType string, idProp string, edgeID any, fields map[string]any) error`
  - `func DeleteEdge(ctx context.Context, c *Client, from, to NodeRef, relType string, idProp string, edgeID any) error`
  - `func Neighbors[T any](ctx context.Context, c *Client, start NodeRef, relType string, dir Direction, targetLabel string, limit int) ([]Neighbor[T], error)`
  - `func QueryRows[T any](ctx context.Context, c *Client, readOnly bool, cypher string, params map[string]any, scan func(*falkordb.Record) (T, error)) ([]T, error)`

- [ ] **Step 1: 在 `edge_query_test.go` 编写失败测试**

覆盖以下测试：
- `TestCreateAndMergeEdgeAndMissingEndpoints`：验证建边 Cypher 及返回解码；当起点或终点不匹配（`MATCH` 返回 0 行）时必须明确返回 `ErrGraphNotFound`（`100004`）；`matchKey` 非法或属性缺失时返回参数错误。
- `TestMergeEdgesBatch`：空切片与 `>100` 条拒绝；`UNWIND` 批量建边中若匹配建边总数 `< len(items)` 时返回 `ErrGraphNotFound`。
- `TestGetUpdateDeleteEdge`：`GetEdge` 走只读查询，0 行返回 `ErrGraphNotFound`；`UpdateEdge` 拒绝空 `fields`、支持零值/`nil` 属性，0 行返回 `ErrGraphNotFound`；`DeleteEdge` 支持按 `edgeID` 或按 `(from, to, relType)` 删除，未命中返回 `ErrGraphNotFound`。
- `TestNeighborsAndQueryRows`：分别测试 `DirectionOut`/`DirectionIn`/`DirectionBoth`、可选 `relType` 与 `targetLabel` 过滤、结果包含解码后的目标节点与关系属性；测试 `QueryRows` 读/写模式切换、空 `scan` 报错、多行扫描结果返回。

- [ ] **Step 2: 运行测试确认失败**

Run: `cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem && go test ./internal/platform/graphstore`
Expected: FAIL。

- [ ] **Step 3: 实现 `edge.go` 与 `query.go`**

实现所有关系 CRUD 与遍历/扫描函数（注意 `NodeRef` 校验 `Label`、`IDProp` 默认 `"id"` 且不能为 `nil`/`uuid.Nil`）。注意在 `MergeEdges` 中比较返回的计数与 `len(items)` 以捕获端点缺失（当不同 `From.Label` / `To.Label` 混用时按同构 `(From.Label, From.IDProp, To.Label, To.IDProp)` 分组或校验一致）。

- [ ] **Step 4: 整理依赖并运行全量离线测试与检查**

Run:
```bash
cd /home/removel-ubuntu/projects/Icarus/apps/icarus-mem
go mod tidy
go test -race ./...
go build -o /tmp/icarus-mem-check ./cmd/icarus-mem && rm -f /tmp/icarus-mem-check
git diff --check
```
Expected: `go test -race ./...` 全部包通过，`go build` 成功，无 `git diff --check` 异常。
