# Agent 如何在会话中读取记忆

`icarus-mem` 插件根据已有对话和本次输入决定是否触发自动召回。查到的内容放在本次发送给模型的用户消息中，排在用户原话前。会话应用层**可以在创建 `SessionApi` 时提供频道绑定查询函数**，绑定里带频道 ID (`channel_id`)和本会话的自动召回开关(`auto_recall_enabled`)，开关默认开启。默认没有绑定来源，会跳过自动召回，直接处理用户消息。 [会话创建](../../../src/agent_app/application/controllers/session_api.py) · [记忆插件](../../../src/agent_app/plugins/icarus_mem/plugin.py)

## 文档里反复出现的几个名字

读下文前先认识这些名字：

| 名字 | 通俗解释 |
| --- | --- |
| 终态 | 这一轮最后停在哪种结果：完成、失败或取消。 |
| 冻结副本（快照） | 这一轮结束时复制下来的一份对话记录，之后再变的历史不会影响它。 |
| 写入回执（回执） | 记忆服务对一次写入返回的明确结果：已保存、确定未写入或未确认。没确认时不允许重发。 |
| 注入 / 记忆上下文包 | 把召回候选真正放进本轮发给模型的上下文叫“注入”；本轮实际注入的那块记忆内容叫“记忆上下文包”，里面包含条目、来源、时效、截断状态和省略数量。 |
| 后台补记（后台抽取，fork） | 任务正常结束后，在后台用一次独立的模型运行检查有没有值得长期保存的事实。它不占用主对话，也不回话给用户。 |
| 临时模型运行 | 就是后台补记用的那次模型运行。它借用主对话的上下文，但不写入主对话历史。 |

## 会话启动时

`SessionRuntime` 为每个会话准备插件。它把 `icarus-mem` 列为必需插件，并在创建插件对象前**排除旧的 `memory`、`knowledge` 和 `relationship`**。**旧插件的源码和清单仍随安装包发布**。 [会话装配](../../../src/agent_app/application/session_runtime.py) · [打包检查](../../../test/test_packaging.py)

> 这里的**排除插件加载**是新增的一个小机制, 关键实现是 `excluded_builtin_plugin_ids`, 是 `PluginAssembly`的新增的构造字段

`SessionRuntime` 把记忆插件声明的 `memory` 区域登记到 Blackboard。Blackboard 负责准备发送给模型的输入，它用这个区域记录本条消息的记忆读取是否结束。`memory` 是区域名，`icarus-mem` 是负责更新它的插件名。 [区域登记](../../../src/agent_app/application/session_runtime.py) · [Blackboard](../../../src/agent_app/plugins/blackboard/plugin.py)

## 读取所需的信息

插件工厂从 `runtime.plugin_config.icarus-mem.endpoint` 读取服务地址，有地址时创建 HTTP 客户端。插件停止时关闭客户端。 [配置](../../../src/agent_app/plugins/icarus_mem/config.py) · [插件工厂](../../../src/agent_app/plugins/icarus_mem/factory.py)

频道决定这次可以查找哪一批记忆。插件用工作区和会话 ID 向会话应用层查询当前频道和本会话的自动召回开关。开关随绑定一起返回，不放进全局插件配置，也不需要逐次授权。查询函数通过 `SessionRuntime` 传给插件，目前由测试提供。缺少服务地址、查询函数或频道绑定时，本次输入跳过记忆读取。 [绑定定义](../../../src/agent_app/contracts/memory.py) · [读取前的绑定检查](../../../src/agent_app/plugins/icarus_mem/recall.py)

## 哪些输入会读取记忆

> 此时需要注意的边界是, `steer_task` 的用户输入消息是不会触发自动召回的

`SessionApi.submit()` 提交的消息轮到执行时，插件向 Blackboard 查询已有对话。*恢复的消息和压缩后的摘要都算已有对话*。 [输入队列](../../../src/agent_app/plugins/user_input/plugin.py) · [模式选择](../../../src/agent_app/plugins/icarus_mem/recall.py)

