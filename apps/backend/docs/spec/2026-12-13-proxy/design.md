# Proxy：跨应用请求代理与能力鉴权

[HTTP 接口与示例](../../../API.md#proxy-http-api) · [RPC 契约与错误处理](../../../RPC.md#proxy-rpc) · [部署与密钥配置](../../../README.md#本地部署-proxy) · [Access 设计](../2026-12-12-access/design.md)

Proxy 解决两个问题：**谁能调用哪项能力，以及获准的请求应该发到哪里**。子系统指 Agent、Memory、前端等相对独立的应用。Backend 内部 RPC 不必经过代理，登录直连 Access API，设备资料和权限管理直连 Device Manage API。Proxy 没有独立的健康检查接口。

## 进程分工

| 进程 | 默认端口 | 职责 |
|---|---:|---|
| [Proxy API](../../../services/proxy/api/proxy.go) | 18080 | 接收管理请求和业务请求，保留原始请求体，按鉴权结果连接上游 |
| [Proxy RPC](../../../services/proxy/rpc/proxy.go) | 18087 | 管理规则和内存快照，匹配路由，调用 Access 后判断是否放行 |
| [Access RPC](../../../services/access/rpc/access.go) | 18085 | 校验用户登录态并按需续期，结果由 gRPC 状态表示 |

[proxy.api](../../../services/proxy/api/proxy.api) 声明六个固定管理接口，[proxy.proto](../../../services/proxy/rpc/proxy.proto) 声明对应的六个管理方法和 `Resolve`。goctl 生成固定路由、消息和客户端。目标应用的每个业务接口不需要新增 `.api` 声明或 RPC 方法。

管理请求由 Proxy RPC 要求有效用户会话且设备级 `allow_control=true`，不查动态授权规则。这样即使禁用了全部能力，获开放控制的 User 仍能管理规则。反过来，**能管理规则不等于能调用所有能力**：若规则级 `allow_user=false`，User 也不能调用该业务接口。

## 一次请求中的四次判断

以用户检索 Memory 为例。调用方把 BaseURL 配成 `http://127.0.0.1:18080/mem`，请求 `POST /mem/v1/search?limit=5`。其中 `mem` 是目标名，`user` 是调用者身份，`mem.search` 是匹配出的能力。三者含义不同。

| 判断 | 谁负责 | 依据 |
|---|---|---|
| 用户是否已登录？ | Access RPC | `Authorization` 中的 Access Key 和 `X-Device-ID` 对应的 SQL 会话 |
| 该设备能否操控 Icarus？ | Access RPC 与 Proxy RPC | Access 返回的设备级 `allow_control` 必须为 `true` |
| 能否检索记忆？ | Proxy RPC | `mem + POST + /v1/search` 命中的规则已启用，且规则级 `allow_user=true` |
| 请求来自持有内部密钥的代理吗？ | 目标应用 | 用本地配置校验 `X-I-Key`，通过后才按需读取 `X-I-Type` |

### 匹配与转发顺序

1. [动态入口](../../../services/proxy/api/internal/handler/proxy.go) 拆分目标和路径。`common.ForwardAuth` 将两个外部凭据头放入 gRPC Metadata。`Resolve` 只接收目标名、方法、实际路径和 WebSocket 升级标记，不接收查询参数、业务请求体或消息流。
2. [Resolve](../../../services/proxy/rpc/internal/logic/resolvelogic.go) 依次检查目标配置、路由匹配、启用状态和 WebSocket 升级标记。这些条件不满足时直接返回规则错误，不调用 Access。因此，未登录访问未注册的路径也可能先得到 `404`。
3. 规则匹配后，Proxy RPC 调用 `Access.CheckLogin`，成功后依次检查设备级 `allow_control` 和规则级 `allow_user`。会话失效、设备未开放控制、认证服务不可用或能力未获授权均不放行。只有放行时才返回上游根地址、协议和身份类型。
4. Proxy API 复核协议，按 `mem` 取出本地密钥，去掉目标前缀。[转发层](../../../services/proxy/api/internal/forward/forward.go) 使用 `httputil.ReverseProxy` 向 Memory 发送 `POST /v1/search?limit=5`，不解析业务请求体，不包装上游响应。上游自己返回的 `404` 与 Proxy 在路由阶段返回的 `404 / 200002` 含义不同。

### 两种密钥不能互换

- **Access Key** 由登录产生，代表某个设备上的用户登录会话。Device Manage 只在 SQL 中保存其 SHA-256 摘要。Proxy API 不把 `Authorization`、`X-Device-ID` 和旧的 `X-Icarus-Identity-Type` 传给上游。
- **Internal Key** 由部署方为每个目标分别提供，只有 Proxy API 和对应目标需要持有。API 覆盖外部请求中的同名头，写入 `X-I-Key` 和认证结果 `X-I-Type: user`。内部密钥不进入 `proxy_rule`、管理接口或 `Resolve` 响应。

目标应用只需在受保护入口校验自己的密钥，不必读取 Backend 数据库或调用 Access。**写入请求头是 Backend 已实现的行为，校验请求头是目标应用的接入责任。** 未接入校验的应用仍可能接受直连请求。跨主机通信使用 HTTPS，内部密钥不应交给浏览器端代码。

### 与 Device Manage 的关系

[统一设备权限](../2026-12-13-agent-manage/design.md) 不创建 Proxy 规则。通过 Access 校验的请求仍只按 `user` 身份授权，必须同时满足设备级 `allow_control` 和规则级 `allow_user`。`local_agent` 不授予用户权限，也不会自动满足规则级 `allow_agent`；外部请求不能通过指定身份将自己变为内部服务。

## 规则存储与匹配

[数据库迁移](../../../migrations/00003_proxy_rule.sql) 将 `permission` 改名为 `proxy_rule`。每条记录同时定义一项能力的路由与授权，避免两份配置分别发布。

| 字段 | 存储与含义 |
|---|---|
| `action` | `varchar(128)` 主键。管理操作以它定位规则，业务调用不提交它 |
| `target`、`method`、`path` | 分别为 `varchar(128)`、`varchar(16)`、`varchar(512)`，三者联合唯一。`path` 是目标应用的原始路径模板，不含目标前缀 |
| `protocol` | `varchar(16)`，默认 `http`，还支持 `sse`、`websocket` |
| `enabled`、`allow_user`、`allow_agent` | `boolean`，默认均为 `false`。总开关和对应身份的授权必须同时成立 |
| `description` | 可空的 `text`，不参与匹配 |
| `created_at`、`updated_at` | `timestamptz`，仅用于持久化，不在管理接口的 `Rule` 中返回 |

旧记录保留 Action、权限和描述，三个路由字段暂为空且禁用，不参与匹配。通过 `PUT` 补全路由时要一并提交要保留的授权值，再显式启用。仅切换开关不能补全旧路由。

[规则管理器](../../../services/proxy/rpc/internal/rule/manager.go) 同时维护 Action 索引和按方法、目标、路径编译的 `http.ServeMux`。数据库能识别完全相同的路由，注册模板时还会拒绝歧义，例如同一目标和方法下的 `/items/{id}` 与 `/items/{key}`。静态路径比参数路径更具体。禁用的完整规则仍占用路由，删除后才释放。`HEAD` 不继承 `GET` 授权，尾斜杠必须一致。

## 发布、失败与生效范围

Proxy RPC 启动时从 PostgreSQL 加载完整规则集，加载或校验失败则不启动。查询和匹配读取当前快照，不逐次查询规则表；登录态仍由 Access 校验。

写入请求串行执行：复制当前记录 → 应用变更 → 构建并校验候选快照 → [持久化](../../../services/proxy/rpc/internal/rule/postgres.go) → 原子替换快照。校验失败不写库，保存报错不发布新快照。已经匹配的请求继续使用原规则。

| 变化 | 何时生效 |
|---|---|
| 通过管理接口增删、替换、启停规则 | 写入成功后，该 RPC 实例的下一次匹配 |
| 直接修改数据库 | 重启 Proxy RPC 后加载；没有数据库变更监听或跨实例广播 |
| [RPC 配置](../../../services/proxy/rpc/etc/proxy.yaml) 的 `Targets` | 重启 Proxy RPC。移除目标前先处理仍引用它的规则，包括已禁用的完整规则 |
| [API 配置](../../../services/proxy/api/etc/proxy-api.yaml) 的 `TargetKeyEnv` 或密钥值 | 重启 Proxy API 重新读取；轮换时同步更新对应目标应用 |

两份配置用同一个目标名关联。已声明的环境变量为空或格式无效，API 拒绝启动；未声明该目标的密钥映射时，规则可注册，但 API 不会转发已获授权的请求。当前由部署环境分发密钥，计划后续接入 Icarus CLI，尚未自动生成或同步。

## 流式请求与连接生命周期

普通 HTTP 默认有 30 秒转发超时。SSE 和 WebSocket 不使用该总超时，但建连前仍须完成 RPC 调用。SSE 由代理设置 `Accept: text/event-stream` 和 `Accept-Encoding: identity`，上游应返回事件流。WebSocket 只在握手时鉴权，升级后直接双向传输。一个连接若复用多个业务方法，连接内的方法权限由目标应用处理。

禁用规则或退出登录不会主动断开已建立的连接，重连时重新检查。流开始或协议升级后，Proxy 不向消息流中插入 JSON 错误。浏览器原生 WebSocket 和 EventSource 无法直接设置所需的两个认证头，当前没有替代的浏览器握手凭据协议。

## 验证入口

- [管理 HTTP 测试](../../../services/proxy/api/internal/handler/rules_test.go) 和 [RPC 测试](../../../services/proxy/rpc/rules_test.go)：管理权限、完整替换、启停和删除后的匹配结果。
- [转发测试](../../../services/proxy/api/internal/handler/proxy_test.go)：路径与查询参数、内外凭据替换、业务错误透传、SSE 首事件和 WebSocket 双向通信。
- [快照测试](../../../services/proxy/rpc/internal/rule/manager_test.go) 和 [SQL 测试](../../../services/proxy/rpc/internal/rule/postgres_test.go)：冲突校验、写入失败保留旧快照、PostgreSQL 方言生成的语句。SQL 测试使用 GORM DryRun，不代替真实数据库迁移验证。
