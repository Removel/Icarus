# 面向 Agent 的记录创建接口架构设计

## 1. 状态、目标与范围

本文描述 `apps/icarus-mem` 中面向 Agent 的两条组合记录创建接口（`POST /api/app/records` 与多文件 `POST /api/app/records/knowledge`）的当前源码设计与边界。现行源码与离线测试为事实基线；真实 PostgreSQL 并发/唯一索引验证与调用侧 harness 集成留待后续联调。

**目标**：让 Agent 在一次调用中完整表达待记录的语义内容与关系；由调用侧 harness 结合执行环境完成确定性转换与上下文注入；由 `icarus-mem` 后端完成校验、关系防重与多表一致性写入。知识文件继续走独立上传入口。

### 已确认的决定

- **混合记录整批提交**：普通记录可同时包含 `event`、`rule`、`entity`/`attribute` 及联系（`link`）；单次请求内全部成功或全部失败。
- **分组 + 临时引用**：按类型分组提交，新增记忆通过请求内临时 `ref` 相互引用，联系独立放在 `links` 中，并允许引用已有 `memory_id`。
- **职责三分**：
  - **AI**：提供语义内容、分类、关系及重要性等级；
  - **harness**：注入执行上下文（`channel_id`、`source_ref`）并执行确定性转换（`importance_level -> importance`、`source_kind -> source`、`source_trust`、实体 `tier`、文件句柄读取）；
  - **后端**：负责主键/状态/时间/衰减等存储策略、结构与业务校验、并发加锁及原子写入。
- **channel 不由 AI 或后端推断**：`channel_id` 必须由 harness 显式传入。
- **来源策略简化**：来源仅按 AI 判断与对话标识记录，本轮不引入证据列表、逐消息强绑定或严格来源核验系统。
- **重要性映射**：AI 给出等级，harness 转换为数值：`normal=0.6`、`important=0.8`、`critical=1.0`。
- **衰减策略后置**：`decay_days` 由后端内部策略确定，AI 与 harness 均不传。
- **知识走独立上传**：`knowledge` 使用专门的 `multipart/form-data` 上传接口完成文件落盘、Git 提交与数据库登记。
- **克制边界**：本轮不实现请求幂等、防重缓存、请求指纹、请求状态、新表或新增基础设施，也不扩展语义去重/自动合并系统。

### 具体化建议（尚待整体确认）

- **新增两个组合入口**：`POST /api/app/records` 与 `POST /api/app/records/knowledge`。后者独立于既有 `POST /api/app/knowledge`，全部既有单类型创建接口契约保持不变。
- **普通请求配额**：单次最多创建 100 条新记忆，最多提交 100 条显式联系；自动生成的 `membership` 联系（最多 100 条）另计。底层 `link` 批量写入单批上限为 100 条，编排层在同一事务内按需分批或分片写入。
- **知识上传边界**：单次请求允许上传 `1..20` 个文件并创建对应的 `knowledge`（1 个文件对应 1 条 `knowledge`），支持通过显式字段名绑定文件与请求体条目，并允许创建文件之间以及文件与已有 `memory` 之间的联系；不在上传入口内顺带创建 `event`/`rule`/`entity` 等其他类型新记忆。
- **channel 身份严格匹配**：harness 传入的 `channel_id` 必须是本服务 `channel.id`；若调用环境使用其他标识，由调用侧自行映射，本接口不按名称自动查找或创建 `channel`。

## 2. 已有代码与模型依据

- **主表与关系模型**：`memory` 只存通用元数据，不存语义正文（`internal/domain/memory/model.go`）；`entity`/`event`/`rule`/`knowledge` 通过共享主键 `memory_id` 关联 `memory.id`；`attribute` 是 `entity.node_type` 的一种取值，不是第五种 `memory.kind`（`internal/domain/entity/model.go`）。
- **多对多归属模型**：`memory` 表无 `channel_id` 外键列，归属通过 `link` 表中 `from_kind=memory -> to_kind=channel, category=membership` 表达（`internal/domain/link/model.go`）。
- **领域层既有批量能力**：
  - `internal/domain/{memory,channel}/repository.go` 已提供 `GetBatchActiveForShare`（单批上限 100，UUID 升序 + `FOR SHARE`）；
  - `internal/domain/link/repository.go` 已提供 `FindActiveDuplicates`（单批上限 100）及 `CreateBatch`（单批上限 100）；
  - `internal/domain/entity/service.go` 已提供 `GetBatch`；`internal/domain/knowledge/service.go` 已提供 `CreateBatch`（单批上限 100）。
- **应用层 DTO 与公共工具**：
  - 既有单类型 DTO：`internal/app/create/dto/{event,rule,entity,knowledge,link}.go`；
  - 统一创建错误、严格解码与关系校验：`internal/app/create/dto/common.go`（`CreateError`、`CreateIssue`、`validateCreateMetadata`、`DecodeStrictJSONObject`、`DecodeStrictRecordLink`、`ValidateRecordLinks`）；
  - 组合记录与多文件知识 DTO：`internal/app/create/dto/{record,record_knowledge}.go`；
  - 事务与公共编排辅助：`internal/app/create/utils/{transaction,common,record}.go`（`WriteCreate`、`WriteStandalone`、`IndexCreateIssues`、`WithCreateDetails`、`ChunkUUIDs`、`ResolveRecordDecayDays`、`ValidateRecordEndpointsInTx`、`ResolveRecordLinks`、`BuildMembershipLinks`、`CreateLinksInChunks`）；
  - HTTP 协议辅助：`internal/app/create/handler/common.go`（包含 JSON 解码与 multipart 上传流/错误封装）；
  - 既有知识上传与文档存储：`internal/app/create/{dto,handler,service}/knowledge.go` 及 `internal/platform/docstore/`（流式暂存、SHA-256 指纹、写锁、`CommitSession` / `BatchCommitSession` 与路径级 `Rollback` 补偿）。
