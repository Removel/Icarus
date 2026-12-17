# Agent 记忆上下文编排开发计划

[架构说明](arch.md) · [八个记忆工具](arch.md#主动补查与显式写入) · [首版验收记录](#2026-12-15-首版验收记录) · [仍有限制的部分](#仍有限制的部分)

## 目标与依据

从 `SessionApi.submit` 提交消息，验证当前 channel 的自动召回、主动补查、显式写入、使用反馈和后台补记。行为与验收以飞书 [编排细节与场景（版本 1152）](https://tcnyvm7vds2s.feishu.cn/wiki/XgPfwZldwiFjOnki6a3cMnJKnZc) 为第一依据，组件职责参考 [架构父节点（版本 1564）](https://tcnyvm7vds2s.feishu.cn/wiki/KqRvwlA8xiEUrZkTR4mckgaEnOd)。

## 基线与约束

- 从上游 `feat/icarus-mem` 的 `aa62d20` 开发，该提交包含上游 `feature` 的 `ab0c2dd`。按仓库分支流程集成，开 PR 前核对后端进入目标分支的进度和 PR 差异。[后端 HTTP 契约](https://github.com/Removel/Icarus/blob/aa62d207f2ec9557988d98ae494ad30e2ed19394/apps/icarus-mem/docs/API.md) · [仓库开发指南](../../../../../AGENTS.md)
- Agent 侧的记忆、知识和关系统一由 Icarus-mem 插件负责。插件通过会话绑定取得当前 channel。插件在召回、搜索和写入前核对当前绑定，只确保自己写入时使用正确的 channel；读取以及后端返回的关系、历史结果不做 channel 归属过滤，按后端 `API.md` 契约使用（`memory_read` 演化模式与 `rela_read` 保留 `truncated`，`rela_read` 丢弃 channel 邻居）。记忆内容进入本次用户消息，主动查到的结果作为工具消息交给模型。哪几条真的送到了模型，由运行侧核对后计数；后台补记由应用层排队调度。自动召回的长度上限见[配置说明](arch.md#怎样调整自动召回的记忆长度)。
- 首版在一轮结束后上报使用情况，正常完成的轮次可以启动后台补记。有证据表明规则变更时，保存新规则，保留旧记录，并记录新规则由哪条旧规则变更而来。

## 开发顺序

| 阶段 | 可验收结果 |
| --- | --- |
| 1. [会话范围与只读召回](#阶段一-会话范围与自动召回) | 从 `SessionApi.submit` 验证 `bootstrap` 和 `turn` 召回进入主模型请求。无绑定、开关关闭、空结果、向量生成失败和超时都不触发自动补查，普通对话照常执行。再覆盖纯续接、带材料输入、`steer_task` 和取消后迟到结果。 |
| 2. [补查与显式写入](#阶段二-主动补查与显式写入) | 验证只有 `memory_recall` 可以回退到关键词搜索。验证按引用读取、`memory_read(include_history=true)` 的演化历史查询和 `rela_read` 的关系邻居读取，以及关键事实不足时暂停相关行动。再接入显式保存、知识与关系操作，分别呈现 PG 提交与图同步结果，结果未确认时结束本次写入尝试。演化历史与关系查询使用后端图读取接口，按 `API.md` 返回结果并保留 `truncated`，不做 channel 归属过滤。 |
| 3. [使用反馈](#阶段三与四-使用反馈和后台补记) | 以最终发给模型的条目为准，同一条每轮只计一次。被长度限制裁掉、只在历史里重复出现、没能送到模型、以及后台补记自己读到的，都不计。本轮结束（完成、失败或取消）后，按服务上限分批提交，每批只尝试一次。 |
| 4. [后台补记](#阶段三与四-使用反馈和后台补记) | 正常结束的一轮用自己冻结的对话副本启动一次临时模型运行。同一会话按顺序逐个进行，主对话可以同时继续。验收内容：请求前半段与原请求一致、可用主会话完整工具集（全部记忆工具和普通工具）、原 channel 复核与写入闸门；以及复用已有记录、补录遗漏事实、记录规则变更、以及什么都不写的情况。 |
| 5. [首版验收](#2026-12-15-首版验收记录) | 用同组样本走完读、写、上报和后台补记，按飞书细节稿 S1–S8 记录通过的保证和需要降级的能力。涉及 Gateway 入口时加跑 Gateway 回归。 |

## 阶段一 会话范围与自动召回

在 `plugins/icarus_mem` 下验证了 `bootstrap` 和 `turn` 的 HTTP 契约。客户端接收 channel 与原始查询，显式发送 `expand_hops=0`，并核对响应中的 channel 和召回模式。

随后接入可信绑定查询。每次召回用包含工作区的 `SessionIdentity` 查当前 channel 和本会话的自动召回开关，未绑定或开关关闭直接跳过。开关默认开启，随绑定返回，不放进全局插件配置。关闭自动召回不影响主动搜索、按引用读取和显式写入。

Icarus-mem 通过标准 `manifest.json` 注册为 `icarus-mem`，并负责更新 Blackboard 的 `memory` 区域。Agent 在装配时跳过 `memory`、`knowledge` 和 `relationship` 三个内置插件，原有源码和清单保留。会话应用层提供可信绑定查询。插件工厂按 `runtime.plugin_config.icarus-mem.endpoint` 创建连接，插件停止时关闭。缺少服务地址或绑定查询时跳过召回。

已从 `SessionApi.submit` 验证首次 `bootstrap` 和后续 `turn` 都能进入主模型请求。恢复会话后只说“继续”会跳过召回，带图或补充具体要求时按原文查询。`steer_task` 沿用已有任务。任务取消或超过等待期限后，迟到的结果会被丢弃。默认等待 **5 秒**，可通过 `recall_timeout_seconds` 调整。 [会话测试](../../../test/agent_app/application/test_icarus_mem_bootstrap.py)

**历史压缩本身不会触发自动召回。** 新消息出队后，插件先完成或跳过召回，再由汇总记忆输入的环节判断是否需要压缩旧对话。两者在同一轮发生时，摘要进入历史消息，本轮查到的记忆进入当前用户消息。 [触发条件与执行顺序](arch.md#自动召回和历史压缩的先后顺序)

**记忆块总预算 `recall_context_tokens` 默认 6000，单条预算 `recall_item_tokens` 默认 1200。** 两项均可在插件配置中调整。超长条目保留开头和引用，整条省略的数量记在本轮的 `memory` 区域。后续用实际样本校准两个默认值。 [配置说明](arch.md#怎样调整自动召回的记忆长度) · [裁剪测试](../../../test/agent_app/plugins/icarus_mem/test_context.py)

Agent 契约 143 项、Runtime 发现与 Host 定向用例 13 项、Gateway 提示词端到端用例 2 项通过。干净 wheel 验证三个旧清单和新清单都在包内。会话启动时向 system prompt 注入 `memory-use` 稳定记忆指南，列出普通记忆与知识类型、引用和来源字段、召回、演化/关系读取、写入证据和回执规则；`memory_read` 只读普通记忆，`knowledge_read` 只读知识正文。[指南测试](../../../test/agent_app/plugins/icarus_mem/test_prompt_contribution.py)

## 阶段二 主动补查与显式写入

八个工具已接入。模型可直接调用 `memory_recall`，其余七个工具用 `tool_search("icarus-mem")` 查找，再通过 `tool_execute` 执行。工具共用插件工厂创建的客户端；需要 channel 的操作核对当前绑定，读取不核对记录所属 channel。[工具用法和写入依据](arch.md#主动补查与显式写入) · [后端 HTTP 接口](../../../../icarus-mem/docs/API.md)

| 顺序 | 用户能得到什么 | 验收重点 |
| --- | --- | --- |
| 1. 主动补查 | 自动召回未命中或已关闭时，模型仍可跨长、中、短期搜索 | 从 `SessionApi.submit` 提交消息。`POST /api/app/memories/search` 只查当前 channel，下一次模型请求能看到引用、类型、来源和截断标记。区分未绑定、channel 改变、服务不可用和未命中。 |
| 2. 主动搜索的关键词回退 | 向量服务不可用时，模型仍可按任务选词补查 | 自动召回向量失败时直接继续对话，不发搜索请求。仅 `memory_recall` 确认查询向量生成失败、channel 未变且还有时间时，才按原查询、channel、类型和条数上限改查一次 `keyword`。成功返回 `keyword_only=true`，再次失败返回工具错误。正常空结果不重试。 |
| 3. 按引用读详情 | 用 `memory_read` 查看指定规则、事件或实体，用 `knowledge_read` 查看知识正文 | `memory_read` 只接受普通记忆引用，`knowledge_read` 只接受 `knowledge:` 引用，错类型直接返回参数错误；用 `batch-get(include_links=true)` 按引用取详情，不核对 channel 归属；后端返回的错误按服务错误处理。知识正文超长标记 `truncated`。 |
| 4. 历史演化与关系读取 | 用 `memory_read(include_history=true)` 回看演化前后版本，用 `rela_read` 查看记录间关系 | `memory_read` 显式请求历史时按 `ref` 调用后端 `search/evolution` 并保留 `truncated`；`rela_read` 模型只传 `ref`，插件固定 `anchor_kind=memory`、`categories` 排除 membership、丢弃 channel 邻居并保留 `truncated`。两者不做 channel 归属过滤；结果沿用字段裁剪和截断，active 引用登记到本轮已交付条目。 |
| 5. 显式保存 | 用 `memory_remember` 保存有依据的记录，知道这次是否保存成功 | 从实际用户输入或工具结果核对来源，不另设逐次审批。一次调用只发一次 `POST /records`。规则变更时保留旧记录，把新记录和从旧到新的变更关系一起提交。 |
| 6. 归档、知识和关系操作 | 按明确要求归档或恢复单条记忆，登记知识文件，维护记录间的关系 | 通过 `memory_archive`、`knowledge_record`、`rela_update` 分别核对用户原话、文件范围和关系 ID/端点/类别；不核对 channel 归属。关系工具不改 channel 归属或版本变更关系。 |

写入回执要分别说明数据库和关系图的结果。例如，服务返回 `900005` 且 `pg_outcome=committed` 时，内容已保存，图同步状态以回执为准。请求发出后丢失回执时，结果记为未确认，不自动重发。

[会话测试](../../../test/agent_app/application/test_icarus_mem_bootstrap.py) 覆盖自动召回与主动补查的先后顺序。[工具测试](../../../test/agent_app/plugins/icarus_mem/test_tools.py) 覆盖关键词补查、演化历史/关系读取、channel 变化、文件与关系检查、写入回执；[客户端测试](../../../test/agent_app/plugins/icarus_mem/test_client.py) 覆盖演化/关系接口请求与响应校验。真实服务的结果见[首版验收记录](#2026-12-15-首版验收记录)。

### 暂不开放的能力

- `memory_correct` 首版不提供：当前设计强调记忆的演化，而不是让 Agent 随意修改已有记忆；更正通过 `memory_remember` 保存新记录、用 `evolution` 关系连接旧记录并保留旧记录。归档/恢复仍只作为用户明确要求下的独立操作。
- `rela_update` 只维护 `related`、`identity`、`attribute` 关系；`evolution` 关系随 `memory_remember` 提交，channel 归属关系不通过模型工具修改。（其实本来就打算这么设计， 并且rela_update使得Agent用到了PATCH接口）

## 阶段三与四 使用反馈和后台补记

**使用反馈**按整轮统计。主模型返回响应或首个流式片段时，检查这次请求中本轮自动召回和主动查到的条目，按首次出现的顺序去重；跨 channel 返回的条目只要实际送达模型也照常计数。任务完成、失败或取消后都上报已确认的条目，每批最多 100 条，每批发送前重新确认 channel。失败和取消不启动后台补记。 [统计与上报](../../../src/agent_app/application/services/memory_turns.py) · [请求检查](../../../src/icarus/core/hooks/wrappers/observable_llm.py) · [服务调用](../../../src/agent_app/plugins/icarus_mem/client.py)

**后台补记**按每轮结束的顺序排队。同一会话一次只处理一轮。任务正常完成且快照完整时，后台等本轮使用反馈结束，再核对原 channel 并启动临时模型运行（fork）。临时运行复用主请求的前缀和工具定义，并使用主会话的完整工具集（全部记忆工具和普通工具，以及工具搜索目录）。记忆工具在后台仍绑定原 channel 与冻结快照；所有后台写入按顺序执行并受写入闸门约束，没拿到明确的写入回执不继续提交。 [调度](../../../src/agent_app/application/services/memory_turns.py) · [临时运行](../../../src/agent_app/application/services/memory_extraction.py)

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
| G、完整工具集 | fork 可以调用主会话普通工具（如写入文件）和全部记忆工具；工具搜索能发现新工具；后台写入仍只接受冻结快照证据 | `test_fork_uses_full_session_tools_and_verifies_original_evidence` |
| H、证据与写入 | 可引用原任务成功的工具输出，拒绝无执行记录和后台自查的结果。明确更正保留旧记录并关联新记录。写入超时或未确认后不再提交下一笔 | `test_fork_uses_full_session_tools_and_verifies_original_evidence`、`test_snapshot_only_accepts_successful_tool_calls_from_this_turn` 和 [后台写入用例](../../../test/agent_app/plugins/icarus_mem/test_tools.py) |
| I、清理 | 队列有等待项时卸载会话，不重放、不产生额外请求 | `test_unload_cancels_background_work_without_replaying_it` |

[新集成测试](../../../test/agent_app/application/test_icarus_mem_after_turn.py) · [交付规则单测](../../../test/agent_app/application/test_memory_turns_confirmation.py)

## 2026-12-15 首版验收记录

验收使用的 Agent 代码对应 `4582f76`，包含 S4 写入修复（`88b59a4`）和 S5 计数修复（`4582f76`）。以下结果全部用原版后端 `aa62d20` 重新验证，镜像为 `icarus-mem-local:aa62d20`。验收使用独立的新数据卷，连接 PostgreSQL、pgvector、FalkorDB 和知识文件存储。从 `SessionApi.submit` 提交合成输入，测试程序提供会话绑定。用脚本模型控制故障和工具调用，另用 DeepSeek 验证实际对话。向量服务返回固定向量，无法评价语义检索质量。本表是上述提交当日的验收快照；之后补充的演化历史/关系读取和完整 fork 工具集变更以本计划上文和最新测试为准。

| [飞书条件](https://tcnyvm7vds2s.feishu.cn/wiki/XgPfwZldwiFjOnki6a3cMnJKnZc) | 结果 | 实际观察 |
| --- | --- | --- |
| S1 channel 隔离 | 通过 | 即使两个 channel 的记录之间存在关系，浅召回、混合搜索和关键词搜索仍只返回当前 channel 的内容。只说“继续”时跳过召回，补充具体要求后按原文查询。 |
| S2 查询向量失败 | 通过 | 停止向量服务后，首轮和后续轮各发一次浅召回，均收到 `900003` 且失败发生在 `embedding`。对话继续。主动搜索才按原条件补查一次关键词并返回 `keyword_only=true`。 |
| S3 按引用核对归属 | 通过 | 另一个 channel 的记录无法读取或归档。当前 channel 可归档、恢复、登记知识文件、创建和修改关系。关闭会话自动召回后仍可主动查、读、写。 |
| S4 写入回执 | 修复后通过 | 第一笔事件时间范围无效，服务明确返回 `not_applied`，后台随后成功保存独立的 C21 规则。模拟丢失响应时只提交一次。停止图服务后，回执保留已保存的记录 ID，图同步状态为未知。 |
| S5 交付给模型的条目 | 修复后通过 | 主动搜索返回 40 条，裁剪后模型看到 2 条，只上报这 2 条。两次带图输入都在本机报 `ImageAssetUnavailableError`，模型端收到 0 次请求，使用次数均未增加。第二次请求在收到响应前取消时，第一份已确认的记忆仍计数。 |
| S6 知识正文 | 通过 | 短文上传后能读回原文。长文能读取，模型拿到节选及 `truncated=true`。 |
| S7 使用反馈 | 通过 | 同轮重复交付只加 1，历史重放、后台自查不计。100 条和 1 条两批均收到逐条回执。空批、101 条、重复 ID 和包含不存在 ID 的批次均被拒绝，未多计。 |
| S8 后台快照和工具限制 | 通过 | 本地 HTTP 接收端核对了主请求与后台请求共用的消息前缀和工具定义，字节一致。后台写文件未执行。前台保存规则后，后台可单独补录回滚事件。更正规则时能查到从 B17 到 C21 的关系，B17 原文仍可读。 |

### DeepSeek 实测

> 这里是在测试用于后台记忆抽取的fork会话的prompt cache是否正常

使用 `deepseek-flash`、Chat Completions 流式调用，关闭思考。下表只统计等待后台运行结束、收到完整用量的两轮。缓存数据取自供应商返回的后台首个请求用量，不能据此推算其他会话的命中率。

| 输入 | 核对保存结果 | 后台首请求命中 / 输入 token |
| --- | --- | --- |
| channel 已有 C21 规则，用户重述规则并提到 B17 演练已完成 | 主对话回复“收到”。后台只新增 1 条演练事件，C21 仍只有 1 条 | 3840 / 4089 |
| 关闭自动召回，询问发布基线 | 主模型调用 `memory_recall` 后回答 C21。后台读了两条记录，未写入。C21 的使用次数从 1 增加到 2 | 3968 / 4219 |

### 仍有限制的部分

> 这里chnnel绑定解析确实设计的是交给会话调用者去实现的, 需要在会话启动时传入这个`Resolver`, 之后会交给 `icarus_mem` 插件来用

- 默认会话入口还缺少 channel 绑定和自动召回开关的存储与查询。以上验证从会话应用层传入测试绑定。
- 关键事实仍无法核实时，模型应暂停依赖该事实的操作并请用户确认。上面的真实模型样本未覆盖这一场景。
- 读取以及后端返回的关系、历史结果不做 channel 归属过滤，跨 channel 关系/演化节点可能出现在 `memory_read` 历史与 `rela_read` 结果中；Agent 侧只在写入时保证使用当前绑定 channel。
- 原版后端在本地已有图索引时重启会报 `Attribute 'id' is already indexed`。本轮使用新数据卷启动，未验证旧数据上的重启恢复。

### 2026-12-15 历史/关系读取与完整工具集复验

按确认方案（工具面采用飞书文档的划分，其余按前述要求）实现后，使用原版后端 `aa62d20`（本机 `127.0.0.1:18081`，固定向量替身）和 `deepseek-flash` 复验。结果对应当前工作区代码。

**受控模型 + 真实后端**

- 读取与写入：本 channel 和另一 channel 的 `memory_read` 均直接返回内容，不按 channel 归属拒绝；跨 channel 的 `memory_archive`、`rela_update` 成功写入；新规则的 membership 归属当前会话绑定 channel。实际交付的 active 条目进入 `/usage` 批次并递增计数。
- 演化与关系：`memory_read(ref, include_history=true)` 调用 `search/evolution`，返回当前、前驱及跨 channel 演化节点和关系边；`rela_read` 只接收 `ref`，固定 `anchor_kind=memory`、`categories` 排除 membership 并丢弃 channel 邻居，保留 `truncated`。
- fork 完整工具集：fork 直接写文件成功；`tool_search` 可加载记忆工具，fork 内 `memory_read(include_history=true)` 成功；`memory_remember` 保存新规则和演化 Link 成功；记忆工具仍受冻结证据和写入闸门约束。
- 工具发现：拆分 `knowledge_read` 的入参后，`tool_search("icarus-mem")` 返回 7 个延迟记忆工具定义约 7906 tokens，低于测试上下文 100k 对应的 8000 token 输出预算。

**DeepSeek 实测**

使用 `deepseek-flash`，Chat Completions 流式调用，关闭思考。两轮主请求与对应 fork 首请求的消息前缀和工具定义均一致，本轮共 12 次模型请求。

| 输入与行为 | 实际观察 | 缓存命中 / 输入 token（fork 首请求） |
| --- | --- | --- |
| 已有 C21 规则；用户提及 B17 回滚演练完成，要求只回复“收到” | 主模型回复“收到”；后台 fork 用工具搜索、搜索、历史读取和保存，只新增 1 条 B17 演练事件，未重复写 C21；C21 使用次数加 1 | 3840 / 4133 |
| 已有 B17→C21 演化链和关联记录；要求查看演化历史与关联记录 | 主模型加载并调用 `memory_read(include_history=true)` 和 `rela_read`，回复旧基线 `B17` 和标记词`青松`；后台 fork 确认已有记录与关系后零写入；三条记录使用次数均加 1 | 5376 / 5728 |

### 2026-12-16 稳定提示词指南与读取类型拆分复验

在 system prompt 的 `session` 层加入 `memory-use` 稳定记忆指南，并严格拆分 `memory_read`（普通记忆引用）与 `knowledge_read`（`knowledge:` 引用）后，再次用 `deepseek-flash` 和真实后端（`127.0.0.1:18081`）复验。

- **提示词与工具面：**主模型每次请求的 system prompt 都包含 `## session/icarus-mem/memory-use`（4862 字符）；`memory_read` 拒绝 `knowledge:`，`knowledge_read` 拒绝普通记忆引用。受控测试和 `84` 项记忆相关测试通过。
- **真实模型发现并修复的问题：**首次 DeepSeek 复验时，`tool_search("icarus-mem")` 的全部工具定义序列化后约 8032 tokens，超过 100k 上下文对应的 8000 token 输出预算，fork 读到截断结果后反复搜索并打开保存的工具结果文件，未写入本轮 B17 事件。缩短工具描述和字段说明后降为 7906 tokens，重新执行 DeepSeek 复验通过；fork 使用 `tool_search("icarus-mem")` 一次加载全部 7 个延迟工具。
- **DeepSeek 实测：**两轮主请求及对应 fork 首请求的消息前缀和工具定义一致，共 13 次模型请求。第一轮主模型回复“收到”，后台 fork 搜索并历史读取后新增 1 条 B17 回滚演练事件，未重复写 C21（fork 首请求缓存命中 4224 / 4532 tokens）；第二轮主模型加载并调用 `memory_read(include_history=true)` 和 `rela_read`，回复旧基线 `B17` 与标记词`青松`，三条记录使用次数均加 1，后台 fork 未写入（fork 首请求缓存命中 5760 / 6098 tokens）。

## 如何复验

1. 从 `SessionApi.submit` 用可控模型和 HTTP 测试替身跑正常执行链路。对照服务收到的请求、模型最终请求和用户可见结果，覆盖迟到、取消、写入回执丢失、反馈超时和后台队列阻塞。[飞书联调验收](https://tcnyvm7vds2s.feishu.cn/wiki/XgPfwZldwiFjOnki6a3cMnJKnZc#doxcn5K3m9XCSHR7h7yfRw32i7c)
2. 用 Windows Docker Desktop 的隔离环境核对真实后端 HTTP、PG/pgvector、FalkorDB 和知识文件存储。固定向量替身用于验证协议与故障表现。先直接验证服务的范围、回执和计数，再让对应 Agent 用例连接这个后端。更正记忆时，验证新内容已保存、旧记录仍可读取、两条记录之间的变更关系可查询。
3. 如获得执行与成本授权，用少量真实模型用例确认主动补查和后台补记是否按证据发生。语义检索质量和模型服务复用已处理内容的效果以真实模型结果为准。

### 复验时要核对的条件

- 自动召回保留原输入、channel 和层级，`expand_hops=0`。在同一会话的首轮和后续轮次模拟查询向量生成失败。每轮只发一次浅召回请求，*首次模型请求前无 `/memories/search`*。插件内部记录 `embedding_unavailable`，模型消息里既没有这个错误码，**也没有本轮记忆块**，对话正常完成。 [飞书验收场景](https://tcnyvm7vds2s.feishu.cn/wiki/XgPfwZldwiFjOnki6a3cMnJKnZc#doxcnyTHEFVpLU4oW9ZXHrN3P5g)
- 主动调用 `memory_recall` 时再模拟同样的失败，按 [阶段二验收](#阶段二-主动补查与显式写入) 检查关键词请求、工具结果和失败后的停止条件。
- 普通按引用读取用 `batch-get(include_links=true)` 取详情；`memory_read(include_history=true)` 与 `rela_read` 分别调用后端 `search/evolution` 和 `search/links`，按 `API.md` 返回结果并保留 `truncated`，不做 channel 归属过滤。基础召回、普通读写和反馈可独立推进。
- `/records` 验收部分成功时的返回结果，`/usage` 验收分批与计数。知识正文、实际送达的条目、冻结副本和后台补记的完整工具集与写入闸门，分别达到细节稿所列条件后再启用对应能力。

## 开发与文档同步

每轮选一个用户可观察的行为。Agent 交付小改动、对应测试、基础自审和验证结果，由用户理解和复核后再提交。实现和对应测试放在同一提交。按顺序跑最小用例、相关应用套件、编译与 `git diff --check`。随已验证行为更新本计划或对应架构说明，把服务差异写成带基线、影响和验收条件的记录。

2026-12-14 基线验证中，Windows Agent 契约测试 129 项通过。额外的 SessionRuntime 测试有两项可复现失败，分别是 `test_session_runtime使用runtime_update并保留单session行为` 的停止阶段错误和 `test_session_runtime_e2e知识工具按需执行且不注册region` 的工具结果断言失败。12 月 15 日复验时，81 项相关测试通过。Agent 全量测试 1356 项通过、36 项跳过、49 项失败，失败用例名称与修复前的 Windows 基线一致。[Windows 契约测试入口](../../../scripts/test-contracts.py) · [SessionRuntime 测试](../../../test/agent_app/application/test_session_runtime.py)
