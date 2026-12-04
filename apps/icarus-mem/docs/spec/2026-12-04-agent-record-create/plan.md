# 面向 Agent 的记录创建接口草案

## 1. 状态、目标与范围

本文是待确认的接口设计，不表示已经实现，也不是已批准的实施步骤。现有代码仍是事实基线；本次不修改现状架构文档。

目标：Agent 一次表达需要记录的语义内容与联系，harness 结合执行环境转换，后端完成多表一致性写入。知识文件使用独立上传入口。

### 已确认的决定

- 普通记录可包含 event、rule、entity/attribute 及联系；一次请求内整体提交，一个失败全部失败。
- 按类型分组，新增记忆使用请求内临时 ref，联系独立放在 links；可引用已有 memory。
- channel 由 harness 决定，不由 AI 或后端从正文推断。
- AI 负责语义内容和分类；harness 负责执行上下文与确定性转换；后端负责身份、存储策略、校验和写入。
- 来源按 AI 判断与对话标识处理，不增加证据列表、逐消息强绑定或严格来源核验。
- 重要性由 AI 给等级，harness 转换：normal=0.6、important=0.8、critical=1.0。
- decay_days 由后端代码策略确定，AI 和 harness 都不提供。
- knowledge 使用独立文件上传接口，完成文件保存和数据库登记。
- 本轮不实现请求幂等、防重缓存、请求指纹、请求状态、新表或新增基础设施；不扩展语义去重系统。

### 本文的具体化建议，尚待整体确认

- 新增 POST /api/app/records 与 POST /api/app/records/knowledge。后者与现有 POST /api/app/knowledge 区分，保留所有现有单类型接口契约。
- 一个普通请求最多创建 100 条记忆，最多提供 100 条显式联系；自动生成的归属联系另计，底层批量调用必要时在同一事务内分片。
- 知识入口每次上传一个文件并创建一条 knowledge，允许一并创建该知识与已有记忆的联系；不在上传入口创建其他类型的新记忆。
- harness 传入的 channel_id 必须是本后端 channel.id；若运行环境使用其他标识，由调用侧完成映射，本入口不按名称自动创建或匹配 channel。

## 2. 已有代码与模型依据

- memory 存通用元数据，不存语义正文：internal/domain/memory/model.go。
- entity/event/rule/knowledge 的 memory_id 共享 memory.id；attribute 是 entity 的 node_type，不是第五种 memory.kind。
- channel 不在 memory 中保存外键列，归属通过 memory -> channel 的 membership link 表达；memory 与 channel 可多对多。
- 既有普通创建 DTO：internal/app/create/dto/{event,rule,entity}.go。
- 既有知识上传：internal/app/create/{dto,handler,service}/knowledge.go；docstore 已负责暂存、文件写入、Git、锁和补偿。
- HTTP 响应沿用 internal/response/response.go：HTTP 200，code=0 表示成功，失败 data=null，error 为安全详情。
- 统一创建错误沿用 internal/app/create/dto/common.go：stage、outcome、issues，以及需要时的 ids。
- 现有 app/create 的单条写入工具各自拥有事务，新组合入口不能逐条调用它们后分别提交；应在应用编排收口同一 tx。

原始设计参考：

- 生命周期：https://tcnyvm7vds2s.feishu.cn/wiki/ESF1wMbnZiZOjbk9fY1cVsHaneh（2026-12-04 核对 revision 502，包含批注）。
- 七表定义：https://tcnyvm7vds2s.feishu.cn/wiki/G9NawBQKji0JGikCCKEcp0r7n4c（2026-12-04 核对 revision 6）。

## 3. 字段所有权与转换

### 3.1 AI 工具参数不等同 HTTP DTO

本文只约定工具参数形状与 HTTP 契约，不要求本轮修改某个尚未指定的 harness 应用。harness 转换是调用侧职责，不在记忆后端重新执行，也不引入后端 LLM 调用。

