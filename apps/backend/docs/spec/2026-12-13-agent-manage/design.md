# Device Manage：设备登记与服务配对

现有 `devicemanage` 进程管理设备记录。用户登录和服务配对可以先后发生在同一个 `device_id` 上，互不要求。配对不代表服务在线，也不能作为用户登录凭据。

## 设备表

[建表 SQL](../../../migrations/00005_device.sql) 直接创建 `device`，不迁移旧 Agent 实例。没有单独的登录、在线或可用标记。

| 字段 | 含义 |
|---|---|
| `device_id` | UUID v4 主键，首次登记或配对时由服务端分配 |
| `device_name` | 最多 128 个字符；首次省略时为「未命名设备」 |
| `service_paired` | 是否配对服务，默认 `false` |
| `user_last_login_at` | 最近一次用户登录登记时间；仅配对时为 `NULL`，不代表当前登录态 |
| `created_at` | 创建时间 |
| `updated_at` | 设备名称或配对关系更新的时间 |

## 设备生命周期

- **用户先登录**：[Access](../2026-12-12-access/design.md) 校验账号密码，调用 `RegisterDevice`。未提供 ID 时创建未配对设备；已有 ID 时只更新 `user_last_login_at`。登录态另存于 Redis。
- **服务先配对**：已登录用户通过管理 API 申请 `pair_code`。配对码为 6 位随机数字字符串，保留前导零。Redis 仅在该码未被占用时写入，有效期 300 秒，只能消费一次。目标设备用配对码调用 `Pair`。没有 ID 时创建已配对设备，已有 ID 时仅设置 `service_paired`，不覆盖名称或用户登录时间。配对只返回设备 ID，不签发登录凭据。
- **复用设备**：提供 ID 时先只读校验配对码，再用 PostgreSQL 行锁串行处理同一设备的配对。未知 ID 返回 `NotFound`。已配对返回 `AlreadyExists`，不修改设备，不消费或续期配对码。未配对时原子消费配对码，再更新配对标记；码一旦消费，即使后续写库失败也不能重用。
- **解除配对**：`UnpairDevice` 只清除配对标记，保留设备记录和用户登录态。用户退出也不影响配对。重复解绑、同名更新不刷新 `updated_at`。
- **首次登录失败**：仅当新建设备后 Redis 写入失败，Access 才调用 `DeleteDevice`。首次登录创建时，三个时间戳使用同一个数据库事务时间。删除条件要求设备未配对且创建、登录、更新时间仍一致，避免清理后续已经复用或修改的设备。

## 调用关系

管理 API（18088）除 `Pair` 外先通过 `Access.CheckLogin` 校验用户登录态。管理 RPC（18082）按服务凭据区分管理 API 和 Access：只有 Access 可调用 `RegisterDevice` 和 `DeleteDevice`，其余设备管理方法仅管理 API 可调用。管理 RPC 不回调 Access。

HTTP 层负责请求和响应转换，RPC 的 `logic` 校验参数、编排业务并映射错误。`model` 封装 PostgreSQL 查询、事务与行锁，以及 Redis 配对码读写。

列表和详情返回设备资料，不探测地址。当前没有设备服务连接或在线状态接口。具体路径和错误码见 [HTTP API](../../../API.md#device-manage) 和 [RPC](../../../RPC.md#device-manage-rpc)。
