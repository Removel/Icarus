# Channel 记忆画布 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 点选主题直接看全主题的记忆网络，通过形状和内嵌图标认出记忆类型，在原位置预览、打开和阅读。

**Architecture:** WebUI 同源代理读取全量活跃成员并聚合主题内直接关系。现有记忆工作台在主题下默认展示 SVG 画布，复用列表详情、权限和安全 Markdown 阅读器。单条记忆的邻居图和演化链仍走原接口。

**Tech Stack:** React 19、TypeScript、Lucide、SVG、d3-force、react-markdown / remark-gfm、Node、pytest / Playwright。

**Spec:** [本页的设计约定](#设计约定)，仅涉及 `apps/webui/`，下文文件路径均相对该应用。

## Global Constraints

- 不修改 icarus-mem、全局导航或其他工作台。复用 `MemoryReader`、`Row`、`Sheet` 和已有写权限。保留主题列表搜索、筛选、时间线及旧书签。
- 以实际主题成员为准，不以搜索结果或 50 个邻居代表整个主题。不捏造节点、关系或文档内容。不向浏览器转发原始记录、向量、存储路径。
- 只在打开文档时请求正文，保留禁用原始 HTML、外部图片与不安全链接的约束。窄屏可直接触控，键盘可以独立完成操作。

## Review Focus

1. 主题超过 100 条：跨页关系只出现一次，孤立节点不丢失，外部端点不泄露。
2. 空主题、后续页失败或快速切换主题：区分空态和失败，旧结果不能覆盖新主题。
3. 人物、事物、属性都来自 `entity`：无色彩时仍能看出差异，缩放后图标和标签不相互遮挡。
4. 在搜索和缩放后开关详情：位置、筛选不丢失，返回列表仍可使用原有检索与编辑。
5. 知识正文很长、含宽表格或不可信内容：阅读区足够宽，窄屏页面不横向溢出，原文与富文本安全切换。

---

## 设计约定

**Approaches.** 让主题作为画布的范围，按记忆之间的真实连线布局。现有主题图只画 `membership`，会形成围着一个中心点的星形，且可能截断；逐节点请求详情又会造成大量请求。改用分页成员 + 批量直接关系，保留原邻居图用于单项探索。

```text
左侧主题目录 │ 主题名    查找节点     图谱 / 列表   刷新
             │                                      │ 点击后才展开
             │       关联簇和独立节点               │ 普通详情约 30%
             │                                      │ 文档阅读约 65%
             │ 类型图例及筛选          − 100% + 适配 │ 可展开至全屏
```

画布占满工作台剩余区域。默认不放中心卡片或常驻详情。近看显示节点内的 Lucide 图标和下方标题；远看优先保留轮廓，压低密集标签。图例复用相同符号，以文字标明含义。悬停或键盘聚焦显示标题、类型、摘要与关系数，并突出直连邻居；图内查找只高亮匹配项，不改变布局。点击或键盘打开详情，关闭回到原视野。

| 类型 | 节点外形 | 节点内图标 | 色组 |
| --- | --- | --- | --- |
| 知识 | 折角文档 | `BookOpen` | 资料 |
| 规则 | 六边形 | `ScrollText` | 资料 |
| 事件 | 三角形 | `CalendarDays` | 事实 |
| 属性 | 菱形 | `Tag` | 事实 |
| 人物 | 圆形 | `UserRound` | 对象 |
| 事物 | 圆角方形 | `Box` | 对象 |

沿用工作台字体、`--paper`、`--text` 与 `--rose` 选中态。按资料、事实、对象固定使用蓝、橙、青三组辅助色（浅色 `#257de0 / #e76624 / #00a888`，深色 `#338ced / #e76624 / #00a888`）。图标和文字用高对比色，关系线默认中性，悬停时强调方向。文档正文左对齐并限制行长，表格和代码块在正文内独立滚动。

### Task 1: 完整读取一个主题的节点和边

**Files:** `server/memories.mjs`、`test/server/test_memory_graph_trash.py`、`docs/api-map.md`。

**Interfaces:** `readMemories(params, request)` 识别仅含 `channel` 与 `view=graph` 的 GET 请求，调用 `readChannelGraph(channel, request)`，复用原分页响应 `items: Row[]`、`total`、`limit`，增加 `edges: { id, from, to, category, description }[]`，端点为记忆 UUID。`unified.mjs` 仍负责附加写权限。

- [x] 在 `test_channel_graph_reads_all_members_and_internal_edges` 中构造 101 个成员，首尾共享一条边，另含主题归属、跨主题边、孤点、私有字段、空主题与分页失败。断言 `assert.equal(data.items.length, 101)`、`assert.deepEqual(data.edges, [internal])`、`assert.doesNotMatch(JSON.stringify(data), /embedding|document_path|source_ref/)`，空主题不发批量请求，后续页失败不返回残图。
- [x] 在应用目录运行 `.venv/bin/python -m pytest test/server/test_memory_graph_trash.py -k channel_graph -q`，先确认当前 `view=graph` 不被支持。
- [x] 在 `readMemories` 的通用子类型校验前分流。校验非零主题 UUID，按每页 100 条复用 `readMemoryPage`，分批 `batch-get` 并设置 `include_links: true`。只投影两端都是当前成员的活跃记忆边，按边 ID 去重。空数据正常返回；页缺失、重复成员或响应不完整不能视作全图。同步 `docs/api-map.md` 的范围及旧图谱语义。
- [x] 重跑上述测试文件全部用例，预期通过。

### Task 2: 主题默认画布与节点交互

**Files:** `packages/memory-app/{package.json,src/unified/ServiceMemories.tsx,src/unified/ServiceTopics.tsx,src/unified/ServiceGraph.tsx,src/unified/navigation.ts}`、`pnpm-lock.yaml`；新增 `packages/memory-app/src/unified/{ChannelBoard.tsx,channel-board.css}`；测试 `test/packages/memory_app/test_service_memories.py`、`test/server/test_unified_access.py`。

**Interfaces:** `ChannelBoard({items, edges, selectedId, onSelect})` 使用 Task 1 的结果，`onSelect(id: string)` 进入原有详情路由。`topicLink(id)` 仍为 `?channel=<id>`；显式 `display=list` 或旧列表筛选参数进入列表，`display` 不传给服务。`view=graph` 仅用于代理请求。

- [x] 扩展 `test_topic_browsing_filters_and_details_keep_the_scoped_list`：点主题先断言画布可见，主动切到列表再测原流程。补 `test_channel_board_nodes_and_navigation` 覆盖六类节点和一条边，`expect(board.locator('[data-graph-node]')).to_have_count(6)`，检查每个轮廓内有对应图标，悬停及聚焦有摘要、相邻高亮，切主题时延迟的旧结果不能覆盖新主题。
- [x] 在仓库根运行 `PATH="$PWD/apps/webui/.venv/bin:$(npm root -g)/corepack/shims:$PATH" make test-webui ARGS='test/packages/memory_app/test_service_memories.py -k "channel_board or topic_browsing" -q'`，预期因为缺少画布失败。
- [x] 在 memory-app 添加 `d3-force@3` 和开发类型 `@types/d3-force@3`。在 `ServiceMemories.tsx` 复用 `useRead`、权限及 `id` 详情；让侧栏、主题管理和列表图谱按钮指向画布，旧图谱的「查看主题全部记忆」明确回列表。按主题切换重置画布，开关详情不能重挂载。
- [x] `ChannelBoard` 以成员与边的副本驱动力布局，碰撞避让、自动适配、停止后稳定；只在图数据变化时重新布局。节点与图例共用类型映射。提供平移、光标定点缩放、缩放按钮、复位、类型筛选、局部文本查找、边界内提示、焦点和 Enter/Space 操作。画布独占宽度的 CSS 只作用于此页面。提供空态、失败重试和列表入口。
- [x] 重跑本任务测试，并在 390、1280 像素视口查看明暗主题、空主题、密集图和长标题截图。预期图形和文字清晰、筛选不重排、无横向溢出。

### Task 3: 原位详情与宽幅知识阅读

**Files:** `packages/memory-app/src/unified/{ServiceMemories.tsx,ServiceDetails.tsx,library.css,channel-board.css}`、`test/packages/memory_app/test_service_memories.py`。

**Interfaces:** 复用 `RecordDetail`、`Sheet`、`KnowledgeMarkdown` 和 `KnowledgeFileEditor`。由画布详情传入 `KnowledgeBody` 的 `initiallyOpen?: boolean`，列表仍按需展开。

- [x] 在画布用例中先查找并缩放，打开普通节点和知识节点。断言 `expect(detail.get_by_role('heading', name='装备清单')).to_be_visible()`，不额外点击「阅读正文」；桌面文档宽于普通抽屉，可全屏、切原文、编辑保存、关闭；断言 `assert page.evaluate('document.documentElement.scrollWidth <= innerWidth')`，返回后缩放、搜索及画布读取次数保持不变（写入后的刷新除外）。
- [x] 复用 Task 2 的测试命令，先确认原抽屉不能直接展开阅读。
- [x] 为画布详情单独设置宽度和全屏开关，手机占满屏幕。保留关联、元数据、编辑与原有权限；按记忆 ID 隔离正文加载与错误。保存后刷新当前主题，归档或删除后不留无效选中项。关闭用 `returnToList` 回到原图，列表路径不改行为。
- [x] 先重跑记忆测试，再在根目录运行 `PATH="$PWD/apps/webui/.venv/bin:$(npm root -g)/corepack/shims:$PATH" make test-webui`。在应用目录运行 `corepack pnpm typecheck`、`corepack pnpm lint`、`corepack pnpm --filter @icarus/shell build`，最后 `git diff --check`。检查桌面与手机阅读截图，失败项与基线比对。

### 验证记录

- 记忆画布、知识阅读与代理相关测试 18 项通过。Chromium 以示例数据检查了 1280px 桌面、390px 手机、120 节点密集图及空主题。补测了低缩放文字遮挡、记忆间 `membership`、全屏切换关联页和删除后浏览器返回。
- 生产构建以本地模拟上游验证了浏览器 → WebUI 同源代理 → 服务的读取链路：101 条记录分两批取边，跨页关系只显示一次；点击知识后才读取一次正文，窄屏长表格和代码未造成页面横向溢出。未对接在线记忆服务。
- WebUI 最终四分片共 360 项，351 通过、5 跳过、4 失败。`test_workspace_history.py` 的 4 个用例把发送优先级选项也当作路径选项，在改动前 `c79feab` 单独导出运行可复现同组失败。本次不改聊天工作台。
- `typecheck`、`lint`、`format:check`、生产构建和 `git diff --check` 通过。
