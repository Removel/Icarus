# Backend 微服务骨架与本地中间件

**目标：** 六个服务可分别编译、启动、探活和退出，均可在没有中间件的环境下独立启动。

**设计依据：** [Icarus 统一后端：架构与技术决策记录，第 10 节](https://tcnyvm7vds2s.feishu.cn/wiki/JYz2wGH7Kix1qbklLtzcLP3mn9d#doxcnhdOoot09gM5VUbc2PwMmUg)（修订 38）。

`proxy` 使用 REST（18080）承担跨子系统代理，`access` 使用 zRPC（18085）负责身份、鉴权与凭据管理。目标依赖为 `proxy → access`，不要求内部调用经过代理。本次仅拆分进程，未实现该业务调用。

## 工程约束

- `apps/backend` 使用单个 Go Module。按服务组织 `services/<服务名>/`，各自拥有启动入口、`etc/` 和 `internal/`，由 Go 限制跨服务导入私有代码。
- 采用 go-zero REST、zRPC、conf 和 logx，优先使用 goctl。框架已提供的能力直接使用，不另建公共启动层。仅当实际业务逻辑重复时再考虑提取。
- 不生成虚构的业务契约或空实现。GORM、Goose 等到实际需要持久化时再接入。
- 保留独立的本机 Compose 项目、回环端口和数据卷。凭据不入库，不改动其他应用或仓库共享中间件。

## 实施与验收

- [x] 用 goctl 1.11.0 从 `services/proxy/proxy.api` 生成 REST 骨架，保留 `GET /healthz` 响应。
- [x] 按 goctl 的入口和配置模板建立五个 zRPC 服务。启用框架内置健康检查，按需注册至 etcd，关闭额外的调试监听。
- [x] 用各服务的 `-f` 配置文件取代集中式配置，移除 Gin、Viper、全局 `bootstrap`、`rpcserver` 和空业务注册函数。
- [x] 运行 `go test ./...`、`go build ./...`、`go vet ./...` 和差异检查。启动与生成命令见 [README](../../../README.md)。

## 验证记录（2026-12-12）

基线 `aa62d20`，本地 Docker Desktop。未启用注册和启用本地 etcd 两种模式下，六个进程并行启动，HTTP 返回 200，五个 RPC 返回 SERVING，注册数分别为 0 和 5。每个进程只监听自己的服务地址。proxy、access 和 device 在配置文件缺失或监听地址冲突时非零退出。六个进程收到终止信号后正常退出，端口和注册记录已释放。

本地 PostgreSQL、Redis、NATS + JetStream、etcd 复用已验证的 Compose 环境。未验证业务接口、跨主机部署或故障恢复。