| 参数/字段 | AI 工具侧 | harness -> 后端 | 后端责任 |
| --- | --- | --- | --- |
| channel | 不填写 | 必填 channel_id | 校验活跃存在，补齐归属关系 |
| 来源类别 | 每条记忆及显式联系填写 source_kind，开放非空字符串 | 转为 source，不增加封闭枚举；可做既有类别名转换 | 校验非空、无 NUL，原样保存其类别含义 |
| 来源引用 | 不填写存储定位 | 顶层 source_ref=当前对话标识 | 回填本次创建的 memory/link.source_ref |
| 来源可信度 | 不直接填写分数 | 每条新记忆显式提供 source_trust | 校验有限 0..1；link 没有该字段 |
| 重要性 | 每条新记忆填 importance_level | 转为 importance：normal 0.6 / important 0.8 / critical 1.0 | 校验有限 0..1；link 没有该字段 |
| 临时 ref | 给新记忆设置短标签，供关系定位 | 保留，不持久化 | 校验唯一，解析成 memory.id |
| 内容/类型/关系语义 | 提供 | 转换并传递，不重新生成内容 | 结构与业务校验，不做语义推断 |
| entity/attribute.tier | 本版不要求 AI 直接填 | harness 按明确的调用侧记忆策略显式提供 | 校验 short/mid/long；不与 importance 自动绑定 |
| event/rule/knowledge.tier | 不填写 | 不填写 | 沿现有明确策略：event=short，rule/knowledge=long |
| decay_days | 不填写 | 不填写 | 代码中按类型策略确定，并校验正数或 NULL |
| event.time_text | 可提供自然语言时间表达 | 传递 | 保存，不自动推断绝对时间 |
| event.time_range | 本版不暴露 PG 范围文本给 AI | 可选，harness 可靠确定时按现有格式传入 | 校验 tstzrange；无法确定时为 NULL |
| embedding | 不让 AI 生成数值数组 | 普通记忆可选提供既有向量，省略为 NULL | 校验并保存；不在本轮新增自动生成；knowledge 始终 NULL |
| 文件 | 知识工具选择执行环境提供的 file_ref | 解析句柄，上传实际文件 | 不读取调用方传入的任意服务器路径 |
| id/kind/status/使用统计/时间戳 | 不填写 | 不填写 | 生成或初始化 |
| document_revision/content_hash | 不填写 | 不填写 | 由文档保存结果计算和回填 |

source_ref 是来源对话定位，不是幂等键，也不是关系端点。顶层值由后端应用于本次新行，不修改任何已有端点的来源。

source_trust 的具体取值由 harness 的来源策略负责，沿原始文档的用户直述/观测/推断参考即可，不为本轮建立严格证据验证系统。后端不擅自从开放的 source 文本推导统一默认值。

entity/attribute 没有既定的统一初始层级，故调用侧必须给出 tier；不得因为重要性高就自动等同长期，也不得为了省参数默认为所有实体 long。调用侧策略没有配置时明确失败，而不是由后端偷偷补值。

后端衰减策略的具体天数在实施时作为内部策略确定，本文不新增参数接口、不把旧 DTO 的必传规则泄漏回高层入口；旧单类型接口仍保留其原契约。

### 3.2 重要性等级

- normal：一般信息，映射 0.6。
- important：重要结果、明确决定或长期约束，映射 0.8。
- critical：安全、禁忌等遗漏会产生严重后果的信息，映射 1.0。
- 缺失或非法等级由 harness 明确报错，不静默默认。重要性不是来源可信度，也不是规则服从优先级。

## 4. 公共关系格式

### 4.1 输入

每条 link 包含：

| 字段 | 规则 |
| --- | --- |
| from | 必填端点 |
| to | 必填端点 |
| category | related / identity / attribute / evolution / membership |
| description | 必填，非空白、无 NUL，说明具体关系 |
| source | harness 从该联系的 source_kind 转换，非空白、无 NUL |

端点必须且只能使用以下一种：

```json
{"ref": "本次新记忆的临时标签"}
```

```json
{"memory_id": "已有 memory.id 的非零 UUID"}
```

所有本次新 ref 建立索引后再解析 links，允许向后引用，不要求数组按依赖顺序排列。AI 若需要引用已有 memory，只能选择上下文或召回结果已提供的身份；harness 不根据名称猜测数据库身份。

本版显式端点只支持 memory。channel 归属自动生成，channel 间联系仍使用已有独立接口。普通记录允许只包含已有 memory 之间的新联系；至少有一条新记忆或一条显式联系。

### 4.2 校验及语义

