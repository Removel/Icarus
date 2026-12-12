# Icarus Backend

一个 Go Module，六个独立进程。当前提供启动配置、健康检查、可选的 etcd 服务注册和本地中间件。尚未实现业务接口、鉴权、代理转发、数据库表或事件流；不替代设备上的 Agent、Gateway 和独立的 icarus-mem。

按设计，`proxy` 解析目标服务标识，通过 zRPC 向 `access` 请求鉴权，获准后按需注入凭据并转发请求和响应。`access` 不依赖 `proxy`。Backend 内部的 zRPC 调用不要求经过 `proxy`。当前两个进程只提供健康检查，可分别启动。

## 独立启动

以下命令在 `apps/backend` 执行，使用 Go 1.27.4 和 go-zero 1.11.0。无需先启动 Docker。各服务从自己的工作目录读取 `etc/<服务名>.yaml`：

```bash
go mod download
go -C services/proxy run .
```

另开终端执行 `curl -fsS http://127.0.0.1:18080/healthz`，应返回 `{"status":"ok"}`。其他服务在各自终端执行 `go -C services/<服务名> run .`，使用 Ctrl+C 停止。

| 服务 | 职责 | 默认监听（127.0.0.1） | 探活 |
| --- | --- | --- | --- |
| proxy | 跨子系统代理 | 18080 | go-zero REST `GET /healthz` |
| interaction | 事件与交互 | 18081 | gRPC Health |
| device | 设备接入 | 18082 | gRPC Health |
| conversation | 对话与资源 | 18083 | gRPC Health |
| configuration | 配置聚合 | 18084 | gRPC Health |
| access | 身份、鉴权与凭据管理 | 18085 | gRPC Health |

内部 RPC 使用标准 `grpc.health.v1.Health/Check`，请求的 `service` 为空字符串，正常返回 `SERVING`。例如已安装 `grpc_health_probe` 时，执行 `grpc_health_probe -addr=127.0.0.1:18082`。探活只表示进程可响应，不代表外部依赖可用。

如需修改监听地址或端口，复制对应服务的 YAML，在副本中修改 `Host` 和 `Port`（REST）或 `ListenOn`（zRPC），再用 `-f` 指定文件。已从旧版 `-config` 和 `ICARUS_BACKEND_<服务名>_LISTEN` 切换到服务独立配置。在模块根目录也可直接运行：

```bash
go run ./services/device -f services/device/etc/device.yaml
```

## 代码生成

`proxy` 用 goctl 从 `proxy.api` 生成 REST 代码。修改契约后，在 `apps/backend` 执行：

```bash
(cd services/proxy && go run github.com/zeromicro/go-zero/tools/goctl@v1.11.0 api go --api proxy.api --dir .)
```

五个 RPC 服务按 goctl 模板组织各自的入口和 `internal/config`，直接使用 zRPC。待有业务契约后，再用 `goctl rpc protoc` 生成对应服务和客户端。当前没有业务表，不初始化 GORM 连接或执行 Goose 迁移。

## Docker Desktop 本地中间件

独立 Compose 项目 `icarus-backend`，不复用仓库级 PostgreSQL。首次启动前创建 `apps/backend/.env`，可参考 `.env.example`。若已有该文件，保留原密码；PostgreSQL 仅在初始化空数据卷时设置密码。

```bash
if [ ! -e .env ]; then
  (umask 077; printf 'ICARUS_BACKEND_POSTGRES_PASSWORD=%s\n' "$(openssl rand -hex 24)" > .env)
fi
docker compose up -d --wait
docker compose ps
```

| 组件 | 本机地址 | 用途 |
| --- | --- | --- |
| PostgreSQL 17 | `127.0.0.1:25432` | 数据库 `icarus_backend`，初始化管理员 `icarus_admin`，密码见本地 `.env` |
| Redis 7.4 | `127.0.0.1:26379` | 启用 AOF |
| NATS 2.12 | `nats://127.0.0.1:24222` | JetStream 已开启，`http://127.0.0.1:28222/jsz` 可查状态 |
| etcd 3.6 | `127.0.0.1:22379` | 单节点服务注册 |

本地端口仅绑定回环地址。Redis、NATS、etcd 未启用认证，仅供可信本机开发。`.env` 由 Compose 读取，不会自动导入 Go 进程。PostgreSQL、Redis 和 NATS 尚无业务调用方，服务启动不会创建表、订阅或 Stream。

要验证注册，在终端中启动一个 RPC 服务，再从另一个终端查询：

```bash
ICARUS_BACKEND_ETCD_ENDPOINT=127.0.0.1:22379 go -C services/device run .
# 另一个终端，工作目录同为 apps/backend
docker compose exec etcd etcdctl get icarus.backend.device/ --prefix
```

五个 RPC 服务的注册前缀分别为 `icarus.backend.<服务名>/`。默认端点为空，不注册。`docker compose down` 停止并移除本项目容器和网络，保留四个命名数据卷。

## 开发验证

```bash
go test ./...
go build ./...
go vet ./...
```

若默认 Go 代理不可达，可在当前终端执行 `export GOPROXY=https://goproxy.cn` 后重试。