| 输入 | 处理方式 |
| --- | --- |
| 没有历史的第一条消息，包括“继续” | 用 `bootstrap` 查询长期和中期记忆 |
| 已有历史，用户只说“继续”，没有附图 | 沿用已有对话，跳过查询 |
| 已有历史，用户说“继续核对发版方案”，或者发来“继续”并附图 | 用 `turn` 查询短期记忆(但是不会拿图片去查) |
| 通过 `steer_task` 给执行中的任务补充信息 | 沿用当前任务的记忆，不再发起查询 |

判断用户是否只要求继续时，插件去掉首尾空白和末尾的 `。．.!！?？`，再看整句是否为“继续”“继续吧”“接着做”“接着做吧”“接着”或“继续做”。

以上查询都先看会话开关。开关关闭时，插件跳过浅召回，用户消息照常处理。已有历史保留，主动搜索、按引用读取和显式写入仍然可用，见 [记忆工具](../2026-12-15-memory-tools/arch.md)。

### 为什么“继续”附图时会查询

`SessionApi.submit()` 的 `resources` 参数接收文件引用。目前这条路径只支持图片。会话运行时校验文件格式，把图片保存到会话中，再把图片引用放进用户输入事件的 `input_images` 列表。提交 PDF 等不支持的文件时，导入会报错。 [资源导入](../../../src/agent_app/application/services/resource_importer.py) · [图片校验与保存](../../../src/icarus/runtime/assets.py)

有了附图，用户就提供了新材料。记忆插件只检查 `input_images` 是否为空。例如，已有对话时，用户发来“继续”并附上一张截图，插件会用原文“继续”做一次 `turn` 查询。**截图随用户消息交给主模型，记忆服务收到的查询只包含文字。** [模式选择](../../../src/agent_app/plugins/icarus_mem/recall.py) · [召回请求](../../../src/agent_app/plugins/icarus_mem/client.py)

## 自动召回和历史压缩的先后顺序

**新消息触发召回判断，压缩历史本身不会触发召回。** 用户消息出队后，`icarus-mem` 收到 `UserInputEvent`，决定本轮是否查询记忆。等召回结束或跳过、其他必需的上下文也准备好后，Blackboard 才检查历史长度。已有对话的估算用量达到上下文窗口的 85% 时，Blackboard 会把旧对话压缩成摘要。 [记忆插件](../../../src/agent_app/plugins/icarus_mem/plugin.py) · [压缩时机](../../../src/agent_app/plugins/blackboard/plugin.py)

如果这一轮既查到了记忆又压缩了历史，主模型会在历史消息里看到摘要，在当前用户消息里看到本轮查到的记忆。若用户只说“继续”且没有附图，即使这一轮压缩了历史，也没有新的召回结果。 [会话测试](../../../test/agent_app/application/test_icarus_mem_bootstrap.py)

当前 TUI 尚未实现手动压缩命令 `/compact`。按现有机制，单独调用历史压缩功能时，只要没有发布新的 `UserInputEvent`，就不会发起自动召回。

## 记忆怎样进入本轮请求

1. 允许读取时，插件把频道 ID、模式和用户原话发给 `POST /api/app/memories/recall/shallow`。两种模式都设置 `expand_hops=0`，只取直接命中的条目。客户端核对响应中的频道和模式。 [HTTP 客户端](../../../src/agent_app/plugins/icarus_mem/client.py)
2. 插件按服务返回顺序保留每个 ID 第一次出现的记录，**只取规则、事件、实体和知识条目中预先选定的字段**。**单条超长时保留正文开头、引用和来源，标记 `truncated`**。下一条放不下时停止，并在本轮的 `memory` 区域用 `omitted_count` 记录整条省略的数量。 [记忆整理](../../../src/agent_app/plugins/icarus_mem/context.py)
3. 插件把记忆标为背景资料，说明当前用户的明确要求优先。任务确认收到后，Blackboard 继续准备模型请求。查不到内容、读取失败、任务拒收或超时时，对话继续处理用户消息。 [记忆插件](../../../src/agent_app/plugins/icarus_mem/plugin.py) · [任务接收](../../../src/agent_app/plugins/agent/plugin.py) · [模型输入](../../../src/icarus/core/agents/react_agent.py)

