# icarus-mem 接口文档（面向 Agent 与前端）

本文档描述 `apps/icarus-mem` 当前已实现的全部 HTTP 接口契约，适用于 **Agent / Harness 侧调用** 与 **前端管理控制台（WebUI）调用**。

- **默认服务地址**：`http://127.0.0.1:8081`（由 `server.host` / `server.port` 配置）
- **鉴权**：所有接口要求单个 `Authorization: Bearer <user_key>`。经 Backend 代理访问时，由代理替换为记忆服务的 `user_key`；直连时须提供与 `ICARUS_MEM_USER_KEY` 匹配的凭据。
- **核心路由前缀**：`/api/app`（业务编排接口，**所有业务读写一律使用本前缀**）
- **辅助列表前缀**：`/api/domain`（单表基础 CRUD / 分页列表，仅供后台列表浏览或调试；禁止绕过 `/api/app` 直接写入、更新或删除关联数据）

---

## 一、通用协议与错误规范

### 1.1 统一响应格式

当请求到达应用层且能够生成 JSON 响应时，**无论业务成功或失败，HTTP 状态码均返回 `200`**，业务成败通过响应体中的 `code` 字段判断：

```json
// 成功（code = 0）
{
  "code": 0,
  "message": "success",
  "data": { ... }
}

// 失败（code != 0，data 固定为 null）
{
  "code": 100001,
  "message": "参数错误",
  "data": null,
  "error": {
    "stage": "validate",
    "outcome": "not_applied",
    "issues": [
      {
        "object_type": "event",
        "index": 0,
        "path": "items[0].content",
        "reason": "content 必须是非空白且不含 NUL 的字符串",
        "suggestion": "提供有效的非空白描述"
      }
    ],
    "ids": []
  }
}
```

### 1.2 `error` 详情字段说明

| 字段 | 说明 |
| --- | --- |
| `stage` | 失败阶段：`decode` / `validate` / `begin` / `stage_document` / `lock_document` / `write_*` / `update_*` / `delete_*` / `commit` 等 |
| `outcome` | 状态结果：<br>- `not_applied`：请求尚未产生任何写入副作用<br>- `rolled_back`：已确定完整回滚（含 PG 与 Git 补偿），可安全修正后重试<br>- `unknown`：提交或回滚补偿结果无法确认（附带 `ids`），**切勿盲目重复写，需先按 `ids` 核对数据库** |
| `issues` | 精确到字段路径与零基下标的问题清单（`index` 仅批量/数组项出错时出现） |
| `ids` | 仅在 `outcome == "unknown"` 时返回，供人工或调用侧对账 |

### 1.3 业务状态码表

**写接口新增结果：PG 已保存但图未完成。** PG 确认提交后，接口继续写 FalkorDB；只有两边确认成功才返回完整成功。图阶段失败使用 `900005`，`data=null`，例如：

```json
{
  "code": 900005,
  "message": "PG 已保存，图同步失败或结果尚未确认，请勿重复提交原写入请求",
  "data": null,
  "error": {
    "stage": "sync_graph",
    "outcome": "pg_committed",
    "pg_outcome": "committed",
    "graph_outcome": "unknown",
    "memory_ids": ["01900000-0000-7000-8000-000000000001"],
    "suggestion": "按返回 ID 核对 PG 与图状态，勿重复提交原写入请求"
  }
}
```

该详情与上节原 PG 提交前的 `issues/ids` 详情是两种结构。按 `stage/pg_outcome/graph_outcome` 判断，不假定任何失败都可重试：

- `pg_outcome=committed` 表示 PG 已保存，即使图失败也不会回滚知识文件。
- `graph_outcome=unknown` 不等于未执行；底层可能已执行但回复丢失。`not_applied` 表示图写尚未发出。
- `memory_ids/channel_ids/link_ids` 为核对范围，不代表每个目标都失败。
- `/api/domain` 批量直接写原本可能部分成功；此时保留 PG 非零业务码，`pg_outcome=partial`，图结果可为 `synced` 或 `unknown`。不能因为图成功就重放整批请求。
- PG Commit unknown 仍保留原详情，不执行后续图写。历史数据不自动回填、图失败不后台补齐；本期不提供修复脚本。
- **读取接口和召回/排序保持现状，不切换到 FalkorDB。**


