# Icarus Backend HTTP API

[单机部署](../../docs/spec/2026-12-19-server-cli/plan.md) · [内部 RPC](RPC.md)

两个 API 进程均提供匿名 `GET /healthz`。业务请求通过单个 `Authorization: Bearer <key>` 传递凭据，JSON 请求设置 `Content-Type: application/json`。除动态代理外，业务响应为 HTTP 200，按 `code` 判断是否成功，例如 `{"code":0,"message":"success","data":null}`。

## Service Manage · `http://127.0.0.1:18090`

| 方法及路径 | 凭据 | 请求和响应 |
|---|---|---|
| `POST /services` | `user_key` | 注册服务，返回 `service` 和新生成的 `keys` |
| `GET /services` | `user_key` | `items` 包含注册信息及在线状态，不返回密钥 |
| `GET /services/:service_id` | `user_key` | 返回 `service`、`capabilities` 和 `last_heartbeat_at` |
| `PATCH /services/:service_id` | `user_key` | 部分更新，只有首次开通权限才返回对应新 Key |
| `DELETE /services/:service_id` | `user_key` | 删除服务并清除在线状态 |
| `POST /services/:service_id/keys/reset` | `user_key` | `{"key_type":"user"}`，可选 `service`、`user`、`agent`；仅返回新 `key` |
| `POST /services/status` | `service_key` | 全量上报能力，并刷新 Redis TTL |
| `POST /services/offline` | `service_key` | 无请求体或 `{}`，可重复下线 |

注册示例：

```json
{"service_name":"mem","url":"http://memory:9001","allow_user_control":true,"allow_agent_control":false}
```

`service_name` 全局唯一，允许 1–128 个小写英文字母、数字、连字符或下划线，保留 `services` 和 `healthz`。`url` 为 HTTP(S) 根地址，不包括凭据、查询参数或片段。仅作为请求来源时可省略，开启 Agent 工具控制时必须提供。PATCH 也可修改 `enabled`；未传字段不变，`false` 和空 URL 显式更新。关闭权限保留凭据，重新开启不重新签发。

心跳示例：

```json
{"capabilities":[{"name":"read","description":"读取信息","parameters":{"type":"object"}}]}
```

`parameters` 为自包含的 JSON Schema。无工具服务传 `{"capabilities":[]}`。建议每 30 秒上报，默认 90 秒过期，校验失败不更新状态。服务身份由凭据决定，不在请求体指定。

### Agent 远程工具

两个接口都使用已启用的 `agent` 服务自身的 `service_key`，不使用用户代理或目标服务的凭据。

- `GET /tools`：`data.items` 按服务返回 `service_id`、`service_name` 和 `capabilities`（与心跳相同的结构）。仅包含在线、已启用、允许 Agent 控制且能力非空的服务。没有可用工具时返回空数组。
- `POST /tools/call`：传 `{"id":"call_1","service_id":"<服务 UUID>","tool_name":"read","arguments":{"id":1}}`，其中 `id` 为本次工具调用 ID，`arguments` 必须是 JSON 对象。后端按最新工具声明校验并转发，不自动重试。

`code=0` 表示拿到了工具结果；`data.success` 才表示工具是否执行成功，`data.output` 保留原始 JSON 值（可以是 `null`），`data.error` 是工具返回的错误文本。超时或通信中断无法确认目标是否已经执行。

### 动态代理

使用来源服务的 `user_key` 请求 `/proxy/{service_name}/{path...}`。例如 `/proxy/mem/api/search?q=test` 转发到示例中的 `http://memory:9001/api/search?q=test`。目标必须启用、在线、开放用户控制，并配置 URL 和有效用户凭据。后端替换为目标的 `user_key`，透传请求方法、业务路径、查询、正文及上游响应。支持 HTTP、SSE 和 WebSocket，不查询 Tool 声明。代理错误使用 HTTP 状态码。

## Event · `http://127.0.0.1:18092`

| 方法及路径 | 凭据 | 语义 |
|---|---|---|
| `POST /events` | `service_key` 或 `user_key` | 普通事件或用户指令，确认入队后返回 `event_id` |
| `GET /events/:event_id` | `user_key` | 事件记录、投递状态、Agent 处理结果及时间；聊天仅来源服务可查 |
| `GET /events` | `user_key` | 按 `service_id`、`delivery_status`、`status` 筛选，返回 `items`、`total` |
| `POST /events/result` | 投递目标的 `service_key` | 提交 Agent 结果快照；聊天以任务回报确认投递，观测事件独立确认 |

上报示例：

```json
{"sender":"传感器","content":"温度过高","priority":"normal","metadata":{"room":"A"}}
```

省略 `kind` 或指定 `observation` 时为观测事件，`priority` 默认 `normal`，也支持 `urgent`。`user_id` 和 RFC 3339 格式的 `occurred_at` 可省略。`metadata` 为字符串键值对。来源和身份由后端确定。观测事件异步入库，立即查询可能暂时返回 `300001`。列表默认 `page=1&page_size=20`，每页最多 100 条。观测事件可跨来源查询，不能携带会话参数。

WebUI 聊天示例（使用 `webui` 服务的 `user_key`）：

```json
{"kind":"chat","content":"继续分析","workspace_key":"a1b2c3d4e5f60718","session_id":"session-1","submission_id":"submit-1","request_options":{"web_search":false}}
```

- `workspace_key`、`session_id` 从 Agent 已有会话获取，`submission_id` 由客户端为每次新提交生成。聊天默认 `urgent`，显式 `normal` 仍使用指定会话。目标 Agent 必须开放用户控制。
- `resources` 复用图片上传返回的 `resource_id`、`media_type` 对象数组，有图片时 `content` 可以为空。`request_options` 可包含 `web_search`、`deep_search`、`local_time`、`time_zone`，不传表示沿用 Agent 默认值。
- 收到 `event_id` 表示已入队，不表示已完成。超时或未获发布确认时，用同一提交标识和原始请求重试。相同来源、工作区和会话中复用提交标识却改变请求，返回 `300002`。已标记投递失败的事件不会因重复提交自动重启。
- 聊天记录仅来源服务可查，其他来源查询详情返回 `300001`，列表及计数不包含该记录。事件表只记录标识、请求指纹和状态，不留聊天正文、图片引用、请求选项或模型回复。完整消息从 Agent 的会话历史和实时流获取。

聊天回调只接受目标会话的 `in_progress` 和 `completed`。任务建立后必须沿用同一 `task_id`；任务创建前失败可省略任务 ID。终态为 `replied` 或 `failed`。失败时仅保存 `cancelled`、`interrupted`、`task_timeout` 或统一的 `failed`，不记录原始错误与回复。

观测事件结果回调示例：

```json
{"event_id":"550e8400-e29b-41d4-a716-446655440000","status":"completed","outcome":"replied","summary":"已处理","draft_reply":"已收到告警"}
```

`in_progress`、`blocked` 不传 `outcome`；`waiting_approval` 对应 `needs_user`；`completed` 对应 `ignored`、`silent_noted`、`replied` 或 `failed`。完整字段见 [event.proto](services/event/rpc/event.proto)。

## 业务码

`0` 成功；`100001` 参数不合法；`100002` 缺少参数；`100003` 请求体格式错误；`100006` 未认证；`100007` 无权限；`300001` 记录不存在；`300002` 服务、凭据或提交标识冲突；`300003` 操作条件不满足；`900001` 内部错误；`900002` 暂不可用；`900003` 超时。
