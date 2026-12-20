# Icarus 扩展服务：Go SDK 与开发模板 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让外部开发者复制模板或直接嵌入 Go SDK，实现独立部署、工具调用、用户接口和事件上报。

**Architecture:** `sdk/go/service` 封装 Backend HTTP 协议和运行生命周期。独立模块 `templates/service-go` 负责部署配置和业务代码，仓库内通过 `templates/go.work` 联调。

**Tech Stack:** Go 1.27.4、`net/http`、`invopop/jsonschema`、`santhosh-tekuri/jsonschema/v6`；模板使用 `go.yaml.in/yaml/v3` 和 `godotenv`。

**Spec:** [本页 · 已确认设计](#目标与归属)，[外部服务 HTTP 协议](../../../apps/backend/API.md)。

## Global Constraints

- 2026-12-20 设计已确认。基线：`feature` 的 `478fea1` 及工作区的远程工具改动。保护已有改动，不修改核心应用、不提交、不发版。
- SDK 不读配置文件；YAML 不存凭据；不把密钥和内部错误回传给 Agent。只用隔离测试数据。
- 心跳默认 30 秒；工具传输遵守 30 秒和 4 MiB 限制。执行和事件上报均不自动重试。

## Review Focus

- Backend 返回 HTTP 200 但 `code` 缺失或非零，不能误报入队成功。
- 取消时仍有心跳在途，下线后不得再次续期。
- 用户凭据不能调用工具，工具凭据不能访问用户路由。
- 工具操作完成后结果无法编码，不能返回业务失败或重试。
- 模板移出仓库后不能依赖原工作区、原 module 名或仓库内的凭据。

---

## 目标与归属

让开发者复制一个项目、配置自己的服务凭据、注册一个普通 Go 函数，就能让 Agent 发现并调用它。已有 Go 应用可以只引入 SDK，不必更换路由或启动方式。

| 路径 | 交付物 | 由谁维护 |
| --- | --- | --- |
| `sdk/go/` | 独立 Go module `github.com/Removel/Icarus/sdk/go`，公开包 `service` | Icarus 维护协议实现和测试 |
| `templates/service-go/` | 独立 Go module，包含启动入口、配置、可删除的业务示例和接入说明 | 开发者只复制此目录，之后按自己的项目维护 |

模板依赖 SDK，SDK 不导入模板、`apps/` 或 Backend 内部 RPC 包。两者都是面向扩展开发者的交付物，不是核心应用共享的内部包，不放在 `packages/`，也不加入单机 CLI 的构建和启停列表。

## 方案选择

- 纯模板容易复制，但每个服务都要分别更新鉴权、心跳和工具协议。
- **采用轻量 SDK + 独立模板**。通用行为只实现一次，业务入口和配置留在模板，已有服务也可以单独使用 SDK。
- 不做接管应用的完整框架。首版不引入专用插件系统、服务端进程、网络隧道、自动注册或任务审批，也不同时实现其他语言。后续 SDK 遵循同一 HTTP 契约，不依赖 Go 源码。

## 使用方式与配置

1. 部署者在 WebUI 注册服务，按需开放 Agent 控制或用户控制。需要回调时填写 Backend 能访问的服务根地址。网络可达性由部署者保证；监听地址不是注册 URL。
2. 复制 `templates/service-go/`，设置自己的 module 路径和本地包导入。已有项目则直接导入 `github.com/Removel/Icarus/sdk/go/service`。
3. 模板的 `config.go` 读取 `config.yaml`（可用 `-f` 指定路径）与环境变量，构造 SDK 参数。`main.go` 组装业务、处理退出信号。SDK 只接收显式参数，不读取文件或环境变量。
4. 在 `tools/` 注册函数，在 `handlers/` 注册用户路由，在业务需要时从 `events/` 调用事件上报。三种能力独立可选。模板本身提供可运行示例，不再维护第二份启动程序。

| 来源 | 内容 |
| --- | --- |
| `config.example.yaml` → `config.yaml` | `server.host`、`server.port`、`icarus.services_url`、`icarus.events_url`、心跳间隔、请求超时、日志级别及业务非敏感配置。默认监听 `127.0.0.1:9000`，可改为 `0.0.0.0`。 |
| `.env.example` → `.env` 或进程环境 | `ICARUS_SERVICE_KEY` 必填；注册工具需要 `ICARUS_AGENT_KEY`，注册用户接口需要 `ICARUS_USER_KEY`。进程环境优先。其他敏感值也只从环境读取。 |

模板自带 `.gitignore` 排除 `.env` 和 `config.yaml`。示例不含真凭据，YAML 不接受 Key 字段，没有密钥回退值。错误只指出配置项，不打印凭据。服务 ID 和名称由 Backend 从凭据确定，不再本地配置。

## SDK 的行为

对接 [Backend HTTP 契约](../../../apps/backend/API.md) 和 [Agent 远程工具](../../../apps/agent/docs/spec/2026-12-20-remote-tools/arch.md)。服务注册是管理操作，外部服务只使用自己的凭据，不持有 WebUI 或 Agent 的调用方密钥。

### 一份工具定义，两处使用

开发者用 `service.Tool(name, description, fn)` 包装 `func(context.Context, Input) (Output, error)`，再交给 `RegisterTool`。输入为带 JSON 标签的 Go 结构体；从字段、可选性及描述生成自包含的对象 JSON Schema。启动前检查重复名称、缺失描述、无效 Schema 和缺失凭据。注册表启动后只读，心跳和执行共用它，不要求另写工具清单。

- **发现**：服务只向 `POST /services/status` 上报 `capabilities`。Agent 调用 Backend 的 `GET /tools`，无需扩展服务另开目录接口。
- **执行**：Backend 用目标服务的 `agent_key` 请求 `POST /tools/call`，正文为 `id`、`name`、`arguments`。SDK 先校验唯一 Bearer 凭据，再查找工具、按声明校验和解码参数，向业务函数传递请求上下文并保留调用 ID。避免数值经 `float64` 中转。
- **响应**：直接返回 `success`、`output`、`error`，不套 Backend 的 `code/data`。鉴权失败、未知工具、参数错误分别使用 401/403、404、400。遵守后端 30 秒和 4 MiB 的限制，不自动重放调用。

首版采用以下约定，确保声明与实际执行一致：

- 参数用 `json:",omitempty"` 标明可以省略；指针本身不代表可选，也不自动允许 `null`。例如未标记可选的 `*int` 必须传入整数。先按 Schema 校验原始对象，再解码到结构体。
- 业务函数返回错误时，返回 HTTP 200、`success:false`、`output:null`。仅显式指定可公开的业务错误才回传具体文案；其他错误使用通用提示，不把内部错误或部分输出发给 Agent。
- 处理函数 panic、输出编码失败或完整响应超过上限时，操作可能已生效。写入成功响应前检查结果；无法交付时返回 5xx，让 [Agent 按结果未知处理](../../../apps/agent/src/agent_app/plugins/remote_tools/plugin.py)，不伪装成业务失败。

### 生命周期与可选能力

- 独立运行用 `Run(ctx)`。先验证配置并成功监听，再立即上报完整能力，默认每 30 秒刷新。无工具时明确发送 `[]`。纯上报服务无入站路由，不启动 HTTP 监听。
- 嵌入已有应用时提供 `net/http` 处理器和独立心跳入口。已有应用负责监听，在就绪后启动心跳，取消上下文时停止。两种方式共用同一套注册表、鉴权和上下线逻辑。
- 使用 `service_key` 请求 Service Manage 和 Event；业务响应需检查 HTTP 状态和 `code == 0`，不向重定向地址转发密钥。心跳失败记录脱敏错误，下个周期再报。退出时先停止并等待心跳，再以独立的短超时请求 `POST /services/offline`，独立模式还负责关闭自己的 HTTP 服务。异常退出由 Backend 默认 90 秒 TTL 处理，不删除注册。
- `HandleUser` 用目标服务的 `user_key` 保护业务路由，供 `/proxy/{service_name}/...` 转发。该凭据不能执行工具，`agent_key` 也不能访问用户路由。
- `ReportEvent(ctx, event)` 只上报观测事件到 Event 的 `POST /events`。返回 `event_id` 表示入队，不表示 Agent 已处理。没有入队确认时不自动重发。服务不模拟 WebUI 聊天，不调用 `/events/result`。

## 源码与 GitHub 发版

SDK 源码随 `Removel/Icarus` 仓库维护，不拆仓。`sdk/go/go.mod` 声明 `module github.com/Removel/Icarus/sdk/go`，SDK 与主应用独立发版。模板只引用公开包，不复制 SDK 源码。

- **仓库内开发**：仅在 `templates/go.work` 将 SDK 依赖解析到 `../sdk/go`，不在根目录创建工作区。模板的 `go.mod` 不提交相对或绝对路径的 `replace`。首版发布前，仓库外的副本可用临时工作区指向本地 SDK。
- **GitHub 发版**：按 Go 多模块仓库规则，Git 标签带模块子目录前缀，例如 `sdk/go/v0.1.0`，而不是仓库级 `v0.1.0`。版本号仅为示例。GitHub Release 可附在该标签上；Go 通过模块路径和版本获取源码，不依赖下载 Release 附件。首次实现不打标签、不推送、不发布。
- **发布后使用**：模板的 `go.mod` 固定已发布的模块版本，例如 `require github.com/Removel/Icarus/sdk/go v0.1.0`。已有 Go 项目可用 `go get github.com/Removel/Icarus/sdk/go/service@v0.1.0` 安装公开包。发版验收在仓库外、`GOWORK=off`、无本地替换的干净模块中验证获取和构建，避免本地工作区掩盖缺失的依赖。

## 实施顺序与验收

### Task 1：服务身份与出站请求

**文件与接口：** `sdk/go/{go.mod,go.sum}`、`sdk/go/service/{service,client,client_test}.go`。`New(Config) (*Service, error)` 接收地址、凭据和超时；`(*Service).ReportEvent(context.Context, Event) (string, error)` 返回入队 ID。

- [x] 写 `TestReportEvent` 和 `TestHeartbeat`：用 `httptest` 断言只传服务凭据、未确认入队时 `err != nil && id == ""`、心跳首次失败后重报 `capabilities:[]`，取消时最后一次请求为下线。
- [x] 运行 `go -C sdk/go test ./service -run 'TestReportEvent|TestHeartbeat'`，确认缺少出站行为。
- [x] 实现共用 HTTP 客户端、观测事件和 `(*Service).Heartbeat(context.Context) error`。心跳串行执行，取消时使用独立短超时下线。
- [x] 重跑定向测试，确认业务码、重定向和下线顺序断言通过。

### Task 2：强类型工具与 HTTP 生命周期

**文件与接口：** `sdk/go/service/{tool,tool_test,http,http_test,service,service_test}.go`。`Tool[I,O](string,string,func(context.Context,I)(O,error)) ToolDefinition`、`RegisterTool(ToolDefinition) error`、`HandleUser(string,http.HandlerFunc) error`、`Handler() http.Handler`、`Run(context.Context) error`。

- [x] 写 `TestTool`、`TestHandler`、`TestRun`：验证声明与实际参数、指针必填和省略、跨凭据拒绝、精确整数、业务错误脱敏、panic/不可编码/超限时 `status >= 500 && calls == 1`，以及监听失败不报在线。
- [x] 运行 `go -C sdk/go test ./service -run 'TestTool|TestHandler|TestRun'`，确认尚不能从声明执行工具。
- [x] 注册时反射生成并编译 Schema，首次使用后冻结注册表。工具和用户路由分别鉴权，独立服务复用嵌入式处理器与心跳，挂载方自行管理监听。
- [x] 重跑定向测试及 `go -C sdk/go test -race ./...`，确认两种模式一致且无竞态。

### Task 3：可独立复制的开发模板

**文件与接口：** `templates/go.work`、`templates/service-go/{go.mod,go.sum,.gitignore,.env.example,config.example.yaml,config.go,config_test.go,main.go,main_test.go,tools/time.go,handlers/status.go,events/report.go,usage.md}`。`loadConfig(path string) (service.Config, error)` 只在模板中读取部署配置。`-report` 显式上报一次观测事件，不在正常启动时发送消息。

- [x] 写 `TestLoadConfig`、`TestTemplate`：断言进程环境覆盖同目录 `.env`，YAML 密钥被拒绝，`get_time` 和用户接口按配置启用，显式上报才产生事件。
- [x] 运行 `go -C templates/service-go test .`，确认模板缺少配置和组装行为。
- [x] 完成配置加载、信号处理、示例和接入说明；模板只导入 SDK 公开包，局部工作区负责联调。
- [x] 在仓库外复制模板、改 module 及本地导入路径，用临时工作区指向 SDK，与测试后端验证上线、工具、用户请求、事件和下线。
- [x] 两个模块分别执行 `go test ./...`、`go build ./...`，最后 `git diff --check`。真实部署联调另需授权。回退只移除新增模块和局部工作区，保留用户配置、注册及其他改动。

## 验证记录（2026-12-20）

基于上述工作区，使用 Go 1.27.4 验证。两个模块的测试、竞态检测、`go vet ./...` 和构建通过。见[模板接入说明](../../../templates/service-go/usage.md)。

- 仓库外使用 `example.com/clock` 副本、独立 `go.work`、本地 HTTP 测试后端和临时凭据，通过首次心跳、带时区的工具执行、用户路由、凭据隔离、`-report` 及 SIGTERM 主动下线。
- 用临时 Go 测试覆盖层接入 Backend 的内存 RPC 测试环境，验证签发的凭据、Schema 上报、目录发现、实际 HTTP 转发、整数精度及下线撤销。未修改 Backend。Backend 服务管理与事件定向测试、Agent 远程工具测试通过。
- `make test-cli` 98 项通过、`make test-backend` 通过、Agent 远程工具 3 项通过。新增模块共 10 项测试通过，包含工具名空白被拒、用户路由注册失败不启用监听，以及仅配置事件地址时独立上报。
- 未连接实际部署、调用模型或发布版本。SDK 发布前模板中 `v0.0.0` 是开发占位，仓库外需使用本地 SDK。发版后再以真实版本号验证 `GOWORK=off` 下载和构建。

## 使用边界

- 嵌入到带前缀的路由时，宿主负责剥离前缀，否则处理器收不到 `/tools/call`。停止时等待在途心跳，较大的 `request_timeout` 会延后下线。
- 工具与 Backend 同为 30 秒上限，接近上限时结果可能未知，不应自动重试。大于 4 MiB 的入站工具请求按无效参数拒绝；Go 整数字段使用整数写法，`1e2` 等写法即使符合 Schema 也可能被解码器拒绝。
- 独立 HTTP 服务给普通请求最多 30 秒关闭时间，长流可能中断；宿主业务自行管理已升级的 WebSocket 连接。
- `PublicError` 只回传业务明确指定的文案，不填文案会没有错误详情。`-report` 仍加载模板配置，因此填写了错误的配置项也会报错。嵌套类型以生成的自包含 Schema 能否编译为准，不承诺支持任意递归类型。
