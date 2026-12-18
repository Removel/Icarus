# WebUI 与仓库接口映射

WebUI 通过同源 `/api/unified` 接入新版后端。Vite 与生产 Node 共用代理，WebUI 本地会话通过 HttpOnly Cookie 鉴权，服务凭据只由服务端注入。配置见 [部署说明](deployment.md)。

| 工作区 | 浏览器接口 | 上游 |
| --- | --- | --- |
| 服务状态与管理 | `GET/POST /api/unified/services`、`GET/PATCH/DELETE /api/unified/services/:id`、`POST /api/unified/services/:id/keys/reset` | Service Manage 服务注册、查询、更新、移除和凭据重置，签发的凭据只在本次操作结果中显示 |
| 动态 | `GET /api/unified/events`、`GET /api/unified/events/:id` | Event 查询接口，按来源服务、投递状态或处理状态筛选 |
| 发送指令 | `POST /api/unified/events` | Event `POST /events`，由 WebUI 设置 sender，返回事件 ID 表示队列已确认 |
| 审批 | `POST /api/unified/events/:id/approval` | 核对事件的等待审批状态和请求 ID，再转发 `/proxy/{agent}/events/approval` |
| 会话与图片 | `/api/unified/agent/rpc`、`/api/unified/agent/resources` | Service Manage `/proxy/{agent}/rpc` 与 `/proxy/{agent}/resources` |
| 记忆 | `/api/unified/memories`、`/search`、`/detail`、`/write`、`/knowledge`（记忆前缀下） | Service Manage `/proxy/{mem}` 下的 icarus-mem `/api/domain` 和 `/api/app` |

记忆侧栏从 `/api/domain/memories` 与 `/api/app/memories/batch-get` 读取内容分类和归档。人物使用 `entity_type=person`，事物显示其他实体，属性在所属实体详情里展示。时间线按可解析的事件发生时间降序浏览，无可解析时间的事件排在末尾。主题列表读取 `/api/domain/channels`，从主题进入图谱时查询 `membership` 关系。主题写入使用 `POST /api/app/channels` 及 `PATCH/DELETE /api/app/channels/:id`，删除主题会解除关联并保留记忆。写入开关和模型依赖见部署说明。旧记忆、人物和知识书签分别跳转到新版记忆的全部、人物和知识视图。

回收站从 `/api/domain/memories` 和 `/api/domain/channels` 读取 `deleted` 记录。恢复通过对应资源的 `PATCH` 将状态改为 `active`。永久删除使用 `/api/app/{memories,channels}/:id/hard` 或 `/api/app/{memories,channels}/batch/hard`，仅提交当页选中并确认的记录。恢复不会重建原有关系。

Event 的入队、投递和处理状态各自展示，详情会自动读取服务回报。服务详情可打开按该服务过滤的活动记录。平台安装与账户连接需要后端提供专用接口。Agent 的 Event 入口使用固定工作区，Event 上报暂缺目标会话、图片、搜索选项及提交幂等 ID。指定会话内的对话、引导、停止和历史仍使用新版 Agent 代理上的 JSON-RPC。

## Agent JSON-RPC

会话方法由 `apps/agent/src/agent_app/transport/protocol/methods.py` 提供。浏览器通过同源 `/api/unified/agent/rpc` WebSocket 调用 JSON-RPC 2.0。

| 操作 | 方法 | 行为 |
| --- | --- | --- |
| 会话列表、新建、状态 | `session.list` / `session.create` / `session.get` | 传服务端 `workspace_path`，会话使用稳定 session ID；WebUI 新建传 `load_runtime: false`，首次提交再加载 Agent |
| 新建时后台整理人格 | `session.consolidate_persona` | 现有新建动作在允许离开后传旧工作区和 session ID；不等待结果，不关闭旧会话，失败不阻断新聊天 |
| AI 会话标题 | `session.generate_title` | 传 workspace_path、session_id；从首条已保存的用户消息生成并保存标题，返回 title，失败时为 null。列表同时提供 title、created_at、updated_at |
| 订阅 | `session.subscribe` | 传状态返回的 workspace_key 与 session_id |
| 恢复历史 | `session.get_history` | 每页最多 500，使用 after_sequence 游标；先订阅并缓存通知，再加载历史 |
| 提交 | `session.submit` | 文本 prompt 与 submission_id；明确失败保留草稿，未知结果不自动重发 |
| 引导 | `session.steer` | 当前 task_id、prompt 与 submission_id；accepted 表示已接收，user.correction 表示已应用，其 payload.submission_id 对应原提交。按标识核对相同文本和断线恢复，旧事件无标识时按文本兼容。已结束或正在取消时恢复草稿，不自动创建新任务 |
| 排队 | 本页队列 + `session.submit` | 执行或等待确认时 Enter 入队；前一任务结束且历史同步成功后依次提交。停止、发送失败或未知结果暂停队列；编辑、删除与继续由用户操作 |
| 取消 | `session.cancel` | 逐个取消当前会话的 active_task_ids，等待 finished 通知更新状态 |
| 实时更新 | `runtime.update` 通知 | 支持 user、assistant text/thinking、tool started/completed、task error/finished；未知类型忽略 |

完整消息替代同一步 delta；按持久化 sequence 去重，迟到 delta 不覆盖完整文本。断线自动重连并恢复历史，显式重试复用原 submission_id。Gateway 重启后提交幂等记录不保证保留，用户需先核对历史。当前支持文本和图片：图片经同源 `POST /api/unified/agent/resources` 上传，历史图片按 Gateway 资源路由读取，提交/引导携带 resources；详细契约见 [图片输入计划](spec/2026-10-24-chat-image-input/plan.md)。浏览器朗读不是语音输入；目前没有语音输入或通用文件对话上传入口。

会话删除使用 `session.delete`，参数为 `workspace_path` 和 `session_id`。返回 `discarded`、`busy` 或 `not_found`；仅在成功或已不存在时移除前端列表项。服务拒绝执行中或正在加载/卸载的会话，空闲会话先停止运行时再软删除。
