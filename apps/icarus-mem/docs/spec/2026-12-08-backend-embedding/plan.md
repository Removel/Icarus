# 后端生成 Embedding

## 目标与范围

完整业务创建、内容更新和检索所需的向量由后端生成，调用方不再提交 `embedding` 或 `query_embedding`，包括显式 `null`。

Embedding 是业务依赖，不作为独立 CRUD 模块。平台层负责 HTTP 协议，业务共用辅助负责文本组装和向量转换，业务 service 决定调用时机。

本功能不包含历史回填、模型自动迁移、文档全文解析、文本分块或后台补偿。

## 配置契约

```yaml
embedding:
  url: "https://embedding.example.com/v1/embeddings"
  model: "deployed-embedding-model"
  timeout: 30s
```

上述地址和模型均为占位示例，不代表具体部署。

- `url` 为完整 HTTP(S) 接口地址，不自动拼接路径，不根据主机名识别来源。
- 当前客户端采用 OpenAI-compatible embeddings 协议，可连接 Ollama 或其他兼容服务；不同协议不能仅靠替换 URL 接入。
- 默认 url/model 均空、timeout 为 30s。地址与模型必须同时设置，超时必须为正值。
- 环境变量 `ICARUS_MEM_EMBEDDING_URL`、`ICARUS_MEM_EMBEDDING_MODEL`、`ICARUS_MEM_EMBEDDING_TIMEOUT` 优先于 YAML。
- 启动仅装配客户端，不探测服务、不发送示例文本、不下载模型。
- 未配置时允许启动，需要生成向量的操作返回服务不可用；无模型操作不受影响。

## 职责划分

| 层级 | 职责 |
| --- | --- |
| config | 配置加载、环境变量覆盖和必要校验 |
| platform/embedding | 批量 HTTP 请求、超时、响应解析及按 index 对齐向量 |
| app/util | Embedder 小接口、共用文本规则及 pgvector 转换 |
| create/update/read service | 调用时机、输入内容和事务编排 |
| domain/repository | 单表持久化和查询，不调用远程模型 |

不增加供应商注册框架、重试层、独立生成端点或依赖容器。客户端检查 HTTP 状态、JSON、返回数量、索引和非空向量，不扩展专项极端场景处理。

## 文本规则

按顺序用空格连接：

| 类型 | 文本 |
| --- | --- |
| event | content、非 nil 的 time_text；time_range 不参与 |
| rule | content、非 nil 的 condition |
| entity | 非 nil 的 entity_type、name、attr_key，以及 attr_value JSON |
| knowledge | title、description、tags（原顺序） |

知识附件全文不参与，因此只替换附件不重新生成。文本规则由创建、更新与检索共用。

## 业务流程

### 创建

整批 DTO 校验 → 生成向量 → 既有文件/Git/PG 协调流程 → PG 提交后同步图。

覆盖四类单类型创建和两个 records 组合入口。生成失败在业务持久化前返回 `stage=embedding, outcome=not_applied`，不部分创建。纯 links 的 records 不调用模型。

### 更新

沿用既有事务与 memory 行锁，读取完整副表并按已声明字段合并补丁；保留未修改字段的原值及 SQL NULL/JSON null 区别。只有生成文本变化的条目才重新生成，正文和向量在同一 PG 事务保存。

仅修改状态、评分等元数据，或最终文本未变化时不调用模型。知识换文件时在 Git 提交前完成必要的文本向量生成。生成失败回滚 PG，不提交知识文件。复制元数据更新 map，不修改调用方补丁。

生成期间持有既有 PG 锁，调用受配置超时和请求 deadline 限制，不引入事务外旧值覆盖。

### 检索

Search 要求非空 query；`mode=vector/hybrid`（省略默认 hybrid）由后端生成一次查询向量，`mode=keyword` 不调用模型。三模式的召回与评分规则见 [搜索模式计划](../2026-12-08-search-modes/plan.md)。ShallowRecall 有 query 时生成，无 query 时保持生命周期召回。

生成失败明确返回错误，不静默降级。历史记录无向量或维度不匹配时仍沿用已有评分处理。

## 错误与兼容性

- 上游连接、HTTP 状态或响应解析失败返回安全的 `900002`；超时或取消返回 `900003`。
- 保留 PG 提交 unknown、PG 已提交但图同步失败等已有语义，不将已提交数据误报为回滚。
- `/api/domain/memories` 拒绝外部向量，但保持缺少正文的单表原语，不自动生成；domain 副表直写不保证向量重算，完整业务写入应使用 `/api/app`。
- 不修改数据库表结构、repository 或评分算法，不记录向量模型版本。
- 写入和检索应保持同一模型。维度相同不保证不同模型的向量可混用，更换模型需要单独处理历史数据。

## 验收

- [x] 配置读取、环境覆盖与必要校验。
- [x] HTTP 协议正常链路、常见失败和超时处理。
- [x] 创建时生成向量；失败不落库。
- [x] 更新合并完整内容，按文本变化重算；失败回滚。
- [x] 无变化的实体更新保留属性原值，不因 SQL NULL/JSON 格式转换触发生成。
- [x] 检索使用后端查询向量，生成失败不隐藏。
- [x] 对外拒绝向量输入，包括 null。
- [x] 仅元数据更新和无 query 浅召回不依赖模型。
- [x] 应用测试、竞态检查、静态检查、编译和 diff 检查通过。

协议和业务测试使用受控替身，不依赖外部模型服务；真实服务联调不属于这些测试的验证结论。
