# Icarus Backend RPC

[本地初始化](README.md) · [HTTP API](API.md)

内部使用 go-zero zRPC，凭据通过 gRPC metadata `authorization: Bearer <key>` 传递。业务错误使用 gRPC 状态码。标准健康检查 `/grpc.health.v1.Health/Check` 使用空服务名。两个 RPC 端口只应部署在可信网络中，尤其不能向客户端暴露返回目标凭据的 `ResolveProxy`。

## Service Manage · `127.0.0.1:18089`

契约：[servicemanage.proto](services/servicemanage/rpc/servicemanage.proto)。

| RPC | 调用方式 |
|---|---|
| `CreateService`、`GetService`、`ListServices`、`UpdateService`、`DeleteService`、`ResetServiceKey` | 有效 `user_key`；仅创建、首次授权和重置返回新凭据 |
| `ReportStatus`、`Offline` | 使用 `service_key` 确定当前服务。心跳全量替换 `service:{service_id}:status`，TTL 默认 90 秒 |
| `VerifyServiceKey` | 校验入站 `service_key` 或 `user_key`，返回服务 ID、名称、凭据类型及权限 |
| `ResolveProxy` | 校验来源 `user_key`，按名称查询允许用户操作的在线目标，返回 URL 和目标 `user_key`，仅供 API 透传 |
| `ResolveEventTarget` | 内部按名称查询已启用、在线且有 URL 的服务，返回 ID 和 URL，不要求控制权限或 Tool 声明 |
| `ListTools` | Agent 内部调用，按服务返回已启用、在线且允许 Agent 控制的非空能力列表 |
| `CallTool` | Agent 内部调用，传 `id`、`service_id`、`tool_name` 和 JSON 对象文本 `arguments` |

工具调用按声明校验参数，后端携带目标 `agent_key` 请求 `POST {url}/tools/call`，正文 `{"id":"call_1","name":"read","arguments":{}}`。目标返回 `{"success":true,"output":{},"error":null}`。工具执行失败通过 `success:false` 表达，网络和协议错误使用 gRPC 状态码。默认 30 秒超时，不自动重试。

## Event · `127.0.0.1:18091`

契约：[event.proto](services/event/rpc/event.proto)。

- `ReportEvent`：通过 `VerifyServiceKey` 补齐来源和身份，生成 UUID，以该 ID 作为 JetStream 消息去重标识，收到发布确认后返回。普通事件使用 `service_key`，用户指令使用 `user_key`。
- `GetEvent`、`ListEvents`：要求 `user_key`，从 PostgreSQL 查询，首次回调前 `result` 为空。
- `ReportResult`：要求绑定目标的 `service_key`。回调可先于投递确认到达，完成后不会被迟到的中间状态覆盖。

RPC 进程同时运行消费者。默认 Stream `ICARUS_EVENT`，Subject `icarus.event.incoming`，持久消费者 `event_dispatcher`。消费者幂等入库后通过 `ResolveEventTarget` 寻找 `agent`，绑定目标 ID，向 `POST {url}/events` 投递 `IncomingEvent` JSON。Agent 在当前进程内按 `event_id` 去重，登记后返回 2xx 和 `{"event_id":"原事件 ID","accepted":true}`。后端记录投递结果后 ACK，不等待 Agent 完成处理。已确认的事件不会因 Agent 重启自动重投，未完成的任务、审批及回调可能丢失。

配置见 [event.yaml](services/event/rpc/etc/event.yaml)。默认重投间隔 10 秒，失败阈值按 JetStream 投递次数设为 5；数据库故障不会直接确认消息。`delivery_status`（`pending`、`delivered`、`failed`）与 Agent `status` 相互独立。
