# Agent 如何读取、保存和补记记忆

用户提交一条消息后，`icarus-mem` 插件先判断是否需要[自动召回](#哪些输入会读取记忆)。查到的记忆放在本次用户消息里，排在用户原话前。模型执行任务时可以[主动补查或保存记忆](#主动补查与显式写入)。一轮结束后，系统[上报本轮使用的记忆](#本轮使用了哪些记忆)。只有正常完成的任务才会进入[后台补记](#正常结束后补记记忆)。

[开发计划与验收记录](plan.md) · [自动召回的长度设置](#怎样调整自动召回的记忆长度)

## 文档里反复出现的几个名字

读下文前先认识这些名字：

| 名字 | 通俗解释 |
| --- | --- |
| 终态 | 这一轮最后停在哪种结果：完成、失败或取消。 |
| 冻结副本（快照） | 这一轮结束时复制下来的一份对话记录，之后再变的历史不会影响它。 |
| 写入回执（回执） | 记忆服务对一次写入返回的明确结果：已保存、确定未写入或未确认。没确认时不允许重发。 |
| 注入 / 记忆上下文包 | 把查到的记忆放入当前用户消息叫“注入”。模型能看到条目、来源、更新时间和截断标记。插件另行记录省略数量。 |
| 后台补记（后台抽取，fork） | 任务正常结束后，在后台用一次独立的模型运行检查有没有值得长期保存的事实。它不占用主对话，也不回话给用户。 |
| 临时模型运行 | 就是后台补记用的那次模型运行。它借用主对话的上下文，但不写入主对话历史。 |

## 会话启动时

`SessionRuntime` 把 `icarus-mem` 列为必需插件。记忆、知识和关系工具都由这个插件提供；安装包不再包含三个独立插件，装配层也不再按插件名排除它们。[会话装配](../../../src/agent_app/application/session_runtime.py) · [打包检查](../../../test/test_packaging.py)

`SessionRuntime` 把记忆插件声明的 `memory` 区域登记到 Blackboard。Blackboard 负责准备发送给模型的输入，它用这个区域记录本条消息的记忆读取是否结束。`memory` 是区域名，`icarus-mem` 是负责更新它的插件名。 [区域登记](../../../src/agent_app/application/session_runtime.py) · [Blackboard](../../../src/agent_app/plugins/blackboard/plugin.py)

插件实现 `PromptContributor.static_prompt_sections()`，在会话启动时向 system prompt 的 `session` 层注入稳定的 `memory-use` 记忆指南，说明记忆类型与引用格式、来源字段、自动召回与截断、演化与关系查询、显式写入的证据要求和回执处理。指南只描述稳定抽象和规则，不包含召回条目或运行期事实；每次用户输入查到的记忆仍放在当前用户消息中。[提示词](../../../src/agent_app/plugins/icarus_mem/plugin.py) · [指南](../../../src/agent_app/plugins/icarus_mem/prompts.py)

## 从旧版升级

新安装直接使用随包配置。已有部署的 `./icarus init` 会保留 `config/agent-settings.json`，不会重写其中的插件设置。升级前备份数据目录下的该文件（自行设置了 `ICARUS_SETTINGS_PATH` 时使用其指向的文件），只调整以下字段：

- `runtime.required_plugin_ids`：移除 `memory`、`knowledge`、`relationship`，确保包含 `icarus-mem`。
- `runtime.plugin_config`：删除上述三个旧插件的配置，保留 `icarus-mem` 和其他插件设置。
- `runtime.plugin_config.persona`：删除 `relationship_enabled`、`relationship_endpoint`、`relationship_timeout_seconds` 和 `max_relationship_tokens`。Persona 会拒绝未知字段。

`ICARUS_MEM0_ENDPOINT`、`ICARUS_OPENKB_ENDPOINT` 和 `ICARUS_RELATIONSHIP_ENDPOINT` 不再生效。独立运行 Agent 且启用 JEV 时，如果原来只设置了 `ARGUS_JEV_API_KEY`，请改为向 Agent 进程提供 `ICARUS_JEV_API_KEY`，否则人格判定会停用。不要把密钥写入 JSON。

旧 `memory.get_context` RPC 已下线。记忆范围由会话的频道绑定决定，不再由客户端拼接旧的用户、Agent 或工作区标识。

## 服务地址和会话绑定

插件工厂从 `runtime.plugin_config.icarus-mem.endpoint` 读取服务地址，创建供自动召回和八个记忆工具共用的 HTTP 客户端。插件停止时关闭客户端。[配置](../../../src/agent_app/plugins/icarus_mem/config.py) · [插件工厂](../../../src/agent_app/plugins/icarus_mem/factory.py)

会话应用层创建 [SessionApi](../../../src/agent_app/application/controllers/session_api.py) 时可以传入 `memory_binding_resolver`。`SessionRuntime` 将它交给插件。插件用工作区和会话 ID 查询 [MemoryChannelBinding](../../../src/agent_app/contracts/memory.py)，取得 channel ID 和本会话的自动召回开关 `auto_recall_enabled`。开关默认开启，随绑定返回。模型、`submit` 和 `steer_task` 都不能指定 channel。

插件在需要 channel 的召回、搜索和写入前核对当前绑定；需要先读后写的工具会在操作开始和提交前各确认一次，绑定变化就停止操作，避免换绑后写错 channel。读取按引用直接取详情，不核对记录是否属于当前 channel，也不按 channel 归属过滤后端返回的关系或历史结果；`memory_read` 演化模式和 `rela_read` 信任后端返回范围（`rela_read` 丢弃 channel 邻居）并保留 `truncated`。记忆工具遵循通用工具执行权限，不额外要求用户逐次授权。[channel 核对](../../../src/agent_app/plugins/icarus_mem/access.py) · [自动召回](../../../src/agent_app/plugins/icarus_mem/recall.py)

在接入 Backend 的 [Agent 入口](../../../src/agent_app/transport/main.py)，[ChannelBindings](../../../src/agent_app/application/services/channel_bindings.py) 优先使用主动事件路由；普通会话选定主题后按工作区和会话读取 `session_channels`，通过记忆代理核对活跃状态。主题不可用时不回退到个人记忆。未选择主题或清空选择时才使用本机所有者的个人频道。更换主题不迁移原记忆或清除会话上下文。参见[会话绑定测试](../../../test/agent_app/application/test_channel_bindings.py)。缺少服务地址或绑定时，插件跳过自动召回，普通对话继续。显式调用工具时，未配置服务返回 `memory_unavailable`，缺少绑定返回 `session_unbound`。

## 哪些输入会读取记忆

`SessionApi.submit()` 提交的消息轮到执行时，插件向 Blackboard 查询已有对话。*恢复的消息和压缩后的摘要都算已有对话*。 [输入队列](../../../src/agent_app/plugins/user_input/plugin.py) · [模式选择](../../../src/agent_app/plugins/icarus_mem/recall.py)

| 输入 | 处理方式 |
| --- | --- |
| 没有历史的第一条消息，包括“继续” | 用 `bootstrap` 查询长期和中期记忆 |
| 已有历史，用户只说“继续”，没有附图 | 沿用已有对话，跳过查询 |
| 已有历史，用户说“继续核对发版方案”，或者发来“继续”并附图 | 用 `turn` 查询短期记忆，只发送文字 |
| 通过 `steer_task` 给执行中的任务补充信息 | 沿用当前任务的记忆，不再发起查询 |

判断用户是否只要求继续时，插件去掉首尾空白和末尾的 `。．.!！?？`，再看整句是否为“继续”“继续吧”“接着做”“接着做吧”“接着”或“继续做”。

以上查询都先看会话开关。开关关闭时，插件跳过浅召回，用户消息照常处理。已有历史保留，主动搜索、按引用读取和显式写入仍然可用，见 [记忆工具](#主动补查与显式写入)。

### 为什么“继续”附图时会查询

`SessionApi.submit()` 的 `resources` 参数接收文件引用。目前这条路径只支持图片。会话运行时校验文件格式，把图片保存到会话中，再把图片引用放进用户输入事件的 `input_images` 列表。提交 PDF 等不支持的文件时，导入会报错。 [资源导入](../../../src/agent_app/application/services/resource_importer.py) · [图片校验与保存](../../../src/icarus/runtime/assets.py)

有了附图，用户就提供了新材料。记忆插件只检查 `input_images` 是否为空。例如，已有对话时，用户发来“继续”并附上一张截图，插件会用原文“继续”做一次 `turn` 查询。**截图随用户消息交给主模型，记忆服务收到的查询只包含文字。** [模式选择](../../../src/agent_app/plugins/icarus_mem/recall.py) · [召回请求](../../../src/agent_app/plugins/icarus_mem/client.py)

## 自动召回和历史压缩的先后顺序

**新消息触发召回判断，压缩历史本身不会触发召回。** 用户消息出队后，`icarus-mem` 收到 `UserInputEvent`，决定本轮是否查询记忆。等召回结束或跳过、其他必需的上下文也准备好后，Blackboard 才检查历史长度。已有对话的估算用量达到上下文窗口的 85% 时，Blackboard 会把旧对话压缩成摘要。 [记忆插件](../../../src/agent_app/plugins/icarus_mem/plugin.py) · [压缩时机](../../../src/agent_app/plugins/blackboard/plugin.py)

如果这一轮既查到了记忆又压缩了历史，主模型会在历史消息里看到摘要，在当前用户消息里看到本轮查到的记忆。若用户只说“继续”且没有附图，即使这一轮压缩了历史，也没有新的召回结果。 [会话测试](../../../test/agent_app/application/test_icarus_mem_bootstrap.py)

当前 TUI 尚未实现手动压缩命令 `/compact`。按现有机制，单独调用历史压缩功能时，只要没有发布新的 `UserInputEvent`，就不会发起自动召回。

## 记忆怎样进入本轮请求

1. 允许读取时，插件把 channel ID、模式和用户原话发给 `POST /api/app/memories/recall/shallow`。两种模式都设置 `expand_hops=0`，只取直接命中的条目。客户端核对响应中的 channel 和模式。 [HTTP 客户端](../../../src/agent_app/plugins/icarus_mem/client.py)
2. 插件按服务返回顺序保留每个 ID 第一次出现的记录，**只取规则、事件、实体和知识条目中预先选定的字段**。**单条超长时保留正文开头、引用和来源，标记 `truncated`**。下一条放不下时停止，并在本轮的 `memory` 区域用 `omitted_count` 记录整条省略的数量。 [记忆整理](../../../src/agent_app/plugins/icarus_mem/context.py)
3. 插件把记忆标为背景资料，说明当前用户的明确要求优先。任务确认收到后，Blackboard 继续准备模型请求。查不到内容、读取失败、任务拒收或超时时，对话继续处理用户消息。 [记忆插件](../../../src/agent_app/plugins/icarus_mem/plugin.py) · [任务接收](../../../src/agent_app/plugins/agent/plugin.py) · [模型输入](../../../src/icarus/core/agents/react_agent.py)

读取和等待确认共用一个期限，从用户输入事件的时间起算，默认 5 秒，可通过 `runtime.plugin_config.icarus-mem.recall_timeout_seconds` 调整。到期后，模型可以先处理当前消息。任务取消时，插件收到 `InputFinishedEvent` 后取消对应的读取。迟到的响应会被丢弃。 [集成测试](../../../test/agent_app/application/test_icarus_mem_bootstrap.py)

### 查询向量生成失败时

客户端只在后端返回 `900002` 或 `900003`，且 `error.stage=embedding` 时，确认是查询向量生成失败。

开场和后续轮次都最多发一次浅召回请求。后端明确报告查询向量生成失败时，插件在 `memory` 区域的 `output.data.failure_reason` 记录 `embedding_unavailable`。Blackboard 发给模型的区域摘要不包含 `data`，因此模型看不到这条报错。**本轮跳过记忆注入，其他必需的上下文就绪后照常处理用户消息**。 [失败处理](../../../src/agent_app/plugins/icarus_mem/plugin.py) · [区域摘要](../../../src/agent_app/plugins/blackboard/regions.py)

用户原话里常有“之前”“那个方案”之类的泛指。直接拿整句做关键词搜索容易带入无关记录，还会延长首次模型请求前的等待。需要核实事实时，模型可以自行选词，调用 [`memory_recall`](#主动补查与显式写入) 补查。

## 主动补查与显式写入

例如，用户问“上次定的回滚条件是什么？”时，自动召回可能只找到了近期事件。模型可以主动搜索长期规则，再按引用读取完整内容。仍无法确认当前适用的条件时，应先向用户核实，暂停依赖该条件的操作。`steer_task` 补充的信息也可以用于主动补查。工具结果作为消息进入同一轮对话，不会再次触发自动召回。

### 模型如何使用工具

`memory_recall` 常驻。其余工具通过 `tool_search("icarus-mem")` 查看，再通过 `tool_execute` 执行。[工具目录](../../../src/icarus/core/tools/tool_surface.py) 按插件 ID 分组，[tool_search](../../../src/icarus/core/tools/tool_search.py) 精确匹配 `icarus-mem`。`memory` 是 Blackboard 区域名，也是旧插件的 ID。

[插件](../../../src/agent_app/plugins/icarus_mem/plugin.py) 创建八个工具。[tools.py](../../../src/agent_app/plugins/icarus_mem/tools.py) 用 [arguments.py](../../../src/agent_app/plugins/icarus_mem/arguments.py) 中的参数模型校验输入，再按参数类型调用 [operations.py](../../../src/agent_app/plugins/icarus_mem/operations.py) 中的读写函数。读写时由 [access.py](../../../src/agent_app/plugins/icarus_mem/access.py) 解析绑定 channel 并取记录详情，由 [client.py](../../../src/agent_app/plugins/icarus_mem/client.py) 发送 HTTP 请求。

| 工具 | 行为 |
| --- | --- |
| `memory_recall` | 在当前 channel 跨长、中、短期搜索，可按类型和数量筛选。默认用 `hybrid`。空结果仅表示本次未命中，不重试。 |
| `memory_read` | 只接受 `rule:`、`event:`、`entity:` 普通记忆引用，拒绝 `knowledge:` 引用；默认调用 `batch-get(include_links=true)` 读取，不核对记录是否属于当前 channel。`include_history=true` 时按引用调用 `POST /api/app/memories/search/evolution`，返回可查到的演化前后版本、关系及 `truncated`，不逐项复核节点 membership。结果受通用工具输出预算约束。 |
| `knowledge_read` | 只接受 `knowledge:` 引用，拒绝普通记忆引用；调用 `batch-get` 取知识条目后读取 `GET /api/app/knowledge/:id/content` 正文，按 12000 个估算 token 取预览，超出时标记 `truncated`。
| `rela_read` | 按已知记忆的 `ref` 调用 `POST /api/app/memories/search/links`；插件固定 `anchor_kind=memory`，`categories` 排除 membership（`related`、`identity`、`attribute`、`evolution`），丢弃 channel 邻居，保留 `truncated`；不逐项复核返回节点 membership。返回邻居条目和关系边（含类型、方向和描述）。 |
| `memory_remember` | 一次提交有共同证据的一组规则、事件、实体、属性及其关系。新记录使用本次调用内唯一的 `key`，已有记录用 `rule:<UUID>` 等正式引用。保存成功后按临时标签返回正式引用。 |
| `memory_archive` | 用户明确提出后，按 `archive` 或 `restore` 修改状态，不再二次确认。仅处理单条规则、事件或实体。先按引用读取当前状态，已是目标状态时跳过写入；不核对 channel 归属。服务未提供按原状态有条件更新的能力，检查到提交之间仍可能发生并发变更。 |
| `knowledge_record` | 一次上传一个工作区内的 Markdown 或文本文件为知识文档，不再逐文件申请业务许可，支持最大 50 MiB。代码检查路径没有逃出工作区、目标是普通文件且不超限。文件和元数据通过 `POST /api/app/records/knowledge` 一起上传到后端，不经过会话的图片导入流程。 |
| `rela_update` | 新建 `related`、`identity`、`attribute` 关系（拒绝 membership / evolution），由后端校验两端记录；修改时先读取端点记录，核对目标 Link 的端点、方向和类别并确认不是 evolution，只更新描述与来源。不核对 channel 归属。 |

**只有模型主动调用 `memory_recall` 时才会回退到关键词搜索。** 后端返回 `900002` 或 `900003` 且 `error.stage=embedding` 时，插件重新核对 channel。channel 未变且工具还有时间时，保留原查询、类型和条数上限，改用 `keyword` 查一次。成功时工具结果带 `keyword_only=true`，再次失败则向模型返回工具错误。两次请求共用一次工具调用的期限。 [错误识别](../../../src/agent_app/plugins/icarus_mem/client.py) · [主动搜索](../../../src/agent_app/plugins/icarus_mem/operations.py)

[按引用读取](../../../src/agent_app/plugins/icarus_mem/access.py) 只按后端 `API.md` 的引用契约取详情，不核对 channel 归属。`memory_read` 演化模式和 `rela_read` 返回的条目沿用 `memory_items` 的字段裁剪与截断，active 引用会登记到本轮已交付条目；归档节点不提交使用反馈。独立更正工具 `memory_correct` 仍不提供，原因见 [暂不开放的能力](plan.md#暂不开放的能力)。

### 写入依据和回执

插件保留本轮原始用户输入和已生效的补充输入，任务结束时清理。写入工具要求提供可在这些输入中找到的原话，或本轮成功工具结果中的原文。归档和恢复只接受用户原话。插件据此填写来源和可追溯的输入或工具调用标识。自动注入的记忆不会被当作用户原话。核对引文只能证明原文存在，内容是否足以支持新记录仍需模型判断；归档、恢复和上传是否被用户明确提出，同样由模型按工具说明判断，代码不做二次确认。 [输入处理](../../../src/agent_app/plugins/icarus_mem/plugin.py) · [保存与回执](../../../src/agent_app/plugins/icarus_mem/operations.py)

当前写入默认重要度为 0.5，用户原话可信度为 1.0，工具观察为 0.8。实体写入长期，属性写入中期。这些初值还需样本验证。规则变更时，新规则和从旧规则指向新规则的关系一次提交。旧规则仍可读取，也可能再次被召回。工具观察不能直接取代用户陈述。

数据库提交和关系图同步分别呈现。例如 `pg_outcome=committed`、`graph_outcome=unknown` 表示内容已保存，图同步结果还不确定。请求发出后没有收到有效回执时，工具报告结果未确认，插件不会重发。

## 本轮使用了哪些记忆

一轮对话可能多次请求主模型。每次收到响应后，系统核对这次请求里包含了哪些本轮新查到的记忆。流式请求收到第一个响应片段就核对一次。每条记忆每轮最多上报一次。这里的“使用”只表示模型收到了这条记忆，无法据此判断模型是否采纳了它。

如果本地图片读取失败，或请求在收到首个响应片段前被取消，就跳过这次请求。即使服务已经收到请求，只要客户端没有收到响应，也保守地少计一次。本轮更早收到响应的请求仍然计数。

系统按任务编号和运行编号保存最近一次已收到响应的请求消息和工具定义。历史压缩、标题生成和后台补记的请求都不计入主对话。 [请求观察接口](../../../src/icarus/core/llm.py) · [主轮上下文](../../../src/icarus/core/hooks/hook_context.py) · [模型包装器](../../../src/icarus/core/hooks/wrappers/observable_llm.py)

- **自动召回（程序化召回）**：只有真正注入本轮记忆上下文包的条目才算；被整条省略的不算。记忆插件先登记条目和所属 channel。
- **记忆工具**：主动搜索、`memory_read`（含演化历史）、`rela_read`、读取知识成功返回的条目也会一起登记；模型看到的文字不变，工具原有的长度限制也不变。
- 例如，三次请求依次包含 A 和 B、B 和 C、仅 C，最终按 A、B、C 的顺序上报。后续请求删掉 A 或 B，不影响先前的计数。
- 从未进入请求的条目、只在历史里重复出现的记忆、写入回执、工具目录和后台补记自己查到的结果都不计入。
- 同一条记忆每轮只计一次，按第一次交付的顺序排列。跨 channel 返回的 active 条目只要实际送达模型也照常计数；归档节点不提交使用反馈。

本轮结束后，系统只上报一次已确认的名单。完成、失败和取消都上报。会话保存失败时按任务失败处理。失败和取消都不启动后台补记。使用反馈按每批最多 100 条提交。每批之前重新确认记忆绑定，未绑定或换绑就停止后面的批次；超时、服务报错或没收到明确的使用回执，只记录这一批，不重放。使用反馈的期限与工具预算、自动召回的等待时间互不影响。 [终态移交](../../../src/agent_app/application/services/update_pipeline.py) · [分批反馈](../../../src/agent_app/application/services/memory_turns.py)

## 正常结束后补记记忆

只有本轮正常完成且快照完整时，才会启动后台补记。

本轮结束时，系统保存一份独立的快照。快照包括最后一次主模型请求的全部消息和工具定义、最终回答、本轮消息在对话中的起点、用户原话和输入事件编号、真正生效的用户纠正，以及本轮确认过的工具输出。之后的新消息、历史压缩和新的工具结果，都不会改动快照。 [快照内容](../../../src/agent_app/application/services/memory_turns.py)

每个会话有一条先进先出的等待队列，同一时间只有一个后台处理者。本轮结束时先登记使用反馈。正常完成时，把快照和这次反馈按终态到达顺序排进队列。**不用等反馈结束，用户就可以立即开始下一轮。** 处理者先等这一轮的反馈结束，再重新确认记忆绑定，然后启动一次临时模型运行做补记。同一会话的补记不会重叠，其他会话也不用等它。队列有数量上限，满了就放弃最新的一次补记并记录原因，已经排队的顺序和反馈不受影响。会话卸载或服务停止时，先不再接受新的补记，再取消并等待反馈、处理者和临时模型结束，最后关闭记忆服务连接。 [调度](../../../src/agent_app/application/services/memory_turns.py) · [会话停止](../../../src/agent_app/application/session_runtime.py)

临时模型运行（fork）尽量复用主模型最后一次请求的前缀：主请求的消息、最终回答，最后追加一条补记指令；系统提示只出现一次，工具定义也与主请求逐项相同，以便模型服务复用已处理过的内容、减少重复计费。临时运行复用主会话的完整工具集：全部记忆工具（含 `memory_read` 历史请求、`rela_read`、归档、知识登记和关系修改）以及主会话的普通工具和工具搜索目录都可以使用。记忆工具在后台仍使用冻结快照、原 channel 和写入闸门。临时运行使用独立的模型连接，结束后单独关闭，不影响主对话。 [临时运行](../../../src/agent_app/application/services/memory_extraction.py)

后台补记可以引用本轮用户原话、已生效的纠正，以及原任务中成功执行的工具输出。比如主任务的构建工具返回“构建通过”，后台可以直接引用这句话，来源记为原任务和那次工具调用。没有对应执行记录的消息、历史消息、记忆查询结果、历史/关系查询结果、工具目录和后台自己查到的内容都不能证明新事实。归档只接受用户原话作为依据。

每次访问记忆服务前都要确认会话仍绑定原 channel。channel 变更就停止本次补记。所有后台写入逐笔执行，同一笔请求只尝试一次并按参数去重。服务明确拒绝或已回滚该笔写入，且关系图没有变更时，可以继续保存其他有独立证据的记录。写入超时、被取消或结果未确认时，本次补记停止后续写入，连已经排队的其他记录也不再提交。后台操作不计入主对话的使用反馈，也不写进主会话的历史或主任务的工具结果文件；大结果使用独立的后台任务目录。 [证据核验与写入限制](../../../src/agent_app/plugins/icarus_mem/tools.py) · [来源与写入结果](../../../src/agent_app/plugins/icarus_mem/operations.py)

## 怎样调整自动召回的记忆长度

在 `settings.json` 的 `runtime.plugin_config.icarus-mem` 下可以设置两个上限。开场和后续轮次共用这组配置。 [配置与校验](../../../src/agent_app/plugins/icarus_mem/config.py)

| 配置项 | 默认值 | 计入预算的内容 |
| --- | ---: | --- |
| `recall_context_tokens` | 6000 | 整个记忆块，包括标签、说明文字和所有已选条目 |
| `recall_item_tokens` | 1200 | 单条记忆，包括引用、来源、正文等字段 |

两个值都按估算的 token 数计算，必须是正整数，单条上限不能超过总上限。例如，把总上限调到 1000 时，也要把单条上限调到 1000 以内。如果总预算连说明文字和第一条记忆都放不下，本轮会省略整个记忆块。 [裁剪测试](../../../test/agent_app/plugins/icarus_mem/test_context.py)