- **响应与错误映射**：沿用 `internal/response/response.go` 与 `internal/apperr/apperr.go`（HTTP 200、`code=0` 成功、失败 `data=null` 且 `error` 为脱敏后的 `CreateError`）。
- **事务收口原则**：现有 `app/create/service/*` 的单类型入口各自管理事务边界，新组合入口不得嵌套调用它们，而应在新的编排 service 中开启单一 PostgreSQL 事务直接调用领域层服务。

原始设计参考（本地契约以本草案及现行代码为准）：

- 生命周期：https://tcnyvm7vds2s.feishu.cn/wiki/ESF1wMbnZiZOjbk9fY1cVsHaneh（2026-12-04 核对 revision 502，包含批注）。
- 七表定义：https://tcnyvm7vds2s.feishu.cn/wiki/G9NawBQKji0JGikCCKEcp0r7n4c（2026-12-04 核对 revision 6）。

## 3. 字段所有权与转换

### 3.1 AI 工具参数、harness 转换与后端职责

本文同时约定面向模型的工具参数形状与面向后端的 HTTP 契约，不要求本轮改动尚未指定的外部 harness 应用。harness 转换是调用侧职责，不在记忆后端重复执行，也不在后端引入 LLM 调用。

| 语义项 | AI 工具侧 | harness -> 后端 HTTP | 后端责任 |
| --- | --- | --- | --- |
| `channel` | 不填写 | 顶层必填 `channel_id`（非零 UUID） | 事务内 `FOR SHARE` 校验活跃存在，并补齐 `membership` |
| 来源类别 | 记忆与显式联系各填 `source_kind`（非空白开放字符串） | 转为 `source`（开放字符串，可做调用侧别名映射） | 校验非空白、无 NUL，`TrimSpace` 后保存 |
| 来源引用 | 不填写存储定位 | 顶层必填 `source_ref`（当前对话标识） | 校验非空白、无 NUL，统一回填到本次新建的 `memory` 与 `link` |
| 来源可信度 | 不直接填写数值 | 每条新记忆显式提供 `source_trust` | 校验有限数值 `0..1`；`link` 无此字段 |
| 重要性 | 每条新记忆填 `importance_level` | 转为 `importance`：`normal=0.6` / `important=0.8` / `critical=1.0` | 校验有限数值 `0..1`；`link` 无此字段 |
| 临时 `ref` | 为新记忆设置短标签供关系引用 | 透传保留，不持久化 | 校验非空白、无 NUL、跨组唯一，并在事务内解析为 `memory.id` |
| 正文/类型/关系语义 | 提供 | 校验并透传，不重新生成 | 结构与业务规则校验，不做语义推断 |
| `entity`/`attribute` 层级 | 本版不要求 AI 填写 | harness 按明确的调用侧策略显式提供 `tier` | 校验 `short`/`mid`/`long`；不与 `importance` 自动绑定 |
| `event`/`rule`/`knowledge` 层级 | 不填写 | 不传入（后端拒绝外部传 `tier`） | 按既定策略生成：`event=short`，`rule`/`knowledge=long` |
| `decay_days` | 不填写 | 不传入（后端拒绝外部传 `decay_days`） | 由后端内部策略按类型/层级确定，保证为有限正数或 `NULL` |
| `event.time_text` | 可提供自然语言时间表达 | 透传 | 校验无 NUL 后保存，不自动推断绝对时间 |
| `event.time_range` | 不暴露 PG 范围文本给 AI | 可选；harness 可靠确定时按现有格式传入 | 校验 `tstzrange` 非空合法范围；省略或 `null` 时存 `NULL` |
| `embedding` | 不让 AI 生成数值数组 | 不传入，包含 `null` 在内的外部向量均拒绝 | 完整业务持久化前根据语义文本生成；知识使用标题、描述、标签，不读附件全文 |
| 文件 | 知识工具选择环境提供的 `file_ref` | 读取合法文件句柄并构造 `multipart` 上传 | 不接收 `file_ref`，不读取调用方传入的服务器路径 |
| `id`/`kind`/`status`/使用统计/时间戳 | 不填写 | 不传入（后端拒绝） | 后端生成 UUIDv7 并初始化 |
| `document_revision`/`content_hash` | 不填写 | 不传入（后端拒绝） | 由 `docstore` 保存结果计算并回填 |

补充规则：

