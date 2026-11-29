# icarus-mem

Icarus 的记忆后端服务（Go + Gin + GORM）。当前只包含可运行骨架：viper 配置加载、
Gin HTTP 服务与健康检查、可选的 GORM PostgreSQL 连接；表结构、记忆记录/召回/遗忘等业务尚未实现。

## 运行

```bash
cd apps/icarus-mem
cp config.example.yaml config.yaml   # 可省略，缺省值等价
go run ./cmd/icarus-mem
curl http://127.0.0.1:8081/health    # {"status":"ready"}
```

执行入口是 `cmd/icarus-mem/main.go`；传入 `-config /path/to/config.yaml` 可指定配置文件。
入口依次加载 viper 配置、初始化可选的 GORM 连接、创建 `gin.Default()`、注册路由，
最后调用 `router.Run(cfg.Addr())` 监听端口。Gin 使用默认的 Logger 和 Recovery 中间件。
尚未接入根 `bin/icarus` 启动链路。

## 配置

| 配置项 | 环境变量 | 默认值 |
| --- | --- | --- |
| `server.host` | `ICARUS_MEM_SERVER_HOST` | `127.0.0.1` |
| `server.port` | `ICARUS_MEM_SERVER_PORT` | `8081` |
| `log.level` | `ICARUS_MEM_LOG_LEVEL` | `info` |
| `database.dsn` | `ICARUS_MEM_DATABASE_DSN` | 空（不连接数据库） |

环境变量优先于配置文件。配置文件缺省时使用默认值。
配置了 `database.dsn` 时，由 GORM 建立连接并自动 Ping；未配置时跳过连接，HTTP 入口仍可运行。
`log.level` 控制 GORM 日志：`debug` 输出 SQL，`error` 仅输出错误，`info`/`warn` 输出警告和错误；
HTTP 访问日志直接使用 Gin 默认日志器。当前 `/health` 仅表示 HTTP 服务可响应，不代表数据库就绪。
