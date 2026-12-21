"""Trusted Session bindings and turn facts for the application memory plugin."""

import asyncio
from collections.abc import Awaitable, Callable
from dataclasses import dataclass, field
from typing import Protocol
from uuid import UUID

from icarus.core.identity import SessionIdentity
from icarus.core.models.messages import Message


@dataclass(frozen=True)
class MemoryChannelBinding:
    channel_id: UUID
    # 只控制自动召回。关闭后主动搜索、按引用读取和显式写入仍然可用。
    auto_recall_enabled: bool = True
    auto_extract_enabled: bool = True


# icarus_mem插件用它来声明所需的函数, 并不实现
MemoryBindingResolver = Callable[[SessionIdentity], Awaitable[MemoryChannelBinding | None]]


class MemoryTurnObserver(Protocol):
    """Session 运行侧接收记忆插件已经发生的交付事实；必须同步、非阻塞。"""

    def begin_turn(
        self,
        *,
        task_id: str,
        input_event_id: str,
        prompt: str,
        channel_id: UUID,
    ) -> None:
        ...

    def record_delivery(
        self,
        *,
        task_id: str,
        event_id: str,
        channel_id: UUID,
        content: str,
        memory_ids: tuple[str, ...],
    ) -> None:
        ...

    def record_tool_scope(
        self,
        *,
        task_id: str,
        channel_id: UUID,
        memory_ids: tuple[str, ...],
    ) -> None:
        ...


@dataclass(frozen=True)
class MemoryEvidence:
    """Freeze the original turn facts a background extraction fork may quote."""

    task_id: str
    channel_id: UUID
    # (事件 ID, 原文)；包含用户原话和真正应用的纠正。
    inputs: tuple[tuple[str, str], ...]
    # 本轮实际进入主模型请求的工具消息，已排除记忆查读和工具目录。
    messages: tuple[Message, ...]


@dataclass
class MemoryForkSession:
    """One extraction fork's evidence plus its write gate; no cross-process ledger."""

    evidence: MemoryEvidence
    write_lock: asyncio.Lock = field(default_factory=asyncio.Lock, repr=False)
    write_attempts: set[str] = field(default_factory=set, repr=False)
    writes_closed: bool = False
    aborted: bool = False