读取和等待确认共用一个期限，从用户输入事件的时间起算，默认 5 秒，可通过 `runtime.plugin_config.icarus-mem.recall_timeout_seconds` 调整。到期后，模型可以先处理当前消息。任务取消时，插件收到 `InputFinishedEvent` 后取消对应的读取。迟到的响应会被丢弃。 [集成测试](../../../test/agent_app/application/test_icarus_mem_bootstrap.py)

### 查询向量生成失败时
> 这里指的是在`/api/app/memories/recall/shallow` 请求中, 向量生成失败（返回 `9xxxxxx`的状态码）

开场和后续轮次都最多发一次浅召回请求。后端明确报告查询向量生成失败时，插件在 `memory` 区域的 `output.data.failure_reason` 记录 `embedding_unavailable`。Blackboard 发给模型的区域摘要不包含 `data`，因此模型看不到这条报错。**本轮跳过记忆注入，其他必需的上下文就绪后照常处理用户消息/发送模型请求**。 [失败处理](../../../src/agent_app/plugins/icarus_mem/plugin.py) · [区域摘要](../../../src/agent_app/plugins/blackboard/regions.py)

用户原话里常有“之前”“那个方案”之类的泛指。直接拿整句做关键词搜索容易带入无关记录，还会延长首次模型请求前的等待。需要核实事实时，模型可以自行选词，调用 [`memory_recall`](../2026-12-15-memory-tools/arch.md) 补查。

## 本轮使用了哪些记忆 -- 用于使用反馈

一轮对话可能多次请求主模型。每次请求交给模型客户端前，系统都核对一遍本轮新查到的记忆。只要其中一条出现在任意一次请求里，轮次结束时就向记忆服务上报一次。这里的“使用”只表示记忆进入了请求，无法据此判断模型是否采纳了它。

模型请求真正发出之前，有一个只检查、不改内容的环节。它按本轮的任务编号和运行编号找到本轮状态，记下最后一次请求的完整消息和工具定义；它出错也不会影响模型调用，更不能启动后台工作。历史压缩、标题生成和后台补记用的临时模型运行即使使用同一个模型，也不算进本轮。 [请求观察接口](../../../src/icarus/core/llm.py) · [主轮上下文](../../../src/icarus/core/hooks/hook_context.py) · [模型包装器](../../../src/icarus/core/hooks/wrappers/observable_llm.py)

- **自动召回（程序化召回）**：只有真正注入本轮记忆上下文包的条目才算；被整条省略的不算。记忆插件先登记条目和所属频道。
- **记忆工具**：主动搜索、按引用读取、读取知识成功返回的条目也会一起登记；模型看到的文字不变，工具原有的长度限制也不变。
- 例如，三次请求依次包含 A 和 B、B 和 C、仅 C，最终按 A、B、C 的顺序上报。后续请求删掉 A 或 B，不影响先前的计数。
- 从未进入请求的条目、只在历史里重复出现的记忆、写入回执、工具目录和后台补记自己查到的结果都不计入。
- 同一条记忆每轮只计一次，按第一次交付的顺序排列。若某条来自另一个频道，这条不报，并放弃本轮的补记。

Turn 到达终态、并且会话状态保存成功之后，系统只在这一个位置把名单移交一次。完成、失败、取消都会把已确认的部分提交使用反馈；失败和取消不启动补记；会话状态保存失败时按失败处理，也不补记。使用反馈按每批最多 100 条提交。每批之前重新确认记忆绑定，未绑定或换绑就停止后面的批次；超时、服务报错或没收到明确的使用回执，只记录这一批，不重放。使用反馈的期限与工具预算、自动召回的等待时间互不影响。 [终态移交](../../../src/agent_app/application/services/update_pipeline.py) · [分批反馈](../../../src/agent_app/application/services/memory_turns.py)

## 正常结束后补记记忆

只有 Turn 正常完成、快照完整、且没有混入其他channel的数据时，才会启动后台补记。

