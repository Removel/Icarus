# 用 Go 开发 Icarus 扩展服务

这是可复制的独立 Go 项目。SDK 处理鉴权、工具调用、心跳和事件协议，模板负责读取配置和组装业务。需要 Go 1.23 或更高版本。

## 1. 准备项目

在 Icarus 仓库内试用：进入 `templates/service-go/` 即可，Go 会使用上级 `go.work` 中的本地 SDK。

开发自己的服务：只复制 `service-go/` 目录（不带本地 `.env` 和 `config.yaml`），在新目录运行 `go mod edit -module=example.com/clock`，并把 `main.go` 中的 `example.com/my-service/` 替换为 `example.com/clock/`。实际项目使用你自己的模块名。

**SDK 首次发版前**，`go.mod` 中的 `v0.0.0` 只是占位。仓库外的新项目需设置临时工作区，指向本机的 SDK 源码目录：

```bash
go work init .
go work edit -replace=github.com/Removel/Icarus/sdk/go=/绝对路径/Icarus/sdk/go
go test ./...
```

不要把本地路径写进项目的 `go.mod`。SDK 发布后，将 `go.mod` 中的占位版本改成实际发布版本，在没有本地替换的环境中运行 `GOWORK=off go mod tidy` 和 `GOWORK=off go test ./...`。Go 依赖版本不带 Git 标签的 `sdk/go/` 前缀。

## 2. 注册与配置

在 WebUI 的服务管理中添加服务。需要 Agent 工具或用户接口时，填写 Backend 能访问的服务根地址，例如 `http://192.168.1.100:9000`，并勾选需要的权限。只主动上报时可不填服务地址。保存本次签发的凭据。

在新项目目录里执行一次：

```bash
cp config.example.yaml config.yaml
cp .env.example .env
```

- `config.yaml`：调整监听地址和两个 Backend 根地址，地址不带 `/services/status` 或 `/events`。跨机器时自行保证双向可达，监听 `0.0.0.0` 不表示注册地址也填它。
- `.env`：填入本服务的凭据，不是 WebUI 或 Agent 进程的凭据。也可不建 `.env`，直接设置进程环境变量。进程环境优先，包括显式空值。不要把密钥写进 YAML、日志或 Git。

| 变量 | 模板中的作用 |
| --- | --- |
| `ICARUS_SERVICE_KEY` | 必填，用于心跳、下线和发送观测事件 |
| `ICARUS_AGENT_KEY` | 填写后注册 `get_time`，能通过 `POST /tools/call` 执行 |
| `ICARUS_USER_KEY` | 填写后注册受保护的 `GET /api/status` |

后两项都不填时，示例只上报在线状态，不监听端口。每次心跳全量替换能力，**每个部署实例使用独立的服务注册和凭据**。

## 3. 运行与验收

```bash
go build -o my-service .
./my-service -f config.yaml
```

`-f` 默认 `config.yaml`，`.env` 从其所在目录读取。启动后在 WebUI 确认在线及工具列表；用 Agent 调用该服务的 `get_time`，参数 `{"timezone":"Asia/Shanghai"}`。用户接口则通过 Backend 的 `/proxy/<服务名>/api/status` 访问，来源端使用自己的用户凭据。正常退出会主动下线，异常退出默认约 90 秒后过期，均不会删除注册。

需要主动通知 Agent 时，在另一个终端显式执行：

```bash
./my-service -report '传感器温度超过阈值'
```

该命令只需 `icarus.events_url` 和 `ICARUS_SERVICE_KEY`，发送一条观测事件，打印入队 ID 并退出，不启动监听、不替换正在运行的心跳。常驻运行时需配置 `icarus.services_url`。入队不代表 Agent 已处理，超时后不要盲目重发。

## 4. 换成自己的业务

- `tools/time.go`：定义带 `json` 标签的输入结构体和 `func(context.Context, Input) (Output, error)`。在 `Register` 中用 `app.RegisterTool(service.Tool("名称", "描述", 函数))` 注册并处理错误。`omitempty` 表示允许省略，指针不自动允许 `null`。处理函数应响应上下文取消，`service.CallID(ctx)` 可取原始调用 ID。只用 `service.PublicError("...")` 返回可公开的业务提示。
- `handlers/status.go`：通过 `app.HandleUser` 注册标准库 HTTP 路由，无需自己验证 `user_key`。不要占用 `/tools/call`。
- `events/report.go`：从你的业务逻辑调用 `app.ReportEvent`，不必另起进程。示例 `-report` 可删除。
- `main.go`：模板按密钥启用示例。业务必须提供某项能力时，直接调用相应的 `Register` 并检查返回错误，缺少凭据时启动即失败。

已有 Go 应用可以只引用 `github.com/Removel/Icarus/sdk/go/service`，用显式参数调用 `service.New`。注册完成后把 `app.Handler()` 挂到现有 HTTP 服务器，确保它能接收 `/tools/call` 和自定义路由。监听就绪后启动 `app.Heartbeat(ctx)`，关机时取消并等待其返回。此模式不再调用 `app.Run(ctx)`；纯事件发送者也可只调用 `app.ReportEvent`。
