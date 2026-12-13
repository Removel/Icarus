# Agent Manage：配对、实例管理与独立登录

**状态：Backend 已实现。** 相关契约见 [Access 设计](../2026-12-12-access/design.md)、[Proxy 设计](../2026-12-13-proxy/design.md)、[HTTP API](../../../API.md) 和 [RPC](../../../RPC.md)。执行顺序见 [实施计划](plan.md)。正式客户端自动登录尚未接入。

## 范围与取舍

一个逻辑 Agent 可以有多个执行实例。它们共享逻辑身份，各自有稳定的 `device_id`、工作空间和 Session。`device_id` 是实例本地首次生成并持久化的 UUID v4，不是机器编号。同一台机器可运行多个实例；复制配置部署新实例时必须生成新的 ID。

本轮要让用户能配对一次、查看已登记实例、按需查看其工作状态，并随时暂停或解除授权。网络可达性由部署者保证。不维护物理设备、心跳、常驻连接或通用服务注册中心，不实现自动选机、Session 迁移、正式客户端或 CLI 改造。

- **配对和登录分开。** 旧方案配对就签发长期有效的 Access Key，Redis 丢失登录态后只能重新配对。新方案把长期信任保存在 PostgreSQL，Access 只管理可过期的登录态。
- **配对即登记。** 长期凭据和实例资料由同一模块维护，不另设设备表、注册请求或跨服务双写实例资料。配对成功不表示已登录或正在运行。
- **状态按需查询。** 只列出已登记实例时不访问各实例。用户查看状态时才探测，避免把网络超时误报成空闲。

## 调用关系与信任边界

| 入口 | 职责 | 下游 |
|---|---|---|
| Agent Manage API `127.0.0.1:18088` | 处理配对和管理 HTTP 请求，校验管理者，协调撤销 | Access RPC、Agent Manage RPC |
| Agent Manage RPC `127.0.0.1:18082` | 替代原 Device 骨架；持有配对码、实例资料和长期凭据，查询状态 | 自己的 PostgreSQL 表、Redis 配对码、已配置的状态端点 |
| Access API `18086` / RPC `18085` | User 与 Agent 登录、续期、退出、撤销和 `GetIdentity` | 仅 Agent 登录需调用 `AgentManage.VerifyAgent`；登录态由 Access 自己写入 Redis |
| Proxy API `18080` / RPC `18087` | 沿用 `Access.GetIdentity` 与 Action 规则，转发业务请求 | 不参与配对、登录或实例登记 |

**Agent Manage RPC 不回调 Access RPC。** 管理 HTTP 请求复用 `common.ForwardAuth`，由 Agent Manage API 调用 `Access.GetIdentity`，只接受 `user`，不能用请求体、`device_id` 或自报身份代替认证。`Pair` 不要求登录，只接受有效的一次性配对码。Access 的 `RequireLogin` 仍默认保护业务方法；新增的 Agent 登录和内部撤销入口分别执行自己的凭据校验，不开放未受保护的管理 RPC。

服务间调用不能依赖“内网一定可信”。沿用现有 `zRPC` 客户端与拦截器模式，使用两个独立的服务凭据：管理 API 只能调用 Agent Manage 的配对/管理方法和 Access 的内部撤销方法；Access RPC 只能调用 `VerifyAgent`。由部署环境分别注入，按调用方和方法校验，缺失或不匹配直接拒绝。内部凭据不能由外部请求头透传，不能复用子系统的 `X-I-Key`。跨主机部署依赖受保护的传输通道。

## 凭据与数据

| 凭据 | 负责方 | 保存和失效规则 |
|---|---|---|
| `pair_key` | Agent Manage | Redis 独立命名空间 `agentmanage:pair:`，5 分钟、一次性；User 签发后交给实例 |
| `agent_key` | Agent Manage | 每实例独立，由服务端生成 32 个随机字节并以 Base64URL 无填充编码。仅配对成功时返回一次原文，实例安全保存；表中只存 SHA-256 摘要，验证时恒定时间比较 |
| `access_key` | Access | User 与 Agent 分开存储。同身份、同 ID 同时只保留一个有效值。30 天有效，认证成功且剩余不超过 7 天时续至 30 天 |
| `X-I-Key` | Proxy API 与对应上游 | 部署时约定的内部密钥，独立于实例登录。配对不能获取或修改它 |

Agent Manage 新增 `agent_instance` 一张表，不改变 `identity` 中唯一的逻辑 Agent。沿用独立的 [Goose 迁移目录](../../../migrations)，不修改已发布的迁移。

