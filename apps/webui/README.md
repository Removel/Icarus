# Icarus WebUI

Icarus WebUI 主导航包含会话、记忆、观测与交互。会话和新版记忆通过 Service Manage 代理访问 Agent 与 icarus-mem。观测与交互读取 Event 动态，支持发送指令、追踪投递和处理结果，并管理服务注册和查看在线状态。

对话局部复用 Semi 的代码高亮与 `AIChatDialogue.Reasoning`，保留现有会话、队列、任务引导与滚动控制。围栏代码提供语言标签、横向滚动和复制；完整回答可复制原始 Markdown。思考明细支持折叠，重新展开不重播已显示的流式文本；历史思考默认折叠。代码高亮支持 JavaScript、TypeScript、Python、Bash、JSON、HTML 和 CSS，其他语言按纯文本展示。复制需要浏览器允许访问剪贴板，失败时显示提示。

自动标题优先概括为 4–8 个中文字或 3–5 个英文词，服务端强制限制为含宽字符时最多 12 字符、英文最多 6 词且 40 字符；生成失败时只取首条消息的 12 字预览，完整原文仍可搜索。手动标题继续允许 80 字符，不改写既有标题。标题与搜索、折叠图标共用 60px 顶栏的中心线，涵盖展开、折叠和标题编辑状态；页面与侧栏标题均单行显示，空间不足时省略。对话和思考链滚动区使用原版 dswui 的 8px 滚动条、圆角滑块、透明轨道及主题配色。

系统设置中的主题、发送方式、字号和宽版立即作用于本浏览器。Agent/模型配置通过 Gateway 写入共享设置文件，保存后建议新建会话使用；刷新页面不会重载已有会话的运行配置。工具限制和模型目录收进默认折叠的高级设置；普通模型页仅选择已配置的对话模型。思考强度不再作为通用开关展示：当前 OpenAI 适配器传递该参数，Anthropic 适配器使用独立预算。原有服务端思考配置仍保留。

引导操作位于输入框内的工具栏，与附件、停止、排队发送统一排列；窄屏可在输入框内换行，不再在卡片下方显示旧按钮。引导仍走 `session.steer`，不会新建任务；`accepted` 仅表示接收，`user.correction` 才表示应用。新事件携带 `submission_id`，用于相同文本、迟到事件和断线重试的精确核对；旧 Gateway 事件缺少标识时保留文本兼容。

## 启动

对话支持图片选择、粘贴和拖入，可预览、移除及重试上传；支持纯图片、图文消息、排队与引导。
发送前的图片统一为 64px 方形缩略图；消息中单图按最长边 240px 等比显示，多图为 64px 方形缩略图，统一 16px 圆角；点击后在页内查看，
支持点击或滚轮缩放、拖拽、左右键切图、缩略图选择与 Escape 关闭。上传失败保留预览并提供重试与原因。
选择入口每条消息最多添加 8 张，单张不超过 20 MiB，格式为 PNG、JPEG、GIF、WebP。
需要同时更新并重启 Gateway；生产部署还需重新构建 WebUI 并重启 Node 入口。
历史图片通过同源接口读取，编辑为新消息会重新暂存图片，不把历史 asset 引用直接当作 incoming 引用提交。
实现边界见 [图片输入计划](docs/spec/2026-10-24-chat-image-input/plan.md)。

联网搜索优化依据与原规格见 [联网搜索实施计划](docs/spec/2026-10-23-web-search/plan.md)。
输入框的「自动联网」默认开启，由主 Agent 按需选择搜索、阅读网页和补搜；无需外部资料时
可直接回答，不产生搜索或浏览节点。关闭按钮后，新任务不能使用这两个联网工具。
开发阶段不迁移旧联网开关记录；改版后主动关闭的选择会保存。TUI 等未传开关的调用同样默认允许按需使用。
系统设置可开启「深度检索（多页）」。普通模式每任务最多尝试 2 次搜索、
3 次读取，深度模式最多 5 次搜索、6 次读取。搜索数量使用实际命中总数，浏览列表只展示
真正 Fetch 成功的页面；正文编号可打开对应来源。失败会显示提示并继续回答，停止和刷新
沿用服务端任务与历史机制。

