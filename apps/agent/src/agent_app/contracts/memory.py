"""Trusted Session bindings for the application memory plugin."""

from collections.abc import Awaitable, Callable
from dataclasses import dataclass
from uuid import UUID

from icarus.core.identity import SessionIdentity


@dataclass(frozen=True)
class MemoryChannelBinding:
    channel_id: UUID
    can_recall: bool


# icarus_mem插件用它来声明所需的函数, 并不实现
MemoryBindingResolver = Callable[[SessionIdentity], Awaitable[MemoryChannelBinding | None]]
