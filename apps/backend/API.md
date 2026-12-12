# Icarus Backend HTTP API

[部署说明](README.md) · [Access 设计](docs/spec/2026-12-12-access/design.md) · [内部 RPC](RPC.md)

客户端直接请求 Access API，默认地址为 `http://127.0.0.1:18086`。Proxy 的 `18080` 端口目前只提供健康检查，不转发 `/auth` 请求。

## Access 接口一览

| 方法与路径 | 调用者 | 用途 |
|---|---|---|
| `POST /auth/login` | 无需登录 | 用户用账号密码登录 |
| `POST /auth/pair-key` | User | 签发一次性配对密钥 |
| `POST /auth/pair` | 无需登录 | Agent 用配对密钥建立登录态 |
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

## 登录与配对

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

### 签发配对密钥 · `POST /auth/pair-key`

使用 User 的认证请求头，不传请求体。将返回的 `pair_key` 交给目标 Agent，不要交给它用户密码或 User 的 `access_key`。`expires_in` 的单位是秒。

```json
{"code":0,"message":"success","data":{"pair_key":"<pair_key>","expires_in":300}}
```

### Agent 配对 · `POST /auth/pair`

提交未使用且未过期的 `pair_key` 和 **Agent 自己的** `device_id`，两者均必填。不需要 User 的认证请求头。

```json
{"pair_key":"<pair_key>","device_id":"ad42d74e-ab98-44e9-9f82-1d91b7cbccb7"}
```

```json
{"code":0,"message":"success","data":{"access_key":"<agent_access_key>"}}
```

配对密钥只能成功使用一次。Agent 登录态不设固定有效期，重启后可复用保存的密钥。重新配对成功会替换同一设备上的旧 Agent 密钥，不影响 User。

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
| `100006` | 账号密码错误、配对密钥失效、未登录或认证凭据无效 |
| `100007` | 账号禁用或身份无权执行操作 |
| `900001` | 服务内部错误，例如登录成功结果缺少访问密钥 |
| `900002` | 服务暂不可用 |
| `900003` | 操作超时 |
| `900004` | 数据存储服务异常 |

## Proxy 健康检查

`GET http://127.0.0.1:18080/healthz` 无需登录。正常返回 HTTP `200` 和 `{"status":"ok"}`，不使用 Access 响应格式，也不检查 Access、PostgreSQL 或 Redis 的可用性。

接口声明：[access.api](services/access/api/access.api) · [proxy.api](services/proxy/proxy.api)