- **禁止混传 AI 字段与后端内部字段**：HTTP DTO 不声明 `importance_level`、`source_kind`、`file_ref` 等 AI 侧字段，也不声明 `id`/`status`/`decay_days`/`document_revision`/`content_hash` 等服务端生成字段；配合严格 JSON 解码（`DisallowUnknownFields`），出现即拒绝。
- **`source_ref` 语义**：仅用于记录本次写入的对话来源，不是幂等键，也不作为关系端点；后端仅应用于本次新建行，不回改任何已有 `memory` 的 `source_ref`。
- **`source_trust` 策略**：具体分值由 harness 按来源策略（如用户直述 / 外部观测 / 模型推断）确定，本轮不建立证据核验系统；后端不根据开放的 `source` 文本推导默认值。
- **`entity`/`attribute` 的 `tier` 策略**：实体与属性没有统一的默认层级，调用侧必须按配置策略显式提供；不得以高重要性自动等同 `long`，也不得默认全部填 `long`。调用侧未配置时应明确报错，而非由后端静默补值。
- **不泄漏旧 DTO 限制**：新入口不在外部暴露 `decay_days` 与固定类型 `tier` 参数；同时单类型创建接口（`/api/app/{events,rules,entities,knowledge}`）也统一禁止外部向量并由后端生成，其余类型策略保持不变。

### 3.2 重要性等级映射

| `importance_level` | 语义 | `importance` |
| --- | --- | --- |
| `normal` | 一般信息 | `0.6` |
| `important` | 重要结果、明确决定或长期约束 | `0.8` |
| `critical` | 安全、禁忌等遗漏会产生严重后果的信息 | `1.0` |

缺失或非法等级由 harness 明确报错，不得静默使用默认值。重要性不等同于来源可信度，也不代表规则执行优先级。

## 4. 公共关系格式（`links`）

### 4.1 输入结构

每条显式 `link` 包含以下字段：

| 字段 | 规则 |
| --- | --- |
| `from` | 必填，端点引用对象 |
| `to` | 必填，端点引用对象 |
| `category` | 必填，枚举：`related` / `identity` / `attribute` / `evolution` / `membership` |
| `description` | 必填，非空白、无 NUL，`TrimSpace` 后保存，说明具体关系 |
| `source` | 必填（harness 从该联系的 `source_kind` 转换），非空白、无 NUL，`TrimSpace` 后保存 |

端点对象必须且只能二选一声明以下一种形式（同时提供、均未提供、或字段值为空白/非零 UUID 之外的值均拒绝）：

```json
{"ref": "本次新记忆的临时标签"}
```

```json
{"memory_id": "已有 memory.id 的非零 UUID"}
```

**引用与端点规则**：

- **支持乱序与向后引用**：先为本次请求中所有新记忆建立 `ref -> memory.id` 索引，再统一解析 `links`，不要求新记忆在数组中的顺序先于引用方。
- **已有记忆来源限制**：AI 只能引用上下文或召回结果中已出现的 `memory_id`；harness 不得按名称猜测数据库主键。
- **显式端点仅限 `memory`**：本版显式 `links` 的两端最终 `kind` 均固定为 `memory`。`channel` 归属由系统自动生成；跨 `channel` 或指向 `channel` 的显式联系仍使用既有 `POST /api/app/links{,/batch}`。
- **允许纯关系写入**：普通记录接口允许只提交 `links`（无新增记忆），此时可仅在已有 `memory` 之间建立新联系；但请求至少要包含 1 条新记忆或 1 条显式联系。

### 4.2 校验分层与语义约束

1. **静态校验（开启事务前）**：
   - 校验端点对象结构、UUID 格式及非 `uuid.Nil`、所有文本非空白与无 NUL、`category` 合法性；
   - **本地 `ref` 解析**：检查所有 `{"ref": ...}` 均指向本次请求已声明的新记忆 `ref`；
   - **拒绝自环**：禁止 `from` 与 `to` 指向同一 `ref` 或同一 `memory_id`；
   - **批内重边检查**：同一请求内 `(from_ref/id, to_ref/id, category)` 相同视为重复关系，返回 `100005`（在所有静态字段校验通过后检查，避免掩盖格式错误）；
   - **可静态判定的 `attribute` 约束**：`attribute` 要求 `from` 为 `node_type=entity` 的实体、`to` 为 `node_type=attribute` 的属性。若端点为本次请求的新记忆，即可直接在静态阶段判定是否合法（`event`/`rule`/`knowledge` 及不匹配的 `entity.node_type` 均拒绝）。
2. **事务内校验（统一 PG 事务中、写入前）**：
   - **已有端点活跃存在与并发锁**：按固定顺序（先 `memory`、后 `channel`，各按 UUID 升序分片 ≤100）执行 `GetBatchActiveForShare`，确保所引用的已有 `memory_id` 均为 `active` 且防止与并发删除产生 TOCTOU 竞态；
   - **已有端点的 `attribute` 约束**：对 `attribute` 联系中引用到的已有 `memory_id`，先检查其 `memory.kind == "entity"`，再在同一事务内查询 `entity` 表（`GetBatch`）核实 `from` 的 `node_type == "entity"` 且 `to` 的 `node_type == "attribute"`；
   - **库内活跃重边检查**：使用 `link.FindActiveDuplicates` 检查解析后的五元组是否与库内已有 `active` 关系冲突，命中则返回 `100005`。
3. **语义边界**：
   - `category` 沿七表定义：`related` 为普通关联；`identity` 表示同一现实实体（非账号归属）；`attribute` 表示实体 -> 属性；`evolution` 表示旧 -> 新演化（非因果）；`membership` 表示成员 -> 圈层或 `channel`。
   - 后端不调用模型判断 `identity` 是否真实同一实体或 `related` 描述是否属实；不擅自追加 `evolution` 必须同 `kind`、唯一前驱/后继或全图无环等额外图约束。

### 4.3 自动归属关系（`membership`）

