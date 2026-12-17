# Icarus Backend

后端由 Service Manage 和 Event 组成。每个服务各有一个 HTTP 入口和一个内部 gRPC 进程。参见 [HTTP API](API.md) 和 [内部 RPC](RPC.md)。

## 本地初始化

需要 Go 1.27.4、Bash、OpenSSL、Docker Compose v2。以下命令从仓库根目录开始：

```bash
cd apps/backend
./init.sh
```

`init.sh` 仅用于新架构。它读取本地受信任的 `.env`，为缺失的 PostgreSQL 密码、Redis 密码和加密主密钥生成随机值。然后启动 PostgreSQL、Redis、NATS JetStream，执行 `migrations/00001_service.sql` 和 `migrations/00002_event.sql` 的建表部分，最后通过本地 Go 程序注册 `webui`、`agent`。不导入旧记录，不执行回滚，不删除已有表或卷。

可在首次初始化前设置 `ICARUS_BACKEND_AGENT_URL` 为后端可访问的 Agent 根地址（不含 `/events`）。留空也能初始化，但需要随后通过 `PATCH /services/:service_id` 设置 URL，Agent 上报心跳后才能投递。

两个默认服务均启用用户控制、关闭 Agent 工具控制。新凭据分别写到 `.bootstrap/webui/.env` 和 `.bootstrap/agent/.env`（权限 `0600`），只交给各自的服务端进程，不能打包进浏览器。每份包含 `SERVICE_ID`、`SERVICE_KEY` 和 `USER_KEY`。服务自身负责用户身份确认。

重复初始化跳过已存在的服务，不改地址、权限和 Key，也不会补发丢失的明文凭据。已有配置与空库冲突时拒绝覆盖。妥善保存 `.env` 中的 `ICARUS_BACKEND_AGENT_KEY_ENCRYPTION_KEY`：它同时用于加密用户和 Agent 的出站凭据。不要将环境文件提交到 Git。

## 运行

Compose 只管理中间件。分别在四个终端进入 `apps/backend`，先加载环境，再按顺序各启动一个进程：

```bash
set -a; source ./.env; set +a
```

| 进程 | 命令 | 本机端口 |
|---|---|---|
| Service Manage RPC | `go -C services/servicemanage/rpc run .` | 18089 |
| Service Manage API | `go -C services/servicemanage/api run .` | 18090 |
| Event RPC（含消费者） | `go -C services/event/rpc run .` | 18091 |
| Event API | `go -C services/event/api run .` | 18092 |

PostgreSQL、Redis、NATS 分别监听 `127.0.0.1:25432`、`:6379`、`:24222`。NATS 监控端口为 `28222`。RPC 直连，不需要服务发现。不要把内部 RPC、数据库或 NATS 暴露到公网。

```bash
curl -fsS http://127.0.0.1:18090/healthz
curl -fsS http://127.0.0.1:18092/healthz
go test ./...
```

健康检查只反映进程可以响应。启动 Event RPC 时需要可用的 JetStream。Agent 通过 HTTP 接收事件，在内存中调度和重试回调；确认接收不代表任务已完成或可在重启后恢复。停止 Go 进程后可运行 `docker compose stop` 停止中间件并保留数据。
