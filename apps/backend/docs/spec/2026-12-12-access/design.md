# Access：身份认证与登录态管理

Icarus 有一个 User 和一个逻辑 Agent，两者都可以在多台设备上登录。`device_id` 是客户端首次启动时生成并保存的 UUID v4，标识客户端实例，不代表物理设备，也不能代替登录凭据。

同一身份在同一客户端只保留一个登录态，重新登录成功后新 `access_key` 替换旧值。即便共用 `device_id`，User 与 Agent 的登录态也互相独立。

## 建立登录态

User 用账号密码登录，Agent 用[配对时取得的长期密钥](../2026-12-13-agent-manage/design.md#首次配对和重新配对)登录。两个 HTTP 入口都在 `18086`，成功后客户端拿到的都是 `access_key`。下图把 Access API 和 RPC 合并为一列，展示成功路径。

```mermaid
sequenceDiagram
    participant C as 客户端
    participant A as Access
    participant M as Agent Manage RPC
    participant R as Redis
    alt User 登录
        C->>A: POST /auth/login（账号、密码、device_id）
        A->>A: Login 校验 PostgreSQL 账号、密码与启用状态
        A->>R: 写入 User 登录态
    else 已配对的 Agent 登录
        C->>A: POST /auth/agent/login（device_id、agent_key）
        A->>R: AgentLogin 创建 30 秒临时票据
        A->>M: VerifyAgent 校验实例密钥和启用状态
        M-->>A: 验证通过
        A->>R: 票据仍有效才消费票据并写入 Agent 登录态
    end
    R-->>A: 登录态已保存，有效期 30 天
    A-->>C: code=0，返回 access_key
```

- `agent_key` 只用于 Agent 登录，Access 不持久化或回传它。日常请求使用 `access_key` 和同一 `device_id`。
- `auth:pending-agent:<device_id>` 是服务端票据，不是客户端凭据。并发登录时仅最新票据可提交；中途撤销后，即使 `VerifyAgent` 返回成功也不能写回旧登录态。
- 客户端先检查响应的 `code`。`100006` 表示凭据或本次登录请求无效，`100007` 表示账号或实例被禁用。`900002` 等依赖故障不表示配对失效，不应自动重配。

## 认证与续期

两个登录接口不要求已有登录态；内部 `InvalidateAgentLogin` 只允许管理 API 的服务凭据。其他请求依次经过以下环节：

1. 客户端携带 `Authorization: Bearer <access_key>` 和 `X-Device-ID: <device_id>`。HTTP 中间件将这两个请求头转为 gRPC Metadata，不判断身份。
2. RPC 拦截器比对 Redis 中该设备的 User 和 Agent 登录态。验证通过后，将身份和设备信息写入当前请求的 Context；验证失败则不执行业务逻辑。
3. 业务逻辑从 Context 获取操作者身份，判断能否执行当前操作。例如，Agent 即使已登录，也不能列出所有登录态。

两种身份登录态有效期为 30 天，认证通过时若剩余不超过 7 天，自动续至 30 天，密钥不变。User 仍使用 `auth:login:<device_id>`；Agent 使用 `auth:agent:v2:<device_id>`。过期或 Redis 登录态丢失后使用各自长期凭据登录，不需重新配对。旧 `auth:agent:<device_id>` 不参与认证或列表。

## 向 Proxy 提供已认证身份

`/access.Access/GetIdentity` 是内部一元 RPC，没有对应的 `/auth` HTTP 接口。调用者发送空的 `GetIdentityRequest`，凭据只放在 Metadata 中。[RequireLogin](../../../common/interceptor.go) 负责校验、续期并写入 Context；[GetIdentity](../../../services/access/rpc/internal/logic/getidentitylogic.go) 从 Context 读取 `identity_type` 和 `device_id`，不再查询 Redis，也不返回访问密钥。

凭据缺失、重复、无效或登录态已失效时返回 `Unauthenticated`。`DeadlineExceeded` 和 `Unavailable` 表示未能完成认证，不代表用户已退出。与其他 Access 方法不同，`GetIdentity` 没有业务码，调用方根据 gRPC 状态判断成功与否。

[Proxy](../2026-12-13-proxy/design.md) 用该结果判断调用者能否管理规则或调用具体 Action。Access 不读取代理规则，也不签发目标应用的 `X-I-Key`。退出或撤销登录态会影响下一次认证，不主动关闭 Proxy 已升级的连接。

相关验证：[身份查询、匿名请求和登录态失效测试](../../../services/access/rpc/access_test.go)。

## 查看与结束登录态

```mermaid
flowchart TD
    S["已登录：access_key 有效"] --> Q["GET /auth/logins：User 查看有效登录态"]
    S --> C{"RequireLogin 校验当前凭据"}
    C -->|有效| V["继续处理，剩余不超过 7 天时续至 30 天"]
    C -->|过期或已撤销| N["未登录：需重新登录"]
    C -->|认证服务不可用| E["本次认证未完成，不能判定已退出"]
    S -->|"POST /auth/logout"| N
    S -->|"DELETE /auth/logins/:identity_type/:device_id"| N
```

`GET /auth/logins` 只供 User 查看，列出的是有效登录态，不代表设备在线。`POST /auth/logout` 只退出自己，并在删除前再次比对凭据，避免误删并发产生的新登录态。`DELETE` 由 User 对指定身份和 ID 执行，目标已下线仍视为成功，其他身份和实例不受影响。

**强制下线不会解除配对。** 撤销 Agent 登录态时会同时清理签发票据，但保留长期 `agent_key`。若要阻止再次登录，需由 User [禁用实例或解除配对](../2026-12-13-agent-manage/design.md#登录续期和退出)。

接口定义见 [HTTP API](../../../services/access/api/access.api) 和 [RPC](../../../services/access/rpc/access.proto)。
