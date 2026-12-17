# Icarus Backend HTTP API

[本地初始化](README.md) · [内部 RPC](RPC.md)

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

### 动态代理

使用来源服务的 `user_key` 请求 `/proxy/{service_name}/{path...}`。例如 `/proxy/mem/api/search?q=test` 转发到示例中的 `http://memory:9001/api/search?q=test`。目标必须启用、在线、开放用户控制，并配置 URL 和有效用户凭据。后端替换为目标的 `user_key`，透传请求方法、业务路径、查询、正文及上游响应。支持 HTTP、SSE 和 WebSocket，不查询 Tool 声明。代理错误使用 HTTP 状态码。

## Event · `http://127.0.0.1:18092`

| 方法及路径 | 凭据 | 语义 |
|---|---|---|
| `POST /events` | `service_key` 或 `user_key` | 普通事件或用户指令，确认入队后返回 `event_id` |
| `GET /events/:event_id` | `user_key` | 原始事件、投递状态、Agent 处理结果及时间 |
| `GET /events` | `user_key` | 按 `service_id`、`delivery_status`、`status` 筛选，返回 `items`、`total` |
| `POST /events/result` | 投递目标的 `service_key` | 提交 Agent 结果快照，不改变投递状态 |

上报示例：

```json
{"sender":"传感器","content":"温度过高","priority":"normal","metadata":{"room":"A"}}
```

`priority` 默认 `normal`，也支持 `urgent`。`user_id` 和 RFC 3339 格式的 `occurred_at` 可省略。`metadata` 为字符串键值对。来源和身份由后端确定。入队成功不代表落库或投递完成，立即查询可能暂时返回 `300001`。列表默认 `page=1&page_size=20`，每页最多 100 条。任一有效 `user_key` 都能跨服务查询。

结果回调示例：

```json
{"event_id":"550e8400-e29b-41d4-a716-446655440000","status":"completed","outcome":"replied","summary":"已处理","draft_reply":"已收到告警"}
```

`in_progress`、`blocked` 不传 `outcome`；`waiting_approval` 对应 `needs_user`；`completed` 对应 `ignored`、`silent_noted`、`replied` 或 `failed`。完整字段见 [event.proto](services/event/rpc/event.proto)。

## 业务码

`0` 成功；`100001` 参数不合法；`100002` 缺少参数；`100003` 请求体格式错误；`100006` 未认证；`100007` 无权限；`300001` 记录不存在；`300002` 服务或凭据冲突；`300003` 操作条件不满足；`900001` 内部错误；`900002` 暂不可用；`900003` 超时。
