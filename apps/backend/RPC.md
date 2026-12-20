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
| `ResolveEventTarget` | 内部按名称查询已启用、在线且有 URL 的服务，返回 ID、URL 及 `allow_user_control`，不下发凭据。仅聊天投递要求允许用户控制 |
| `ListTools` | `agent` 服务的 `service_key`；按服务返回已启用、在线且允许 Agent 控制的非空能力列表 |
| `CallTool` | `agent` 服务的 `service_key`；传 `id`、`service_id`、`tool_name` 和 JSON 对象文本 `arguments` |

工具调用按声明校验参数，后端携带目标 `agent_key` 请求 `POST {url}/tools/call`，正文 `{"id":"call_1","name":"read","arguments":{}}`。目标返回 `{"success":true,"output":{},"error":null}`。工具执行失败通过 `success:false` 表达，网络和协议错误使用 gRPC 状态码。默认 30 秒超时，不自动重试。

## Event · `127.0.0.1:18091`

契约：[event.proto](services/event/rpc/event.proto)。

- `ReportEvent`：通过 `VerifyServiceKey` 确定来源和身份，以事件 UUID 作为 JetStream 消息去重标识。`kind=chat` 只允许 `webui` 的用户凭据；先按来源、工作区、会话和提交 ID 登记请求指纹，再发布并记录入队时间。并发重试共用同一 ID，内容冲突返回 `AlreadyExists`。核对时不包含后端生成的时间或 ID。
- `GetEvent`、`ListEvents`：要求 `user_key`，首次回调前 `result` 为空。聊天按来源服务过滤后再计数和分页。PostgreSQL 不保存聊天正文、资源、选项和自定义元数据。完整对话从 Agent 会话读取。
- `ReportResult`：要求绑定目标的 `service_key`。聊天只记录对应会话的任务标识和状态，进度和终态均可确认投递；观测事件支持原有审批和完整结果。已完成状态不被迟到的进度覆盖。

同一 `ICARUS_EVENT` Stream 使用两组独立的 Subject 和持久消费者：普通 `icarus.event.incoming` / `event_dispatcher`，紧急 `icarus.event.urgent` / `event_dispatcher_urgent`。优先级只决定投递通道，不授予权限，也不抢占已执行任务。消费者通过 `ResolveEventTarget` 找到 `agent`，绑定目标 ID 后向 `POST {url}/events` 投递 `IncomingEvent` JSON。聊天额外要求目标的 `allow_user_control=true`。

- 观测事件在消费时入库，Agent 返回 2xx 和 `{"event_id":"原事件 ID","accepted":true}` 后记录投递成功并 ACK。
- 聊天在发布前只登记标识和请求指纹。完整载荷由文件型 JetStream 临时持有。HTTP `accepted` 只代表内存登记；收到目标的 `in_progress` 或 `completed` 回调才确认投递，未确认时延迟检查或重投。超过重试上限记投递失败，队列 ACK 后不再保留可重放的消息。Agent 在进程内按事件和提交标识去重，跨进程重启不承诺恰好一次执行。
- 若登记成功但发布失败，Backend 没有正文可自动补发，客户端须用原提交标识和相同请求重试。部署前先应用 `migrations/00003_event_chat.sql` 的 Up 段并升级 Service Manage 和 Agent，再启用新版 Event。

配置见 [event.yaml](services/event/rpc/etc/event.yaml)。默认重投间隔 10 秒，失败阈值按 JetStream 投递次数设为 5；数据库故障不会直接确认消息。`delivery_status`（`pending`、`delivered`、`failed`）与 Agent `status` 相互独立。
