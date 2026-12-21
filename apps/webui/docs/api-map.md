# WebUI 与仓库接口映射

WebUI 通过同源 `/api/unified` 接入新版后端。Vite 与生产 Node 共用代理，WebUI 本地会话通过 HttpOnly Cookie 鉴权，服务凭据只由服务端注入。配置见 [部署说明](deployment.md)。

| 工作区 | 浏览器接口 | 上游 |
| --- | --- | --- |
| 账户 | `GET /api/unified/session`、`POST /api/unified/login`、`POST /api/unified/logout` | 顶栏账户浮层读取本地登录状态；只有已登录会话才返回 `username`，不返回密码或服务凭据 |
| 服务状态与管理 | `GET/POST /api/unified/services`、`GET/PATCH/DELETE /api/unified/services/:id`、`POST /api/unified/services/:id/keys/reset` | Service Manage 服务注册、查询、更新、移除和凭据重置，签发的凭据只在本次操作结果中显示 |
| 动态 | `GET /api/unified/events`、`GET /api/unified/events/:id` | Event 查询接口，按来源服务、投递状态或处理状态筛选 |
| 会话发送 | `POST /api/unified/events` | Event `POST /events`；Node 校验参数并固定 `sender=webui`，返回 `event_id` 只表示已入队 |
| 审批 | `POST /api/unified/events/:id/approval` | 核对事件的等待审批状态和请求 ID，再转发 `/proxy/{agent}/events/approval` |
| 会话与图片 | `/api/unified/agent/rpc`、`/api/unified/agent/resources` | Service Manage `/proxy/{agent}/rpc` 与 `/proxy/{agent}/resources` |
| 记忆 | `/api/unified/memories`、`/search`、`/detail`、`/write`、`/knowledge`（记忆前缀下） | Service Manage `/proxy/{mem}` 下的 icarus-mem `/api/domain` 和 `/api/app` |

## 记忆浏览与写入

- 侧栏按「全部记忆、主题、已归档、回收站」导航。主题目录读取 `/api/domain/channels`；点主题按 `channel` 请求 `/api/app/channels/:id/memories`，按活跃归属边分页，不用有限的图谱邻居推算总数。全局列表和归档仍用 `/api/domain/memories` 与 `/api/app/memories/batch-get`。
- 类型、层级、状态和视图在主区切换。关键词、语义和混合搜索使用 `/api/app/memories/search`，保留当前 `channel_id`，最多展示 20 条；人物、事物和属性传 `kinds: ["entity"]` 与 `entity_view`。事件时间线按可解析的发生时间降序，缺失时间排在末尾。旧记忆、人物和知识书签分别指向全部、人物和知识视图。
- 主题默认打开画布。`GET /api/unified/memories?channel=<id>&view=graph` 按每页 100 条收齐活跃成员，再分批用 `/api/app/memories/batch-get` 的 `include_links=true` 取直接关系。按边 ID 去重，只展示两端都在主题内的活跃记忆边，保留孤立节点。图内查找只高亮，切到列表可使用服务端检索。单项邻居图和演化链仍使用原图查询。
- 详情「关联」按需以 `include_links=true` 读取直接关系，批量解析对端名称和所属主题。写入主题使用 `POST /api/app/channels` 及 `PATCH/DELETE /api/app/channels/:id`，删除主题会解除关联并保留记忆。
- 在「全部记忆」手工新增记忆或上传知识，不自动绑定主题。知识文件和直接输入共用 `POST /api/app/knowledge`，编辑正文用 `PATCH /api/app/knowledge/:id`。正文从 `GET /api/app/knowledge/:id/content` 读取：画布点击知识节点直接在宽侧栏渲染，可全屏阅读；列表仍按需展开。两处均可切换 Markdown 与原文；知识关键词匹配标题、摘要和标签，不索引文件全文。写入开关和模型依赖见部署说明。

回收站从 `/api/domain/memories` 和 `/api/domain/channels` 读取 `deleted` 记录。恢复通过对应资源的 `PATCH` 将状态改为 `active`。永久删除使用 `/api/app/{memories,channels}/:id/hard` 或 `/api/app/{memories,channels}/batch/hard`，仅提交当页选中并确认的记录。恢复不会重建原有关系。

## 会话投递

