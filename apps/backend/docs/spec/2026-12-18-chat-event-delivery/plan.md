# Backend 聊天事件投递 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task.

**Goal:** `POST /events` 接收 WebUI 聊天，支持优先投递和幂等重试，聊天历史只归 Agent。

**Architecture:** 沿用 Event API/RPC、PostgreSQL、JetStream 和现有 Agent 回调。选择只存投递记录而非复制完整历史；聊天在入队前登记标识和指纹，完整载荷只为投递暂存在 JetStream。

**Tech Stack:** Go、protobuf、GORM、PostgreSQL、NATS JetStream。

**Spec:** [Agent 投递约定](../../../../agent/docs/spec/2026-12-18-chat-event-delivery/plan.md)。

## Global Constraints

保持未指定 kind 的上报、普通观测事件的跨来源查询和现有 HTTP 路由兼容。用户控制由 Service Manage 提供权限依据。禁止向浏览器或队列传递内部凭据。

## Review Focus

- 服务凭据或非 WebUI 来源不能提交聊天；关闭用户控制的目标不接收聊天。
- 支持只上传图片，保留请求选项的缺省值和显式 false 的区别。
- 并发重试返回同一 ID，改变内容则冲突，未获发布确认时允许以同一提交补投。
- PostgreSQL 和查询不保留聊天载荷、模型回复或自由格式的错误详情；其他来源无权读聊天记录。
- 普通消费者阻塞不影响紧急投递，内存接收与 Agent 写入会话分开，迟到的回调不能覆盖终态。

### Task 1: 投递契约与权限

**Files:** `services/event/rpc/event.proto`、`internal/envelope/event.go`、`internal/logic/reporteventlogic.go`、`services/servicemanage/rpc/servicemanage.proto`、`internal/logic/resolveeventtargetlogic.go` 及对应生成文件和测试。

**Interfaces:** `ReportEventRequest`、`IncomingEvent` 和 `ResolveEventTargetResponse`。`kind=chat` 默认 urgent，普通观测默认 normal。

- [x] 先跑 `TestEventContract`、`TestEventWriteHTTP` 和 `TestResolveEventTarget`，验证新字段及权限缺失。
- [x] 扩展协议、校验来源/工作区/输入并验证 HTTP 到队列的消息格式。

### Task 2: 幂等登记与存储边界

**Files:** `migrations/00003_event_chat.sql`、`init.sh`、`services/event/rpc/internal/{model,logic}`、`services/event/api/internal/handler/response.go` 及对应测试。

**Interfaces:** 使用 Task 1 的协议；`(service_id, workspace_key, session_id, submission_id)` 唯一；按来源过滤聊天查询。

- [x] 测试重复提交、冲突、发布失败、查询隔离和回调脱敏。
- [x] 登记事件后以 event_id 发布，发布确认后记录入队时间；复用原有观察事件写入与回调机制。

### Task 3: 独立消费与投递确认

**Files:** `services/event/rpc/internal/{config,svc,consumer}`、`etc/event.yaml`、`consumer_test.go`、`API.md`、`RPC.md`。

**Interfaces:** 同一 Stream 下的两个独立持久消费者，聊天按 Task 2 的登记记录投递。

- [x] 用内嵌 JetStream 和本地 HTTP Agent 验证优先消费、投递确认、失败重试和去重。
- [x] RPC 测试按实际模块分布到 `internal/logic`、`internal/consumer`、`internal/model`、`internal/server`、`internal/svc` 和协议包，跨包夹具放在各服务的 `internal/testutil`。
- [x] 在仓库根目录跑 `go -C apps/backend test ./services/event/... ./services/servicemanage/rpc/...`，再跑 `make test-backend`、`go -C apps/backend build ./...`、`git diff --check`，预期全绿。
