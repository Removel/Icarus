# Agent 如何主动查询和写入记忆

[自动召回](../2026-12-14-memory-context-orchestration/arch.md) 发生在本轮首次请求模型之前。如果模型执行任务时还需要核查事实，可以直接调用 `memory_recall`。结果作为工具消息回到同一轮对话，不会触发下一次自动召回。用户通过 `steer_task` 补充新要求时，模型也可以这样补查。

## 谁决定能查什么、能写什么

会话应用层在创建 [SessionApi](../../../src/agent_app/application/controllers/session_api.py) 时可以传入 `memory_binding_resolver`。插件每次访问后端前，用工作区和会话 ID 查询当前绑定。模型和普通消息提交接口都不传频道 ID。插件工厂创建的 [HTTP 客户端](../../../src/agent_app/plugins/icarus_mem/client.py) 由自动召回和记忆工具共用。

- [MemoryChannelBinding](../../../src/agent_app/contracts/memory.py) 只有频道 ID 和 `auto_recall_enabled`。开关只控制自动召回，默认开启，随绑定返回，不放进全局插件配置。工具不看这个开关：关闭自动召回后，主动搜索、按引用读取和显式写入照常可用。
- 同一次工具调用可能先检查记录再写入。第二次请求前若绑定已变或频道不同，插件停止操作。没有绑定时，普通对话继续，工具返回 `session_unbound`。插件不设逐次业务授权，也不新增审批层。
- 当前仓库没有默认的频道分配策略。[会话测试](../../../test/agent_app/application/test_icarus_mem_bootstrap.py) 展示了应用层如何提供绑定。归档、恢复和上传该不该做，由工具说明约束模型；代码只强制检查下面这些能核实的事实。

## 模型如何使用工具

`memory_recall` 常驻。其余工具通过 `tool_search("icarus-mem")` 查看，再通过 `tool_execute` 执行。搜索工具时使用插件 ID。自动召回用的 Blackboard 区域仍叫 `memory`。

[插件](../../../src/agent_app/plugins/icarus_mem/plugin.py) 创建七个工具。[tools.py](../../../src/agent_app/plugins/icarus_mem/tools.py) 用 [arguments.py](../../../src/agent_app/plugins/icarus_mem/arguments.py) 中的参数模型校验输入，再按参数类型调用 [operations.py](../../../src/agent_app/plugins/icarus_mem/operations.py) 中的读写函数。读写时由 [access.py](../../../src/agent_app/plugins/icarus_mem/access.py) 核对频道和记录归属，由 [client.py](../../../src/agent_app/plugins/icarus_mem/client.py) 发送 HTTP 请求。

| 工具 | 行为 |
| --- | --- |
| `memory_recall` | 在当前频道跨长、中、短期搜索，可按类型和数量筛选。默认用 `hybrid`。空结果仅表示本次未命中，不重试。 |
| `memory_read`、`knowledge_read` | 根据引用里的类型选择普通详情或知识正文。读取前用 `batch-get(include_links=true)` 核验 ID、类型、状态和指向当前频道的有效归属关系。无法确认时返回 `scope_unverified`，不向模型提供内容。知识正文先按 12000 个估算 token 取预览，超出时标记 `truncated`。所有结果仍受通用工具输出预算约束。 |
| `memory_remember` | 一次提交有共同证据的一组规则、事件、实体、属性及其关系。新记录使用本次调用内唯一的 `key`，已有记录用 `rule:<UUID>` 等正式引用。保存成功后按临时标签返回正式引用。 |
| `memory_archive` | 用户明确提出后，按 `archive` 或 `restore` 修改状态，不再二次确认。仅处理单条规则、事件或实体。先查当前状态，已是目标状态时跳过写入。服务未提供按原状态有条件更新的能力，检查到提交之间仍可能发生并发变更。 |
| `knowledge_record` | 一次登记一个工作区相对路径，不再逐文件申请业务许可。支持 Markdown 和文本文件，最大 50 MiB。代码检查路径没有逃出工作区、目标是普通文件且不超限。文件和元数据一起上传，不经过会话的图片导入流程。 |
| `rela_update` | 核验两端的频道归属后，新建相关、同一对象或属性关系。修改时还要核对关系 ID、方向和类别，只更新描述与来源。 |

**只有模型主动调用 `memory_recall` 时才会回退到关键词搜索。** 后端返回 `900002` 或 `900003` 且 `error.stage=embedding` 时，插件重新核对频道。频道未变且工具还有时间时，保留原查询、类型和条数上限，改用 `keyword` 查一次。成功时工具结果带 `keyword_only=true`，再次失败则向模型返回工具错误。两次请求共用一次工具调用的期限。 [错误识别](../../../src/agent_app/plugins/icarus_mem/client.py) · [主动搜索](../../../src/agent_app/plugins/icarus_mem/operations.py)

[按引用核验](../../../src/agent_app/plugins/icarus_mem/access.py) 只在插件内部使用后端返回的关系数据。关系邻居、演化历史和独立更正工具仍未开放，原因见 [阶段二计划](plan.md)。

## 写入依据和回执

插件保留本轮原始用户输入和已生效的补充输入，任务结束时清理。写入工具要求提供可在这些输入中找到的原话，或本轮成功工具结果中的原文。插件据此填写来源和可追溯的输入或工具调用标识。自动注入的记忆不会被当作用户原话。核对引文只能证明原文存在，内容是否足以支持新记录仍需模型判断；归档、恢复和上传是否被用户明确提出，同样由模型按工具说明判断，代码不做二次确认。 [输入处理](../../../src/agent_app/plugins/icarus_mem/plugin.py) · [保存与回执](../../../src/agent_app/plugins/icarus_mem/operations.py)

当前写入默认重要度为 0.5，用户原话可信度为 1.0，工具观察为 0.8。实体写入长期，属性写入中期。这些初值还需样本验证。规则变更时，新规则和从旧规则指向新规则的关系一次提交。旧规则仍可读取，也可能再次被召回。工具观察不能直接取代用户陈述。

数据库提交和关系图同步分别呈现。例如 `pg_outcome=committed`、`graph_outcome=unknown` 表示内容已保存，图同步结果还不确定。请求发出后没有收到有效回执时，工具报告结果未确认，插件不会重发。