使用前更新并重启 Gateway，在服务端进程环境或仓库 `.env` 设置
`ICARUS_WEB_SEARCH_API_KEY`；不要使用 `VITE_` 前缀。Key 不下发浏览器。
DeepSeek 官方 Search/Fetch 使用普通 DeepSeek API Key，可将同一个有效 Key 填入根 `.env`
的 `ICARUS_WEB_SEARCH_API_KEY`；程序不会自动从模型 Key 回退。缺少搜索密钥时继续普通回答；
密钥无效、余额不足、接口拒绝访问和限流会分别显示原因。修改后重启 Gateway，并新建会话。
自定义中转/代理配置见 [Agent 联网检索架构](../agent/docs/spec/2026-10-23-web-search/arch.md)。请求由服务端
发出，浏览器无需直连 DeepSeek，也无需增加跨域配置。未配置凭据或中转不支持接口时
会显示可读降级提示。设置页展示官方每次成功请求的成本估算，另计模型费用。

需要 Node.js 22.12+ 和 pnpm 10.32.1。在 `apps/webui` 执行：

```sh
pnpm install --frozen-lockfile
pnpm dev
```

默认离线测试使用 `python scripts/test.py`（根目录可运行 `make test-webui`），由入口启动并清理独立 dev server。
记录分阶段耗时可加 `--timings-json=test-results/timings.json --durations=20`。
CI 将完整 collection 分为四组，例如 `python scripts/test.py --shard-index=1 --shard-total=4`；
每组必须运行在独立目录或 runner，第一组包含生产服务测试。所有分片通过后再校验用例清单，
确保每项恰好执行一次。已有构建可显式加 `--use-existing-build`，未构建时该选项会使生产测试失败。
页面夹具、分片和报告门禁见 [测试性能架构](docs/spec/2026-10-29-test-performance/arch.md)，
基线与验收要求见 [实施计划](docs/spec/2026-10-29-test-performance/plan.md)。

打开 <http://127.0.0.1:5173>。记忆工作区的入口是 `/#/memories/service`。

会话页填写 Agent 可访问的工作区绝对路径，再选择或新建会话。配置新版服务后，用「账户 → 登录」连接。浏览器日常开发只需访问 `127.0.0.1:5173`，后端端口由 WebUI 服务端调用。

## 通过 Icarus 控制面启动

WebUI 也可以作为仓库原生后台进程运行，由 `icarus` 统一管理（不使用 Docker）：

```sh
icarus install webui   # 安装依赖并构建 apps/shell/dist
icarus start webui     # 后台启动 node server/index.mjs
icarus status          # 与其他应用一起查看状态
icarus stop webui
```

受管启动默认监听 `127.0.0.1:8080`，监听配置来自 `icarus.toml`。统一后端和本地账号配置从根 `.env` 或进程环境读取。日常使用时选择 Vite 开发入口或受管 Node 入口之一。

## 这版可以体验什么

- 记忆：浏览和检索服务端记忆，读取正文和关系，维护归档、回收站和恢复。新增和编辑使用 icarus-mem 的业务接口。
- 知识文件支持上传、阅读、修改、归档和恢复，关系图谱展示记忆与主题之间的关联。
- 服务管理支持注册、更新、停用、移除和查看服务能力。

- 设计规范独立保存于 [docs/design-system.html](docs/design-system.html)，可直接用浏览器离线打开。文件内置样式和交互示例，不依赖 CDN 或后端；不属于应用路由，不进入 Vite 生产构建。部署仅使用 `apps/shell/dist/`。

外壳保留会话侧栏。手机使用抽屉，支持 Esc、遮罩关闭及键盘焦点恢复。会话、记忆和观测与交互通过主导航切换。

内容区独立滚动；对话页的会话列表和消息各自滚动，保留搜索、新建、切换和删除。工作区配置位于账户菜单的「系统设置 → 工作区」，未连接时也可从输入区打开连接表单。正文居中限宽，输入卡片固定在底部，阅读历史时新消息不会抢走滚动位置。管理页与对话共用 DSWUI 的 Inter 字体、灰阶、控件尺寸与圆角；系统设置和管理页共用 DSWUI 下拉框。Semi 仍提供按钮、输入框、弹窗、复选框等基础控件，外观由共享样式统一；保留粉灰主题、浅深色和减少动效偏好。此前布局调研见 [布局优化记录](docs/spec/2026-10-23-layout-refresh/plan.md)。