- 本接口每创建 1 条新 `memory`，都在同一事务内自动创建 1 条 `link`：`from_kind="memory"`、`from_ref=新 memory.id`、`to_kind="channel"`、`to_ref=channel_id`、`category="membership"`、`status="active"`。
- 自动归属关系的 `description` 使用后端固定归属说明，`source` 使用固定技术来源标记 `"harness"`，`source_ref` 使用顶层传入的对话标识（无需 AI 生成）。
- 引用已有 `memory_id` 不会为其补充或修改 `channel` 归属；纯 `links` 请求（无新记忆）不生成 `membership` 记录；`channel` 本身不由本接口创建。

## 5. 普通记录接口

### 5.1 路由

`POST /api/app/records`，`Content-Type: application/json`。

### 5.2 AI 工具参数

顶层可选分组：`events`、`rules`、`entities`、`links`，省略或为空数组表示无该类操作；不接受 `knowledge`。

每条新记忆共有 AI 字段：`ref`、`importance_level`、`source_kind`，加上对应分组语义字段：

| 分组 | 语义字段 |
| --- | --- |
| `events` | `content`（必填，非空白）；`time_text`（可选，非空白或省略/null） |
| `rules` | `content`（必填，非空白）；`condition`（可选，自然语言适用条件；空白按 `null` 规范化） |
| `entities`（`node_type="entity"`） | `node_type`、`entity_type`、`name`（均必填非空白）；禁止出现 `attr_key`、`attr_value`（含显式 `null`） |
| `entities`（`node_type="attribute"`） | `node_type`、`attr_key`（均必填非空白）、`attr_value`（必填有效 JSON，允许 JSON `null`）；禁止出现 `entity_type`、`name` |
| `links` | `from`、`to`、`category`、`description`、`source_kind`（均必填，不填重要性） |

`attr_value` 沿用既有 `internal/app/create/dto/entity.go` 语义：显式 JSON `null` 合法，漏传不合法。`name` 与 `attr_key` 仅是描述文本，不作为身份、唯一键或 upsert 依据。

### 5.3 后端 HTTP 入参

- **顶层上下文**：`channel_id`（必填，非零 UUID）、`source_ref`（必填，非空白、无 NUL）。
- **分组数组**：`events`、`rules`、`entities`、`links` 均保留扁平数组结构；各分组**不能显式传入 JSON `null`**（省略或 `[]` 表示无该类操作，显式 `null` 返回 `100001`）。
- **数量限制**：新增记忆合计（`len(events) + len(rules) + len(entities)`）在 `1..100` 之间，或者在无新增记忆时 `len(links)` 在 `1..100` 之间；`len(links)` 无论何时均不超过 `100`。
- **条目字段**：保留 AI 的分组与 `ref`；由 harness 将 `importance_level`/`source_kind` 转为 `importance`/`source`，并为每条新记忆补全 `source_trust`、为每条 `entity`/`attribute` 补全 `tier`。新记忆的 `embedding` 由后端生成，禁止传入；`event` 可选传 `time_range`。
- **严格解码与字段拒绝**：使用平铺字段与 `DisallowUnknownFields()`，拒绝尾随 JSON 内容。外部传入 `decay_days`、条目级 `source_ref`、`event`/`rule` 的 `tier`、AI 侧字段（`importance_level`/`source_kind`）或内部字段（`id`/`kind`/`status`/`use_count`/`last_used_at`/`created_at`/`updated_at`）均直接拒绝。
- **`ref` 规则**：非空白、无 NUL，在单次请求的 `events`/`rules`/`entities` 间全局唯一（建议使用可读短标签，推荐长度 ≤ 64 个字符）。

```json
{
  "channel_id": "019b6fc0-0000-7000-8000-000000000001",
  "source_ref": "conversation-42",
  "events": [
    {
      "ref": "deployment_failure",
      "content": "本次部署在数据库迁移阶段失败，任务未完成。",
      "importance": 0.8,
      "source_trust": 0.85,
      "source": "task_feedback"
    }
  ],
  "rules": [
    {
      "ref": "backup_requirement",
      "content": "数据库迁移前必须完成备份。",
      "condition": "执行数据库迁移时",
      "importance": 0.8,
      "source_trust": 1.0,
      "source": "user_statement"
    }
  ],
  "links": [
    {
      "from": {"ref": "backup_requirement"},
      "to": {"ref": "deployment_failure"},
      "category": "related",
      "description": "用户针对本次部署失败补充了迁移前备份的要求。",
      "source": "conversation"
    }
  ]
}
```

### 5.4 成功出参

沿用统一响应包装，5 个分组字段始终返回数组（对应分组无数据时返回 `[]`，不返回 `null`）。`entities` 条目对应的主键统一使用 `memory_id`，不生成独立 `entity_id`。

```json
{
  "code": 0,
  "message": "success",
  "data": {
    "events": [
      {"ref": "deployment_failure", "memory_id": "019b6fc0-0000-7000-8000-000000000011"}
    ],
    "rules": [
      {"ref": "backup_requirement", "memory_id": "019b6fc0-0000-7000-8000-000000000012"}
    ],
    "entities": [],
    "links": [
      {"index": 0, "id": "019b6fc0-0000-7000-8000-000000000021"}
    ],
    "memberships": [
      {"ref": "deployment_failure", "id": "019b6fc0-0000-7000-8000-000000000022"},
      {"ref": "backup_requirement", "id": "019b6fc0-0000-7000-8000-000000000023"}
    ]
  }
}
```

