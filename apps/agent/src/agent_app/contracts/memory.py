"""Trusted Session bindings for the application memory plugin."""

from collections.abc import Awaitable, Callable
from dataclasses import dataclass
from uuid import UUID

from icarus.core.identity import SessionIdentity


@dataclass(frozen=True)
class MemoryChannelBinding:
    channel_id: UUID
    # 只控制自动召回。关闭后主动搜索、按引用读取和显式写入仍然可用。
    auto_recall_enabled: bool = True


# icarus_mem插件用它来声明所需的函数, 并不实现
MemoryBindingResolver = Callable[[SessionIdentity], Awaitable[MemoryChannelBinding | None]]
