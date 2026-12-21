# 按主题浏览 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement task by task.

**Goal:** 侧栏浏览当前工作区主题和会话，输入框选择或清空主题。

**Architecture:** Shell 提供既有主题请求，ChatApp 管理对话弹窗，使用已有 WebSocket 会话连接保存归属。主题管理仍归记忆页。

**Tech Stack:** TypeScript、React、Playwright。

**Spec:** [会话主题](../../../../../spec/2026-12-19-chat-channels.md)。

## Global Constraints
- 遵循原会话切换和草稿保护，主题不放进 Event 消息。验证后仅更新试用版 Agent、WebUI。

## Review Focus
- 区分未分类、主动事件、不可用主题和加载错误。多页列表、切换工作区和网络失败不误改归属。
- 沿用 Inter、白色 #fff、墨色 #0f1115、灰色 #61666b、浅灰 #f1f3f5、玫红 #a45b70 和深色变量。复用搜索弹窗，左对齐层级列表（主题名 → 会话），不用卡片或第二套导航。

### Task 1: 聊天工作区主题入口
**Files:** `apps/shell/src/{App,GlobalPanel}.tsx`、`packages/chat-app/src/{ChatApp,DswComposer,ChatTopics}.tsx`、`useChatSession.ts`、`packages/ui/src/gateway.ts`、`test/packages/chat_app/test_chat_topics.py`。
- [x] 先用浏览器验证两个入口，断言 `session.create` 带预选 `channel_id`，换绑用 `session.set_channel`，检查旧版占位失败。
- [x] 接入浏览与选择，走既有 `memories/detail?section=topics` 和 Agent RPC，测试桌面、窄屏、失效频道；执行类型、构建、浏览器检查，再验证试用版。
