# Agent Manage 与 Access 登录拆分实施计划

> Backend 已实施，验收范围和未覆盖项见文末。

**目标：** 同一逻辑 Agent 的多个实例只需首次配对。登录态过期或丢失后，实例可独立登录，User 可查询、禁用或解除指定实例的配对。

**架构：** 用 Agent Manage API 和 RPC 替换 Device 空骨架。Agent Manage 持有实例资料与长期凭据，Access 签发短期凭据，Proxy 保持现有授权链路。管理 API 负责调用 Access，不允许两个 RPC 服务互调。

**技术栈：** Go 1.27.4、go-zero/goctl 1.11.0、Protobuf、GORM、Goose、PostgreSQL、Redis。沿用现有 Go 模块和本地生成工具。

**设计依据：** [Agent Manage](design.md) · [Access](../2026-12-12-access/design.md) · [Proxy](../2026-12-13-proxy/design.md)

## 执行约束

- 以下相对路径以 `apps/backend/` 为根。先核对 `feat/backend` 是否包含目标远端的 `feature`，保留现有未提交改动。未经授权不提交、推送或重置 Git。
- 先定义 `.api`、`.proto`，由 goctl 生成路由、类型、RPC Server 和客户端。手写实现放入 Logic、Model、配置和依赖注入位置。生成前后比对差异，禁止覆盖已有 Access 业务逻辑。
- 每项先运行新增测试，确认因目标行为缺失而失败，再做最小实现并复测。每项的验收条件通过后才进入下一项。旧契约移除与替代契约一同发布，不部署中间状态。
- 本轮不修改正式 Agent、Gateway、前端或 CLI。联调工具留在仓库外的 `Icarus-workbench/backend-lab/`，不向正式环境写入数据。

## 重点复核

1. 同一配对码被并发提交时只能成功一次；存储失败不能使配对码重新可用（任务 2）。
2. 旧 Agent 永久登录态不可继续通过认证；User 和其他实例不受切换影响（任务 3）。
3. 验证中的旧登录不得在禁用、重新配对或解除配对成功后写回（任务 3、4）。
4. 管理操作不能被 Agent 或未认证的直接 RPC 调用绕过；撤销失败不能误报成功（任务 1、4）。
5. 仅就绪、探测超时、异常响应均不能被当成空闲，列表不受单个实例拖累（任务 5）。

## 任务 1：契约、生成骨架与内部访问控制

**文件：** 新增 `services/agentmanage/api/agentmanage.api`、`services/agentmanage/rpc/agentmanage.proto`，调整 `services/access/api/access.api`、`services/access/rpc/access.proto`。两个新进程分别配置 `etc/agentmanage-api.yaml` 和 `etc/agentmanage.yaml`，在各自 `internal/config/config.go`、`internal/svc/servicecontext.go` 装配依赖。

- [x] 按设计表定义 8 个 Agent Manage HTTP 方法、对应 RPC 和内部 `VerifyAgent`。Access 新增 `AgentLogin` 与内部 `InvalidateAgentLogin`，只为前者增加 HTTP 路由。保持 `GetIdentity` 不变。
- [x] 在对应目录执行下列命令，检查生成结果；Access 同样使用 `access.api`、`access.proto`。保留既有 `common.ForwardAuth`，不保留空的认证中间件实现。

```bash
(cd services/agentmanage/api && goctl api go -api agentmanage.api -dir .)
(cd services/agentmanage/rpc && goctl rpc protoc agentmanage.proto --go_out=. --go-grpc_out=. --zrpc_out=.)
(cd services/access/api && goctl api go -api access.api -dir .)
(cd services/access/rpc && goctl rpc protoc access.proto --go_out=. --go-grpc_out=. --zrpc_out=.)
```

- [x] 先在 `services/agentmanage/rpc/agentmanage_test.go` 和 `services/access/rpc/access_test.go` 编写 `TestInternalCaller`：匿名或错误凭据 → `Unauthenticated`；合法但越权的服务 → `PermissionDenied`。直连内部方法时外部身份头不能代替服务凭据。
- [x] 在 RPC 入口按方法注册拦截器，在调用方使用固定的服务 Metadata，不复制外部同名头。Access 只对 User 登录、Agent 登录放开匿名访问，内部撤销单独保护；关闭敏感方法的正文日志。
- [x] 执行 `go test ./services/agentmanage/rpc ./services/access/rpc -run TestInternalCaller -count=1`，确认拒绝路径和合法服务调用均符合契约。

