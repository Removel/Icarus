# Access：身份认证与登录态管理

Access 只处理单一用户在多台设备上的登录。服务配对由 [Device Manage](../2026-12-13-agent-manage/design.md) 管理，既不是用户登录的前提，也不会产生登录态。

## 建立登录态

1. Access 启动时读取 `ICARUS_BACKEND_USERNAME` 和 `ICARUS_BACKEND_PASSWORD`，在内存中保存用户名与 bcrypt 哈希，不直接连接 PostgreSQL。
2. `POST /auth/login` 接收账号、密码和可选的 `device_id`、`device_name`。凭据校验成功后调用 `RegisterDevice`。无 ID 时分配 UUID v4，已有设备只更新最近登录时间。未知 ID 返回 `300001`，不补建。
3. Access 将随机凭据写入 Redis 的 `auth:login:<device_id>`，覆盖同一设备的旧登录态，成功后返回 `device_id` 和 `access_key`。登记和 Redis 写入不是同一事务，最近登记时间不代表登录态有效。仅当首次登录新建设备后写 Redis 失败，Access 才调用 DeviceManage 的内部 `DeleteDevice` 补偿。补偿有独立超时，若失败则记录错误，不覆盖原登录失败原因。已有设备不触发删除。

## 认证与续期

客户端携带 `Authorization: Bearer <access_key>` 和 `X-Device-ID: <device_id>`。HTTP 中间件转为 gRPC Metadata，RPC 拦截器验证 Redis 登录态后将当前设备 ID 和访问凭据写入 Context。登录态有效期为 30 天，剩余不超过 7 天时认证通过即续至 30 天，密钥不变。旧 Agent 登录态不参与认证或列表。

## 供其他模块校验登录态

`/access.Access/CheckLogin` 是内部 RPC，不暴露 HTTP 入口。请求和响应均为空消息，凭据只放在 Metadata 中。[RequireLogin](../../../common/interceptor.go) 在 Redis 中原子校验并按需续期。[CheckLogin](../../../services/access/rpc/internal/logic/checkloginlogic.go) 只确认 Context 中存在已验证的登录记录，不重复访问 Redis。

调用方只看 gRPC 状态：`OK` 表示登录有效，`Unauthenticated` 表示凭据缺失、重复、无效或登录已过期。`DeadlineExceeded` 和 `Unavailable` 表示认证未完成，不能据此判定用户已退出。

设备管理 API 用它校验用户请求。[Proxy](../2026-12-13-proxy/design.md) 对用户请求另行检查能力规则中的 `allow_user`。退出或撤销影响后续认证，不主动关闭 Proxy 已升级的连接。

相关验证：[登录校验、续期和退出测试](../../../services/access/rpc/access_test.go)。

## 查看与结束登录态

```mermaid
flowchart TD
    S["已登录：access_key 有效"] --> Q["GET /auth/logins：User 查看有效登录态"]
    S --> C{"RequireLogin 校验当前凭据"}
    C -->|有效| V["继续处理，剩余不超过 7 天时续至 30 天"]
    C -->|过期或已撤销| N["未登录：需重新登录"]
    C -->|认证服务不可用| E["本次认证未完成，不能判定已退出"]
    S -->|"POST /auth/logout"| N
    S -->|"DELETE /auth/logins/:device_id"| N
```

`GET /auth/logins` 从 Redis 列出有效的用户登录态，每项只含 `device_id` 和 `is_current`。它不查询设备资料，也不要求服务已配对或在线。前端需要组合展示时按 `device_id` 关联设备列表。

`POST /auth/logout` 只退出自己，并在删除前再次比对凭据，避免误删并发产生的新登录态。`DELETE` 仅撤销指定设备的用户登录态，目标已下线仍视为成功。退出或撤销均不改变设备资料和配对关系。

接口定义见 [HTTP API](../../../services/access/api/access.api) 和 [RPC](../../../services/access/rpc/access.proto)。
