# Agent 记忆上下文编排开发计划

## 目标与依据

从正常的 `SessionApi.submit` 入口跑通channel的只读召回，确认记忆进入本轮主模型请求，再逐步加入主动补查、显式写入、使用反馈和轮次结束后的后台补记。行为与验收以飞书 [编排细节与场景（版本 1152）](https://tcnyvm7vds2s.feishu.cn/wiki/XgPfwZldwiFjOnki6a3cMnJKnZc) 为第一依据，组件职责参考 [架构父节点（版本 1564）](https://tcnyvm7vds2s.feishu.cn/wiki/KqRvwlA8xiEUrZkTR4mckgaEnOd)。

## 基线与约束

- 从上游 `feat/icarus-mem` 的 `aa62d20` 开发，该提交包含上游 `feature` 的 `ab0c2dd`。按仓库分支流程集成，开 PR 前核对后端进入目标分支的进度和 PR 差异。[后端 HTTP 契约](https://github.com/Removel/Icarus/blob/aa62d207f2ec9557988d98ae494ad30e2ed19394/apps/icarus-mem/docs/API.md) · [仓库开发指南](../../../../../AGENTS.md)
- Agent 侧的记忆、知识和关系统一由 Icarus-mem 插件负责。插件通过会话绑定取得当前频道。记忆内容进入本次用户消息，主动查到的结果作为工具消息交给模型。哪几条真的送到了模型，由运行侧核对后计数；后台补记由应用层排队调度。记忆的分层等级保留在运行侧，注入总预算和单条上限先用样本验证再定值。
- 首版在一轮结束后上报使用情况，正常完成的轮次可以启动后台补记。有证据表明规则变更时，保存新规则，保留旧记录，并记录新规则由哪条旧规则变更而来。

## 开发顺序

| 阶段 | 可验收结果 |
| --- | --- |
| 1. 会话范围与只读召回 | 从 `SessionApi.submit` 验证 `bootstrap` 和 `turn` 召回进入主模型请求。无绑定、开关关闭、空结果、向量生成失败和超时都不触发自动补查，普通对话照常执行。再覆盖纯续接、带材料输入、`steer_task` 和取消后迟到结果。 |
| 2. [补查与显式写入](../2026-12-15-memory-tools/plan.md) | 验证只有 `memory_recall` 可以回退到关键词搜索。验证按引用读取、范围核验和关键事实不足时暂停相关行动。再接入显式保存、知识与关系操作，分别呈现 PG 提交与图同步结果，结果未确认时结束本次写入尝试。图读取通过 Channel 范围验收后再开放。 |
| 3. 使用反馈 | 以最终发给模型的条目为准，同一条每轮只计一次。被长度限制裁掉、只在历史里重复出现、没能送到模型、以及后台补记自己读到的，都不计。本轮结束（完成、失败或取消）后，按服务上限分批提交，每批只尝试一次。 |
| 4. 后台补记 | 正常结束的一轮用自己冻结的对话副本启动一次临时模型运行。同一会话按顺序逐个进行，主对话可以同时继续。验收内容：请求前半段与原请求一致、实际能调用的工具受限、原频道复核；以及复用已有记录、补录遗漏事实、记录规则变更、以及什么都不写的情况。 |
| 5. 首版验收 | 用同组样本走完读、写、上报和后台补记，按飞书细节稿 S1–S8 记录通过的保证和需要降级的能力。涉及 Gateway 入口时加跑 Gateway 回归。 |

### 阶段 1 进展

在 `plugins/icarus_mem` 下验证了 `bootstrap` 和 `turn` 的 HTTP 契约。客户端接收 Channel 与原始查询，显式发送 `expand_hops=0`，并核对响应中的 Channel 和召回模式。

随后接入可信绑定查询。每次召回用包含工作区的 `SessionIdentity` 查当前 Channel 和本会话的自动召回开关，未绑定或开关关闭直接跳过。开关默认开启，随绑定返回，不放进全局插件配置。关闭自动召回不影响主动搜索、按引用读取和显式写入。

Icarus-mem 通过标准 `manifest.json` 注册为 `icarus-mem`，并负责准备模型输入时的记忆格子。Agent 在装配时跳过 `memory`、`knowledge` 和 `relationship` 三个内置插件，原有源码和清单保留。会话应用层提供可信绑定查询。插件工厂按 `runtime.plugin_config.icarus-mem.endpoint` 创建连接，插件停止时关闭。缺少服务地址或绑定查询时跳过召回。

已从 `SessionApi.submit` 验证首次 `bootstrap` 和后续 `turn` 都能进入主模型请求。恢复会话后只说“继续”会跳过召回，带图或补充具体要求时按原文查询。`steer_task` 沿用已有任务。任务取消或超过等待期限后，迟到的结果会被丢弃。默认等待 **5 秒**，可通过 `recall_timeout_seconds` 调整。 [会话测试](../../../test/agent_app/application/test_icarus_mem_bootstrap.py)

**历史压缩本身不会触发自动召回。** 新消息出队后，插件先完成或跳过召回，再由汇总记忆输入的环节判断是否需要压缩旧对话。两者在同一轮发生时，摘要进入历史消息，本轮查到的记忆进入当前用户消息。 [触发条件与执行顺序](arch.md#自动召回和历史压缩的先后顺序)

**记忆块总预算 `recall_context_tokens` 默认 6000，单条预算 `recall_item_tokens` 默认 1200。** 两项均可在插件配置中调整。超长条目保留开头和引用，整条省略的数量记在本轮的 `memory` 区域。后续用实际样本校准两个默认值。默认会话入口还需接入可信频道绑定查询，再与真实服务联调。 [配置说明](arch.md#怎样调整自动召回的记忆长度) · [裁剪测试](../../../test/agent_app/plugins/icarus_mem/test_context.py)

Agent 契约 143 项、Runtime 发现与 Host 定向用例 13 项、Gateway 提示词端到端用例 2 项通过。干净 wheel 验证三个旧清单和新清单都在包内。


## 阶段三与四进展

**使用反馈**按整轮统计。每次请求主模型前，检查本轮自动召回和主动查到的条目，按首次出现在请求中的顺序去重。任务完成、失败或取消后都上报已确认的条目，每批最多 100 条，每批发送前重新确认频道。失败和取消不启动后台补记。 [统计与上报](../../../src/agent_app/application/services/memory_turns.py) · [请求检查](../../../src/icarus/core/hooks/wrappers/observable_llm.py) · [服务调用](../../../src/agent_app/plugins/icarus_mem/client.py)

**后台补记**：Turn 正常完成且快照完整时，每个 Turn 按终态到达顺序排进本会话的补记队列。同一个会话同时只有一个临时模型运行（fork）在做补记：先等这一轮的使用反馈结束，重新确认记忆绑定（channel），再启动一次临时模型运行。临时运行复用主请求的前缀和工具定义，实际只能调用指定的记忆读写入口。写入只使用快照里的证据，按顺序执行，没拿到明确的写入回执不重发。 [调度](../../../src/agent_app/application/services/memory_turns.py) · [临时运行](../../../src/agent_app/application/services/memory_extraction.py)

术语见 [架构说明的术语表](arch.md#文档里反复出现的几个名字)。

验收用例位置（全部使用按脚本回答的测试模型和本地模拟的记忆服务）：

| 编号 | 证明什么 | 用例位置 |
| --- | --- | --- |
| A、交付去重与跨轮 | 同一轮只计一次；下一轮重放历史不重复计数，重新交付才再计 | `test_turn_feedback_and_fork_reuse_the_final_request_prefix` |
| B、多次请求 | 从未进入请求的条目不计。三次请求依次含 A/B、B/C、C，最终上报 A、B、C 各一次 | `test_rewritten_request_does_not_report_removed_tool_results`、`test_confirmation_accumulates_visible_references_in_first_seen_order` |
| C、终态 | 取消只提交已确认部分且不补记；会话保存失败只反馈不补记 | `test_cancelled_turn_reports_only_the_confirmed_part_and_skips_extraction`；`test_checkpoint_failure_reports_usage_but_never_starts_extraction` |
| D、服务失败与分批 | 101 条拆成 100 和 1 两批；首批使用回执丢失，第二批照发且不重发首批 | `test_usage_feedback_splits_batches_and_continues_after_a_lost_receipt` |
| E、队列与隔离 | 第一轮补记被卡住时，第二轮主任务照常完成；两轮补记顺序执行，快照互不污染 | `test_extraction_queue_is_serial_and_does_not_block_the_main_session` |
| F、绑定与开关 | 自动召回关闭后，记忆工具仍反馈、仍补记；等待期间换绑则跳过补记 | `test_switch_off_keeps_proactive_feedback_and_extraction`；`test_channel_change_while_waiting_skips_extraction` |
| G、派发限制 | 有副作用的非记忆工具直接调用、通过工具发现间接派发都执行不了；允许的读取真正执行 | `test_fork_limits_tool_dispatch_and_verifies_original_evidence` |
| H、证据与写入 | 可引用原任务成功的工具输出，拒绝无执行记录和后台自查的结果。明确更正保留旧记录并关联新记录。写入超时后不再提交下一笔 | `test_fork_limits_tool_dispatch_and_verifies_original_evidence`、`test_snapshot_only_accepts_successful_tool_calls_from_this_turn` 和 [后台写入用例](../../../test/agent_app/plugins/icarus_mem/test_tools.py) |
| I、清理 | 队列有等待项时卸载会话，不重放、不产生额外请求 | `test_unload_cancels_background_work_without_replaying_it` |

[新集成测试](../../../test/agent_app/application/test_icarus_mem_after_turn.py) · [交付规则单测](../../../test/agent_app/application/test_memory_turns_confirmation.py)

**仍待真实环境验证**：

- S5（最终请求确实含目标）：只用可控模型证明了请求内容，不能证明模型供应商实际收到。
- S7（批量使用反馈的接口约定）：只用本地模拟服务证明，还没有连过后端 `aa62d20`。
- S8（快照完整与实际工具派发限制）：只用按脚本回答的测试模型证明。
- 真实的记忆绑定来源、真实服务的使用计数变化、真实模型能否正确去重并选择“不写”，以及模型服务复用已处理内容的效果（提示缓存命中率），都还没有验收。
- 集成用例里主动搜索返回的条目没有触发真实的长度裁剪，裁剪后是否仍算交付由单独的规则测试覆盖。

## 联调与验收

1. 从 `SessionApi.submit` 用可控模型和 HTTP 测试替身跑正常执行链路。对照服务收到的请求、模型最终请求和用户可见结果，覆盖迟到、取消、写入回执丢失、反馈超时和后台队列阻塞。[飞书联调验收](https://tcnyvm7vds2s.feishu.cn/wiki/XgPfwZldwiFjOnki6a3cMnJKnZc#doxcn5K3m9XCSHR7h7yfRw32i7c)
2. 用 Windows Docker Desktop 的隔离环境核对真实后端 HTTP、PG/pgvector、FalkorDB 和知识文件存储。固定向量替身用于验证协议与故障表现。先直接验证服务的范围、回执和计数，再让对应 Agent 用例连接这个后端。更正记忆时，验证新内容已保存、旧记录仍可读取、两条记录之间的变更关系可查询。
3. 如获得执行与成本授权，用少量真实模型用例确认主动补查和后台补记是否按证据发生。语义检索质量和模型服务复用已处理内容的效果以真实模型结果为准。

### 服务启用条件

- 自动召回保留原输入、Channel 和层级，`expand_hops=0`。在同一会话的首轮和后续轮次模拟查询向量生成失败。每轮只发一次浅召回请求，*首次模型请求前无 `/memories/search`*。插件内部记录 `embedding_unavailable`，模型消息里既没有这个错误码，**也没有本轮记忆块**，对话正常完成。 [飞书验收场景](https://tcnyvm7vds2s.feishu.cn/wiki/XgPfwZldwiFjOnki6a3cMnJKnZc#doxcnyTHEFVpLU4oW9ZXHrN3P5g)
- 主动调用 `memory_recall` 时再模拟同样的失败，按 [阶段二验收](../2026-12-15-memory-tools/plan.md) 检查关键词请求、工具结果和失败后的停止条件。
- 普通按引用读取用 `batch-get(include_links=true)` 核验活跃 membership。`aa62d20` 的关系与演化查询契约尚未声明 Channel 约束，面向模型启用前需与后端确认范围保证并通过隔离验收。基础召回、普通读写和反馈可独立推进。
- `/records` 验收部分成功时的返回结果，`/usage` 验收分批与计数。知识正文、实际送达的条目、冻结副本和后台补记能调用的工具，分别达到细节稿所列条件后才启用对应能力。

## 开发与文档同步

每轮选一个用户可观察的行为。Agent 交付小改动、对应测试、基础自审和验证结果，由用户理解和复核后再提交。实现和对应测试放在同一提交。按顺序跑最小用例、相关应用套件、编译与 `git diff --check`。随已验证行为更新本计划或对应架构说明，把服务差异写成带基线、影响和验收条件的记录。

2026-12-14 基线验证中，Windlows Agent 契约测试 129 项通过。额外的 SessionRuntime 测试有两项可复现失败，分别是 `test_session_runtime使用runtime_update并保留单session行为` 的停止阶段错误和 `test_session_runtime_e2e知识工具按需执行且不注册region` 的工具结果断言失败。后续按测试名与同环境的基线对比。[Windows 契约测试入口](../../../scripts/test-contracts.py) · [SessionRuntime 测试](../../../test/agent_app/application/test_session_runtime.py)