会话输入框默认「直接发送」（`kind=chat, priority=urgent`），选择「后台执行」则以 `normal` 投递本条消息。两种方式均绑定已订阅会话的 `workspace_key`、`session_id`，携带 `submission_id`、`content`、可选 `resources` 和 `request_options`。WebUI 不向 Event 提交工作区路径或服务身份。

收到 `event_id` 只表示入队。WebUI 优先通过 `user.message.payload.submission_id` 关联任务；未收到时短暂查询事件详情，取得任务 ID 后停止，回复仍由 WebSocket 推送。投递失败恢复草稿；结果未知时仅在用户明确重试后使用原 ID 和原参数重发。动态页面只展示聊天投递和处理记录，登录工作区与事件匹配时可以跳回会话，正文从 Agent 读取。

## Agent JSON-RPC

会话方法由 `apps/agent/src/agent_app/transport/protocol/methods.py` 提供。浏览器通过同源 `/api/unified/agent/rpc` WebSocket 调用 JSON-RPC 2.0。

| 操作 | 方法 | 行为 |
| --- | --- | --- |
| 会话列表、新建、状态 | `session.list` / `session.create` / `session.get` | 传服务端 `workspace_path`，会话使用稳定 session ID；WebUI 新建传 `load_runtime: false`，首次提交再加载 Agent。新建可传 `channel_id`，摘要及状态返回 `channel_id` 和 `channel_locked` |
| 会话主题 | `session.set_channel` | 传 `workspace_path`、`session_id` 和 `channel_id`（活跃主题 UUID；显式 `null` 恢复个人频道），成功返回 `{channel_id}`。Agent 持久化并在后续召回和写入时解析；任务执行中及主动事件会话不可换绑。不会搬移历史消息、旧记忆或把频道参数传给 Event |
| 按主题浏览 | `GET /api/unified/memories/detail?section=topics&page=1` | 复用记忆页分页目录，按当前工作区会话摘要关联 Channel ID；未分类表示无显式选择，失效主题单独显示。选择主题不会触发消息发送 |
| 新建时后台整理人格 | `session.consolidate_persona` | 现有新建动作在允许离开后传旧工作区和 session ID；不等待结果，不关闭旧会话，失败不阻断新聊天 |
| AI 会话标题 | `session.generate_title` | 传 workspace_path、session_id；从首条已保存的用户消息生成并保存标题，返回 title，失败时为 null。列表同时提供 title、created_at、updated_at |
| 订阅 | `session.subscribe` | 传状态返回的 workspace_key 与 session_id |
| 恢复历史 | `session.get_history` | 每页最多 500，使用 after_sequence 游标；先订阅并缓存通知，再加载历史 |
| 引导 | `session.steer` | 当前 task_id、prompt 与 submission_id；accepted 表示已接收，user.correction 表示已应用，其 payload.submission_id 对应原提交。按标识核对相同文本和断线恢复，旧事件无标识时按文本兼容。已结束或正在取消时恢复草稿，不自动创建新任务 |
| 排队 | 本页队列 + `POST /api/unified/events` | 执行或等待确认时 Enter 入队；前一任务结束且历史同步成功后依次提交。停止、发送失败或未知结果暂停队列；编辑、删除与继续由用户操作 |
| 取消 | `session.cancel` | 逐个取消当前会话的 active_task_ids，等待 finished 通知更新状态 |
| 实时更新 | `runtime.update` 通知 | 支持 user、assistant text/thinking、tool started/completed、task error/finished；未知类型忽略 |

完整消息替代同一步 delta；按持久化 sequence 去重，迟到 delta 不覆盖完整文本。断线自动重连并恢复历史，显式重试复用原 submission_id。Backend 在来源、工作区和会话内校验提交标识与请求指纹；Agent 重启不保证恰好一次执行，用户需先核对历史。当前支持文本和图片：图片经同源 `POST /api/unified/agent/resources` 上传，历史图片按 Gateway 资源路由读取，提交/引导携带 resources；详细契约见 [图片输入计划](spec/2026-10-24-chat-image-input/plan.md)。浏览器朗读不是语音输入；目前没有语音输入或通用文件对话上传入口。

会话删除使用 `session.delete`，参数为 `workspace_path` 和 `session_id`。返回 `discarded`、`busy` 或 `not_found`；仅在成功或已不存在时移除前端列表项。服务拒绝执行中或正在加载/卸载的会话，空闲会话先停止运行时再软删除。
