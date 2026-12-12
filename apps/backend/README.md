# Icarus Backend

Backend 使用 Go 和 go-zero。[Access](docs/spec/2026-12-12-access/design.md) 提供用户登录、Agent 配对和多设备登录态管理。Access API 接收 HTTP 请求，Access RPC 负责认证及数据访问。其余服务目前提供启动和健康检查能力。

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

服务启动时不会自动迁移。**仅在首次初始化空库时**执行以下命令，使用容器内的 `psql` 按顺序创建 Access 的 `identity` 表和 Proxy 的 `permission` 表：

```bash
for sql in migrations/00001_access.sql migrations/00002_proxy.sql; do
  docker compose exec -T postgres psql -X -v ON_ERROR_STOP=1 \
    -U icarus_admin -d icarus_backend -1 -f - < "$sql" || break
done
```

如果已用 Goose 管理该库，请继续使用 Goose 执行迁移，不要重复运行上述命令。

### 3. 启动 Access RPC 和 API

**终端一**：Compose 会读取 `.env`，Go 进程不会。下面的命令导入本地数据库密码，并在首次启动 RPC 时创建唯一用户。应用登录密码与数据库密码是两回事。

```bash
source .env
export ICARUS_BACKEND_POSTGRES_PASSWORD
(
  read -rp '初始用户名：' ICARUS_BACKEND_INITIAL_USERNAME
  read -rsp '初始密码：' ICARUS_BACKEND_INITIAL_PASSWORD; printf '\n'
  export ICARUS_BACKEND_INITIAL_USERNAME ICARUS_BACKEND_INITIAL_PASSWORD
  go -C services/access/rpc run .
)
```

后续启动只需导入数据库密码并运行 `go -C services/access/rpc run .`。重复提供初始账号不会覆盖已有用户或重置密码。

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

## 其他服务与配置

| 进程 | 默认端口 | 用途 |
|---|---:|---|
| `access/api` | 18086 | HTTP 登录与配对入口 |
| `access/rpc` | 18085 | 身份认证与登录态管理 |
| `proxy` | 18080 | 跨子系统代理，当前仅 `GET /healthz` |
| `interaction` | 18081 | 事件与交互 |
| `device` | 18082 | 设备接入 |
| `conversation` | 18083 | 对话与资源 |
| `configuration` | 18084 | 配置聚合 |

按需运行 `go -C services/<进程> run .`，各进程从自身的 `etc/` 读取 YAML。修改 RPC 端口时，同步调整 [API 配置](services/access/api/etc/access-api.yaml) 中的 `AccessRPC.Endpoints` 和 [RPC 配置](services/access/rpc/etc/access.yaml) 中的 `ListenOn`。

需要完整中间件环境时运行 `docker compose up -d --wait`。如需启用 etcd 注册，在启动 RPC 的终端设置 `export ICARUS_BACKEND_ETCD_ENDPOINT=127.0.0.1:22379`。本地 Redis、NATS 和 etcd 未启用认证，请勿直接暴露到公网。
