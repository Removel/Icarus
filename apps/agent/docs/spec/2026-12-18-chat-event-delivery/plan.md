# Agent 聊天事件投递 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让受信 Backend 投递的聊天消息进入指定的已有用户会话，保留图片、请求选项和个人记忆。

**Architecture:** `POST /events` 负责校验投递，`ProactiveOrchestrator` 按用途路由、按优先级分配资源，`TeamCoordinator` 调用原有 `SessionApi.submit`。回复走会话流，Backend 只接收任务关联和状态。

**Tech Stack:** Python 3.11+、FastAPI、Pydantic、asyncio、pytest。

**Spec:** 本文「投递约定」。

## Global Constraints

只修改 `apps/agent`；保留原有 RPC 和外部事件行为。应用层不依赖传输模型。复用现有会话、权限、回调及并发机制。

## 投递约定

- 省略 `kind` 等同于 `observation`。`urgent` 只影响调度，不授予会话访问权。观测事件不可通过新增字段指定会话。
- `kind=chat` 仅接受 Backend 确认的 `source=webui`、`identity_type=user`。`workspace_key` 匹配 Agent 配置的工作区；`session_id`、`submission_id` 必填。请求使用 `content`、可选 `resources` 和 `request_options`，允许仅图片。Backend 负责上报者授权；Agent 不根据 sender、user_id 或 metadata 选择个人记忆。
- `accepted` 表示已登记，不代表会话已受理。会话不存在或属于当前已知的观测事件时，回报失败，不新建会话。
- 受理任务后回报 `in_progress` 和 `event_id/session_id/task_id`，结束时回报 `completed` 与 `replied` 或 `failed`。回调不复制聊天正文。运行中去重及回调重试沿用进程内状态，不承诺跨进程可靠投递。
- WebUI 的直接发送使用 `priority=urgent`，`normal` 的聊天仍按指定会话执行。现有 WebSocket 的 `user.message.payload.submission_id` 与客户端提交标识一致，消息正文和图片通过会话流及历史读取。

## Review Focus

- 非用户投递、工作区不符及观测事件夹带聊天字段须被拒绝。
- 只有图片的输入应保留资源，无文本和图片则拒绝。
- 同文不同提交不能误合并，重复提交不应等待已结束的任务。
- JSON 回复不触发外发审批、写回或二次回复。
- 失败或取消不得报告成功；进度回调不得覆盖终态。

---

### Task 1: 聊天投递与会话标识

**Files:** `apps/agent/src/agent_app/` 下的 `transport/events.py`、`application/proactive/{models,state}.py`、`application/services/channel_bindings.py`、`application/controllers/session_api.py`；测试位于 `apps/agent/test/agent_app/` 下的 `transport/test_events.py`、`application/test_channel_bindings.py`、`application/test_agent_runtime.py`。

**Interfaces:** `Delivery` → `IncomingEvent(kind, session_id, submission_id, resources, request_options)`；`ActiveRunRecord.kind`；`user.message.payload.submission_id`。

- [x] 用 ASGI 验证可信聊天投递、图片、选项和拒绝路径；检查原用户频道与历史中的提交标识。先运行对应测试确认失败。
- [x] 复用 `ResourceRef` 和现有请求校验，保留原始用户提交标识；频道解析忽略聊天调度记录。
- [x] 运行 `apps/agent/.venv/bin/python -m pytest -q apps/agent/test/agent_app/{transport/test_events,application/test_channel_bindings,application/test_agent_runtime}.py`，全部通过。

### Task 2: 路由、执行和回报

**Files:** `apps/agent/src/agent_app/application/proactive/{orchestrator,coordinator,state}.py`；`apps/agent/test/agent_app/application/proactive/{conftest,test_orchestrator,test_proactive_state}.py`。

**Interfaces:** 用 Task 1 的 `IncomingEvent` 调用 `SessionFacade.submit`，通过现有 `CallbackRetryQueue` 发送 `EventResult`。

- [x] 先验证指定会话、JSON 回复、失败、重投和回报顺序在现有调度下不满足约定。
- [x] 聊天绕过分类和外部结果解析，使用真实提交 ID 而非正文关联，保留按优先级分配并发。进度回调独立于 `complete_run`。
- [x] 运行 `apps/agent/.venv/bin/python -m pytest -q apps/agent/test/agent_app/application/proactive`，再跑 `make test-agent` 和 `git diff --check`，预期全部通过。