`events`、`rules`、`entities`、`links` 的返回顺序与输入保持一致；`index` 为显式 `links` 的零基索引；`memberships` 按新记忆的输入顺序（如 `events` -> `rules` -> `entities`）通过 `ref` 绑定对应归属记录 ID。出参不回传正文、向量或内部绝对路径。

### 5.5 处理流程

1. **严格解码与静态校验**：先解码外层结构并保留各分组的原始元素切片，逐条严格解码以精确定位数组索引；随后校验数量限制、顶层上下文、各条目字段与 `ref` 跨组唯一性、显式 `links` 结构与本地引用及静态 `attribute` 约束（尽量一次收集全部 `100001` 字段问题），再检查显式 `links` 批内重边（`100005`）。
2. **策略字段转换**：由后端内部策略确定每条新记忆的 `decay_days`，为 `event`/`rule` 设置 `tier`（`short`/`long`），初始化 `status="active"`，并复用既有校验确保语义字段与领域模型完全对齐。
3. **开启唯一 PG 事务并加锁校验端点**：
   - 统一收集顶层 `channel_id` 与显式 `links` 引用的去重 `memory_id`；
   - 按固定顺序（先 `memory` 再 `channel`、各自按 UUID 升序、每片 ≤100）调用 `GetBatchActiveForShare` 确认活跃存在；
   - 核验 `attribute` 联系涉及的已有 `memory_id` 具备 `kind="entity"` 与匹配的 `entity.node_type`；
   - 调用 `link.FindActiveDuplicates` 检查显式 `links` 是否与库内已有 `active` 关系重复。
4. **事务内写入**：
   - 为全部新记忆生成 UUIDv7 并批量写入 `memory` 主表，建立 `ref -> memory.id` 映射，随后分别写入 `event`、`rule`、`entity` 副表；
   - 解析显式 `links` 端点并生成所有新记忆的 `membership` 联系，在同一事务内按每批 ≤100 写入 `link` 表（例如显式 `links` 与 `memberships` 各自不超过 100 条，可分别批写）。
5. **提交与结果处理**：提交成功后返回；任意阶段确定失败则整体回滚（校验类冲突 `outcome="not_applied"`，写入后回滚 `outcome="rolled_back"`）；提交或回滚结果无法确认时返回 `outcome="unknown"` 及已分配的 `ids` 供核对，不伪称回滚成功。

本入口不执行语义相似度去重、自动合并、按名称匹配身份、upsert、请求幂等去重、FalkorDB 写图或缓存更新；既有单类型创建入口保持原样。

## 6. 知识上传记录接口

### 6.1 路由与边界

`POST /api/app/records/knowledge`，`Content-Type: multipart/form-data`。

单次请求支持上传 `1..20` 个文件并创建对应的 `1..20` 条新 `knowledge`（每个文件一一对应 1 条 `knowledge` 及其自动 `membership`），同时支持创建文件之间、以及文件与已有 `memory` 之间的显式联系。不在本接口内顺带创建 `event`/`rule`/`entity` 等其他类型新记忆；本接口与普通 JSON 接口 `POST /api/app/records` 是两个独立请求，不承诺跨请求事务。

### 6.2 AI 工具参数与 harness 转换

- **AI 工具参数**：
  - `items`（必填数组，`1..20` 条）：每条提供 `ref`、`file_ref`（环境中可见的文件引用）、`title`、`description`、可选 `tags`、`importance_level`、`source_kind`。AI 不提供真实磁盘路径、`channel`、对话标识、`source_trust`、`tier`、`decay_days`、版本号、内容指纹或 HTTP 表单字段名；
  - `links`（可选数组，`0..100` 条）：使用公共关系格式，可通过 `ref` 在本次上传的多份知识文件之间互相建立联系，或通过 `memory_id` 关联已有记忆。
- **harness 转换**：
  - 校验每条 `items[i].file_ref` 并读取合法文件句柄，为每个文件分配请求内唯一的表单字段名 `file_field`（如 `file_0`、`file_1`）写入 `metadata.items[i].file_field`，并按对应字段名附加文件流 part 构成 `multipart` 请求；
  - 注入顶层 `channel_id`、`source_ref`，为每条知识补全 `source_trust`、转换 `importance`/`source` 及可选逻辑 `document_path`，转换 `links` 中的 `source_kind` 为 `source`；
  - `file_ref` 不作为 HTTP 表单字段传入后端；当 AI 生成纯文本知识时，先由调用侧落为临时/工作区文件再走同一上传流程，本轮不额外设计 JSON 正文传输协议。

### 6.3 HTTP 入参

表单允许以下 part（出现顺序不限，不要求 `metadata` 在文件之前或之后）：

| part 名称 | 类型 | 规则 |
| --- | --- | --- |
| `metadata` | JSON 文本 | 必填且恰好 1 次；不超过 1 MiB；按单 JSON 对象严格解码（拒绝未知字段与尾随内容） |
| `<file_field>`（由 `metadata.items[i].file_field` 指定） | 文件流 | 每个声明的 `file_field` 必填且恰好 1 次；`filename` 非空；文件内容非空，单文件不超过 `wiki.max_file_bytes`（默认 50 MiB） |

禁止出现未在 `metadata.items` 中声明的未知文件/表单 part，也禁止同一 `file_field` 重复出现。

`metadata` 顶层字段规则：