- 端点 kind 最终固定 memory；已有 ID 事务内确认活跃存在，按既有有序 FOR SHARE 查询约定访问。
- 拒绝自环、批内重复关系及已有 active 重复关系，沿现有业务冲突规则处理；这是已有关系约束，不是新建请求幂等。
- category 语义沿七表定义：related 为普通关联；identity 是同一现实实体而非账号归属；attribute 是实体 -> 属性；evolution 是旧 -> 新而非因果；membership 是成员 -> 圈层或 channel。
- 新入口至少落实结构可判断的 attribute 约束：起点为 node_type=entity 的实体，终点为 node_type=attribute 的属性，检查当前请求及已有端点的实际类型。
- 对 identity 是否真实同一对象、related 描述是否属实等，后端不调用模型判断；不擅自增加 evolution 必须同 kind、唯一前驱/后继或全图无环等限制。

### 4.3 自动归属关系

为每条新 memory 创建一条 link：from_kind=memory、from_ref=新 memory.id、to_kind=channel、to_ref=channel_id、category=membership。

description 使用固定的归属说明；source 使用明确的技术来源标记 harness；source_ref 使用顶层对话标识。无需 AI 生成这些机械性字段。

引用已有 memory 不会为它自动增加 channel 归属，也不改变其已有归属。channel 本身不由本接口创建。

## 5. 普通记录接口

### 5.1 路由

POST /api/app/records，Content-Type: application/json。

### 5.2 AI 工具参数

顶层可包含 events、rules、entities、links，各列表省略等于无该类操作；不接受 knowledge。

每条新记忆共有 AI 字段：ref、importance_level、source_kind，加对应的语义字段。

| 分组 | 语义字段 |
| --- | --- |
| events | content 必填；time_text 可选 |
| rules | content 必填；condition 可选，表示自然语言适用条件 |
| entities，node_type=entity | node_type、entity_type、name 必填；禁止属性键值 |
| entities，node_type=attribute | node_type、attr_key、attr_value 必填；禁止 entity_type/name |
| links | from、to、category、description、source_kind；不填重要性 |

attr_value 沿现有 JSON 语义，显式 JSON null 合法，漏传不合法。实体名称和属性键不是身份、唯一键或 upsert 指令。

### 5.3 后端 HTTP 入参

顶层 channel_id、source_ref 由 harness 提供，均必填。events/rules/entities/links 的结构保留 AI 分组与 ref；harness 将 importance_level/source_kind 转为 importance/source，并为每条新记忆补 source_trust、为 entity/attribute 补 tier。不同时接受 AI 等级和后端数值字段。

字段仍是平铺参数，不增加通用 data/payload 包裹。源模型校验复用现有 DTO/公开类型与领域能力，高层差异显式转换，不改变旧 DTO 的行为。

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

示例 source 字符串仅作示例，不定义封闭枚举。每条 memory 可选 embedding；event 可选 time_range。entity/attribute 必填 tier。顶层 source_ref 统一回填，不在条目中再开放同名覆盖字段。decay_days、内部 ID/状态/统计等字段在该入口拒绝，由后端生成。

严格解码拒绝未知字段及尾随内容；ref 非空、无 NUL，跨分组唯一，建议长度最多 64 个字符。各数组不能为 null；省略或空数组表示没有该类操作。memory 合计 1..100 或纯 links 1..100；显式 links 最多 100。

### 5.4 成功出参

沿用统一响应，按输入分组返回；即使输入省略某组，输出仍给空数组。实体条目对应的 id 统一叫 memory_id，不生成独立 entity_id。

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

每组记忆和显式 links 返回顺序与输入一致，index 为 links 的零基索引；memberships 用 ref 绑定新记忆。不回传全文、向量或内部绝对路径。

### 5.5 处理流程

1. 解码并检查数量、公共上下文、全部内容、ref 唯一性及本地引用；尽量收集可确定的所有字段错误。
2. 后端计算各条 decay_days，并应用 event/rule 的现有初始层级策略；转换与现有模型相同的值，不静默重新解释字段。
3. 开始唯一 PG 事务。统一收集当前 channel 及已有端点；沿固定顺序 memory 再 channel、各类 UUID 升序分片查询并加共享锁，确认端点活跃。不能在事务外检查后直接假定其持续有效。
4. 在同一 tx 中创建全部 memory 与对应副表，回填 UUIDv7，建立 ref -> memory.id 索引。
5. 解析、校验和创建所有显式关系；补齐所有新 memory 的 membership。查重/锁/批量拆分均在同一事务，不能逐项独立提交。
6. 提交成功后构造响应；确定失败则整体回滚。提交或回滚无法确认时，返回 outcome=unknown 及可核对的已分配 ID，不伪称回滚成功。

