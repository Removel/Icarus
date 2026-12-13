# Icarus Backend HTTP API

[部署说明](README.md) · [Access 设计](docs/spec/2026-12-12-access/design.md) · [Proxy 设计](docs/spec/2026-12-13-proxy/design.md) · [内部 RPC](RPC.md)

| 调用目的 | 默认入口 | 如何判断结果 |
|---|---|---|
| [登录与登录态管理](#access-接口一览) | `http://127.0.0.1:18086/auth/...` | Access 的统一响应使用 HTTP 200，再看 `code` |
| [配对与管理实例](#agent-manage) | `http://127.0.0.1:18088` | 与 Access 相同，检查 `code` |
| [管理代理规则](#proxy-http-api) | `http://127.0.0.1:18080/proxy/rules` | 成功为 HTTP 200、`code=0`；失败看 HTTP 状态和 Proxy 错误码 |
| [调用目标应用](#动态转发) | `http://127.0.0.1:18080/{target}/...` | 放行后按目标应用的接口约定处理，不假定响应有 `code` 或 `data` |

User 直接登录 Access。Agent 先在 Agent Manage 配对，再用长期凭据登录 Access。之后使用同一组调用者凭据访问 Proxy，不需要取得或传递目标应用的内部密钥。

## Access 接口一览

| 方法与路径 | 调用者 | 用途 |
|---|---|---|
| `POST /auth/login` | 无需登录 | 用户用账号密码登录 |
| `POST /auth/agent/login` | 已配对实例 | 使用 Agent Key 换取短期 Access Key |
| `GET /auth/logins` | User | 查看全部有效登录态 |
| `POST /auth/logout` | User、Agent | 退出自己的当前登录态 |
| `DELETE /auth/logins/:identity_type/:device_id` | User | 强制指定身份在指定设备上下线 |

### 请求与响应约定

- 客户端首次启动时生成 UUID v4 并持久化为 `device_id`。它标识客户端实例，不是物理设备或认证凭据。
- 有请求体的接口使用 `Content-Type: application/json`。需要登录的接口必须各携带一次以下两个请求头，值取自**调用者**，不是操作目标：

```http
Authorization: Bearer <access_key>
X-Device-ID: <device_id>
```

Access 能生成统一 JSON 响应时，业务成功和失败均返回 HTTP `200`。先检查网络及 HTTP 响应，再判断整数 `code`：只有 `0` 表示成功。`message` 供人阅读；失败或成功但无返回数据时，`data` 为 `null`。

```json
{"code":100006,"message":"未认证或凭据无效","data":null}
```

## 登录

以下示例中，User 和 Agent 分别使用自己的设备 ID。尖括号中的值为占位符。

### 用户登录 · `POST /auth/login`

`username` 必填，不能全为空白，最多 64 个字符。`password` 必填，按原值验证，不去除首尾空格。`device_id` 必填。

```json
{"username":"alice","password":"<password>","device_id":"550e8400-e29b-41d4-a716-446655440000"}
```

```json
{"code":0,"message":"success","data":{"access_key":"<user_access_key>"}}
```

同一客户端重新登录成功后，旧密钥失效。User 登录态有效期 30 天，认证通过时若剩余不超过 7 天，自动续至 30 天，密钥不变。

### Agent 登录 · `POST /auth/agent/login`

无需旧登录态。首次登录前先[配对](#agent-manage)。两个字段必填，`device_id` 为配对时的 UUID v4。

```json
{"device_id":"ad42d74e-ab98-44e9-9f82-1d91b7cbccb7","agent_key":"<agent_key>"}
```

```json
{"code":0,"message":"success","data":{"access_key":"<agent_access_key>"}}
```

同一实例再次登录会替换旧 Access Key，不影响同 ID 的 User。两类登录态均有 30 天有效期，剩余不超过 7 天时认证成功续至 30 天。重启后可复用有效凭据；临时凭据过期或退出后用 `agent_key` 再登录，不必重新配对。`100007` 表示禁用，不能靠重试恢复。

## Agent Manage

[HTTP 契约](services/agentmanage/api/agentmanage.api) · [实例设计](docs/spec/2026-12-13-agent-manage/design.md) · [部署](README.md#本地部署-agent-manage)

`18088` 接收实例配对和管理请求。除 `POST /agent/pair` 外，必须使用 **User** 的两个 [Access 请求头](#请求与响应约定)。路径里的 `device_id` 是目标实例，不是 User 的设备 ID。响应使用 Access 风格的 `code/message/data`，有请求体时设 `Content-Type: application/json`。原 `/auth/pair-key` 和 `/auth/pair` 已移除。

| 路径 | 输入 → 成功 `data` |
|---|---|
| `POST /agent/pair-key` | 无请求体 → `{"pair_key":"<pair_key>","expires_in":300}` |
| `POST /agent/pair` | 配对码与实例资料 → `{"agent_key":"<agent_key>"}`，不是登录凭据 |
| `GET /agents` | 无请求体 → `items`，按设备 ID 排序，包括禁用实例，不触发探测 |
| `GET /agents/:device_id` | 无请求体 → 实例详情，不返回密钥或摘要 |
| `PUT /agents/:device_id` | `name`、`endpoint` 同时必填 → `null`，不变更密钥或启用状态 |
| `PATCH /agents/:device_id/enabled` | `{"enabled":false}` 或 `{"enabled":true}` → `null` |
| `DELETE /agents/:device_id` | 无请求体 → `null`，删除配对关系并撤销该实例登录态 |
| `GET /agents/:device_id/status` | 无请求体 → 该实例本次探测结果 |

**配对示例**：User 先申请配对码，只将该码交给目标实例。实例提交下列请求，名称最多 128 个字符，服务根地址必须已列入 `AllowedEndpoints`。每个实例独立保存自己的 ID 和返回的长期密钥。不要将长期密钥放入日常请求头。

```http
POST /agent/pair HTTP/1.1
Host: 127.0.0.1:18088
Content-Type: application/json

{"pair_key":"<pair_key>","device_id":"ad42d74e-ab98-44e9-9f82-1d91b7cbccb7","name":"家庭助手","endpoint":"http://agent-status:8000"}
```

```json
{"code":0,"message":"success","data":{"agent_key":"<agent_key>"}}
```

配对码有效期 5 分钟，消费后不能重用。相同 ID 重配会轮换长期密钥并撤销旧登录态，不会解除禁用。成功后调用 `POST /auth/agent/login`。禁用阻止再登录，重新启用后要重新登录；解除配对后必须重新配对。仅强制下线不会删除长期凭据。

**详情与状态示例**（两个接口各自的 `data`）：

```json
{"device_id":"ad42d74e-ab98-44e9-9f82-1d91b7cbccb7","name":"家庭助手","endpoint":"http://agent-status:8000","enabled":true,"created_at":"2026-12-13T08:00:00Z","updated_at":"2026-12-13T08:00:00Z"}
```

```json
{"reachable":true,"runtime":"ready","work_state":"busy","active_tasks":2,"queued_tasks":1,"active_sessions":3,"version":"lab","platform":"linux"}
```

`reachable` 表示收到 HTTP 响应，非运行许可。`runtime` 为 `ready/stopped/unknown`，`work_state` 为 `busy/queued/idle/unknown`。缺失的计数为 `null`，不要显示为零。上游 `/status` 返回 404 时回退到 `/health`，两次请求合计最多 2 秒。探测不可达仍返回 `code=0` 和状态对象；禁用不会停止远端进程。

**错误与恢复**：沿用 [Access 业务码](#access-业务码)。`300001` 表示实例不存在。`300002` 表示长期变更已提交但登录态撤销未确认，旧登录可能仍有效，不会返回密钥。先核对实例，再重试禁用或通过 `DELETE /auth/logins/agent/:device_id` 补做下线；不要自动重放删除，以免删除同 ID 的新配对。未收到新密钥时须用新码重配。

## 登录态管理

### 查看登录列表 · `GET /auth/logins`

无需请求参数。`is_current` 仅在身份和设备都与调用者一致时为 `true`。列表表示登录态有效，不代表设备在线。没有记录时 `items` 为空数组。

```json
{
  "code": 0,
  "message": "success",
  "data": {
    "items": [
      {"identity_type":"user","device_id":"550e8400-e29b-41d4-a716-446655440000","is_current":true},
      {"identity_type":"agent","device_id":"ad42d74e-ab98-44e9-9f82-1d91b7cbccb7","is_current":false}
    ]
  }
}
```

### 主动退出 · `POST /auth/logout`

不传请求体。仅退出请求头对应的当前登录态。若请求期间已重新登录，旧密钥不能删除新登录态。退出成功后客户端应清除本地密钥。

### 强制下线 · `DELETE /auth/logins/:identity_type/:device_id`

不传请求体。路径参数取自列表中的**目标**记录：`identity_type` 为 `user` 或 `agent`，`device_id` 为 UUID v4。请求头仍使用操作者自己的 User 凭据。

```http
DELETE /auth/logins/agent/ad42d74e-ab98-44e9-9f82-1d91b7cbccb7 HTTP/1.1
Authorization: Bearer <user_access_key>
X-Device-ID: 550e8400-e29b-41d4-a716-446655440000
```

调用者认证有效时，目标已下线也返回成功。主动退出和强制下线的成功响应相同：

```json
{"code":0,"message":"success","data":null}
```

## Access 业务码

| `code` | 含义 |
|---|---|
| `0` | 成功 |
| `100001` | 参数不合法，例如 UUID 版本或目标身份错误 |
| `100002` | 缺少必要参数 |
| `100003` | 请求体格式错误或解析失败 |
| `100006` | 账号密码错误、实例凭据失效、未登录或认证凭据无效 |
| `100007` | 账号禁用或身份无权执行操作 |
| `900001` | 服务内部错误，例如登录成功结果缺少访问密钥 |
| `900002` | 服务暂不可用 |
| `900003` | 操作超时 |
| `900004` | 数据存储服务异常 |

接口声明：[access.api](services/access/api/access.api)

## Proxy HTTP API

默认地址 `http://127.0.0.1:18080`。管理和转发请求都要带上[调用者的认证头](#请求与响应约定)。`/proxy/rules` 下的[固定接口](services/proxy/api/proxy.api) 仅允许 User 调用，不受动态规则控制。Agent 只能按规则调用业务接口。

### 规则管理

管理请求体使用 `Content-Type: application/json`。成功时 HTTP 200，写入统一返回 `{"code":0,"message":"success","data":null}`。`:action` 是路径参数，例如 `mem.search`。

| 方法与路径 | 请求 | 成功结果 |
|---|---|---|
| `GET /proxy/rules` | 无请求体、无分页 | `data.items` 按 Action 升序排列，含禁用规则，空列表为 `[]` |
| `GET /proxy/rules/:action` | 无请求体 | `data` 为一条规则 |
| `POST /proxy/rules` | 完整规则，含 `action` | 创建新能力，重复名称返回 `409 / 200012` |
| `PUT /proxy/rules/:action` | 完整规则，不含 `action` | 替换已有规则，不能改名，不存在时返回 `404 / 200002` |
| `PATCH /proxy/rules/:action/enabled` | 必填 `{"enabled":true}` 或 `{"enabled":false}` | 只切换开关，保留授权与路由 |
| `DELETE /proxy/rules/:action` | 无请求体 | 删除规则并释放路由；再次删除返回 `404 / 200002` |

### 规则字段

| 字段 | 类型 | 约束与默认值 |
|---|---|---|
| `action` | string | 创建必填，全局唯一。1–128 位，首位为英文字母、数字或 `_`，其余还可用 `.`、`-` |
| `target` | string | 必填，[部署配置](README.md#本地部署-proxy) 中的目标名，例如 `mem`。不能填 URL，`proxy` 是保留名称 |
| `method` | string | 必填，`GET`、`POST`、`PUT`、`DELETE`、`PATCH`、`HEAD`、`OPTIONS` 之一 |
| `path` | string | 必填，上游路径模板，以 `/` 开头，最多 512 字节，不含目标前缀或查询串 |
| `protocol` | string | 默认 `http`；还可选 `sse`、`websocket`（仅 `GET`） |
| `enabled` | boolean | 默认 `false`，禁用时所有调用者都不能使用该能力 |
| `allow_user`、`allow_agent` | boolean | 各自默认 `false`。授权相互独立，不按身份继承 |
| `description` | string | 可选，默认空字符串 |

**PUT 是全量替换。** 省略可选字段会恢复默认值；只想停用时使用 PATCH。禁用的规则仍占用路由。相同目标和方法下，`/items/{id}` 和 `/items/{key}` 属于相同匹配范围，不能同时注册。`{id}` 只匹配一个路径段，不支持多段通配。`GET` 不自动开放 `HEAD`，`/items` 与 `/items/` 不等价。

### 示例：注册后由 Agent 调用

假设已为 `mem` 配好地址和内部密钥，且目标应用提供 `POST /v1/search`。示例中的地址、路径和业务请求体仅用于说明转发方式。先由 User 注册规则：

```http
POST /proxy/rules HTTP/1.1
Host: 127.0.0.1:18080
Authorization: Bearer <user_access_key>
X-Device-ID: 550e8400-e29b-41d4-a716-446655440000
Content-Type: application/json

{"action":"mem.search","target":"mem","method":"POST","path":"/v1/search","protocol":"http","allow_user":false,"allow_agent":true,"enabled":true,"description":"检索记忆"}
```

User 可以通过 `GET /proxy/rules/mem.search` 查询已生效的配置：

```json
{
  "code": 0,
  "message": "success",
  "data": {
    "action": "mem.search", "target": "mem", "method": "POST", "path": "/v1/search",
    "protocol": "http", "allow_user": false, "allow_agent": true,
    "enabled": true, "description": "检索记忆"
  }
}
```

这条规则只允许 Agent 调用。Agent 使用登录得到的 Access Key 请求业务接口：

```http
POST /mem/v1/search?limit=5 HTTP/1.1
Host: 127.0.0.1:18080
Authorization: Bearer <agent_access_key>
X-Device-ID: ad42d74e-ab98-44e9-9f82-1d91b7cbccb7
Content-Type: application/json

{"query":"用户的兴趣爱好"}
```

目标收到 `POST /v1/search?limit=5` 和相同的业务请求体。换成 User 凭据调用会得到 `403 / 200005`。User 禁用这条规则后，Agent 再次请求得到 `403 / 200003`；删除后，若没有其他匹配规则，则得到 `404 / 200002`。

### 动态转发

调用地址为 `/{target}/{上游原始路径}`。客户端拼接 URL 时要保留目标前缀；查询串不参与匹配。动态路径中的 `%2F`、重复斜杠、`.` 或 `..` 路径段不能用于匹配。业务请求无需提交 Action，也不能指定实际部署地址。

| 协议 | 调用约定 |
|---|---|
| `http` | 按上游业务契约发送请求；默认转发超时 30 秒 |
| `sse` | Proxy 向上游发送 `Accept: text/event-stream`；客户端按事件流读取，不等待完整 JSON |
| `websocket` | 通过 GET 发起 WebSocket 升级，握手时携带凭据；升级后透明双向传输，不逐条鉴权 |

SSE 和 WebSocket 不使用普通 HTTP 的 30 秒转发超时。禁用规则或退出后，已有连接不会被主动断开，新请求和重连重新鉴权。浏览器原生 `EventSource` 和 `WebSocket` 不能直接设置这两个认证头；SSE 可用支持请求头的 `fetch` 读取流。当前没有基于查询参数的替代认证方式。

外部调用方只提交 Access 凭据。转发前 Proxy API 移除 `Authorization`、`X-Device-ID` 和旧的 `X-Icarus-Identity-Type`，覆盖 `X-I-Key`（目标独享的内部密钥）与 `X-I-Type`（认证后的 `user` 或 `agent`）。目标应用须先校验密钥，再信任身份。配置见 [Proxy 部署说明](README.md#本地部署-proxy)。

### Proxy 错误响应

Proxy 自身在响应开始前出错时返回 HTTP 错误状态和 JSON，例如：

```json
{"code":200002,"message":"接口未注册","data":null}
```

| HTTP | `code` | `message` | 如何处理 |
|---|---|---|---|
| 404 | `200001` | 目标子系统不存在 | 检查前缀是否在 RPC `Targets` 中 |
| 404 | `200002` | 接口未注册 | 检查方法、原始路径、尾斜杠，或管理请求中的 Action |
| 403 | `200003` | 接口已禁用 | 由 User 确认是否启用此规则 |
| 401 | `200004` | 身份认证失败 | 核对调用者设备与凭据，必要时重新登录或配对 |
| 403 | `200005` | 权限不足 | 检查调用身份和授权字段；管理接口只允许 User |
| 400 | `200006` | 请求协议不匹配 | 检查 WebSocket 握手与路由协议 |
| 503 | `200007` | 认证服务不可用 | 检查 Proxy RPC、Access RPC 连接及超时；不代表登录失效 |
| 502 | `200008` | 目标服务不可用 | 检查上游连接及目标根地址 |
| 504 | `200009` | 目标服务响应超时 | 检查上游响应时间和 `ForwardTimeout` |
| 500 | `200010` | 代理服务内部错误 | 检查持久化、目标密钥映射及代理配置 |
| 400 | `200011` | 规则无效或路由冲突 | 检查管理请求格式、字段、目标和模板歧义 |
| 409 | `200012` | 能力已注册 | 查询现有 Action，需要替换时使用 PUT |

动态代理先匹配规则，再认证调用者，因此未注册路径不一定先返回 `401`。上游返回的状态码和业务响应不重新包装；不要只凭 HTTP 状态推断错误来自 Proxy。流已开始或协议已升级时，不会再向流内追加上述 JSON。