| 字段 | 来源与规则 |
| --- | --- |
| `channel_id` | harness 注入；必填，非零 UUID，事务内校验为活跃 `channel.id` |
| `source_ref` | harness 注入；必填，非空白、无 NUL，统一回填到本次新建的全部 `knowledge` 与 `links`/`memberships` |
| `items` | 必填数组（不能为 JSON `null`），`1..20` 条，1 条对应 1 个上传文件 |
| `links` | 可选数组（不能为 JSON `null`），`0..100` 条，元素使用第 4 节公共 `link` 格式；见下方专项约束 |

`metadata.items[i]` 字段规则：

| 字段 | 来源与规则 |
| --- | --- |
| `ref` | AI 提供；必填，非空白、无 NUL，在本次 `items` 内唯一，代表该知识文件的临时标签 |
| `file_field` | harness 注入；必填，非空白、无 NUL，不能等于 `"metadata"`，在本次 `items` 内唯一，用于精确绑定对应的文件 part |
| `title` | AI 提供；必填，非空白、无 NUL，`TrimSpace` 后保存 |
| `description` | AI 提供；必填，非空白、无 NUL，`TrimSpace` 后保存（正文摘要，非全文） |
| `tags` | AI 可选；数组（不能传含 NUL 的元素），每项 `TrimSpace` 后去空去重 |
| `importance` | harness 转换提供；必填有限数值 `0..1` |
| `source` | harness 转换提供；必填，非空白、无 NUL |
| `source_trust` | harness 提供；必填有限数值 `0..1` |
| `document_path` | harness 可选；若提供则必须为合法逻辑相对路径（复用 `docstore.NormalizePath`），且批内规范化后不得重复 |

**`metadata.links` 专项约束**：

- 本入口不创建其他类型新记忆，任意 `{"ref": ...}` 必须属于本次 `metadata.items[*].ref`；
- 每条联系**至少有一端**必须是本次上传的知识（允许「本次文件 <-> 本次文件」或「本次文件 <-> 已有 `memory_id`」，禁止两端均为已有 `memory_id`）；
- 禁止自环（两端指向同一个 `ref`）；
- 因本入口只创建 `knowledge`，禁止 `category="attribute"`；
- 同样禁止批内重复关系及与库内已有 `active` 关系重复（`100005`）。

**拒绝字段与默认策略**：

- `items[i]` 禁止传入 `tier`、`decay_days`、`embedding`、`document_revision`、`content_hash`、`file_ref` 或内部状态字段；
- 每条知识的初始 `tier="long"`、后端生成的 `embedding`、`status="active"`，`decay_days` 由后端策略确定。

**传输与落盘约束**：

- 单文件上限 `wiki.max_file_bytes`（默认 50 MiB）、`metadata` 上限 1 MiB；总请求体上限按最大文件数（20）× 单文件上限 + `metadata` 上限 + multipart 封装余量控制。全程流式写入临时文件，禁止把二进制正文整体读入内存；
- 文件 part 与 `metadata` 可以任意顺序到达，但在完整读取表单、匹配全部 `file_field` 与 `items`、并完成全量静态校验前，不执行 `docstore` 写锁提交或数据库写入；
- 未指定 `document_path` 时沿现有 `raw/` 安全文件名规则自动落盘，并在与仓库已有文件或本批前序文件重名时顺延后缀；显式指定 `document_path` 若批内重复或目标路径已存在则返回冲突（`100005`），不覆盖已有文档。路径越界、保留目录、NUL、符号链接绕过等沿 `docstore` 既有约束拒绝。`document_path` 仅是仓库内逻辑相对路径，不是公开 URL。

```json
{
  "channel_id": "019b6fc0-0000-7000-8000-000000000001",
  "source_ref": "conversation-42",
  "items": [
    {
      "ref": "migration_guide",
      "file_field": "file_0",
      "title": "数据库迁移操作说明",
      "description": "本次整理的数据库迁移、备份与恢复操作说明。",
      "tags": ["数据库", "迁移"],
      "importance": 0.8,
      "source_trust": 0.7,
      "source": "model_inference"
    },
    {
      "ref": "rollback_checklist",
      "file_field": "file_1",
      "title": "迁移回滚检查清单",
      "description": "配合迁移说明使用的回滚前置检查与验证步骤。",
      "tags": ["数据库", "回滚"],
      "importance": 0.8,
      "source_trust": 0.7,
      "source": "model_inference"
    }
  ],
  "links": [
    {
      "from": {"ref": "rollback_checklist"},
      "to": {"ref": "migration_guide"},
      "category": "related",
      "description": "回滚检查清单用于配套执行迁移说明中的异常恢复步骤。",
      "source": "model_inference"
    },
    {
      "from": {"ref": "migration_guide"},
      "to": {"memory_id": "019b6fc0-0000-7000-8000-000000000012"},
      "category": "related",
      "description": "该文档提供落实迁移前备份规则的操作方法。",
      "source": "model_inference"
    }
  ]
}
```

### 6.4 成功出参