不执行语义相似度去重、自动合并、按名称查找身份、upsert、请求重放去重、FalkorDB 写图或缓存。已有低层创建入口保持原样。

## 6. 知识上传记录接口

### 6.1 路由与边界

POST /api/app/records/knowledge，Content-Type: multipart/form-data。

每次一个文件、一条新 knowledge，以及可选的该知识与已有 memory 的联系。JSON 普通记录与本次上传是两个独立请求，不承诺跨请求整体事务。

### 6.2 AI 工具参数与 harness 转换

AI 提供 ref、title、description、可选 tags、importance_level、source_kind、环境中已知的 file_ref，以及可选 links。AI 不提供真实磁盘路径、channel、来源对话 ID、分数、衰减、文档版本或内容指纹。

harness 读取合法文件句柄并构造 multipart。file_ref 不作为 HTTP 表单字段传入，后端不按这个值读服务器文件；AI 生成文本时，先由执行环境产生实际文件，再使用相同上传流程，本轮不再设计一套 JSON 正文传输协议。

### 6.3 HTTP 入参

只允许两个表单 part，各恰好一次，不要求顺序：

| part | 类型 | 说明 |
| --- | --- | --- |
| file | 文件流 | 必填，文件名非空，内容非空 |
| metadata | JSON 文本 | 必填，严格解码下述元数据 |

metadata：

| 字段 | 规则/来源 |
| --- | --- |
| channel_id | harness 注入，活跃 channel.id |
| source_ref | harness 注入，对话标识 |
| ref | AI 给本次知识的临时标签 |
| title | AI 提供，非空白标题 |
| description | AI 提供，非空白的正文版本简述，不是正文 |
| tags | AI 可选提供，去空白、去重 |
| importance | harness 从等级转换 |
| source | harness 从 AI 来源判断转换 |
| source_trust | harness 按来源策略提供 |
| document_path | harness 可选提供，仅合法相对路径；AI 默认不指定服务器存储布局 |
| links | 可选，公共格式；本地 ref 只能引用这条知识，其余必须为已有 memory_id，且每条联系至少有一端是这条知识 |

