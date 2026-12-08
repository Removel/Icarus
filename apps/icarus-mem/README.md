# icarus-mem

Icarus 的记忆后端服务（Go + Gin + GORM），提供记忆、知识文档、主题和关系的创建、更新、删除、生命周期维护及读取检索接口。PostgreSQL 是权威源；写入确认提交后，在请求内写 FalkorDB。读取业务继续使用原 PG/docstore 路径。

完整接口见 [docs/API.md](docs/API.md)，写同步架构与实施记录见 [docs/spec/2026-12-08-pg-falkordb-write-sync/](docs/spec/2026-12-08-pg-falkordb-write-sync/arch.md)。

## 运行

```bash
cd apps/icarus-mem
cp config.example.yaml config.yaml
# 配置已有的 PG 数据库/账号、FalkorDB 地址/认证及可选 wiki 目录。
go run ./cmd/icarus-mem -config config.yaml
```

数据库需预先应用 `migrations/0001_init.sql`；服务不会自动迁移。配置了 PG DSN 时建立 PG 和图连接，连接或必要图索引初始化失败则退出；未配置 PG 时仍可启动 HTTP 路由，但数据接口不可用。知识文件操作需要配置 `wiki.dir`。不在启动时扫描或导入历史数据，也不提供历史修复脚本。

## 配置

环境变量优先于 YAML，示例见 [config.example.yaml](config.example.yaml)。

| 配置项 | 环境变量 | 默认值 |
| --- | --- | --- |
| server.host / server.port | ICARUS_MEM_SERVER_HOST / ICARUS_MEM_SERVER_PORT | 127.0.0.1 / 8081 |
| database.dsn | ICARUS_MEM_DATABASE_DSN | 空，不连接数据库 |
| falkordb.address | ICARUS_MEM_FALKORDB_ADDRESS | 127.0.0.1:16379 |
| falkordb.graph | ICARUS_MEM_FALKORDB_GRAPH | icarus_mem |
| falkordb.username / password | ICARUS_MEM_FALKORDB_USERNAME / PASSWORD | 空 |
| falkordb.max_retries | ICARUS_MEM_FALKORDB_MAX_RETRIES | 3 |
| falkordb.min_retry_backoff / max_retry_backoff | ICARUS_MEM_FALKORDB_MIN_RETRY_BACKOFF / MAX_RETRY_BACKOFF | 10ms / 1s |
| falkordb.dial_timeout / read_timeout / write_timeout | ICARUS_MEM_FALKORDB_DIAL_TIMEOUT / READ_TIMEOUT / WRITE_TIMEOUT | 均为 5s |
| falkordb.operation_timeout | ICARUS_MEM_FALKORDB_OPERATION_TIMEOUT | 5s |
| wiki.dir | ICARUS_MEM_WIKI_DIR | 空；可回退 ICARUS_DATA_DIR/wiki |

表中斜杠缩写的环境变量均保留完整前缀，例如 `ICARUS_MEM_FALKORDB_PASSWORD`。

重试由底层 go-redis 执行，业务层不叠加重试。`max_retries=3` 通常为首次执行加最多三次重试；`0` 使用驱动默认值，`-1` 禁用。整体图阶段预算和请求 deadline 会限制实际尝试次数，不保证次数全部用完。不是所有服务端错误都可重试。

## 写入结果与限制

- PG 确认提交后才写图；Commit 结果无法确认时保持 unknown，不写图。
- 节点沿用 memory/channel ID，memory 与对应副表合成一个节点；link 以原 ID 形成有向边。知识文件正文不进图。
- 图写最终失败返回非零业务码与 `pg_outcome/graph_outcome`、相关对象 ID；**PG 已保存，不能直接重放整个创建请求**。不回滚已提交的 PG，也不回退知识文件。
- `/api/domain` 写入口同样写图，但仍是单表接口，可能部分落库；业务调用优先使用 `/api/app`。
- 无跨库原子事务、后台补偿、自动最终一致或历史回填。本期不提供导入/修复脚本；已有 PG 历史数据不保证已出现在图中。
- 图节点和关系保留 archived/deleted 状态，不用 TTL；本期面向单实例、低并发，不解决任意并发乱序。

## 验证

```bash
go test -count=1 -race ./...
go vet ./...
go build ./...
```

默认测试离线运行，底层重试测试只监听本地临时 TCP 端口，不连接生产 PG/FalkorDB。真实服务验证应使用隔离数据库、图名和文档目录并另行授权。
