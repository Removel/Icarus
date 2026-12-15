# Icarus Backend RPC

[部署说明](README.md) · [HTTP API](API.md) · [Proxy RPC](#proxy-rpc) · [Access RPC](#access-调用约定)

本文面向 Backend 服务调用方。客户端登录、配对和业务转发请使用 HTTP 入口。所有业务 RPC 均为一元调用，SSE 数据和 WebSocket 帧不会经过 gRPC。

## 服务与地址

Access、Device Manage 和 Proxy 提供业务 RPC。下面是本地默认地址。除 Proxy 外各进程还提供标准 gRPC 健康检查。

| 进程 | 监听地址 | 业务服务 |
|---|---|---|
| `interaction` | `127.0.0.1:18081` | 暂无 |
| `devicemanage/rpc` | `127.0.0.1:18082` | `devicemanage.DeviceManage` |
| `conversation` | `127.0.0.1:18083` | 暂无 |
| `configuration` | `127.0.0.1:18084` | 暂无 |
| `access/rpc` | `127.0.0.1:18085` | `access.Access` |
| `proxy/rpc` | `127.0.0.1:18087` | `proxy.Proxy` |

健康检查调用 `/grpc.health.v1.Health/Check`，请求中的 `service` 传空字符串，正常返回 `SERVING`。该结果只表示进程可响应，不保证业务依赖可用。

## 公共认证与返回约定

Proxy 业务方法和 Access 的 `CheckLogin`、`ListLogins`、`RevokeLogin`、`Logout` 的调用方通过 gRPC Metadata 各传一次以下两个键。不要将凭据放进请求消息，也不要提交 `X-I-Key` 或 `X-I-Type`。这两个内部头只用于 Proxy API 向目标应用发出的 HTTP 请求。

```text
authorization: Bearer <access_key>
x-device-id: <device_id>
```

`device_id` 是调用者的 UUID v4。Proxy RPC 只把以上两个键转交给 `Access.CheckLogin`，不会采信调用者自报的身份。以下 Go 示例假设 `ctx` 尚无认证 Metadata，使用同一个 `authCtx` 时不要重复追加凭据。

```go
authCtx := metadata.AppendToOutgoingContext(ctx,
    "authorization", "Bearer "+accessKey,
    "x-device-id", deviceID,
)
```

**先检查 gRPC 状态。** 不同方法的响应结构不同，不能对所有方法统一读取 `res.Code`。

| 方法组 | gRPC `OK` 后如何判断结果 |
|---|---|
| Access 的 `CheckLogin` | 只检查 gRPC 状态，成功时返回空消息 |
| Access 其他方法 | 检查 `code`，为 `0` 才成功 |
| Proxy 六个规则管理方法 | 直接读取 `Rule`、`RuleList` 或空消息 `Empty`，没有业务码 |
| Proxy 的 `Resolve` | 还需 `code=0` 才可转发，非零时不得使用上游信息 |

## Device Manage RPC

[契约](services/devicemanage/rpc/devicemanage.proto) · [客户端](services/devicemanage/rpc/devicemanage/devicemanage.go) · [管理 HTTP 接口](API.md#device-manage)

`/devicemanage.DeviceManage/` 下的方法不接受终端登录凭据代替服务认证。Device Manage API 先调用 `Access.CheckLogin` 校验用户登录态（`Pair` 除外），再用 `common.ServiceContext` 重建 outgoing Metadata，仅设置 `x-service-key`。管理 API 的服务凭据用于下表前六个方法；Access RPC 的独立服务凭据只能调用 `RegisterDevice` 和 `DeleteDevice`。两者不得混用或转发到目标应用。

| 方法 | 请求 → 响应 | 说明 |
|---|---|---|
| `IssuePairCode` | `Empty` → `PairCode` | `pair_code` 为 6 位数字字符串，保留前导零，`expires_in=300` |
| `Pair` | `PairRequest` → `PairResult` | `pair_code` 和可选的 `device_id, device_name` → `device_id`。已配对设备提交有效码时返回 `AlreadyExists`，保留该码和原有效期 |
| `ListDevices` | `Empty` → `DeviceList` | `items: repeated Device`，不查询在线状态 |
| `GetDevice` | `DeviceRequest` → `Device` | 按 `device_id` 查询 |
| `UpdateDevice` | `UpdateRequest` → `Empty` | `device_id, device_name`，只修改名称 |
| `UnpairDevice` | `DeviceRequest` → `Empty` | 清除服务配对，保留设备及用户登录记录；重复操作仍成功 |
| `RegisterDevice` | `RegisterDeviceRequest` → `RegisterDeviceResponse` | `device_id` 为空则生成 UUID v4，`device_name` 只在创建时使用；已有设备仅更新登录时间，未登记的 ID 返回 `NotFound`；成功返回 `device_id` |
| `DeleteDevice` | `DeviceRequest` → `Empty` | 仅供 Access 补偿首次登录写 Redis 失败。按 `device_id` 清理未再使用的新记录；目标不存在或已经发生后续变更时不删除，重复补偿仍成功。无 HTTP 入口 |

这些方法使用 gRPC 状态，无业务码。非法输入为 `InvalidArgument`，查询或修改不存在的实例为 `NotFound`，凭据错误为 `Unauthenticated`，越权为 `PermissionDenied`，存储错误为 `Internal`。成功的 `Empty` 不含字段。

配对和解除配对不影响用户登录。管理 RPC 不回调 Access。

## Proxy RPC

[Protobuf 契约](services/proxy/rpc/proxy.proto) · [Go 客户端](services/proxy/rpc/proxy/proxy.go) · [设计](docs/spec/2026-12-13-proxy/design.md)

方法全路径为 `/proxy.Proxy/<方法名>`。前六个方法只允许 User 调用，`Resolve` 在校验用户登录态后检查目标能力的 `allow_user`。

| 方法 | 请求 → 响应 | 语义 |
|---|---|---|
| `ListRules` | `Empty` → `RuleList` | 从当前快照读取全部规则，包括禁用项，按 Action 升序返回 |
| `GetRule` | `RuleKey` → `Rule` | 按 `action` 精确查询 |
| `CreateRule` | `Rule` → `Empty` | 创建新 Action，拒绝重复名称或路由冲突 |
| `UpdateRule` | `Rule` → `Empty` | 以 `action` 定位并整体替换已有记录，不合并省略字段 |
| `SetRuleEnabled` | `EnabledRequest` → `Empty` | 仅设置指定 Action 的总开关 |
| `DeleteRule` | `RuleKey` → `Empty` | 删除已有规则，释放对应路由 |
| `Resolve` | `ResolveRequest` → `ResolveResponse` | 匹配并鉴权，不发送实际业务请求 |

### 管理消息

- `Empty` 是 `proxy.Empty` 空消息。`RuleKey` 只有 `action: string`。`RuleList.items` 是 `repeated Rule`。
- `Rule` 的字符串字段为 `action`、`target`、`method`、`path`、`protocol`、`description`；布尔字段为 `enabled`、`allow_user`、`allow_agent`。创建和替换均需传 `action`。`protocol` 为空时按 `http` 处理。字段取值和路径约束见 [规则字段](API.md#规则字段)。
- `EnabledRequest` 包含 `action: string` 和 `enabled: bool`。Protobuf 的普通 `bool` 未赋值时为 `false`；启用时必须明确设为 `true`。

成功写入后，同一 RPC 实例的后续查询和匹配使用新快照。校验或保存失败不会发布候选快照。规则变更不会主动关闭已放行的连接。

### Resolve：供 Proxy API 使用

| `ResolveRequest` 字段 | 类型 | 示例与含义 |
|---|---|---|
| `target` | string | `mem`，取自对外路径第一段，不是 URL |
| `method` | string | `POST`，原始 HTTP 方法 |
| `path` | string | `/v1/search`，去掉目标前缀的实际路径；不传模板、查询串或请求体 |
| `websocket` | bool | 仅合法 WebSocket 升级请求为 `true`。普通 HTTP 和 SSE 均为 `false`，由命中规则区分 |

`ResolveResponse.code` 为 `int32`。成功时另有三个 `string`：`upstream` 是目标根地址，`protocol` 是 `http`、`sse` 或 `websocket`，用户请求的 `identity_type` 由 Proxy 设为 `user`。响应不含设备 ID、访问凭据或内部密钥。调用方不能缓存放行结果供其他请求复用。

Go 示例：`client` 为生成的 `proxy.Proxy`，`authCtx` 已带当前调用者的凭据。

```go
res, err := client.Resolve(authCtx, &proxy.ResolveRequest{
    Target: "mem", Method: "POST", Path: "/v1/search",
})
if err != nil {
    return err
}
if res.Code != 0 {
    return fmt.Errorf("代理未放行：%d", res.Code)
}
// 此时才可读取 res.Upstream、res.Protocol 和 res.IdentityType。
```

`Resolve` 在调用 Access 之前依次检查目标、路由、开关和 WebSocket 升级标记。以下四种结果返回 gRPC `OK`，但只设置非零 `code`：

| `code` | 含义 | HTTP 映射 |
|---|---|---|
| `200001` | `Targets` 中没有该目标 | 404 |
| `200002` | 目标存在，方法与路径未匹配 | 404 |
| `200003` | 命中规则但未启用 | 403 |
| `200006` | 规则是否要求 WebSocket 与请求标记不一致 | 400 |

### Proxy 的 gRPC 错误

| gRPC 状态 | 触发条件 | Proxy API 映射 |
|---|---|---|
| `Unauthenticated` | Access 拒绝凭据 | `401 / 200004` |
| `PermissionDenied` | `Resolve` 匹配的能力未向用户开放 | `403 / 200005` |
| `NotFound` | 管理操作指定的 Action 不存在 | `404 / 200002` |
| `AlreadyExists` | 创建时 Action 已存在 | `409 / 200012` |
| `InvalidArgument` | 规则不合法、目标未配置或路由冲突 | `400 / 200011` |
| `Unavailable` / `DeadlineExceeded` | 认证依赖不可用或 RPC 超时；不能据此判断登录态失效 | `503 / 200007` |
| `Internal` | 规则持久化失败 | `500 / 200010` |

`Resolve` 放行后仍可能因 API 未配置内部密钥或目标服务连接失败而无法转发。这些错误发生在 HTTP 层，不是 RPC 业务码。详见 [Proxy 错误响应](API.md#proxy-错误响应)。

## Access 调用约定

[Protobuf 契约](services/access/rpc/access.proto) · [Go 客户端](services/access/rpc/access/access.go) · [设计](docs/spec/2026-12-12-access/design.md)

方法全路径为 `/access.Access/<方法名>`。除 `Login` 外，认证信息由[公共 Metadata](#公共认证与返回约定) 提供。

[认证拦截器](common/interceptor.go) 校验凭据并将当前设备和凭据写入服务端 Context。User 登录态有效期为 30 天，剩余不超过 7 天时认证成功即自动续期。

Go 示例：`client` 为 `access.Access`。`CheckLogin` 仅供 RPC 使用，不存在同名 HTTP 接口。

```go
if _, err := client.CheckLogin(authCtx, &access.CheckLoginRequest{}); err != nil {
    return err
}
```

## 方法与消息

下表列出每个方法的全部请求字段。非空请求的字段均为必填 `string`。空请求仍需传对应的空消息，认证信息不放在消息体内。

| 方法 | 请求消息 | 响应消息 | 调用者 |
|---|---|---|---|
| `Login` | `LoginRequest { username, password, device_id?, device_name? }` | `LoginResponse` | 无需登录 |
| `CheckLogin` | `CheckLoginRequest {}` | `CheckLoginResponse` | User |
| `Logout` | `LogoutRequest {}` | `EmptyResponse` | User |
| `ListLogins` | `ListLoginsRequest {}` | `LoginListResponse` | User |
| `RevokeLogin` | `RevokeLoginRequest { device_id }` | `EmptyResponse` | User |

### 响应字段

`CheckLogin` 的请求和响应消息均为空，凭据只放在 Metadata 中。`OK` 表示当前用户登录态有效；`Unauthenticated` 表示凭据无效或已过期；`DeadlineExceeded` 或 `Unavailable` 表示本次校验未完成。此方法不返回身份、设备 ID 或密钥。调用其他受保护的 Access 方法时无需先调用 `CheckLogin`，拦截器会执行相同校验。

其他 Access 响应都包含 `code: int32` 和 `message: string`。`code = 0` 表示业务成功；失败时不设置 `data`，不要依赖 `message` 文本判断结果。

| 响应消息 | 成功时的 `data` |
|---|---|
| `LoginResponse` | `LoginResult`：`access_key: string`，同时返回 `device_id: string` |
| `LoginListResponse` | `LoginList`：`items: repeated LoginInfo` |
| `EmptyResponse` | 没有 `data` 字段，只返回业务码和消息 |

`LoginInfo` 只包含 `device_id: string` 和 `is_current: bool`。设备 ID 与当前请求的设备 ID 一致时标为当前项。登录列表只查 Redis，不按服务配对或在线状态过滤。

### 操作语义

- `Login`：用户名不能全为空白，最多 64 个字符；密码按原值验证。校验通过后调用 `RegisterDevice`，登记成功后才替换该设备的 User 登录态。`device_id` 可省略；`device_name` 可省略，非空时最多 128 个字符且不能全为空白。
- `Logout`：仅删除与当前凭据匹配的登录态。认证时登录记录已不存在，返回 gRPC `Unauthenticated`「登录态已过期」。若凭据已被同设备的新登录替换，不删除新登录态。
- `ListLogins` → `RevokeLogin`：User 可从列表中选择目标。撤销请求只传目标列表项的 `device_id`，Metadata 对应操作者。无需目标密钥；调用者认证有效时，目标已下线仍返回成功。

## 错误处理

**先检查 gRPC 状态，再检查业务码。** 例如，未携带有效凭据调用 `ListLogins` 会收到 gRPC `Unauthenticated`。

| 层次 | 状态或业务码 | 含义 |
|---|---|---|
| gRPC | `Unauthenticated` | 认证 Metadata 缺失、重复、格式不正确，或凭据已失效 |
| gRPC | `DeadlineExceeded` / `Unavailable` | 认证超时或服务不可用，不能据此判断登录态已失效 |
| 业务 | `100001` / `100002` | 参数不合法 / 缺少必要参数 |
| 业务 | `100006` | 账号密码错误，或退出时登录态已失效 |
| 业务 | `100007` | 当前身份无权操作 |
| 业务 | `300001` | User 登录提供的设备 ID 不存在 |
| 业务 | `900002` | 设备登记或认证服务不可用 |
| 业务 | `900003` / `900004` | 业务处理超时 / 存储服务异常 |