```json
{
  "channel_id": "019b6fc0-0000-7000-8000-000000000001",
  "source_ref": "conversation-42",
  "ref": "migration_guide",
  "title": "数据库迁移操作说明",
  "description": "本次整理的数据库迁移、备份与恢复操作说明。",
  "tags": ["数据库", "迁移"],
  "importance": 0.8,
  "source_trust": 0.7,
  "source": "model_inference",
  "links": [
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

不接受 tier、decay_days、embedding、document_revision、content_hash 或内部状态字段。初始 tier=long；embedding=NULL；半衰期由后端策略确定。

复用已有上传限制：单文件 wiki.max_file_bytes，当前默认 50 MiB；metadata 最大 1 MiB；总请求上限与 multipart 实际开销需要共同控制。空文件拒绝，禁止把全部二进制读入内存；文件 part 可先于 metadata，完整解码前不产生最终文件/Git/数据库业务写入。

未指定 document_path 时沿现有 raw/安全文件名规则自动落盘并顺延重名；显式路径已存在则冲突，不覆盖。拒绝路径越界、保留目录、NUL、符号链接绕过等，复用 docstore 现有约束。document_path 仅是仓库内逻辑相对路径，不是公开 URL。

### 6.4 成功出参

```json
{
  "code": 0,
  "message": "success",
  "data": {
    "ref": "migration_guide",
    "memory_id": "019b6fc0-0000-7000-8000-000000000031",
    "knowledge": {
      "title": "数据库迁移操作说明",
      "document_path": "raw/migration-guide.md",
      "document_revision": "由文档存储返回的完整 Git commit ID",
      "content_hash": "由文档存储生成的内容指纹"
    },
    "links": [
      {"index": 0, "id": "019b6fc0-0000-7000-8000-000000000032"}
    ],
    "membership": {"id": "019b6fc0-0000-7000-8000-000000000033"}
  }
}
```

示例版本和指纹是说明性占位，实际输出必须是保存结果。单知识必有一个归属关系，显式 links 仍按零基 index 返回。正文不回传、不另存到 PG，不暴露服务器绝对路径。文件下载/读取不在本轮新增接口范围内。

### 6.5 处理流程与补偿

1. 校验依赖、multipart 结构与大小限制；暂存上传流，完整解析 metadata 并做全部静态校验。临时文件可以清理，不代表知识已经创建。
2. 复用 docstore 流式暂存、内容指纹、写锁和 CommitSession。慢速上传在文档锁之外完成；文档最终提交与 PG 写入保持在受控锁窗口内。
3. 在统一 PG 事务中按普通入口相同锁序校验 channel、已有端点及可确定的关系类型/冲突，随后完成文档提交、memory + knowledge、显式 links 和 membership 写入；各调用只使用同一 tx。
4. 文档保存结果回填 document_path/document_revision/content_hash；PG 提交成功后才释放会话并返回成功。
5. 可确认未提交或已回滚时，调用 docstore 补偿本次文件/Git 修改，清理暂存并放锁；不改动其他已存在文档。
6. PG 提交结果不确定时保留文件与 Git，不擅自删除可能被已提交记录引用的正文；补偿失败也返回 unknown。

PG 与文件/Git 没有真正的跨存储原子事务：这是复用已有补偿模型，保证确定失败的补偿与结果如实上报，不声称对进程崩溃、磁盘损坏等情形已具备强原子恢复。本轮不为此新增恢复表、Outbox、状态机或后台清理系统。该限制不表示允许正常路径部分成功。

具体文档提交和 PG 事务开启的相对位置、清理细节由实施者在保持上述锁序、补偿和不确定结果语义下确定，优先复用现有 docstore 会话，避免无必要重写；不得宣称已经具备进程崩溃恢复保证。

## 7. 公共错误协议

HTTP 200，code 非零；data=null；error 为 CreateError。保留现有业务码，不另建一套错误编码。

| code | 情况 |
| --- | --- |
| 100001 | 字段/数量/范围/引用结构/路径/大小等参数不合法 |
| 100002 | 缺少请求、必要字段或 file/metadata |
| 100003 | JSON/multipart 格式、未知字段、重复 part 等解码错误 |
| 100004 | channel 不存在/非 active 等资源缺失 |
| 100005 | 既有活跃关系冲突、显式文档路径冲突等 |
| 200001 | 已有 memory 端点不存在/非 active |
| 900002 | 数据库或文档存储等创建依赖未就绪 |
| 900004 | 数据库异常 |
| 900006 | 文档存储异常 |

错误路径使用调用方请求结构：events[0].content、entities[1].attr_value、links[0].to.ref、metadata.links[0].to.memory_id、file 等。普通接口不再统一写 items[i]。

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

outcome：not_applied=未应用；rolled_back=确定已补偿/回滚；unknown=结果无法确认。stage 沿用 decode、validate、begin、stage_document、write_document、write_memory、write_event/rule/entity/knowledge/link、commit 等实际阶段。分配但未确认的 ids 仅供核对，不能当作成功结果。

## 8. 实施约束、验证范围与不做事项

- 只在 apps/icarus-mem 内拥有本轮后端实现。调用侧契约不等于已授权修改其他应用的 harness。
- handler 只解码/渲染，应用编排持有事务和跨表规则，domain 保持单表能力；不调用自身 HTTP 接口，不嵌套独立提交，不引入反向依赖。
- 优先复用已有 DTO 校验、领域方法、响应错误、docstore 和事务能力，只扩展有具体调用需求的能力，不为了统一创建框架大改现有代码。
- source_ref 顶层对话标识、等级转换、来源可信度及 entity tier 的调用侧转换需要在调用者测试覆盖；不把所有外部字段直接暴露为 AI 工具参数。
- 普通入口重点验证混合类型成功、只建关系、跨组 ref/已有 ID、属性关系、归属、字段错误及整批回滚/unknown。
- 知识入口重点验证 multipart 两种顺序、单文件与限制、正文版本/指纹、关系和归属同事务、DB 失败补偿以及 unknown 不误删文件。
- 现有单类型测试与接口需保持兼容。先跑最小影响测试，再全应用测试、编译与 git diff --check；文档阶段不以旧测试通过冒充新接口已实现。
- 不新增表、数据库列、基础设施、请求幂等、自动语义去重/合并、后端 LLM、自动向量生成、批量知识上传、跨请求事务或图缓存写入。
- 文档确认后再形成逐步实施计划；未经用户要求不创建分支、不提交、不推送。
