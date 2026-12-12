# Icarus Backend RPC

[部署说明](README.md) · [HTTP API](API.md) · [Protobuf 契约](services/access/rpc/access.proto) · [Go 客户端](services/access/rpc/access/access.go)

## 服务与地址

当前只有 Access 注册了业务 RPC。下面是本地默认地址，各进程还提供标准 gRPC 健康检查。

| 进程 | 监听地址 | 业务服务 |
|---|---|---|
| `interaction` | `127.0.0.1:18081` | 暂无 |
| `device` | `127.0.0.1:18082` | 暂无 |
| `conversation` | `127.0.0.1:18083` | 暂无 |
| `configuration` | `127.0.0.1:18084` | 暂无 |
| `access/rpc` | `127.0.0.1:18085` | `access.Access` |

健康检查调用 `/grpc.health.v1.Health/Check`，请求中的 `service` 传空字符串，正常返回 `SERVING`。该结果只表示进程可响应，不保证业务依赖可用。

## Access 调用约定

服务全名为 `access.Access`，方法全路径为 `/access.Access/<方法名>`，均为一元 RPC。`Login` 和 `Pair` 无需已有登录态，其他四个方法必须通过 gRPC Metadata 传入调用者凭据：

```text
authorization: Bearer <access_key>
x-device-id: <device_id>
```

每个键只能出现一次。`device_id` 是客户端实例的 UUID v4。调用方不传自己的身份类型；[认证拦截器](common/interceptor.go) 根据凭据确定身份并写入服务端 Context。User 登录态有效期为 30 天，剩余不超过 7 天时认证成功即自动续期；Agent 登录态不设固定期限。

Go 调用示例，`client` 为 `access.Access`，`ctx` 为调用方的 `context.Context`：

```go
ctx = metadata.AppendToOutgoingContext(ctx,
    "authorization", "Bearer "+accessKey,
    "x-device-id", deviceID,
)
res, err := client.ListLogins(ctx, &access.ListLoginsRequest{})
if err != nil {
    // gRPC 调用失败，不能读取业务结果。
    return err
}
if res.Code != 0 {
    return fmt.Errorf("查询登录态失败：%d %s", res.Code, res.Message)
}
```

## 方法与消息

下表列出每个方法的全部请求字段。非空请求的字段均为必填 `string`。空请求仍需传对应的空消息，认证信息不放在消息体内。

| 方法 | 请求消息 | 响应消息 | 调用者 |
|---|---|---|---|
| `Login` | `LoginRequest { username, password, device_id }` | `LoginResponse` | 无需登录 |
| `IssuePairKey` | `IssuePairKeyRequest {}` | `PairKeyResponse` | User |
| `Pair` | `PairRequest { pair_key, device_id }` | `LoginResponse` | 无需登录 |
| `Logout` | `LogoutRequest {}` | `EmptyResponse` | User、Agent |
| `ListLogins` | `ListLoginsRequest {}` | `LoginListResponse` | User |
| `RevokeLogin` | `RevokeLoginRequest { identity_type, device_id }` | `EmptyResponse` | User |

### 响应字段

所有响应都包含 `code: int32` 和 `message: string`。`code = 0` 表示业务成功；失败时不设置 `data`，不要依赖 `message` 文本判断结果。

| 响应消息 | 成功时的 `data` |
|---|---|
| `LoginResponse` | `LoginResult`：`access_key: string`，用于后续请求 |
| `PairKeyResponse` | `PairKey`：`pair_key: string`、`expires_in: int64`（秒，当前为 300） |
| `LoginListResponse` | `LoginList`：`items: repeated LoginInfo` |
| `EmptyResponse` | 没有 `data` 字段，只返回业务码和消息 |

`LoginInfo` 包含 `identity_type: string`（`user` 或 `agent`）、`device_id: string` 和 `is_current: bool`。只有身份与设备均匹配当前调用者的记录才标为当前项，列表不返回访问密钥。

### 操作语义

- `Login`：用户名不能全为空白，最多 64 个字符；密码按原值验证。成功后替换同一设备的 User 登录态。
- `IssuePairKey` → `Pair`：User 先签发临时密钥，Agent 再用该密钥和自身设备 ID 配对。配对成功时一次性消费密钥并替换该设备的 Agent 登录态。过期或重复使用不会覆盖已有登录态。
- `Logout`：仅删除与当前凭据匹配的登录态。若凭据已被同设备的新登录替换，不删除新登录态。
- `ListLogins` → `RevokeLogin`：User 可从列表中选择目标。撤销请求体中的 `identity_type` 和 `device_id` 指向目标，Metadata 对应操作者。无需目标密钥；调用者认证有效时，目标已下线仍返回成功。

## 错误处理

**先检查 gRPC 状态，再检查业务码。** 例如，未携带有效凭据调用 `ListLogins` 会收到 gRPC `Unauthenticated`；以有效 Agent 身份调用则收到 gRPC `OK`，但响应的 `code` 为 `100007`。

| 层次 | 状态或业务码 | 含义 |
|---|---|---|
| gRPC | `Unauthenticated` | 认证 Metadata 缺失、重复、格式不正确，或凭据已失效 |
| gRPC | `DeadlineExceeded` / `Unavailable` | 认证超时或服务不可用，不能据此判断登录态已失效 |
| 业务 | `100001` / `100002` | 参数不合法 / 缺少必要参数 |
| 业务 | `100006` | 账号密码错误、配对密钥无效，或退出时登录态已失效 |
| 业务 | `100007` | 账号禁用或当前身份无权操作 |
| 业务 | `900003` / `900004` | 业务处理超时 / 存储服务异常 |
