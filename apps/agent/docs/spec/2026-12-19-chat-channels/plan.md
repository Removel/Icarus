# 会话记忆频道 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement task by task.

**Goal:** 普通聊天可以加入或离开记忆频道，跨重启保留选择。

**Architecture:** SessionStore 与会话一起保存显式频道，`ChannelBindings` 向现有记忆插件提供动态绑定，不修改 ReAct 或事件投递。

**Tech Stack:** Python、SQLite、SQLAlchemy、JSON-RPC。

**Spec:** [会话主题](../../../../../spec/2026-12-19-chat-channels.md)。

## Global Constraints
- 旧会话无记录时走原路径；工作区与会话联合标识。仅更新自己的应用和共享协议，不提交 Git。

## Review Focus
- 口令、内部个人频道名不出现在聊天目录；失效的频道不回退个人。
- 换绑不能篡改运行中任务或主动事件；重启后已有历史不变。

### Task 1: 归属持久化和 RPC
**Files:** `application/repositories/session_{entities,store}.py`、`application/models/status.py`、`application/controllers/session_api.py`、`application/services/channel_bindings.py`、`transport/{main,protocol/methods,protocol/responses}.py`、共享 `packages/gateway_protocol/models.py` 和镜像测试。
- [x] 用 `test_channel_bindings.py`、`test_session_store.py`、`test_methods.py` 验证新建、换绑、清空、错误、隔离和恢复，先观察失败。
- [x] `session.create(channel_id?)` 与 `session.set_channel(workspace_path, session_id, channel_id)` 校验并持久化。列表、状态暴露 `channel_id` 和路由只读标识。确认 `assert (await bindings(identity)).channel_id == selected`，运行 Agent 回归。