| `code` | 含义 | 处理建议 |
| --- | --- | --- |
| `0` | 成功 | 正常处理 `data`（空查询列表返回 `[]` 仍为 `code = 0`） |
| `100001` | 参数错误 | UUID 非法、零值 UUID、数组空/超 100/批内重复、枚举值错误、空更新、`PATCH status="deleted"`、外部传入向量等 |
| `100002` | 缺少必要参数 | 缺少请求体、缺少必填字段（`ids`/`items`/`memory_ids`/`channel_id`/`mode` 等）或上传文件为空文件名 |
| `100003` | 请求体格式错误 | JSON 语法错误、尾随多余 JSON、**传入了未知或只读禁止字段**（如 `id`/`kind`/`use_count`/`from_ref`/`node_type`/`decay_days` 等） |
| `100004` | 资源不存在 | `channel` 或 `link` 不存在（含激活 `link` 时 `channel` 端点不存在） |
| `100005` | 资源冲突 | `channel` 活跃重名、`link` 活跃五元组重复、知识 `document_path` 已存在冲突 |
| `100006` | 未认证 | 检查 `Authorization` 是否唯一、格式正确，并确认记忆服务的 `user_key` 已同步 |
| `200001` | 记忆不存在 | `memory` 记录不存在或按当前查询规则不可见（如已被软删/硬删） |
| `200002` | 记忆状态冲突 | `usage` 命中非 `active` 记忆，或激活 `link` 时端点处于非 `active` 状态 |
| `200003` | 记忆类型不匹配 | 如用 `/events/:id` 修改了一条 `knowledge` 记忆，或用 `/knowledge/:id/content` 读取非 `knowledge` 记忆 |
| `900001` | 服务内部错误 | 服务端未预期异常 |
| `900002` | 服务暂不可用 | PostgreSQL 未配置/不可用，或涉及知识文件读写时 `docStore`（`wiki.dir`）未配置 |
| `900003` | 操作超时或已取消 | 请求上下文超时或被客户端取消 |
| `900004` | 数据存储服务异常 | PostgreSQL 基础设施故障 |
| `900005` | 图存储操作失败或未确认 | 写接口先检查 `pg_outcome`；PG 已保存时不要重放原请求 |
| `900006` | 知识文档存储异常 | 文件读取、Git 替换/删除提交或补偿回滚失败 |

### 1.4 严格解码约定

所有 `/api/app` JSON 接口均启用 **`DisallowUnknownFields` 且拒绝尾随多余 JSON**，**不要多传服务端生成或禁止修改的字段**，否则直接返回 `100003`。

---

## 二、Agent 与前端调用分工建议

| 调用方 | 典型场景 | 推荐接口 |
| --- | --- | --- |
| **Agent / Harness** | 写入一次对话产生的事件/规则/实体/联系 | `POST /api/app/records` |
| **Agent / Harness** | 批量上传知识文件并绑定主题与联系 | `POST /api/app/records/knowledge` |
| **Agent / Harness** | 对话开场加载主题记忆（长/中期） | `POST /api/app/memories/recall/shallow` (`mode="bootstrap"`) |
| **Agent / Harness** | 对话每轮潜意识浅召回（短期 + 1 跳） | `POST /api/app/memories/recall/shallow` (`mode="turn"`) |
| **Agent / Harness** | 主动工具搜索（关键词/向量/类型/标签） | `POST /api/app/memories/search` |
| **Agent / Harness** | 追溯记忆演化链 / 关系邻居跳转 | `POST /api/app/memories/search/evolution`、`.../search/links` |
| **Agent / Harness** | 读取某篇知识文档全文 | `GET /api/app/knowledge/:id/content` |
| **Agent / Harness** | 对话结束后反馈真正用进答案的记忆 | `POST /api/app/memories/usage` |
| **Agent / 定时整理** | 周期性评分降级（`long→mid`）与低分归档 | `POST /api/app/memories/maintain` |
| **前端管理台** | 查看主题/记忆分页列表与详情 | `GET /api/domain/{channels,memories,links}` + `POST /api/app/memories/batch-get` |
| **前端管理台** | 人工新建/修改/恢复主题、记忆、知识文件或关系 | `POST /api/app/{channels,links,...}`、`PATCH /api/app/{events,rules,entities,knowledge,channels,links}/:id` |
| **前端管理台** | 人工软删或彻底硬删（含清理断链提示） | `DELETE /api/app/{memories,channels,links}/:id{,/hard}` & `/batch{,/hard}` |

---

## 三、创建接口（Create）