Turn 到达终态时，系统会复制并冻结一份快照：最后一次主模型请求的全部消息和工具定义、最终回答、本轮消息在对话中的起点、用户原话和输入事件编号、真正生效的用户纠正，以及本轮确认过的工具输出。之后的新消息、历史压缩和新的工具结果，都不会改动快照。 [快照内容](../../../src/agent_app/application/services/memory_turns.py)

每个会话有一条先进先出的等待队列，同一时间只有一个后台处理者。Turn 到达终态时先登记使用反馈；正常完成时，把快照和这次反馈按终态到达顺序排进队列。**不用等反馈结束，用户就可以立即开始下一轮。** 处理者先等这一轮的反馈结束，再重新确认记忆绑定，然后启动一次临时模型运行做补记。同一会话的补记不会重叠，其他会话也不用等它。队列有数量上限，满了就放弃最新的一次补记并记录原因，已经排队的顺序和反馈不受影响。会话卸载或服务停止时，先不再接受新的补记，再取消并等待反馈、处理者和临时模型结束，最后关闭记忆服务连接。 [调度](../../../src/agent_app/application/services/memory_turns.py) · [会话停止](../../../src/agent_app/application/session_runtime.py)

临时模型运行（fork）尽量复用主模型最后一次请求的前缀：主请求的消息、最终回答，最后追加一条补记指令；系统提示只出现一次，工具定义也与主请求逐项相同，以便模型服务复用已处理过的内容、减少重复计费。它能实际调用的工具单独限制：直接调用只有主动搜索记忆、工具搜索、执行已发现的工具三个入口；工具搜索只列出按引用读取记忆、读取知识、保存记忆三项；执行入口也只能调用本次搜索到的目标。展示给模型的工具说明不代表可以执行，主对话里的其他工具即使出现在定义中也调不动。临时运行使用独立的模型连接，结束后单独关闭，不影响主对话。 [临时运行](../../../src/agent_app/application/services/memory_extraction.py)

后台补记可以引用本轮用户原话、已生效的纠正，以及原任务中成功执行的工具输出。比如主任务的构建工具返回“构建通过”，后台可以直接引用这句话，来源记为原任务和那次工具调用。没有对应执行记录的消息、历史消息、记忆查询结果、工具目录和后台自己查到的内容都不能证明新事实。

每次访问记忆服务前都要确认会话仍绑定原频道。频道变更就停止本次补记。写入逐笔执行，相同内容只尝试一次。写入超时、被取消或结果未确认时，本次补记停止后续写入，连已经排队的其他记录也不再提交。后台操作不计入主对话的使用反馈，也不写进主会话的历史或工具结果文件。 [证据核验与写入限制](../../../src/agent_app/plugins/icarus_mem/tools.py) · [来源与写入结果](../../../src/agent_app/plugins/icarus_mem/operations.py)

## 怎样调整自动召回的记忆长度


> 这里的两个 字段本来不在PluginConfig中, 现在放到`PluginConfig`, 开发给用户配置(可在settings.json中配置, `session_runtime.py:152-155`)

在 `settings.json` 的 `runtime.plugin_config.icarus-mem` 下可以设置两个上限。开场和后续轮次共用这组配置。 [配置与校验](../../../src/agent_app/plugins/icarus_mem/config.py)

| 配置项 | 默认值 | 计入预算的内容 |
| --- | ---: | --- |
| `recall_context_tokens` | 6000 | 整个记忆块，包括标签、说明文字和所有已选条目 |
| `recall_item_tokens` | 1200 | 单条记忆，包括引用、来源、正文等字段 |

两个值都按估算的 token 数计算，必须是正整数，单条上限不能超过总上限。例如，把总上限调到 1000 时，也要把单条上限调到 1000 以内。如果总预算连说明文字和第一条记忆都放不下，本轮会省略整个记忆块。 [裁剪测试](../../../test/agent_app/plugins/icarus_mem/test_context.py)

模型执行任务期间的主动补查和写入见 [记忆工具](../2026-12-15-memory-tools/arch.md)。使用反馈和正常结束后的后台补记分别见上文的“本轮使用了哪些记忆”和“正常结束后补记记忆”。