| 字段 | 约束与用途 |
|---|---|
| `device_id` | `uuid` 主键；进入 Redis、RPC 及路径匹配前统一为小写 UUID v4 |
| `name` | `varchar(128) NOT NULL`，去除首尾空白后不可为空，允许重名 |
| `endpoint` | `varchar(512) NOT NULL`，实例服务根地址，不含用户信息、查询、片段或业务路径 |
| `agent_key_hash` | `bytea NOT NULL`，仅用于校验，任何列表、详情、日志都不返回 |
| `enabled` | `boolean NOT NULL DEFAULT true`，表示是否允许登录，不代表在线 |
| `created_at`、`updated_at` | `timestamptz NOT NULL`，首次创建时间和最后修改时间 |

版本、平台、任务数和在线状态不随配对固化。认证方法从日志、链路追踪和联调页面请求历史中排除敏感正文，不打印原始凭据或摘要。

## HTTP 与 RPC 契约

HTTP 统一采用 Access 的 `code/message/data` 结构，正常业务响应使用 HTTP 200；无数据时 `data=null`。认证头仍为 `Authorization: Bearer <access_key>` 和 `X-Device-ID`。以下路径的 `:device_id` 是管理目标，不能取代操作者设备头。

| HTTP | 调用者 | 对应 RPC | 输入 → 成功数据 |
|---|---|---|---|
| `POST /agent/pair-key` | User | `IssuePairKey` | 空 → `pair_key, expires_in=300` |
| `POST /agent/pair` | 持配对码的实例 | `Pair` | `pair_key, device_id, name, endpoint` → `agent_key`，不返回 `access_key` |
| `POST /auth/agent/login` | 已配对实例 | `Access.AgentLogin` | `device_id, agent_key` → `access_key`，复用 `LoginResponse` |
| `GET /agents` | User | `ListAgents` | 空 → `items`，按 `device_id` 排序，含已禁用实例，不探测状态 |
| `GET /agents/:device_id` | User | `GetAgent` | ID → 单个实例 |
| `PUT /agents/:device_id` | User | `UpdateAgent` | `name, endpoint` 全量替换，不能修改 ID、凭据或开关 |
| `PATCH /agents/:device_id/enabled` | User | `SetAgentEnabled` | 必填 `enabled` → 无；重复设置结果相同 |
| `DELETE /agents/:device_id` | User | `UnpairAgent` | 删除实例和长期凭据 → 无；已删除时仍执行登录态清理并返回成功 |
| `GET /agents/:device_id/status` | User | `GetAgentStatus` | ID → 运行状态，见下文 |

除 `Access.AgentLogin` 外表中 RPC 均属于 `agentmanage.AgentManage`。实例返回字段为 `device_id, name, endpoint, enabled, created_at, updated_at`，时间为 UTC RFC 3339。内部另有 `AgentManage.VerifyAgent(device_id, agent_key)` 和 `Access.InvalidateAgentLogin(device_id)`，不映射为 HTTP，后者只能撤销 Agent，不能指定任意身份。两者成功只返回空消息。

参数错误、缺少字段、无效凭据和无权操作分别沿用 `100001`、`100002`、`100006`、`100007`。不存在的实例详情、修改、状态查询使用 `300001`；依赖不可用、超时、持久化失败用 `900002`、`900003`、`900004`。管理者身份认证失败不执行管理操作。内部认证失败使用 gRPC `Unauthenticated`，调用方越权使用 `PermissionDenied`；不得把上游超时解释成配对关系失效。

## 生命周期与失败处理

### 首次配对和重新配对

**配对成功后，实例已经登记，但还没有登录。** 前两个 HTTP 请求发给 Agent Manage API（`18088`），最后一个发给 Access API（`18086`）。图中 Access 列合并展示其 HTTP 和 RPC 入口。

```mermaid
sequenceDiagram
    participant U as 已登录的 User
    participant A as Agent 实例
    participant H as 管理 API
    participant M as 管理 RPC
    participant X as Access
    U->>H: POST /agent/pair-key
    H->>X: GetIdentity 确认是 User
    H->>M: IssuePairKey 生成一次性配对码
    M-->>H: pair_key，有效期 5 分钟
    H-->>U: 返回配对码
    U-->>A: 只交付配对码，不交付用户凭据
    A->>H: POST /agent/pair（配对码、实例 ID、名称、地址）
    H->>M: Pair 消费配对码，登记实例并保存密钥摘要
    M-->>H: 新 agent_key
    H->>X: InvalidateAgentLogin 清理该实例旧登录态
    alt 清理已确认
        H-->>A: code=0，返回一次 agent_key
        Note over A,H: 已配对，尚未登录
        A->>X: POST /auth/agent/login 换取临时凭据
        X-->>A: 登录成功才返回 access_key
    else 已登记但清理未确认
        H-->>A: code=300002，不返回密钥
    end
```