完整业务创建需要配置 embedding 服务。服务使用来源无关的 `embedding.url / model / timeout`；配置方法见 [README](../README.md#embedding)。事件文本为 content + time_text，规则为 content + condition，实体为类型/名称或属性内容，知识为 title + description + tags；知识附件全文不参与向量生成。各流程在现有持久化之前生成向量，上游失败返回 `900002`，超时/取消返回 `900003`，错误阶段为 `embedding`。


### 3.1 面向 Agent：混合记录整批创建

- **Method & Path**：`POST /api/app/records`
- **用途**：在单个 PostgreSQL 事务内同时创建多个 `event`、`rule`、`entity`/`attribute`、显式 `links`，并为每条新记忆自动生成归属到 `channel_id` 的 `membership` 边。
- **核心约束**：
  - `channel_id`（必填非零 UUID，需为活跃 `channel`）、`source_ref`（必填非空白来源对话标识，自动回填至本批所有新建 `memory` 与 `link`）。
  - `events` / `rules` / `entities` 至少 1 项，合计最多 `100` 条；`links` 最多 `100` 条；数组字段不可显式传 `null`。
  - 每条新记忆必须指定请求内唯一短标签 `ref`（`<= 64` 字符），供 `links` 通过 `{"ref": "..."}` 互连；引用已有记忆用 `{"memory_id": "..."}`。
  - **禁止传入** `decay_days`、`id`、`status`、`use_count`、`last_used_at`、`created_at`、`updated_at`；`events`/`rules` 禁止传 `tier`（后端固定 `event=short, decay_days=14`；`rule=long, decay_days=null`）；`entities` 必须显式传 `tier`（`short`/`mid`/`long`，`decay_days=null`）。
  - `embedding` 由后端按业务内容生成，禁止外部传入（包括 `null`）。生成失败在事务开始前返回错误，不部分创建。

**请求示例**：
```json
{
  "channel_id": "019b6fc0-0000-7000-8000-000000000001",
  "source_ref": "conv-20261205-01",
  "events": [
    {
      "ref": "e1",
      "content": "用户确认 icarus-mem 先以 PostgreSQL 为唯一权威存储",
      "time_text": "2026-12-05",
      "time_range": "[2026-12-05T00:00:00Z,2026-12-05T23:59:59Z]",
      "importance": 0.8,
      "source_trust": 1.0,
      "source": "user_stated"
    }
  ],
  "rules": [
    {
      "ref": "r1",
      "content": "写操作必须遵守 docstore -> memory -> channel -> link 加锁顺序",
      "condition": "并发更新或删除时",
      "importance": 1.0,
      "source_trust": 1.0,
      "source": "user_stated"
    }
  ],
  "entities": [
    {
      "ref": "ent1",
      "node_type": "entity",
      "entity_type": "system",
      "name": "icarus-mem",
      "tier": "long",
      "importance": 0.8,
      "source_trust": 1.0,
      "source": "observed"
    },
    {
      "ref": "attr1",
      "node_type": "attribute",
      "attr_key": "storage_engine",
      "attr_value": {"primary": "PostgreSQL 17", "vector": "pgvector"},
      "tier": "mid",
      "importance": 0.6,
      "source_trust": 1.0,
      "source": "observed"
    }
  ],
  "links": [
    {
      "from": {"ref": "ent1"},
      "to": {"ref": "attr1"},
      "category": "attribute",
      "description": "icarus-mem 使用 PostgreSQL 作为主存储",
      "source": "observed"
    },
    {
      "from": {"ref": "e1"},
      "to": {"ref": "r1"},
      "category": "related",
      "description": "决策对应的工程约束",
      "source": "observed"
    }
  ]
}
```

**响应示例（`data`）**：
```json
{
  "events": [{"ref": "e1", "memory_id": "019b6fc0-..."}],
  "rules": [{"ref": "r1", "memory_id": "019b6fc0-..."}],
  "entities": [
    {"ref": "ent1", "memory_id": "019b6fc0-..."},
    {"ref": "attr1", "memory_id": "019b6fc0-..."}
  ],
  "links": [
    {"index": 0, "id": "019b6fc0-..."},
    {"index": 1, "id": "019b6fc0-..."}
  ],
  "memberships": [
    {"ref": "e1", "id": "019b6fc0-..."},
    {"ref": "r1", "id": "019b6fc0-..."},
    {"ref": "ent1", "id": "019b6fc0-..."},
    {"ref": "attr1", "id": "019b6fc0-..."}
  ]
}
```

---

### 3.2 面向 Agent：多文件知识上传创建

- **Method & Path**：`POST /api/app/records/knowledge`
- **Content-Type**：`multipart/form-data`
- **表单字段**：
  - `metadata`（必填 JSON 字符串，最大 `1 MiB`）
  - `<file_field>`（`1..20` 个文件字段，字段名与 `metadata.items[i].file_field` 一一对应，顺序不限）
- **`metadata` JSON 字段**：
  - `channel_id`、`source_ref`（同上）
  - `items`（`1..20` 条，每条含 `ref`、`file_field`、`title`、`description`、可选 `tags`、可选 `document_path`、`importance`、`source_trust`、`source`；禁止传 `tier`/`decay_days`/`embedding`，后端固定 `tier="long", decay_days=90`）
  - `links`（可选，`0..100` 条，每条至少有一端必须指向本次 `items` 中的 `ref`，且禁止创建 `attribute` 关系）

**`metadata` 示例**：
```json
{
  "channel_id": "019b6fc0-0000-7000-8000-000000000001",
  "source_ref": "conv-20261205-01",
  "items": [
    {
      "ref": "k1",
      "file_field": "doc1",
      "title": "PostgreSQL 并发锁序手册",
      "description": "定义写事务全局锁序与防死锁规则",
      "tags": ["postgres", "locking"],
      "document_path": "guides/pg-locking.md",
      "importance": 0.9,
      "source_trust": 1.0,
      "source": "user_stated"
    }
  ],
  "links": []
}
```

**响应示例（`data`）**：
```json
{
  "items": [
    {
      "ref": "k1",
      "memory_id": "019b6fc0-...",
      "knowledge": {
        "title": "PostgreSQL 并发锁序手册",
        "document_path": "guides/pg-locking.md",
        "document_revision": "3fb0de79...",
        "content_hash": "sha256:..."
      }
    }
  ],
  "links": [],
  "memberships": [{"ref": "k1", "id": "019b6fc0-..."}]
}
```

---

### 3.3 主题（Channel）、独立关系（Link）与单类型创建（供前端/管理侧）

| 接口 | 说明 | 核心请求体 |
| --- | --- | --- |
| `POST /api/app/channels` | 创建单个活跃主题（同名活跃主题报 `100005`） | `{"name":"工作","description":"工作记忆"}` |
| `POST /api/app/channels/batch` | 批量创建主题（`items`: `1..100`） | `{"items":[{"name":"...","description":"..."}]}` |
| `POST /api/app/links` | 创建单条关系（校验两端活跃、禁止自环与重复五元组） | `{"from_kind":"memory","from_ref":"...","to_kind":"channel","to_ref":"...","category":"membership","description":"...","source":"manual","source_ref":null}` |
| `POST /api/app/links/batch` | 批量创建关系（`items`: `1..100`） | `{"items":[...]}` |
| `POST /api/app/events` / `/batch` | 单/批量创建事件（`decay_days` 必填正数或 `null`） | `{"content":"...","time_text":null,"time_range":null,"importance":0.8,"source_trust":1,"source":"manual","decay_days":14}` |
| `POST /api/app/rules` / `/batch` | 单/批量创建规则 | `{"content":"...","condition":null,"importance":1,"source_trust":1,"source":"manual","decay_days":null}` |
| `POST /api/app/entities` / `/batch` | 单/批量创建实体/属性 | `{"node_type":"entity","entity_type":"person","name":"张三","tier":"long","importance":0.8,"source_trust":1,"source":"manual","decay_days":null}` |
| `POST /api/app/knowledge` | 单篇知识上传（`multipart/form-data`：`metadata` + `file`） | `metadata` 含 `title`/`description`/`tags`/`document_path`/`importance`/`source_trust`/`source`/`decay_days` |

> `link.category` 合法枚举：`related`、`identity`、`attribute`、`evolution`、`membership`。

---

## 四、读取与检索接口（Read / Search）

> **只读承诺**：以下所有接口**绝不修改 `use_count`、`last_used_at` 或 `tier`**。召回后如确认记忆真正被用进回答，请调用 `POST /api/app/memories/usage`。

### 4.1 聚合批量读取详情

- **Method & Path**：`POST /api/app/memories/batch-get`
- **请求体**：
  ```json
  {
    "ids": ["019b6fc0-..."],
    "include_archived": false,
    "include_links": true
  }
  ```
- **响应（`data`）**：按输入 `ids` 顺序返回 `items`（含 `memory` 元数据 + 对应 `detail` 副表；`include_links=true` 时每项带 `links: [...]`，无边时为 `[]`；`include_links=false` 时省略 `links`）。任一 ID 不存在或不可见时返回 `200001`。

### 4.1.1 按主题列出记忆

`GET /api/app/channels/:id/memories`：活跃主题 UUID。按 `memory → channel` 的活跃 `membership` 关系过滤，先统计再按记忆 `created_at DESC, id DESC` 分页。可选 `kind`（event/rule/entity/knowledge）、`tier`（short/mid/long）、`status`（active 默认或 archived）、`page`（从 1 开始）、`limit`（1–100，默认 20）。响应 `data` 包含 `total` 与 `items`，每项含 `memory`（省略向量值）和 `detail`。不调用 embedding，不受图邻居数量限制。不存在或已停用的主题返回 `100004`；有检索词时使用 `/api/app/memories/search` 的 `channel_id`。

### 4.2 读取知识文档正文

- **Method & Path**：`GET /api/app/knowledge/:id/content?include_archived=false`
- **用途**：安全读取 `knowledge` 对应的 Markdown/文本正文，不暴露服务端文件路径。
- **响应（`data`）**：
  ```json
  {
    "memory_id": "019b6fc0-...",
    "title": "PostgreSQL 并发锁序手册",
    "document_revision": "3fb0de79...",
    "content_hash": "sha256:...",
    "content": "# 正文内容...",
    "size_bytes": 1024
  }
  ```
- **常见错误**：非 `knowledge` 类型报 `200003`；未配置 `docStore` 报 `900002`；指纹校验失败或文件异常报 `900006`。

### 4.3 浅召回（围绕 Channel 自动注入）

- **Method & Path**：`POST /api/app/memories/recall/shallow`
- **请求字段**：
  - `channel_id`（必填，活跃 `channel` UUID；不存在报 `100004`）
  - `mode`（必填）：
    - `"bootstrap"`：对话开场加载，召回该 `channel` 下活跃的 `long` / `mid` 记忆，默认 `top_k=20`、`expand_hops=0`；
    - `"turn"`：对话进行中潜意识召回，召回该 `channel` 下活跃的 `short` 记忆，默认 `top_k=10`、`expand_hops=1`（沿活跃**非 `membership`** 边扩展 1 跳相关记忆）。
  - `query`（可选检索词；非空时由后端生成查询向量，无 query 时不调用模型）；禁止传入 `query_embedding`（包括 `null`）
  - `top_k`（`1..50`）、`expand_hops`（`0..1`）、`vec_weight` / `text_weight`（默认 `0.7` / `0.3`）

**响应（`data`）**：
```json
{
  "channel_id": "019b6fc0-...",
  "mode": "turn",
  "items": [
    {
      "memory": { "id": "...", "kind": "event", "tier": "short", ... },
      "detail": { "memory_id": "...", "content": "..." },
      "score": 0.72,
      "score_breakdown": {
        "lifecycle": 0.85,
        "vector": 0.91,
        "text": 0.70
      },
      "hop": 0
    }
  ]
}
```

### 4.4 统一搜索（关键词 / 向量 / 类型 / 标签）

- **Method & Path**：`POST /api/app/memories/search`
- **请求字段**：
  - `query`（必填非空白字符串）；禁止传入 `query_embedding`（包括 `null`）
  - `mode`（可选）：`keyword` 仅关键词、`vector` 仅向量、`hybrid` 混合；省略默认 `hybrid`，显式空字符串、`null` 或其他值报参数错误。只有 `vector` / `hybrid` 调用后端 embedding 服务
  - `kinds`（可选非空不重复数组，元素取自 `event`/`rule`/`entity`/`knowledge`；省略代表跨全部 4 类搜索）
  - `channel_id`（可选，限定归属到该活跃 `channel` 下的记忆；在候选集截断前按活跃 `membership` 限定）
  - `entity_view`（可选，仅与 `kinds: ["entity"]` 一起使用）：`person` 为人物（实体类型忽略大小写和首尾空格后为 `person`），`thing` 为其他实体，`attribute` 为属性。关键词与向量召回均先限定子类再排序。
  - `tiers`（可选非空不重复数组，取自 `short`/`mid`/`long`）
  - `tags`（可选字符串数组，仅当 `kinds` 省略或包含 `knowledge` 时允许传入）
  - `include_archived`（可选布尔，默认 `false`）
  - `top_k`（`1..100`，默认 `20`）
  - `vec_weight` / `text_weight`（可选非负有限数且不全为 `0`，默认 `0.7` / `0.3`）；仅影响 `hybrid` 评分，不控制召回分支
- **打分与退化**：
  - `keyword`：`lifecycle * text`，不调用 embedding，不执行向量召回；未配置模型也可使用；
  - `vector`：`lifecycle * cos`，不执行关键词召回或文本评分，无向量或维度不匹配记录不参与候选；
  - `hybrid`：合并两类候选，沿用 `lifecycle * (vec_weight * cos + text_weight * text)`；历史记录无向量或维度不匹配时以纯文本分 × 生命周期分参与排序，不会被权重稀释。
  - 单模式仍校验权重数值，但不使用它们缩放分数；未使用的 `score_breakdown` 分量为 `0`。`vector` / `hybrid` 生成查询向量失败返回错误，不静默降级。
- **响应（`data`）**：`{"total_candidates": 6, "items": [ ... ]}`（结构同 4.3 `items`，无 `hop` 字段）。

### 图读取的数据来源与限制（4.5 / 4.6）

- 两个接口不调用 embedding。FalkorDB 执行多跳关系发现；PG 按返回的关系/端点 ID 批量核验当前状态，复用详情读取；应用仅在内存拓扑上做 BFS、深度标注和截断，不逐跳查询 PG。
- 图查询约束路径内的所有节点和边；PG 核验后不可见的中间节点或边也会阻断遍历。图存在但 PG 已删除的关系不会返回。
- 根节点在 PG 不存在或不可见时沿用原 not-found；PG 有根但图缺少根投影时返回 `900002`，提示核对图同步。根存在且无邻居时成功返回空数组。
- 图数据可能落后于 PG，历史关系不会自动补齐；批量核验只能剔除陈旧结果，不能召回图中缺失的路径。不承诺 PG/图跨库快照一致性，不自动回退 PG 遍历。
- 图读取和拓扑批量核验共用 `falkordb.operation_timeout` 预算（未给正值时为 5s），受请求 deadline 约束。最多读取 10000 条不同关系，超过返回 `900002` 并要求缩小范围；不会拿任意截断的子图冒充完整结果。图错误为 `900005`，超时/取消为 `900003`。
- `BatchGet(include_links)`、浅召回及搜索中的 channel 归属查询仍使用原 PG 路径，不属于本次图遍历切换。

### 4.5 演化链追踪（Evolution Search）

- **Method & Path**：`POST /api/app/memories/search/evolution`
- **请求体**：
  ```json
  {
    "memory_id": "019b6fc0-...",
    "direction": "both",
    "max_depth": 5,
    "include_archived": false
  }
  ```
  - `direction`：`"both"`（默认）/ `"backward"`（仅溯源前驱）/ `"forward"`（仅追踪后继）
  - `max_depth`：`1..10`（默认 `5`）；单次最多返回 `100` 个节点（超限置 `truncated: true`）
- **响应（`data`）**：
  ```json
  {
    "root_id": "019b6fc0-...",
    "truncated": false,
    "nodes": [
      { "memory": { ... }, "detail": { ... }, "depth": 0 },
      { "memory": { ... }, "detail": { ... }, "depth": 1 }
    ],
    "edges": [
      { "id": "...", "from_ref": "...", "to_ref": "...", "description": "方案演进" }
    ]
  }
  ```

### 4.6 关系邻居检索（Link Search）

- **Method & Path**：`POST /api/app/memories/search/links`
- **请求体**：
  ```json
  {
    "anchor_kind": "memory",
    "anchor_id": "019b6fc0-...",
    "categories": ["related", "attribute"],
    "direction": "both",
    "depth": 1,
    "limit": 50
  }
  ```
  - `anchor_kind`：`"memory"`（默认）或 `"channel"`
  - `categories`：可选过滤数组（省略表示全 5 类）；`direction`：`"both"` / `"out"` / `"in"`；`depth`：`1..3`；`limit`：`1..100`
- **响应（`data`）**：
  ```json
  {
    "anchor_kind": "memory",
    "anchor_id": "019b6fc0-...",
    "truncated": false,
    "neighbors": [
      { "kind": "memory", "memory": { ... }, "detail": { ... }, "depth": 1 },
      { "kind": "channel", "channel": { ... }, "depth": 1 }
    ],
    "edges": [ ... ]
  }
  ```

---

## 五、更新与生命周期接口（Update & Lifecycle）

### 5.1 直接更新接口（`PATCH`，支持单条与批量）

所有 `PATCH` 接口采用**部分字段更新**（未传字段保持原值，传至少 1 个合法字段）：
- **向量由后端维护**：禁止传入 `embedding`，包括 `null`。后端合并完整内容后比较生成文本，变化时重算并与内容在同一事务保存；仅修改状态、评分等元数据或只换知识附件不重算。生成失败时更新回滚。
- **重要状态规则**：
  - `PATCH` 的目标 `status` **仅允许 `"active"` 或 `"archived"`**（禁止传入 `"deleted"`，传 `"deleted"` 报 `100001`；软删除请统一调用 `DELETE` 接口）；
  - 允许通过 `PATCH` 将处于软删除（`status = "deleted"`）的记录恢复为 `"active"` 或 `"archived"`（恢复 `memory` 时**不会自动恢复**此前级联软删的旧 `link`）。
- **禁止通过 `PATCH` 修改的字段**（传入报 `100003`）：`id`、`memory_id`、`kind`、`use_count`、`last_used_at`、`created_at`、`updated_at`、`document_path`、`document_revision`、`content_hash`、`entity.node_type`、`link.{from_kind,from_ref,to_kind,to_ref,category}`。

| 接口 | 可修改字段（全可选，至少传 1 项） |
| --- | --- |
| `PATCH /api/app/events/:id`<br>`PATCH /api/app/events/batch` | **通用元数据**：`status`、`tier`、`importance`、`source_trust`、`source`、`source_ref`（可传 `null`）、`decay_days`（正数或 `null`）<br>**事件副表**：`content`、`time_text`（或 `null`）、`time_range`（或 `null`） |
| `PATCH /api/app/rules/:id`<br>`PATCH /api/app/rules/batch` | **通用元数据**：同上<br>**规则副表**：`content`、`condition`（或 `null`） |
| `PATCH /api/app/entities/:id`<br>`PATCH /api/app/entities/batch` | **通用元数据**：同上<br>**实体/属性副表**（按原 `node_type` 隔离）：`node_type='entity'` 允许 `entity_type`、`name`；`node_type='attribute'` 允许 `attr_key`、`attr_value`（可传合法 JSON `null`） |
| `PATCH /api/app/knowledge/:id`<br>`PATCH /api/app/knowledge/batch` | **通用元数据**：同上<br>**知识副表**：`title`、`description`、`tags`（非 `null` 字符串数组）<br>**单条换文件**：`PATCH /api/app/knowledge/:id` 支持使用 `multipart/form-data`（可选 `metadata` JSON + 可选 `file`），可**只传 `file`** 替换文档正文并自动生成新 Git commit、刷新 `document_revision` 与 `content_hash` |
| `PATCH /api/app/channels/:id`<br>`PATCH /api/app/channels/batch` | `name`、`description`、`status`（激活/改名若与现有活跃主题重名报 `100005`） |
| `PATCH /api/app/links/:id`<br>`PATCH /api/app/links/batch` | `description`、`status`、`source`、`source_ref`（恢复为 `active` 时校验两端活跃且不重边，否则报 `200001`/`100004`/`200002`/`100005`） |

> 批量接口统一格式：`{"items": [{"id": "...", ...更新字段...}]}`（`1..100` 条，批内禁止重复 `id`）。

---

### 5.2 记忆使用反馈（Agent 专用）

- **Method & Path**：`POST /api/app/memories/usage`
- **用途**：Agent/Harness 确认哪些记忆**真正被用于回答**后上报 ID，由后端统一计算 `use_count + 1`、`last_used_at = now`，并按规则执行受控晋升（`event`/`entity` 满足条件时 `short → mid → long`；`event` 晋升时同步拉长有限 `decay_days`：`14 → 30 → 90`，不清成 `null`）。
- **前置状态限制**：全部 ID 必须存在（否则 `200001`）且处于 `active`（否则 `200002` 整批回滚）。

**请求与响应示例**：
```json
// 请求
{
  "memory_ids": ["019b6fc0-0000-7000-8000-000000000011"]
}

// 响应 data
{
  "items": [
    {
      "memory_id": "019b6fc0-0000-7000-8000-000000000011",
      "use_count": 3,
      "last_used_at": "2026-12-05T12:00:00Z",
      "previous_tier": "short",
      "tier": "mid",
      "promoted": true,
      "decay_days": 30
    }
  ]
}
```

---

### 5.3 生命周期衰减与退场维护（周期整理/调度）

- **Method & Path**：`POST /api/app/memories/maintain`
- **用途**：纯数学算分执行“先降级再归档”的软着陆退场（仅作用于 `status = 'active'` 且 `decay_days IS NOT NULL` 的记忆）：
  - `Score < 0.10` → 置为 `status = 'archived'`（退出日常检索）；
  - `0.10 <= Score < 0.25` 且当前 `tier == 'long'` → 降级为 `tier = 'mid'`（退出开场优先注入；若为 `event` 同步调整 `decay_days` 至 `30`）。
- **请求体**（所有字段均可选；`ids` 与 `limit` 互斥）：
  ```json
  {
    "ids": ["019b6fc0-..."],
    "dry_run": true
  }
  // 或按最久未用扫描一批：
  {
    "limit": 100,
    "dry_run": false
  }
  ```
- **响应（`data`）**：
  ```json
  {
    "dry_run": true,
    "evaluated": 3,
    "demoted": [
      { "memory_id": "...", "from_tier": "long", "to_tier": "mid", "score": 0.18 }
    ],
    "archived": [
      { "memory_id": "...", "from_tier": "mid", "score": 0.06 }
    ]
  }
  ```

---

## 六、删除接口（Delete，软删与硬删）

### 6.1 路由清单（共 12 条）

| 资源 | 单条软删 | 批量软删 | 单条硬删 | 批量硬删 |
| --- | --- | --- | --- | --- |
| **记忆** | `DELETE /api/app/memories/:id` | `DELETE /api/app/memories/batch` | `DELETE /api/app/memories/:id/hard` | `DELETE /api/app/memories/batch/hard` |
| **主题** | `DELETE /api/app/channels/:id` | `DELETE /api/app/channels/batch` | `DELETE /api/app/channels/:id/hard` | `DELETE /api/app/channels/batch/hard` |
| **关系** | `DELETE /api/app/links/:id` | `DELETE /api/app/links/batch` | `DELETE /api/app/links/:id/hard` | `DELETE /api/app/links/batch/hard` |

- 批量请求体：`{"ids": ["..."]}`（`1..100` 个非零不重复 UUID）。

### 6.2 删除核心语义

1. **级联处理直连边，不跨边扩散删对端节点**：
   - 软删 `memory`/`channel`：在同一事务内将所有直连非 `deleted` 边级联置为 `deleted`；
   - 硬删 `memory`/`channel`：在同一事务内物理删除所有直连边；
   - 删除 `channel` **绝不删除**归属于它的 `memory`；删除 `entity` **绝不自动删除**其 `attribute` 节点；不自动重接或扩删 `evolution` 链。
2. **软删幂等 & 硬删不限前置状态**：
   - 软删对已处于 `deleted` 的记录幂等成功（仅记录不存在库中时整批回滚报 `200001`/`100004`）；
   - 硬删允许直接彻底删除任何状态（含已 `deleted`）的记录；硬删 `knowledge` 时会自动执行 `git rm` 并生成一次 Git 提交记录，返回 `document_revision`。

**统一成功响应（`data`）**：
```json
{
  "deleted_ids": ["019b6fc0-0000-7000-8000-000000000011"],
  "cascaded_link_ids": ["019b6fc0-0000-7000-8000-000000000021"],
  "broken_evolution_links": [
    {
      "id": "019b6fc0-0000-7000-8000-000000000021",
      "from_ref": "019b6fc0-0000-7000-8000-000000000010",
      "to_ref": "019b6fc0-0000-7000-8000-000000000011",
      "description": "并发锁序方案演进"
    }
  ],
  "document_revision": "硬删 knowledge 且触发 Git 提交时返回新 commit ID，否则省略"
}
```

---

## 七、附录：单表列表查询接口（`/api/domain`）

> 仅供前端列表分页浏览或调试读取；**写/改/删操作请一律使用上文 `/api/app/*` 接口**。
> domain 单表写接口仍保留，但 memories 不接受外部向量，也不按副表正文自动生成；副表直写不保证已有向量同步。历史数据不自动回填；模型变更须另行处理历史向量。

- `GET /api/domain/memories?kind=&status=active&tier=&page=1&limit=20`（也支持 `?ids=uuid1&ids=uuid2`）
- `GET /api/domain/memories/:id`
- `GET /api/domain/channels?status=active&page=1&limit=20` / `GET /api/domain/channels/:id`
- `GET /api/domain/links?status=active&page=1&limit=20` / `GET /api/domain/links/:id`
- `GET /api/domain/{events,rules,entities,knowledge}?page=1&limit=20` / `GET /api/domain/{events,rules,entities,knowledge}/:id`
