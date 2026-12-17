# icarus-mem

Icarus 的记忆后端服务（Go + Gin + GORM），提供记忆、知识文档、主题和关系的创建、更新、删除、生命周期维护及读取检索接口。PostgreSQL 是权威源；写入确认提交后，在请求内写 FalkorDB。关系和演化查询由 FalkorDB 发现多跳拓扑，PG 批量核验并补详情；其他读取沿用 PG/docstore。

完整接口见 [docs/API.md](docs/API.md)，写同步架构与实施记录见 [docs/spec/2026-12-08-pg-falkordb-write-sync/](docs/spec/2026-12-08-pg-falkordb-write-sync/arch.md)。

## 运行

```bash
cd apps/icarus-mem
cp config.example.yaml config.yaml
# 启动前在进程环境中设置 ICARUS_MEM_USER_KEY，并配置 PG、FalkorDB 及可选 wiki 目录。
go run ./cmd/icarus-mem -config config.yaml
```

数据库需预先应用 `migrations/0001_init.sql`；服务不会自动迁移。配置了 PG DSN 时建立 PG 和图连接，连接或必要图索引初始化失败则退出；未配置 PG 时仍可启动 HTTP 路由，但数据接口不可用。知识文件操作需要配置 `wiki.dir`。不在启动时扫描或导入历史数据，也不提供历史修复脚本。

## Backend 代理接入

在 Backend 注册记忆服务（默认名 `mem`），启用用户控制并填写可达的根地址。在记忆服务进程中设置：

- `ICARUS_MEM_USER_KEY`（必填）：记忆服务自己的 `user_key`，用于校验代理转发的 Bearer 凭据。重置后需同步更新并重启。独立运行时也须设置本地密钥。
- `ICARUS_MEM_SERVICE_KEY`（可选）：仅用于每 30 秒向 `/services/status` 上报心跳。未设置则不上报。`ICARUS_SERVICES_URL` 默认 `http://127.0.0.1:18090`。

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
| embedding.url | ICARUS_MEM_EMBEDDING_URL | 空；配置完整 OpenAI-compatible embeddings 接口地址 |
| embedding.model | ICARUS_MEM_EMBEDDING_MODEL | 空；与 url 同时配置 |
| embedding.timeout | ICARUS_MEM_EMBEDDING_TIMEOUT | 30s |

表中斜杠缩写的环境变量均保留完整前缀，例如 `ICARUS_MEM_FALKORDB_PASSWORD`。

重试由底层 go-redis 执行，业务层不叠加重试。`max_retries=3` 通常为首次执行加最多三次重试；`0` 使用驱动默认值，`-1` 禁用。整体图阶段预算和请求 deadline 会限制实际尝试次数，不保证次数全部用完。不是所有服务端错误都可重试。

## Embedding

`embedding.url` 是来源无关的完整接口地址，客户端按 OpenAI-compatible embeddings 协议发送 `model`、字符串数组 `input` 和 `encoding_format="float"`；不自动拼接路径或识别供应商。示例指向 Ollama 的 `/v1/embeddings`，`nomic-embed-text` 仅是示例，需要部署方预先准备，不会自动下载或在启动时调用模型。

- `platform/embedding` 负责 HTTP 调用，`app/util/embedding.go` 提供业务共用文本规则与向量转换，创建/更新/检索 service 决定调用时机。
- `/api/app` 四类记忆及两个 records 入口在创建持久化前生成向量；更新按完整对象合并补丁，仅生成文本变化时重算。知识使用标题、描述及标签，不处理附件全文，只替换附件不重算。
- Search 要求非空 `query`，`mode` 可选 `keyword/vector/hybrid`（省略默认 hybrid）；keyword 不调用 embedding，vector/hybrid 后端生成查询向量。无 query 的浅召回不调用模型。所有相关请求拒绝外部 `embedding` / `query_embedding`，包括 `null`，响应中的向量不受影响。
- 上游失败返回服务不可用，超时或取消沿用操作超时错误；创建不落库，更新回滚，检索不静默降级。只改元数据、channel/link 和删除等操作不依赖模型。内容更新会在既有 PG 事务内持锁等待有超时限制的生成调用。
- 默认 url/model 均空，服务仍可启动；需要生成向量的业务返回 `900002`。`/api/domain` 仍是单表原语，不自动生成或重算，业务写入使用 `/api/app`。
- 不回填历史数据，不记录向量模型版本。写入与查询应保持同一模型；换模型后历史向量须单独处理，维度相同不保证可以混用。

## 图读取

`/api/app/memories/search/links` 与 `/search/evolution` 不调用 embedding。图查询发现有界路径中的关系 ID，PG 批量核验节点和边，原有 BFS 在内存中处理可见性、深度和截断，不逐跳查 PG。图缺根投影、图故障或关系超过 10000 条预算时明确报错，不回退 PG 遍历。批量核验不能补回图中缺失的路径，切换存量环境前需要单独核对图覆盖。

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

默认测试离线运行，底层重试测试只监听本地临时 TCP 端口，不连接生产 PG/FalkorDB。可选集成测试仅在显式设置 `ICARUS_MEM_TEST_GRAPH_ADDRESS` / `ICARUS_MEM_TEST_PG_DSN` 时运行；必须指向获准的隔离实例，测试会在随机名称的图或 schema 中写入样例数据，不自动删除这些命名空间。推荐使用无挂载的临时容器，完成后整体清理容器。测试使用固定向量替身，不调用外部 embedding 服务。