`Pair` 先校验字段和地址，再用 Redis `GETDEL` 原子消费配对码。首次插入默认启用；同 ID 重配会替换密钥、名称和地址，保留首次创建时间和原启用状态，不能借重配解除禁用。常规重启、续期、地址修改不触发重新配对。登录细节见 [Access 登录流程](../2026-12-12-access/design.md#建立登录态)。

**一次性码优先保证不重复使用。** Redis 和 PostgreSQL 没有共同事务。字段校验失败不消费码；消费后若写库失败，不恢复原码，需重新申请。事务回滚时原记录不变。提交结果不明或响应丢失时不回读密钥原文，使用新码为同一 ID 重新配对，避免创建第二个实例。

### 登录、续期和退出

下图展示**操作成功后**的授权状态。`GET /agents/:device_id` 查询实例，`PUT /agents/:device_id` 只修改名称和地址，两者都不改变配对或登录状态。为便于阅读，图中的 `:id` 表示 `:device_id`。

```mermaid
stateDiagram-v2
    state "未配对" as Unpaired
    state "已配对，允许登录" as Enabled
    state "已配对，禁止登录" as Disabled
    [*] --> Unpaired
    Unpaired --> Enabled: POST /agent/pair 首次登记
    Enabled --> Disabled: PATCH /agents/:id/enabled 设为 false
    Disabled --> Enabled: PATCH /agents/:id/enabled 设为 true
    Enabled --> Unpaired: DELETE /agents/:id
    Disabled --> Unpaired: DELETE /agents/:id
```

`enabled=true` 只表示允许登录。实例仍须用 `POST /auth/agent/login` 换取 `access_key`。登录态过期后可用同一 `agent_key` 重新登录，不需要重新配对。正式客户端自动重试尚未接入。

| 操作 | 当前 Access Key | 原 Agent Key | 下一步 |
|---|---|---|---|
| 退出、User 强制下线、登录态过期 | 失效 | 仍有效 | 允许再次登录；强制下线不是永久封禁 |
| 禁用 | 撤销 | 保留，但不能登录 | 启用后重新登录，不恢复旧登录态 |
| 解除配对 | 撤销 | 删除 | 重新申请配对码 |
| 同 ID 重新配对 | 撤销 | 被替换 | 改用新 Agent Key 登录 |

### 并发登录与撤销

第一版按单个 Agent Manage API 实例部署。该进程串行处理配对、启停和解除配对，避免并发启用在读取相同旧状态后重复撤销刚签发的登录态。查询、状态探测和 Access 登录不持有管理锁。该锁不跨进程，不支持直接横向扩展管理写入。

仅在验证后写入 Redis 会有竞态：旧登录请求可能在禁用完成后才写回。由 Access 为每次 Agent 登录生成一次短期登录票据，先写入独立的 `auth:pending-agent:<device_id>`（30 秒），再调用 `VerifyAgent`。签发时用 Redis Lua 原子检查票据仍是本次请求的值、消费票据并设置 30 天 TTL。并发登录只允许最新票据提交；票据被撤销、过期或丢失时不签发。失败请求不能删除别人的票据。

禁用、解除配对和重新配对先改变长期授权，再由管理 API 调用 `InvalidateAgentLogin`，Access 在一次 Redis 操作中删除相应 Agent 登录态和待提交票据。User 强制撤销 Agent 登录态复用同一操作。这样，撤销成功前已提交的旧登录会被删掉，尚未提交的旧登录也不能写回。相同 ID 的 User 登录态、其他实例不受影响。已放行的业务请求和长连接不主动中断。

**部分失败：** 若 PostgreSQL 已提交但 Access 撤销失败，接口返回“变更已保存，登录态撤销未确认”（`300002`），不返回密钥。旧 Access Key 在清理完成前可能仍有效且可续期，不能靠等待 30 天保证失效。若管理 API 在两步间退出，调用者未收到结果也需先查询实例与登录态核对。

- 禁用可重复执行，每次都要撤销。由禁用转为启用前先确认清理旧登录态，清理失败则保持禁用并报告依赖错误，不能把旧凭据重新带回可用状态。已启用实例的重复启用不踢掉当前会话。
- 解除配对后若只有短期凭据清理失败，通过 `DELETE /auth/logins/agent/:device_id` 补做撤销，不自动重放删除实例请求。按 ID 删除作用于**当前**配对，同 ID 重配后重放会误删新记录。先重新读取实例；若已有新配对，停止自动补偿，由 User 核实。
- 配对未收到密钥时，先由 User 清理旧登录态，再用新码重配。旧码不可复用。本方案不承诺故障时跨存储即时撤销；若要求故障时也立即阻断，需要另选授权校验策略。

## 实例状态

| User 想知道什么 | 查询接口 | 如何解读 |
|---|---|---|
| 登记了哪些实例？ | `GET /agents` | `enabled` 只表示允许登录；禁用的实例也在列表中 |
| 哪些实例已登录？ | `GET /auth/logins` | 查找 `identity_type=agent` 且 `device_id` 相同的记录，不能据此判断在线 |
| 哪些实例正在工作？ | `GET /agents/:device_id/status` | 按实例读取 `reachable`、`runtime` 和 `work_state`，不修改登记或登录状态 |

```mermaid
flowchart TD
    Q["GET /agents/:device_id/status"] --> A["GetAgentStatus 查实例并核对地址白名单"]
    A -->|不存在或地址未获准| E["返回错误，不探测"]
    A -->|允许探测| S["请求实例 GET /status"]
    S -->|未收到响应| N["不可达，工作状态未知"]
    S -->|仅 404| H["回退 GET /health，只判断运行时"]
    S -->|收到其他响应| R{"就绪且有有效任务计数？"}
    H --> U["可达，工作状态未知"]
    R -->|否| U
    R -->|是| W["按计数显示工作中、排队中或空闲"]
```

例如，实例进程停止后，登记和登录态可能仍在，但此时探测会显示 `reachable=false`。反过来，禁用实例并不会停止远端进程，探测仍可能显示 `reachable=true`。

第一版仅探测部署方明确允许的实例根地址。配对或修改时按规范化后的完整根地址匹配 `AllowedEndpoints`，只接受 HTTP(S)，禁止跳转；不把调用者的凭据或 Proxy 内部密钥发送到实例自报地址。该名单只限制状态查询，不为 Proxy 自动增加 `Targets` 或 Action。受保护的状态接口需另行约定接入，不以匿名访问失败推断实例离线。

先请求 `GET /status`，仅在 404 时回退到当前 [Gateway 的 `/health`](../../../../gateway/src/app.py)。单次查询总预算 2 秒，不做后台轮询。`/status` 是拟议的汇总协议，本轮用联调替身验证，不能将现有按 Session 的任务字段当成实例级汇总。

- `reachable` 表示本次查询至少收到一次 HTTP 响应；没有收到任何 HTTP 响应才是 `false`。例如 `/status` 返回 404，随后 `/health` 超时，仍为 `reachable=true`，但 `runtime` 和 `work_state` 均为 `unknown`。`runtime` 取 `ready`、`stopped` 或 `unknown`。
- `active_tasks`、`queued_tasks`、`active_sessions` 为可空的非负整数，缺失不补零。`work_state` 只在就绪且有明确执行数时判定：执行数大于零为 `busy`，执行数和排队数均明确为零才是 `idle`，仅有排队为 `queued`，其余为 `unknown`。版本、平台按上游可用信息返回。
- 仅 `/health` 返回 `ready` 时，显示“可达，工作状态未知”。探测失败返回该实例的状态结果，不删除记录、不变更 `enabled`，也不影响其他实例。禁用只阻止认证，不代表远端进程已停止。

## 切换与验收

本轮采用一次切换：停用旧 `/auth/pair-key`、`/auth/pair` 及对应 Access RPC。新 Agent 登录态使用 `auth:agent:v2:<device_id>`，旧 `auth:agent:<device_id>` 不再校验、续期或列出。旧凭据没有对应长期摘要，不能直接升级；旧实例需重新配对一次。保留 User 身份、User 登录态和 Proxy 规则。不自动清空 Redis 或删除旧键。切换时停止旧 Access 写入，避免新旧实例混用；回退前处理旧凭据复活风险。

验收以两个实例分别完成配对、登录、查询、禁用、启用、解除配对为准；其中一个实例的操作不得影响另一个。还要覆盖配对并发消费、续期边界、登录与撤销交错、依赖故障、重启恢复和不可达状态。具体任务与验证入口见 [plan.md](plan.md)。
