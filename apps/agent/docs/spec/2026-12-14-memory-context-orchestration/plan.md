# Agent 记忆上下文编排开发计划

## 目标与依据

从正常的 `SessionApi.submit` 入口跑通可信 Channel 的只读召回，确认记忆进入本轮主模型请求，再逐步加入主动补查、显式写入、使用反馈和 Turn 后台抽取。行为与验收以飞书 [编排细节与场景（版本 1152）](https://tcnyvm7vds2s.feishu.cn/wiki/XgPfwZldwiFjOnki6a3cMnJKnZc) 为第一依据，组件职责参考 [架构父节点（版本 1564）](https://tcnyvm7vds2s.feishu.cn/wiki/KqRvwlA8xiEUrZkTR4mckgaEnOd)。

## 基线与约束

- 从上游 `feat/icarus-mem` 的 `aa62d20` 开发，该提交包含上游 `feature` 的 `ab0c2dd`。按仓库分支流程集成，开 PR 前核对后端进入目标分支的进度和 PR 差异。[后端 HTTP 契约](https://github.com/Removel/Icarus/blob/aa62d207f2ec9557988d98ae494ad30e2ed19394/apps/icarus-mem/docs/API.md) · [仓库开发指南](../../../../../AGENTS.md)
- Agent 侧的记忆、知识和关系统一由 Icarus-mem 插件负责。插件通过可信 Session 绑定取得 Channel。记忆块通过既有投递流程进入 User Prompt，主动查读结果作为工具消息交付。Harness 负责实际交付计数，应用层负责后台调度。`tier` 留在运行侧，注入总预算和单条上限由样本验证后定。
- 首版在 Turn 结束后上报使用反馈，正常完成的 Turn 可启动后台抽取。有证据表明规则变更时，保存新规则，保留旧记录，并记录新规则由哪条旧规则变更而来。

## 开发顺序

| 阶段 | 可验收结果 |
| --- | --- |
| 1. 会话范围与只读召回 | 从 `SessionApi.submit` 验证 `bootstrap` 和 `turn` 召回进入主模型请求。无绑定、开关关闭、空结果、向量生成失败和超时都不触发自动补查，普通对话照常执行。再覆盖纯续接、带材料输入、`steer_task` 和取消后迟到结果。 |
| 2. [补查与显式写入](../2026-12-15-memory-tools/plan.md) | 验证只有 `memory_recall` 可以回退到关键词搜索。验证按引用读取、范围核验和关键事实不足时暂停相关行动。再接入显式保存、知识与关系操作，分别呈现 PG 提交与图同步结果，结果未确认时结束本次写入尝试。图读取通过 Channel 范围验收后再开放。 |
| 3. 使用反馈 | 以最终送给主模型的条目为准，同一 ID 每 Turn 计一次。裁剪、历史回放、未送达结果和 fork 自己的读写均排除。Turn 到达终态后按服务上限分批尝试提交，每批一次。 |
| 4. 后台抽取 | 正常结束的 Turn 用自己的快照启动临时 fork。同一 Session 按轮次串行，主会话可同时续聊。验收请求前缀、实际工具派发限制、原会话绑定复核，以及复用、补录、追加演化和零写入。 |
| 5. 首版验收 | 用同组样本走完读、写、反馈和抽取，按飞书细节稿 S1–S8 记录通过的保证和需要降级的能力。涉及 Gateway 入口时加跑 Gateway 回归。 |

### 阶段 1 进展

在 `plugins/icarus_mem` 下验证了 `bootstrap` 和 `turn` 的 HTTP 契约。客户端接收 Channel 与原始查询，显式发送 `expand_hops=0`，并核对响应中的 Channel 和召回模式。

随后接入可信绑定查询。每次召回用包含工作区的 `SessionIdentity` 查当前 Channel 和本会话的自动召回开关，未绑定或开关关闭直接跳过。开关默认开启，随绑定返回，不放进全局插件配置。关闭自动召回不影响主动搜索、按引用读取和显式写入。

Icarus-mem 通过标准 `manifest.json` 注册为 `icarus-mem`，拥有 Blackboard 的 `memory` 区域。Agent 在装配时跳过 `memory`、`knowledge` 和 `relationship` 三个内置插件，原有源码和清单保留。会话应用层提供可信绑定解析器。插件工厂按 `runtime.plugin_config.icarus-mem.endpoint` 创建 HTTP 客户端，插件停止时关闭。缺少服务地址或绑定解析器时跳过召回。

已从 `SessionApi.submit` 验证首次 `bootstrap` 和后续 `turn` 通过 TaskChannel 进入主模型请求。恢复会话后只说“继续”会跳过召回，带图或补充具体要求时按原文查询。`steer_task` 沿用已有任务。任务取消或超过等待期限后，迟到的结果会被丢弃。默认等待 **5 秒**，可通过 `recall_timeout_seconds` 调整。 [会话测试](../../../test/agent_app/application/test_icarus_mem_bootstrap.py)

**历史压缩本身不会触发自动召回。** 新消息出队后，插件先完成或跳过召回，Blackboard 再判断是否需要压缩旧对话。两者在同一轮发生时，摘要进入历史消息，本轮查到的记忆进入当前用户消息。 [触发条件与执行顺序](arch.md#自动召回和历史压缩的先后顺序)

**记忆块总预算 `recall_context_tokens` 默认 6000，单条预算 `recall_item_tokens` 默认 1200。** 两项均可在插件配置中调整。超长条目保留开头和引用，整条省略的数量记在本轮的 `memory` 区域。后续用实际样本校准两个默认值。默认会话入口还需接入可信频道绑定查询，再与真实服务联调。 [配置说明](arch.md#怎样调整自动召回的记忆长度) · [裁剪测试](../../../test/agent_app/plugins/icarus_mem/test_context.py)

Agent 契约 143 项、Runtime 发现与 Host 定向用例 13 项、Gateway 提示词端到端用例 2 项通过。干净 wheel 验证三个旧清单和新清单都在包内。


## 联调与验收

1. 从 `SessionApi.submit` 用可控模型和 HTTP 测试替身跑正常执行链路。对照服务收到的请求、模型最终请求和用户可见结果，覆盖迟到、取消、写入回执丢失、反馈超时和后台队列阻塞。[飞书联调验收](https://tcnyvm7vds2s.feishu.cn/wiki/XgPfwZldwiFjOnki6a3cMnJKnZc#doxcn5K3m9XCSHR7h7yfRw32i7c)
2. 用 Windows Docker Desktop 的隔离环境核对真实后端 HTTP、PG/pgvector、FalkorDB 和知识文件存储。固定向量替身用于验证协议与故障表现。先直接验证服务的范围、回执和计数，再让对应 Agent 用例连接这个后端。更正记忆时，验证新内容已保存、旧记录仍可读取、两条记录之间的变更关系可查询。
3. 如获得执行与成本授权，用少量真实模型用例确认补查和抽取是否按证据发生。语义检索质量和提示缓存命中率以真实模型结果为准。

### 服务启用条件

- 自动召回保留原输入、Channel 和层级，`expand_hops=0`。在同一会话的首轮和后续轮次模拟查询向量生成失败。每轮只发一次浅召回请求，*首次模型请求前无 `/memories/search`*。插件内部记录 `embedding_unavailable`，模型消息里既没有这个错误码，**也没有本轮记忆块**，对话正常完成。 [飞书验收场景](https://tcnyvm7vds2s.feishu.cn/wiki/XgPfwZldwiFjOnki6a3cMnJKnZc#doxcnyTHEFVpLU4oW9ZXHrN3P5g)
- 主动调用 `memory_recall` 时再模拟同样的失败，按 [阶段二验收](../2026-12-15-memory-tools/plan.md) 检查关键词请求、工具结果和失败后的停止条件。
- 普通按引用读取用 `batch-get(include_links=true)` 核验活跃 membership。`aa62d20` 的关系与演化查询契约尚未声明 Channel 约束，面向模型启用前需与后端确认范围保证并通过隔离验收。基础召回、普通读写和反馈可独立推进。
- `/records` 验收部分提交回执，`/usage` 验收批量与计数。知识正文、实际交付 ID、终态快照和 fork 工具派发分别达到细节稿所列条件后启用对应能力。

## 开发与文档同步

每轮选一个用户可观察的行为。Agent 交付小改动、对应测试、基础自审和验证结果，由用户理解和复核后再提交。实现和对应测试放在同一提交。按顺序跑最小用例、相关应用套件、编译与 `git diff --check`。随已验证行为更新本计划或对应架构说明，把服务差异写成带基线、影响和验收条件的记录。

2026-12-14 基线验证中，Windlows Agent 契约测试 129 项通过。额外的 SessionRuntime 测试有两项可复现失败，分别是 `test_session_runtime使用runtime_update并保留单session行为` 的停止阶段错误和 `test_session_runtime_e2e知识工具按需执行且不注册region` 的工具结果断言失败。后续按测试名与同环境的基线对比。[Windows 契约测试入口](../../../scripts/test-contracts.py) · [SessionRuntime 测试](../../../test/agent_app/application/test_session_runtime.py)
