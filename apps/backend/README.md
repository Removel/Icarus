# Icarus Backend

Backend 使用 Go 和 go-zero。[Access](docs/spec/2026-12-12-access/design.md) 管理 User 和 Agent 的登录态；[Agent Manage](docs/spec/2026-12-13-agent-manage/design.md) 负责实例配对、长期凭据和状态查询；[Proxy](docs/spec/2026-12-13-proxy/design.md) 管理跨应用调用权限，转发 HTTP、SSE 和 WebSocket 请求。其他 RPC 服务目前提供启动和健康检查能力。

客户端接入见 [HTTP API](API.md)，服务间调用见 [RPC](RPC.md)。配对或 Agent 登录还需[启动 Agent Manage](#本地部署-agent-manage)；需要跨应用转发时再按[本地部署 Proxy](#本地部署-proxy)启动两个 Proxy 进程。

## 本地部署 Access

需要 Go 1.27.4、Docker Compose v2 和 OpenSSL。以下 Bash 命令均在 `apps/backend` 目录执行。默认只监听 `127.0.0.1`，适用于本机开发。

### 1. 启动 PostgreSQL 和 Redis

```bash
go mod download
if [ ! -e .env ]; then
  (umask 077; printf 'ICARUS_BACKEND_POSTGRES_PASSWORD=%s\n' "$(openssl rand -hex 24)" > .env)
fi
docker compose up -d --wait postgres redis
```

PostgreSQL 监听 `25432`，Redis 监听 `26379`。已有 `.env` 时保留原密码，修改文件不会重置已有数据卷中的数据库密码。Go 依赖下载超时时，可设置 `export GOPROXY=https://goproxy.cn` 后重试。

### 2. 首次建表

服务启动时不会自动迁移。**仅在首次初始化空库时**执行以下命令，使用容器内的 `psql` 按顺序创建 `identity` 和 `permission`，再把后者迁移为 `proxy_rule` 并创建 `agent_instance`：

```bash
for sql in migrations/00001_access.sql migrations/00002_proxy.sql migrations/00003_proxy_rule.sql migrations/00004_agent_instance.sql; do
  docker compose exec -T postgres psql -X -v ON_ERROR_STOP=1 \
    -U icarus_admin -d icarus_backend -1 -f - < "$sql" || break
done
```

如果已用 Goose 管理该库，请继续使用 Goose 执行迁移，不要重复运行上述命令。

已有库按当前进度仅增量执行缺失迁移。已执行 `00003_proxy_rule.sql` 的非 Goose 环境：

```bash
docker compose exec -T postgres psql -X -v ON_ERROR_STOP=1 -U icarus_admin -d icarus_backend -1 -f - < migrations/00004_agent_instance.sql
```

### 3. 启动 Access RPC 和 API

首次使用前，在本机 `.env` 中加入两个不同的随机值（已配置时勿覆盖），只保存在部署环境：

```bash
for var in ICARUS_BACKEND_MANAGER_KEY ICARUS_BACKEND_ACCESS_RPC_KEY; do
  grep -q "^${var}=" .env || printf '%s=%s\n' "$var" "$(openssl rand -hex 32)" >> .env
done
```

两个 RPC 进程都需要这两个环境变量。管理 API 只需要 `ICARUS_BACKEND_MANAGER_KEY`。这与 Proxy 的目标密钥、实例自身的 `agent_key` 无关。

**终端一**：Compose 会读取 `.env`，Go 进程不会。下面的命令导入本地数据库密码，并在首次启动 RPC 时创建唯一用户。应用登录密码与数据库密码是两回事。

```bash
source .env
export ICARUS_BACKEND_POSTGRES_PASSWORD ICARUS_BACKEND_MANAGER_KEY ICARUS_BACKEND_ACCESS_RPC_KEY
(
  read -rp '初始用户名：' ICARUS_BACKEND_INITIAL_USERNAME
  read -rsp '初始密码：' ICARUS_BACKEND_INITIAL_PASSWORD; printf '\n'
  export ICARUS_BACKEND_INITIAL_USERNAME ICARUS_BACKEND_INITIAL_PASSWORD
  go -C services/access/rpc run .
)
```

后续启动只需导入以上三个环境变量并运行 `go -C services/access/rpc run .`。重复提供初始账号不会覆盖已有用户或重置密码。

**终端二**：启动 HTTP API。默认直连 `127.0.0.1:18085`，无需启动 Proxy、etcd 或 NATS。

```bash
go -C services/access/api run .
```

### 4. 验证与停止

新开终端，不带凭据查询登录列表：

```bash
curl -sS http://127.0.0.1:18086/auth/logins
```

预期 HTTP `200`，响应体中 `code` 为 `100006`（未认证）。这表示请求已到达 RPC 认证拦截器，不代表数据库登录已验证。业务是否成功以 `code` 是否为 `0` 判断。

用 `Ctrl+C` 停止 Go 进程，再执行 `docker compose down` 停止中间件并保留数据卷。

## 本地部署 Agent Manage

配置 [AllowedEndpoints](services/agentmanage/rpc/etc/agentmanage.yaml)，例如 `AllowedEndpoints: ["http://127.0.0.1:8000"]`。地址须从管理 RPC 所在网络可达，且为 HTTP(S) 根地址。默认空列表拒绝配对和探测；变更后重启管理 RPC。跨主机调用应使用受保护通道。

```bash
# 终端三：管理 RPC，复用原 Device 的 18082
source .env
export ICARUS_BACKEND_POSTGRES_PASSWORD ICARUS_BACKEND_MANAGER_KEY ICARUS_BACKEND_ACCESS_RPC_KEY
go -C services/agentmanage/rpc run .
```

```bash
# 终端四：管理 API，18088
source .env
export ICARUS_BACKEND_MANAGER_KEY
go -C services/agentmanage/api run .
```

按 [HTTP 示例](API.md#agent-manage) 完成 User 签发配对码、实例配对、Agent 登录。配对只登记实例，不自动给 Proxy 增加路由。升级前停止旧 Access 进程，旧版 Agent 无长期凭据，需重配一次；旧 Redis 登录键不会由迁移清除，新版不再读取。回退旧版前须先处理旧键以免旧授权恢复。不要清空共享 Redis。

重新生成骨架（`protoc` 3.15+ 原生支持 proto3 optional；3.13 需在 `protoc` 包装命令中添加 `--experimental_allow_proto3_optional`，而不是作为 goctl 参数）：

```bash
(cd services/agentmanage/api && goctl api go -api agentmanage.api -dir .)
(cd services/agentmanage/rpc && goctl rpc protoc agentmanage.proto --go_out=. --go-grpc_out=. --zrpc_out=.)
```

## 本地部署 Proxy

先启动 Access RPC。若数据库已执行过 `00002_proxy.sql` 而尚未升级，只执行一次 `00003_proxy_rule.sql`（沿用上面的 `psql` 命令或 Goose）。旧记录保留权限值，补齐路由并启用前不会转发。

每个目标应用使用独立的内部密钥，部署时将相同的值分别注入 Proxy API 和对应目标应用。例如 Memory：

```yaml
# services/proxy/rpc/etc/proxy.yaml：根地址，proxy 是保留名称
Targets:
  mem: http://127.0.0.1:8000

# services/proxy/api/etc/proxy-api.yaml：同一目标名映射到环境变量名
TargetKeyEnv:
  mem: MEMORY_INTERNAL_KEY
```

`MEMORY_INTERNAL_KEY` 的值由部署环境提供，不要把密钥写入 YAML。Proxy API 启动时读取已列出的环境变量，值为空或格式不合法时拒绝启动。若 RPC 已配置目标而 API 没有对应映射，鉴权通过后仍返回 `500 / 200010`，不会转发。轮换密钥时同步更新目标应用和 Proxy API，并重启两者。跨主机部署使用 HTTPS。

目标应用在处理受保护请求前先校验 `X-I-Key`，通过后才能使用 `X-I-Type`。只配置 Backend 不会阻止客户端直接访问尚未校验密钥的目标应用。

两个终端分别运行：

```bash
# 终端一：加载数据库规则，提供 Proxy RPC
source .env
export ICARUS_BACKEND_POSTGRES_PASSWORD
go -C services/proxy/rpc run .
```

```bash
# 终端二：HTTP 管理和透明转发入口
go -C services/proxy/api run .
```

通过 [HTTP API](API.md#proxy-http-api) 或 [RPC](RPC.md#proxy-rpc) 管理规则，单个 Proxy RPC 进程内实时生效。直接修改数据库或更改 `Targets` 后需重启 Proxy RPC。默认不注册任何目标应用。

从契约重新生成骨架（在 `apps/backend` 下）：

```bash
(cd services/proxy/api && goctl api go -api proxy.api -dir .)
(cd services/proxy/rpc && goctl rpc protoc proxy.proto --go_out=. --go-grpc_out=. --zrpc_out=.)
```

## 其他服务与配置

| 进程 | 默认端口 | 用途 |
|---|---:|---|
| `access/api` | 18086 | HTTP 登录与登录态入口 |
| `access/rpc` | 18085 | 身份认证与登录态管理 |
| `proxy/api` | 18080 | 规则管理 HTTP 接口及跨应用透明代理 |
| `proxy/rpc` | 18087 | 规则存储、热更新与能力鉴权 |
| `interaction` | 18081 | 事件与交互 |
| `agentmanage/rpc` | 18082 | 配对、实例资料、凭据验证与状态查询 |
| `agentmanage/api` | 18088 | 实例管理和配对 HTTP 入口 |
| `conversation` | 18083 | 对话与资源 |
| `configuration` | 18084 | 配置聚合 |

按需运行 `go -C services/<进程> run .`，各进程从自身的 `etc/` 读取 YAML。修改 RPC 端口时，同步调整 [API 配置](services/access/api/etc/access-api.yaml) 中的 `AccessRPC.Endpoints` 和 [RPC 配置](services/access/rpc/etc/access.yaml) 中的 `ListenOn`。

需要完整中间件环境时运行 `docker compose up -d --wait`。如需启用 etcd 注册，在启动 RPC 的终端设置 `export ICARUS_BACKEND_ETCD_ENDPOINT=127.0.0.1:22379`。本地 Redis、NATS 和 etcd 未启用认证，请勿直接暴露到公网。