## 任务 2：配对与实例持久化

**文件：** `migrations/00004_agent_instance.sql`、`services/agentmanage/rpc/internal/model/{instance,pair}.go`、同目录 `_test.go`；生成的 `internal/logic/{issuepairkey,pair,verifyagent}logic.go`。

- [x] 编写 `TestPairOnce`、`TestPairStorageFailure`、`TestVerifyAgent`。使用 miniredis 验证 `TTL=300s`、并发只有一次消费、参数错误不消费、过期无效、写库失败须申请新码。重复配对替换摘要但不提升禁用状态。
- [x] 新增迁移，按设计建立唯一 `device_id` 主键，保留 `identity` 不变。实现 `ConsumePairKey(ctx context.Context, key string) (bool, error)` 和 `UpsertInstance(ctx context.Context, instance Instance) error`；用 PostgreSQL `ON CONFLICT (device_id)` 更新资料及摘要，保留 `enabled` 和 `created_at`。
- [x] `Pair` 只返回一次新 `agent_key`；`VerifyAgent` 验证 ID、摘要和启用状态，不返回摘要。确认列表和详情无密钥字段。用 `go test ./services/agentmanage/rpc/... -count=1` 验证。

## 任务 3：Access 登录、撤销和旧契约迁移

**文件：** `services/access/rpc/internal/model/login.go`、`login_test.go`、`internal/logic/agentloginlogic.go`、`invalidateagentloginlogic.go`、`revokeloginlogic.go`、`access.go`、`access_test.go`，以及 `services/access/api/internal/logic/agentloginlogic.go` 和 `internal/handler/access_test.go`。

- [x] 用 `TestAgentLoginAndRenew` 替换旧的永久有效断言。覆盖剩余 8 天不续、7 天续至 30 天、过期不可恢复、同 ID 的 User 独立、Redis 丢失后凭长期密钥重新登录。验证旧 `auth:agent:<id>` 既不可认证也不出现在 `ListLogins` 中。
- [x] 编写 `TestInvalidateDuringLogin`：用同步信号暂停 `VerifyAgent`，完成撤销后再返回验证成功，断言旧请求未写入 Agent 登录态；反向顺序也必须清除已签发的登录态。不要以固定等待模拟竞态。
- [x] 实现 `BeginAgentLogin(ctx context.Context, deviceID string) (string, error)`、`FinishAgentLogin(ctx context.Context, deviceID, ticket, accessKey string) (bool, error)`、`InvalidateAgentLogin(ctx context.Context, deviceID string) error`。按设计将票据校验、消费与写入合成一次 Redis 操作；只对有效登录态续期。User 强制撤销 Agent 时走同一清理路径。
- [x] 移除 Access 的旧配对契约、专用 Logic/Handler、旧 Redis 方法和测试桩，重新生成绑定。将现有 `TestGetIdentity`、`TestAuthenticatedRPC`、退出与列表测试改为使用新登录流程，不降低原有断言。验证 `go test ./services/access/... -count=1`。

## 任务 4：管理流程和失效联动

**文件：** `services/agentmanage/api/internal/logic/`、`api/internal/handler/agentmanage_test.go`、`rpc/internal/logic/`、`rpc/agentmanage_test.go`。

- [x] `TestManageAsUser` 覆盖仅 User 管理、Agent 无权及错误设备 ID；Docker 联调验证同名不同实例独立、PUT 不改变密钥及列表按 ID 排序。`TestRevocationRetry` 模拟已提交但撤销失败，断言返回 `300002` 且无密钥；验证再次禁用会重新清理、撤销未确认前不重新启用、删除失败后不自动重放删除请求。
- [x] API 复用 `Access.GetIdentity` 确认管理者，`Pair` 不需要旧 Access Key。创建或轮换、禁用、删除由 API 在 RPC 成功后调用内部撤销；仅在清理确认后返回成功。禁用转为启用前先清理旧登录态，失败则保持禁用。`GET /agents` 不调用状态接口。
- [x] `go test ./services/agentmanage/... ./services/access/... -count=1`。验证 User 临时下线、禁用、重新启用与解除配对的差异符合设计表。

