# Access：设备登录认证与控制权限

Access 负责账号校验和统一设备登录会话。Device Manage 在 PostgreSQL 的同一条设备记录中保存会话与 `allow_control`、`local_agent` 两个权限开关；不再有独立配对状态，也不使用 Redis 保存登录态。

## 建立登录态

1. Access 启动时读取 `ICARUS_BACKEND_USERNAME` 和 `ICARUS_BACKEND_PASSWORD`，在内存中保存用户名与 bcrypt 哈希。
2. `POST /auth/login` 接收账号、密码、可选的 `device_id`、`device_name`，以及必填布尔值 `local_agent`。省略或为 `null` 都是参数错误，显式 `false` 合法。
3. Access 校验账号密码，生成 32 字节随机 Access Key，只把 SHA-256 摘要传给 Device Manage 的 `OpenSession`。原始密钥仅返回给登录客户端。
4. 新设备在同一条 SQL 中创建设备和首个会话：`allow_control=true`，`local_agent` 使用请求值。已有设备复用原 ID，保留 `allow_control`，以本次请求更新 `local_agent`，不覆盖名称；未知 ID 返回 `300001`，不补建。
5. 每次成功登录都更换 Access Key，旧密钥立即失效，有效期重置为 30 天。会话写入和设备创建／更新在同一个数据库事务中完成，不再需要跨存储补偿。

## 认证与续期

客户端携带 `Authorization: Bearer <access_key>` 和 `X-Device-ID: <device_id>`。HTTP 中间件转为 gRPC Metadata，Access 的 RPC 拦截器计算摘要后调用 Device Manage 的 `CheckSession`。

Device Manage 通过 GORM 按设备主键锁定记录，在 PostgreSQL 事务中验证摘要，并根据 `login_expires_at` 与当前时间判断有效期。登录有效期为 30 天，剩余不超过 7 天时，在同一事务内续至 30 天，Access Key 不变。行锁避免旧请求给并发重新登录的新凭据续期。已过期会话不能续期，必须重新登录。

SQL 不会像 Redis 一样自动删除过期字段。过期后即使摘要和过期时间暂时仍在记录中，也无法通过认证；重新登录直接覆盖它们。本轮没有心跳或后台清理任务，长期没有认证请求的设备会正常过期。

`CheckLogin` 成功时返回当前设备的 `allow_control` 和 `local_agent`，不返回设备 ID、访问密钥或摘要。`allow_control=false` 不会使会话本身失效，但会禁止登录态管理、设备管理、Proxy 管理和用户业务调用；主动退出只要求会话有效。`local_agent` 仅表达反向控制授权，不参与用户请求的认证。

相关验证：[Access RPC 测试](../../../services/access/rpc/access_test.go) 和 [PostgreSQL 会话测试](../../../services/devicemanage/rpc/internal/model/device_test.go)。

## 供其他模块校验登录态

`/access.Access/CheckLogin` 是内部 RPC，不暴露 HTTP 入口，凭据只放在 Metadata 中。[RequireLogin](../../../common/interceptor.go) 完成会话校验后将当前设备、权限和本次凭据写入 Context。

调用方先看 gRPC 状态：`OK` 表示登录有效，`Unauthenticated` 表示凭据缺失、重复、无效或登录已过期，`DeadlineExceeded` 和 `Unavailable` 表示认证未完成。成功后还须检查 `allow_control`；[Device Manage](../2026-12-13-agent-manage/design.md) 的管理 API 和 [Proxy](../2026-12-13-proxy/design.md) 都执行这项检查。

## 查看与结束登录态

```mermaid
flowchart TD
    S["已登录：Access Key 有效"] --> Q["GET /auth/logins：查看未过期会话"]
    S --> C{"CheckSession 校验凭据"}
    C -->|有效| V["允许会话维护；控制操作另查 allow_control"]
    C -->|过期或已撤销| N["未登录：需重新登录"]
    C -->|认证服务不可用| E["本次认证未完成，不能判定已退出"]
    S -->|"POST /auth/logout"| N
    S -->|"DELETE /auth/logins/:device_id"| N
```

`GET /auth/logins` 要求调用者 `allow_control=true`，只列出 Access Key 存在且尚未超过 `login_expires_at` 的会话。每项包含 `device_id`、`is_current`、`allow_control` 和 `local_agent`，不查询或推断在线状态。全部登记设备仍由 Device Manage 的设备列表提供。

`POST /auth/logout` 只退出自己，通过条件更新清除 `access_key_hash` 和 `login_expires_at`，避免旧请求误删并发产生的新会话。`DELETE /auth/logins/:device_id` 要求调用者 `allow_control=true`，幂等清除目标会话。两者都保留设备记录和两个权限开关。

接口定义见 [HTTP API](../../../services/access/api/access.api) 和 [RPC](../../../services/access/rpc/access.proto)。
