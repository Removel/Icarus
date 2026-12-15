# Device Manage：统一设备记录、会话与权限

`devicemanage` 进程是 PostgreSQL `device` 表的唯一所有者。每条记录同时保存设备资料、当前登录会话和双向控制权限，不再有服务配对、配对码或独立 Agent 登录态。`local_agent` 不代表设备在线，反向连接及运行期鉴权尚未实现。

## 设备表

[初始建表](../../../migrations/00005_device.sql) 和 [统一鉴权迁移](../../../migrations/00006_device_auth.sql) 共同形成当前结构。迁移使用原 `service_paired` 回填 `local_agent`，现有设备的 `allow_control` 为 `true`，随后删除 `service_paired`。原 Redis 会话不迁移，升级后需要重新登录。

| 字段 | 含义 |
|---|---|
| `device_id` | UUID v4 主键，首次登录时由服务端分配 |
| `device_name` | 最多 128 个字符；首次省略时为「未命名设备」 |
| `access_key_hash` | 当前 Access Key 的 SHA-256 摘要，可空；原值不写入数据库 |
| `login_expires_at` | 当前会话过期时间，可空；只有晚于当前时间才有效 |
| `allow_control` | 是否允许从该设备操控 Icarus，新设备默认 `true` |
| `local_agent` | 是否允许 Icarus 操控该设备，无数据库默认值，每次登录必须显式提供 |
| `user_last_login_at` | 最近一次成功登录时间，不代表当前会话仍有效 |
| `created_at` | 创建时间 |
| `updated_at` | 设备名称或权限变化时间；会话续期不刷新 |

## 登录与权限生命周期

- **首次登录**：Access 完成账号校验后调用 `OpenSession`。服务端生成 UUID，通过同一次 GORM 创建写入设备和 30 天会话，`allow_control=true`，`local_agent` 使用请求值。
- **已有设备登录**：更新密钥摘要、过期时间和最近登录时间，保留 `allow_control`，以本次请求覆盖 `local_agent`。设备名称和未知 ID 的处理不变。
- **认证续期**：`CheckSession` 在事务和行锁内验证当前摘要与过期时间，剩余不超过 7 天时续至 30 天。过期只使认证失败，不删除设备或修改权限。
- **退出与强制下线**：条件清除会话字段，保留设备资料及两个开关。旧 Access Key 不能清除新会话；撤销目标不存在或已退出也成功。
- **修改权限**：`PUT /devices/:device_id/permissions` 全量设置两个开关。关闭 `allow_control` 禁止目标设备的控制和管理操作，但其有效会话仍可主动退出；关闭 `local_agent` 不影响用户会话。相同值更新不刷新 `updated_at`。
- **修改名称**：只更新名称，不改变会话或权限。

## 调用关系

管理 API（18088）先通过 `Access.CheckLogin` 校验会话，再要求调用者的 `allow_control=true`，最后使用自己的服务凭据调用管理 RPC。管理 RPC（18082）不回调 Access。

管理 API 的服务凭据可调用 `ListDevices`、`GetDevice`、`UpdateDevice` 和 `UpdatePermissions`。Access 的独立服务凭据只能调用 `OpenSession`、`CheckSession`、`CloseSession`、`RevokeSession` 和 `ListSessions`。两类凭据不得混用，也不能转发到目标应用。Access 只向 Device Manage 发送 Access Key 摘要，不发送用户密码。

HTTP 层负责请求和响应转换，RPC 的 `logic` 校验参数、编排业务并映射错误，`model` 封装 PostgreSQL 查询、事务与行锁。列表和详情不探测地址；当前没有设备服务连接、在线状态或心跳接口。具体路径和错误码见 [HTTP API](../../../API.md#device-manage) 和 [RPC](../../../RPC.md#device-manage-rpc)。