对话执行区持续显示波浪状态，展开明细的滚动窗口最高为 194 px，向上滚动暂停跟随、滚回底部恢复。发送、停止和引导位于输入框底部；空闲时 Enter 发送，执行中 Enter 加入本页队列，Shift + Enter 换行。引导使用当前任务的 session.steer；排队消息按顺序在任务结束后提交，可编辑、删除或暂停，停止任务也暂停队列。队列不跨页面刷新保存，离开及刷新前与草稿一起保护；放弃确认会真正清空未发送内容；删除对话与放弃消息的弹窗仅展示一句确认问题和两个操作。

## 目录

```text
apps/shell/                导航、工作区外壳
packages/ui/               共用组件、主题变量与地址栏路由辅助
packages/memory-app/       icarus-mem 列表、详情、关系与回收站
packages/chat-app/         Agent JSON-RPC、流式对话与会话管理
server/                   生产静态入口、代理、认证与真实服务检查
test/                     按 apps / packages 镜像组织的浏览器功能测试
docs/api-map.md            已核对的服务接口和接入差异
```

当前业务模块作为 workspace 包嵌入外壳，保留各自的筛选与编辑状态；它们没有调用或导入彼此的业务实现。生产入口面向单用户部署，支持 Basic 认证与服务端凭据代理；不支持 iframe 嵌入或多租户权限隔离。

## 验证

启动开发服务后，使用 uv 运行隔离的 pytest + Playwright 测试。首次使用默认 Chromium 时安装浏览器：

```sh
uv run --no-project --with-requirements test/requirements.txt python -m playwright install chromium
pnpm test
pnpm lint
pnpm format:check
pnpm typecheck
pnpm build
```

Windows 已安装 Edge 时，可在 PowerShell 设置 `$env:WEBUI_BROWSER_CHANNEL = 'msedge'` 后直接 `pnpm test`。用 `WEBUI_BASE_URL` 指定其他预览地址。单独验证记忆页：`pnpm test test/packages/memory_app`。

## 功能边界

记忆写入和语义检索依赖 icarus-mem 的 embedding 配置。Event 指令返回事件 ID 后可进入详情查看处理回报。会话断线后恢复历史，发送结果未知时先核对历史。显式重试复用提交 ID，幂等范围为同一 Agent 进程。

本轮收尾结果、验证限制和接手步骤见 [交接文档](docs/spec/2026-10-01-delivery-readiness/handoff.md)。

首次 PR 准备时的测试结果、镜像构建、已知基线问题与截图见
[历史验证记录](docs/spec/2026-10-01-delivery-readiness/pre-pr.md)，当时的文件分组见
[历史提交清单](docs/spec/2026-10-01-delivery-readiness/commit-plan.md)。这些记录保留各自时间点的结果。

PR #6 之后的体验调整过程见 [历史执行记录](docs/spec/2026-10-01-delivery-readiness/execution-experience.md)，
最新 WSL 验收见 [2026-10-05 验收记录](docs/spec/2026-10-01-delivery-readiness/acceptance-2026-10-05.md)。
提交范围与远端检查见 [PR #8](https://github.com/Removel/Icarus/pull/8)。

会话支持手动改名、当前浏览器置顶、Markdown 导出；列表分组右侧及会话菜单可进入多选，支持全选、批量置顶／取消置顶、确认删除与 Esc 退出。批量删除逐条提交，部分失败时保留未删除项和错误提示以便重试；当前会话有文字或图片草稿、队列或任务时禁止删除它。回答支持公式、换行、复制、页面评价、浏览器朗读与分享，用户消息支持复制和填回输入框。再次提问与编辑为新消息同时恢复原文字和图片，追加一轮，不修改已保存历史。历史缓存用于加快切换，进入会话仍增量同步服务端。

图片支持选择、粘贴、拖入、上传重试和全屏查看；联网搜索开关允许按需检索，来源可从正文引用打开。输入框暂不展示没有接入控制接口的“深度思考”按钮。凭据表单与真正的历史分支仍待实现，细节见 [补齐记录与后续规划](docs/spec/2026-10-23-dswui-chat-integration/plan-refinements.md)。
