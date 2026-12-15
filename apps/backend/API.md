# Icarus Backend HTTP API

[部署说明](README.md) · [Access 设计](docs/spec/2026-12-12-access/design.md) · [Proxy 设计](docs/spec/2026-12-13-proxy/design.md) · [内部 RPC](RPC.md)

| 调用目的 | 默认入口 | 如何判断结果 |
|---|---|---|
| [登录与登录态管理](#access-接口一览) | `http://127.0.0.1:18086/auth/...` | Access 的统一响应使用 HTTP 200，再看 `code` |
| [设备与权限管理](#device-manage) | `http://127.0.0.1:18088` | 与 Access 相同，检查 `code` |
| [管理代理规则](#proxy-http-api) | `http://127.0.0.1:18080/proxy/rules` | 成功为 HTTP 200、`code=0`；失败看 HTTP 状态和 Proxy 错误码 |
| [调用目标应用](#动态转发) | `http://127.0.0.1:18080/{target}/...` | 放行后按目标应用的接口约定处理，不假定响应有 `code` 或 `data` |

用户登录后在 SQL 设备记录中保存会话及权限。`allow_control` 决定是否能从该设备操控 Icarus，`local_agent` 表示是否允许 Icarus 操控该设备；后者不代表在线，也不产生另一套登录态。

## Access 接口一览

| 方法与路径 | 调用者 | 用途 |
|---|---|---|
| `POST /auth/login` | 无需登录 | 用户用账号密码登录，并显式声明 `local_agent` |
| `GET /auth/logins` | 已登录且 `allow_control=true` | 查看全部未过期登录会话 |
| `POST /auth/logout` | 已登录 | 退出自己的当前会话，不要求 `allow_control` |
| `DELETE /auth/logins/:device_id` | 已登录且 `allow_control=true` | 撤销目标设备的登录会话 |

### 请求与响应约定

- 用户首次登录没有 `device_id` 时由服务端分配 UUID v4，客户端保存并复用。`device_id` 不代替登录凭据。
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

尖括号中的值为占位符。

### 用户登录 · `POST /auth/login`

`username` 必填，不能全为空白，最多 64 个字符。`password` 必填，按原值验证，不去除首尾空格，最多 72 字节。跨主机登录使用 HTTPS。

`local_agent` **必填**，必须显式传 `true` 或 `false`，省略或为 `null` 返回 `100002`。首次登录可省略 `device_id` 或传空字符串。`device_name` 可选，非空时不能全为空白，最多 128 个字符；省略名称时新设备使用「未命名设备」。

```json
{"username":"alice","password":"<password>","device_name":"工作电脑","local_agent":true}
```

```json
{"code":0,"message":"success","data":{"device_id":"550e8400-e29b-41d4-a716-446655440000","access_key":"<user_access_key>","allow_control":true,"local_agent":true}}
```

新设备默认 `allow_control=true`，`local_agent` 使用请求值。已有设备须传本机保存的 `device_id`；重新登录保留 `allow_control`，以本次请求更新 `local_agent`，不覆盖名称。若返回 `300001`，表示该 ID 未登记，确认后清除本地旧 ID 并重新登录。依赖故障时保留本地 ID。

同一设备重新登录成功后旧密钥失效。会话有效期 30 天，认证通过时若剩余不超过 7 天，自动续至 30 天，密钥不变。过期后必须重新登录；当前没有心跳续期接口。数据库只保存 Access Key 的 SHA-256 摘要。

## Device Manage

[HTTP 契约](services/devicemanage/api/devicemanage.api) · [设备表与权限](docs/spec/2026-12-13-agent-manage/design.md) · [部署](README.md#本地部署-device-manage)

管理 API 监听 `18088`。所有接口均须携带调用者的 [Access 请求头](#请求与响应约定)，且调用者设备必须 `allow_control=true`。路径中的 ID 指定目标设备。

| 方法与路径 | 请求及成功结果 |
|---|---|
| `GET /devices` | 列出所有登记设备，按 ID 排序，包括已退出或登录过期设备 |
| `GET /devices/:device_id` | 查询设备详情 |
| `PUT /devices/:device_id` | 传 `device_name` 修改名称，不改变会话或权限 |
| `PUT /devices/:device_id/permissions` | 全量传 `allow_control` 和 `local_agent`，修改目标设备权限 |

权限接口的两个布尔字段均必填，省略或为 `null` 返回 `100002`：

```json
{"allow_control":true,"local_agent":false}
```

关闭 `allow_control` 后，目标设备不能管理登录态、设备、Proxy 规则或调用用户业务，但仍可用有效会话主动退出。关闭 `local_agent` 只撤销反向控制授权，不影响用户会话。权限修改不更换 Access Key，也不改变过期时间。同名更新和相同权限更新不会刷新 `updated_at`。

设备详情示例（从未登录时省略 `user_last_login_at`）：

```json
{"device_id":"ad42d74e-ab98-44e9-9f82-1d91b7cbccb7","device_name":"家庭电脑","allow_control":true,"local_agent":true,"user_last_login_at":"2026-12-13T08:00:00Z","created_at":"2026-12-13T08:00:00Z","updated_at":"2026-12-13T08:00:00Z"}
```

原配对码、配对和解绑接口已删除：`POST /device/pair-code`、`POST /device/pair`、`DELETE /devices/:device_id/pair`。

## 登录态管理

### 查看登录列表 · `GET /auth/logins`

无需请求参数。列出 Access Key 存在且尚未过期的会话，包括 `allow_control=false` 但仍未退出的设备；不要求 `local_agent=true`，也不查询在线状态。`is_current` 表示是否为当前请求的设备。需要设备名称时，前端可用 `device_id` 关联设备列表。没有记录时 `items` 为空数组。

```json
{
  "code": 0,
  "message": "success",
  "data": {
    "items": [
      {"device_id":"550e8400-e29b-41d4-a716-446655440000","is_current":true,"allow_control":true,"local_agent":true},
      {"device_id":"ad42d74e-ab98-44e9-9f82-1d91b7cbccb7","is_current":false,"allow_control":false,"local_agent":true}
    ]
  }
}
```

### 主动退出 · `POST /auth/logout`

不传请求体，只要求当前会话有效，不要求 `allow_control=true`。仅退出请求头对应的当前会话。若请求期间已重新登录，旧密钥不能删除新会话。退出成功后客户端清除本地 `access_key`，保留 `device_id`；设备记录和两个权限开关不变。

请求头格式正确，但 SQL 中已无有效会话（包括自然过期、已退出或被撤销）时，返回 HTTP `200`：

```json
{"code":100006,"message":"登录态已过期","data":null}
```

缺少认证头、格式错误或密钥与现有记录不匹配时仍返回 `100006`「未认证或凭据无效」。数据库或设备服务不可用不视为过期。

### 强制下线 · `DELETE /auth/logins/:device_id`

不传请求体。路径中的 `device_id` 取自登录列表中的目标记录，请求头仍使用操作者自己的凭据。调用者必须 `allow_control=true`。撤销只清除目标会话，不删除设备，也不修改两个权限开关。

```http
DELETE /auth/logins/ad42d74e-ab98-44e9-9f82-1d91b7cbccb7 HTTP/1.1
Authorization: Bearer <user_access_key>
X-Device-ID: 550e8400-e29b-41d4-a716-446655440000
```

目标已下线或设备 ID 没有记录时也返回成功。主动退出和强制下线的成功响应相同：

```json
{"code":0,"message":"success","data":null}
```

## Access 业务码

| `code` | 含义 |
|---|---|
| `0` | 成功 |
| `100001` | 参数不合法，例如设备 ID 不是 UUID v4 |
| `100002` | 缺少必要参数，包括未显式提供 `local_agent` 或权限字段 |
| `100003` | 请求体格式错误或解析失败 |
| `100006` | 账号密码错误、未登录或认证凭据无效 |
| `100007` | 设备未开放 `allow_control`，无权执行管理操作 |
| `300001` | 设备 ID 不存在 |
| `900001` | 服务内部错误，例如登录成功结果缺少访问密钥 |
| `900002` | 服务暂不可用 |
| `900003` | 操作超时 |
| `900004` | 数据存储服务异常 |

接口声明：[access.api](services/access/api/access.api)

## Proxy HTTP API

默认地址 `http://127.0.0.1:18080`。管理和转发请求都要带上[调用者的认证头](#请求与响应约定)，且调用者设备必须 `allow_control=true`。`/proxy/rules` 下的[固定接口](services/proxy/api/proxy.api) 仅允许 User 调用，不受动态规则控制。设备控制权限校验通过后，业务请求仍须命中允许用户调用的规则。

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
| `allow_user`、`allow_agent` | boolean | 各自默认 `false`，是能力级授权，与设备级 `allow_control`、`local_agent` 不互相替代 |
| `description` | string | 可选，默认空字符串 |

**PUT 是全量替换。** 省略可选字段会恢复默认值；只想停用时使用 PATCH。禁用的规则仍占用路由。相同目标和方法下，`/items/{id}` 与 `/items/{key}` 属于相同匹配范围，不能同时注册。`{id}` 只匹配一个路径段，不支持多段通配。`GET` 不自动开放 `HEAD`，`/items` 与 `/items/` 不等价。

### 示例：注册后由用户调用

假设已为 `mem` 配好地址和内部密钥，且目标应用提供 `POST /v1/search`。示例中的地址、路径和业务请求体仅用于说明转发方式。先由 User 注册规则：

```http
POST /proxy/rules HTTP/1.1
Host: 127.0.0.1:18080
Authorization: Bearer <user_access_key>
X-Device-ID: 550e8400-e29b-41d4-a716-446655440000
Content-Type: application/json

{"action":"mem.search","target":"mem","method":"POST","path":"/v1/search","protocol":"http","allow_user":true,"allow_agent":false,"enabled":true,"description":"检索记忆"}
```

User 可以通过 `GET /proxy/rules/mem.search` 查询已生效的配置。这条规则允许用户调用。用户使用登录得到的 Access Key 请求业务接口：

```http
POST /mem/v1/search?limit=5 HTTP/1.1
Host: 127.0.0.1:18080
Authorization: Bearer <user_access_key>
X-Device-ID: ad42d74e-ab98-44e9-9f82-1d91b7cbccb7
Content-Type: application/json

{"query":"用户的兴趣爱好"}
```

目标收到 `POST /v1/search?limit=5` 和相同的业务请求体。若设备未开放 `allow_control`，或规则只开放 `allow_agent`，用户调用会得到 `403 / 200005`。禁用规则后再次请求得到 `403 / 200003`；删除后，若没有其他匹配规则，则得到 `404 / 200002`。

### 动态转发

调用地址为 `/{target}/{上游原始路径}`。客户端拼接 URL 时要保留目标前缀；查询串不参与匹配。业务请求无需提交 Action，也不能指定实际部署地址。

| 协议 | 调用约定 |
|---|---|
| `http` | 按上游业务契约发送请求；默认转发超时 30 秒 |
| `sse` | Proxy 向上游发送 `Accept: text/event-stream`；客户端按事件流读取，不等待完整 JSON |
| `websocket` | 通过 GET 发起 WebSocket 升级，握手时携带凭据；升级后透明双向传输，不逐条鉴权 |

SSE 和 WebSocket 不使用普通 HTTP 的 30 秒转发超时。禁用规则或退出后，已有连接不会被主动断开，新请求和重连重新鉴权。浏览器原生 `EventSource` 和 `WebSocket` 不能直接设置这两个认证头；SSE 可用支持请求头的 `fetch` 读取流。当前没有基于查询参数的替代认证方式。

外部调用方只提交 Access 凭据。转发前 Proxy API 移除 `Authorization`、`X-Device-ID` 和旧的 `X-Icarus-Identity-Type`，覆盖 `X-I-Key`（目标独享的内部密钥）与 `X-I-Type`（用户请求为 `user`）。目标应用须先校验密钥，再信任身份。配置见 [Proxy 部署说明](README.md#本地部署-proxy)。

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
| 401 | `200004` | 身份认证失败 | 核对调用者设备与凭据，必要时重新登录 |
| 403 | `200005` | 权限不足 | 检查设备 `allow_control`、调用身份和规则授权字段 |
| 400 | `200006` | 请求协议不匹配 | 检查 WebSocket 握手和路由协议 |
| 503 | `200007` | 认证服务不可用 | 检查 Proxy RPC、Access RPC、Device Manage RPC 及数据库；不代表登录失效 |
| 502 | `200008` | 目标服务不可用 | 检查上游连接及目标根地址 |
| 504 | `200009` | 目标服务响应超时 | 检查上游响应时间和 `ForwardTimeout` |
| 500 | `200010` | 代理服务内部错误 | 检查持久化、目标密钥映射及代理配置 |
| 400 | `200011` | 规则无效或路由冲突 | 检查管理请求格式、字段、目标和模板歧义 |
| 409 | `200012` | 能力已注册 | 查询现有 Action，需要替换时使用 PUT |

动态代理先匹配规则，再认证调用者，因此未注册路径不一定先返回 `401`。上游返回的状态和业务响应不重新包装；不要只凭 HTTP 状态推断错误来自 Proxy。流已开始或协议已升级时，不会再向流内追加上述 JSON。