## 任务 5：状态查询和替换 Device

**文件：** `services/agentmanage/rpc/internal/logic/getagentstatuslogic.go` 及对应测试、`rpc/internal/config/config.go`、`rpc/etc/agentmanage.yaml`、旧 `services/device/`。

- [x] `TestAgentStatus` 用 `httptest` 覆盖执行中、排队、空闲、仅 `/health`、超时、非成功响应、非法计数、未获准的根地址及禁止跳转。`/status` 返回 404 后 `/health` 超时，断言 `reachable=true` 且工作状态未知。缺少计数时不补零。
- [x] 按 ID 从实例表取地址，在 2 秒总预算内按设计探测。状态请求不携带外部认证信息，不写实例表。验证 `go test ./services/agentmanage/rpc/... -count=1`。
- [x] 核对旧 Device 的 4 个文件、启动说明和端口引用，获得删除确认后移除空骨架。用新进程真实启动测试替代 `services/device/device_test.go`，确认 `18082` 只有一个监听者。

## 任务 6：真实环境验收与文档

- [x] 更新 `README.md`、`API.md`、`RPC.md` 及相关设计文档，把已实施内容与未来工作分开。核对登录、配对示例、错误码、Redis 旧键过渡及回退条件。
- [x] 执行 `go test ./... -count=1`、`go test -race ./services/access/... ./services/agentmanage/...`、`go build ./...`、`go vet ./...` 和 `git diff --check`。不修复无关失败。
- [x] 更新仓库外联调台的 `compose.yaml`、`start.sh`、`nginx.conf`、`index.html`、`smoke.py`。单独验证空库初始化及保留旧数据的增量迁移，不删除现有卷。使用两个测试实例和一个状态替身，页面凭据仅驻留内存，日志与历史脱敏。
- [ ] 验收配对 → 登录 → Proxy 鉴权 → 退出后再登录 → 禁用 → 重新启用 → 解除配对。验证撤销并发、依赖失败、重启及 Redis 登录态丢失后的行为。真实 Agent 尚未接入的状态字段不写成已联调。
- [x] 在本计划记录实际命令、结果和未覆盖项，提交前交给维护者审阅，不自动提交。

## 本轮验收记录

- 基线 `cf8e178`，在 `feat/backend` 工作区执行，未提交。使用 goctl 从契约生成 API 和 RPC；本机 protoc 3.13 由临时包装命令补充 `--experimental_allow_proto3_optional`。
- `go test ./... -count=1`、`go test -race ./services/access/... ./services/agentmanage/...`、`go build ./...`、`go vet ./...`、`git diff --check`。生成的 `.api` 尾部空行已清理。`goctl api validate` 校验了两个 HTTP 契约。
- PostgreSQL：在空 schema 内按顺序运行 00001–00004 后回滚测试事务；原联调库增量应用 00004，保留原有 2 条身份和 4 条转发规则。未更改正式数据库。
- `Icarus-workbench/backend-lab/`：`bash start.sh` 和 `python3 -I smoke.py` 验证 User 登录、两实例配对、一次性码拒绝复用、独立登录、状态查询、修改资料、禁用与再启用、重配轮换、Proxy 放行与拒绝、强制下线和解除配对。Windows Chrome 已渲染新版页面。工作状态使用测试服务，不代表正式 Agent 客户端已接入。
- 未覆盖：实际容器重启与真实 Redis 临时会话丢失的组合验收未获执行许可；登录态丢失后免配对恢复由 miniredis 的 `TestAgentLoginLifecycle` 验证。存储和撤销失败、登录并发使用受控测试替身验证，未在运行的 Docker 环境主动注入故障。
- 独立审阅后的回归：并发启用不重复撤销、服务凭据配置异常不冒充实例凭据失效、签发配对码的存储错误返回 `900004`、重复的状态字段不得误判空闲。四项测试均先复现，再在 `-race -count=3` 下通过；后端全量测试、构建、静态检查和 Docker 联调已复跑。
