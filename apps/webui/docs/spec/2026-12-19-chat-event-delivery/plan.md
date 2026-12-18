# WebUI 聊天事件投递

**目标**：用同一个输入框发送聊天和后台委托。既有会话、附件、联网、引导和停止交互不变。只通过 Event 接受新消息，不用 RPC 重发。

**契约**：[Backend Event](../../../../backend/API.md) · [Agent 会话](../../../../agent/docs/spec/2026-12-18-chat-event-delivery/plan.md)。

## 输入框

沿用现有 IcarusDswInter 和中文系统字体、白色底 `#ffffff`、文字 `#0f1115`、辅助文字 `#61666b` 和玫瑰色 `#a45b70`、选中底色 `#f9edf1`；用现有主题变量响应暗色。左侧仍是联网和主题，右侧紧靠发送箭头提供本条消息的优先级，窄屏允许换行。独立的「发送指令」表单移除，动态保留状态查询和审批。

## 任务

- [ ] 在 `test/packages/chat_app/` 中使用真实的 HTTP POST / GET 形状替换会话提交模拟，覆盖入队、回报乱序、重试和排队。
- [ ] `apps/shell` 提供同源请求；`packages/chat-app` 先订阅，再以 `workspace_key`、`session_id`、`submission_id` 提交 `kind=chat`。`urgent` 默认直接发送，`normal` 后台执行。仅 `user.message` 或该事件的任务回报能将事件关联到任务；不把队列确认当作任务创建。
- [ ] `server/events.mjs` 校验和转发聊天参数；动态页在没有正文时展示投递记录。验证重试、会话恢复、图片、停止和权限。
- [ ] 运行 WebUI 检查、浏览器测试、生产构建和临时环境三端联调；确认消息从事件进入 Agent 且只回复一次。