```json
{
  "code": 0,
  "message": "success",
  "data": {
    "items": [
      {
        "ref": "migration_guide",
        "memory_id": "019b6fc0-0000-7000-8000-000000000031",
        "knowledge": {
          "title": "数据库迁移操作说明",
          "document_path": "raw/migration-guide.md",
          "document_revision": "由文档存储返回的完整 Git commit ID",
          "content_hash": "由文档存储生成的内容指纹"
        }
      },
      {
        "ref": "rollback_checklist",
        "memory_id": "019b6fc0-0000-7000-8000-000000000032",
        "knowledge": {
          "title": "迁移回滚检查清单",
          "document_path": "raw/rollback-checklist.md",
          "document_revision": "由文档存储返回的完整 Git commit ID",
          "content_hash": "由文档存储生成的内容指纹"
        }
      }
    ],
    "links": [
      {"index": 0, "id": "019b6fc0-0000-7000-8000-000000000041"},
      {"index": 1, "id": "019b6fc0-0000-7000-8000-000000000042"}
    ],
    "memberships": [
      {"ref": "migration_guide", "id": "019b6fc0-0000-7000-8000-000000000043"},
      {"ref": "rollback_checklist", "id": "019b6fc0-0000-7000-8000-000000000044"}
    ]
  }
}
```

示例中的版本与指纹为说明占位，实际返回必须来自本次 `docstore` 保存结果；`items` 与 `memberships` 均按输入 `items` 顺序返回，`links` 按输入顺序返回且无显式联系时返回 `[]`。单次批量上传在同一 Git 提交落盘时，各条目共享本次提交的 `document_revision`，各自返回独立的 `document_path` 与 `content_hash`。出参不回传文件内容、不将正文存入 PG、不暴露服务器绝对路径。文件下载/读取不在本轮范围。

### 6.5 处理流程与补偿

1. **依赖检查与表单流式读取**：检查 DB、服务与 `docstore` 可用性；在 `multipart` 限流读取下把各文件 part 流式落入临时上传文件（记录 `partName -> 临时文件/文件名`）、严格解码 `metadata`（支持 `metadata` 与文件 part 任意出现顺序；超数量或流式阶段发现重复非文件 `metadata` 即拒绝并清理已落地临时文件）。
2. **文件绑定与全量静态校验**：
   - 检查 `metadata` 全部字段、`items` 数量（`1..20`）、`ref` 唯一性、`file_field` 唯一性及与上传文件 part 集合的一一对应关系（缺失文件、多余 part、空文件名均精准定位报错）；
   - 检查批内显式 `document_path` 不重复，校验 `links` 本地 `ref`/专项约束及批内重边；
   - 在文档写锁之外逐个调用 `docstore.Stage` 校验非空与单文件大小上限并计算 SHA-256 指纹（全部暂存文件通过 `defer` 清理）。
3. **批量文档提交与统一 PG 事务**：在 `docstore` 扩展批量提交会话（延续既有 `CommitSession` 语义，单次持仓库写锁）：
   - 批量规划全部文件的目标路径（显式路径查重，自动路径顺延避开既有文件与同批前序文件），统一落盘、`git add` 并生成**单次 `git commit`**，回填每条 `knowledge` 的 `document_path`、`document_revision`、`content_hash`；若发生 `ErrDocumentConflict` 等前置失败直接清理未提交文件并放锁返回（`outcome="not_applied"`）；
   - 开启单一 PG 事务，按普通入口相同锁序（先 `memory` 后 `channel`、UUID 升序、`FOR SHARE`）校验 `channel_id` 与 `links` 引用的已有 `memory_id` 活跃存在，并校验 `FindActiveDuplicates`；
   - 在同一 PG 事务内批量写入全部 `memory`、`knowledge`、显式 `links` 与 `memberships`（各批量写入均保持单批 ≤100）并提交；释放批量 `CommitSession`。
   - （注：若实施者选择在文档落盘提交前于同一受控边界内先完成 PG 校验或调整相对顺序，必须保证不引入长时外部等待持锁或双边锁序反转。）
4. **失败补偿与不确定语义**：
   - 批量提交尚未产生 Git commit 即失败：撤回本批已放置的临时文件与暂存区记录，返回 `outcome="not_applied"`；
   - Git commit 已产生但 PG 校验失败或写入回滚成功：调用批量会话 `Rollback`（使用 `context.WithoutCancel(ctx)`）将 `HEAD` 原子回退到 `parent`、按本批全部路径执行 `git reset`/`git rm --cached` 并删除本次新增文件及空目录，不改动仓库内其他已有文档；补偿成功返回 `outcome="rolled_back"`，补偿失败返回 `outcome="unknown"`；
   - PG 提交或回滚结果无法确认时：返回 `outcome="unknown"`（附带已分配的 `ids`），**保留文件与 Git 提交不擅自删除**，避免已提交数据库记录出现悬空文档引用。

PG 与文件系统/Git 之间不存在跨存储原子事务：本设计复用既有补偿模型，确保正常路径全成功、确定失败可补偿、不确定结果如实上报，不声称对进程崩溃或磁盘损坏具备强原子恢复保证，本轮也不为此新增恢复表、Outbox、状态机或后台清理任务。

## 7. 公共错误协议

沿用 HTTP 200 统一响应：失败时 `code` 非零、`data=null`、`error` 为 `CreateError`。全部复用既有业务码，不另建编码体系：

