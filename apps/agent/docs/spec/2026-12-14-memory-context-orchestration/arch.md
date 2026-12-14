# Agent 如何在会话开场读取记忆

会话没有已有消息时，`icarus-mem` 插件做 `bootstrap` 自动召回。查到的内容放在本次发送给模型的用户消息中，排在用户原话前。默认会话入口尚未接入频道绑定查询(对应实现中的 `MemoryBindingResolver`，因此目前会跳过记忆读取，直接处理用户消息。 [会话创建](../../../src/agent_app/application/services/session_registry.py) · [记忆插件](../../../src/agent_app/plugins/icarus_mem/plugin.py)

## 会话启动时

`SessionRuntime` 为每个会话准备插件。它把 `icarus-mem` 列为必需插件，并在创建插件对象前**排除旧的 `memory`、`knowledge` 和 `relationship`**。**旧插件的源码和清单仍随安装包发布**。 [会话装配](../../../src/agent_app/application/session_runtime.py) · [打包检查](../../../test/test_packaging.py)

> 这里的**排除**是新增的一个小机制, 关键实现是 `excluded_builtin_plugin_ids`, 是 `PluginAssembly`的新增的构造字段

`SessionRuntime` 把记忆插件声明的 `memory` 区域登记到 Blackboard。Blackboard 负责准备发送给模型的输入，它用这个区域记录本条消息的记忆读取是否结束。`memory` 是区域名，`icarus-mem` 是负责更新它的插件名。 [区域登记](../../../src/agent_app/application/session_runtime.py) · [Blackboard](../../../src/agent_app/plugins/blackboard/plugin.py)

## 读取所需的信息

插件工厂从 `runtime.plugin_config.icarus-mem.endpoint` 读取服务地址，有地址时创建 HTTP 客户端。插件停止时关闭客户端。 [配置](../../../src/agent_app/plugins/icarus_mem/config.py) · [插件工厂](../../../src/agent_app/plugins/icarus_mem/factory.py)

频道决定这次可以查找哪一批记忆。插件用工作区和会话 ID 向会话应用层查询当前频道和读取许可。查询函数通过 `SessionRuntime` 传给插件，目前由测试提供。缺少服务地址、查询函数、频道绑定或读取许可时，本次输入跳过记忆读取。 [绑定定义](../../../src/agent_app/contracts/memory.py) · [读取前的权限检查](../../../src/agent_app/plugins/icarus_mem/recall.py)

## 第一条消息怎样用到记忆

1. `SessionApi.submit()` 接受用户消息。记忆插件先向 Blackboard 查询已有消息，已有消息时跳过开场读取。
2. 允许读取时，插件把频道 ID 和用户原话发给 `POST /api/app/memories/recall/shallow`。请求使用开场模式 `bootstrap`，并设置 `expand_hops=0`，只取直接命中的条目。客户端核对响应中的频道和模式。 [HTTP 客户端](../../../src/agent_app/plugins/icarus_mem/client.py)
3. 插件按返回顺序整理结果。**它按记录 ID 去重，只取规则、事件、人物等对象和知识条目中预先选定的字段**。代码按文本长度估算词元数，再加一条会超过 6000 时就停止。发送给模型的文字把这些记忆标为背景资料，并说明当前用户的明确要求优先。 [记忆整理](../../../src/agent_app/plugins/icarus_mem/context.py)
4. 插件把整理好的文字交给本次任务，并等待接收确认。Blackboard 等记忆插件报告完成，再继续准备模型请求。读取和等待确认共用一个期限，从用户输入事件的时间起算，最多 5 秒。查不到内容、读取失败、任务拒收或超时时，对话继续处理用户消息。 [记忆插件](../../../src/agent_app/plugins/icarus_mem/plugin.py) · [任务接收](../../../src/agent_app/plugins/agent/plugin.py) · [模型输入](../../../src/icarus/core/agents/react_agent.py)

集成测试从 `SessionApi.submit()` 发送两条消息，检查记忆出现在第一次模型请求的用户消息里，第二条沿用已有对话并跳过开场读取。测试也覆盖缺少配置、未绑定、无权限、空结果、服务不可用和超时。 [集成测试](../../../test/agent_app/application/test_icarus_mem_bootstrap.py)

后续的逐轮读取、主动补查、写入、使用反馈和后台提取见 [开发计划](plan.md)。
