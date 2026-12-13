# Access：身份认证与登录态管理

Icarus 有一个 User 和一个逻辑 Agent，两者都可以在多台设备上登录。`device_id` 是客户端首次启动时生成并保存的 UUID v4，标识客户端实例，不代表物理设备，也不能代替登录凭据。

同一身份在同一客户端只保留一个登录态。重新登录或配对成功后，新 `access_key` 替换旧密钥。User 和 Agent 的登录态相互独立，即使共用同一个 `device_id`，用户退出也不会让 Agent 下线。

## 建立登录态

- **User 登录**：客户端提交账号、密码和 `device_id`。Access 从 PostgreSQL 查询用户，验证密码和账号状态，在 Redis 写入登录态并返回 `access_key`。
- **Agent 配对**：已登录的 User 申请有效期为 5 分钟的 `pair_key`，交给目标设备。Agent 提交该密钥和自己的 `device_id`。Access 在 Redis 中一次完成密钥校验、Agent 登录态写入和配对密钥删除，再返回 Agent 自己的 `access_key`。同一密钥只能成功配对一次。

## 认证与续期

登录和配对不要求已有登录态。其他请求依次经过以下环节：

1. 客户端携带 `Authorization: Bearer <access_key>` 和 `X-Device-ID: <device_id>`。HTTP 中间件将这两个请求头转为 gRPC Metadata，不判断身份。
2. RPC 拦截器比对 Redis 中该设备的 User 和 Agent 登录态。验证通过后，将身份和设备信息写入当前请求的 Context；验证失败则不执行业务逻辑。
3. 业务逻辑从 Context 获取操作者身份，判断能否执行当前操作。例如，Agent 即使已登录，也不能签发配对密钥。

User 登录态有效期为 30 天，认证通过时若剩余不超过 7 天，自动续至 30 天，密钥不变。Agent 登录态不设固定期限，重启后可复用本地保存的密钥。登录态仅保存在 Redis 中，失效后 User 需重新登录，Agent 需重新配对。

## 向 Proxy 提供已认证身份

`/access.Access/GetIdentity` 是内部一元 RPC，没有对应的 `/auth` HTTP 接口。调用者发送空的 `GetIdentityRequest`，凭据只放在 Metadata 中。[RequireLogin](../../../common/interceptor.go) 负责校验、续期并写入 Context；[GetIdentity](../../../services/access/rpc/internal/logic/getidentitylogic.go) 从 Context 读取 `identity_type` 和 `device_id`，不再查询 Redis，也不返回访问密钥。

凭据缺失、重复、无效或登录态已失效时返回 `Unauthenticated`。`DeadlineExceeded` 和 `Unavailable` 表示未能完成认证，不代表用户已退出。与其他 Access 方法不同，`GetIdentity` 没有业务码，调用方根据 gRPC 状态判断成功与否。

[Proxy](../2026-12-13-proxy/design.md) 用该结果判断调用者能否管理规则或调用具体 Action。Access 不读取代理规则，也不签发目标应用的 `X-I-Key`。退出或撤销登录态会影响下一次认证，不主动关闭 Proxy 已升级的连接。

相关验证：[身份查询、匿名请求和登录态失效测试](../../../services/access/rpc/access_test.go)。

## 查看与结束登录态

- **查看**：只有 User 可以列出有效登录态。列表按身份和设备标记当前项，不返回密钥，也不表示设备在线。
- **退出**：User 和 Agent 都可以退出自己。删除前再次比对当前密钥，避免旧请求误删同一设备的新登录态。
- **撤销**：只有 User 可以按目标身份和 `device_id` 强制下线。目标已下线时仍返回成功，其他身份和设备不受影响。

接口定义见 [HTTP API](../../../services/access/api/access.api) 和 [RPC](../../../services/access/rpc/access.proto)。