| `code` | 典型场景 |
| --- | --- |
| `100001` | 字段类型/取值范围/UUID 格式/数量限制/引用结构/`attribute` 结构/路径/文件大小/分组数组传 `null` 等参数错误 |
| `100002` | 缺少请求体、必填字段、`metadata` 或声明的 `<file_field>` 文件 part、上传文件名为空 |
| `100003` | JSON/multipart 语法或格式错误、未知字段（含被拒绝的内部/AI 侧字段）、尾随内容、未声明的额外表单 part、重复 part |
| `100004` | `channel_id` 对应的 `channel` 不存在或非 `active` |
| `100005` | 批内重复关系、与库内已有 `active` 关系冲突、批内重复 `document_path`、显式 `document_path` 已存在 |
| `200001` | 引用的已有 `memory_id` 不存在或非 `active` |
| `900002` | 数据库或文档存储等依赖未配置/未就绪 |
| `900004` | 数据库异常 |
| `900006` | 文档存储异常或补偿失败 |

**`CreateIssue` 定位规范**（`object_type`、`index`、`path` 按调用方输入结构生成，普通接口不再使用 `items[i]`）：

- 普通接口顶层上下文/数量问题：`object_type="record"`（省略 `index`），`path` 为 `"channel_id"`、`"source_ref"` 或 `""`；
- 普通接口分组内问题：`object_type` 取 `"event"` / `"rule"` / `"entity"` / `"link"`，`index` 为对应分组零基下标，`path` 形如 `"events[0].content"`、`"entities[1].attr_value"`、`"links[0].to.ref"`；
- 知识上传接口：
  - `metadata` 顶层或未绑定到具体条目的表单问题：`object_type="knowledge"`（省略 `index`），`path` 形如 `"metadata"`、`"channel_id"`、`"source_ref"`、`"items"` 或未知/重复表单字段名；
  - `metadata.items[i]` 或对应文件 part 问题：`object_type="knowledge"`、`index=i`，`path` 形如 `"metadata.items[0].title"`、`"metadata.items[1].file_field"` 或对应的 `<file_field>`（如 `"file_1"`）；
  - `metadata.links[i]` 问题：`object_type="link"`、`index=i`，`path` 形如 `"metadata.links[0].to.memory_id"` 或 `"metadata.links[0].from.ref"`。

```json
{
  "code": 100001,
  "message": "参数错误",
  "data": null,
  "error": {
    "stage": "validate",
    "outcome": "not_applied",
    "issues": [
      {
        "object_type": "link",
        "index": 0,
        "path": "links[0].to.ref",
        "reason": "引用的临时标签不存在",
        "suggestion": "使用本次请求中已声明的 ref，或提供已有 memory_id"
      }
    ]
  }
}
```

`outcome` 仅使用：`not_applied`（未产生副作用）、`rolled_back`（已确认回滚/补偿）、`unknown`（结果无法确认）。`stage` 沿用 `decode`、`validate`、`begin`、`stage_document`、`write_document`、`write_memory`、`write_event`/`write_rule`/`write_entity`/`write_knowledge`/`write_link`、`commit` 等实际阶段。`outcome="unknown"` 时附带的 `ids` 仅供核对，不代表对象已成功持久化。

## 8. 实施约束、验证范围与不做事项

- **改动作用域**：本轮后端实现限定在 `apps/icarus-mem` 内；第 3 节对调用侧 harness 契约的约定不等于授权修改其他应用代码。
- **分层纪律**：`handler` 仅负责协议解码与响应渲染；`app/create` 编排层持有事务与跨表规则；`domain` 保持单表纯净，不互调、不引入反向依赖；不通过 HTTP 自调、不嵌套提交。
- **最小复用扩展**：优先复用既有 DTO 校验、领域服务、错误映射、`docstore` 原子原语与事务语义，仅按具体需求最小扩展（含 `docstore` 批量提交会话），不为了抽象统一框架大改既有单类型实现。
- **调用侧职责验证边界**：`source_ref` 注入、等级转换、`source_trust` 策略、`entity.tier` 配置与 `file_ref -> file_field` 封装属于调用侧覆盖范围，不在后端模拟测试中替代。
- **重点验证场景**：
  - `POST /api/app/records`：混合类型成功、纯 `links` 成功、乱序/向后 `ref`、引用已有 `memory_id`、`attribute` 约束（含已有端点 `node_type` 校验）、自动 `membership` 写入、百条上限与 `link` 分片写入、字段与冲突错误定位、整批回滚及 `unknown` 语义；
  - `POST /api/app/records/knowledge`：单文件与多文件（`1..20`）批量上传成功、`metadata` 与各 `<file_field>` part 任意乱序、`file_field` 缺失/多余/重复匹配报错、同文件名自动顺延不互相覆盖、显式 `document_path` 批内及库内冲突、文件间与文件-已有记忆的 `links` 及归属同事务、禁止 `attribute` 与无效 `ref`、DB 失败整批文件与 Git 补偿及 `unknown` 时保留文件/Git；
  - 既有单类型接口（含 `POST /api/app/knowledge`）与测试保持 100% 兼容。
- **验证顺序**：实施清单与验收记录见 [实施计划](./plan.md)；已完成离线全量 `go test -count=1 -race ./...`、`go vet ./...`、编译与 `git diff --check`（数据库采用 `DryRun` 替身，真实 PostgreSQL 锁竞争与迁移唯一索引待联调验证）；未经用户要求不创建分支、不提交、不推送。

Embedding 作为业务依赖由 `platform/embedding` 提供 HTTP 能力，业务共用辅助在 `app/util/embedding.go`。两个 records 流程各自调用，生成失败在文件/Git/PG 写入之前返回；配置和限制见 [后端 Embedding](../2026-12-08-backend-embedding/plan.md)。
