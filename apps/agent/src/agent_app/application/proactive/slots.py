"""Reserve capacity for interactive events."""

import asyncio
from collections.abc import AsyncIterator
from contextlib import asynccontextmanager

from .models import EventPriority


class ConcurrencySlots:
    def __init__(self, max_concurrency: int = 4, reserved_urgent_slots: int = 1) -> None:
        if not 0 <= reserved_urgent_slots < max_concurrency:
            raise ValueError("reserved_urgent_slots must be below positive max_concurrency")
        self._total = asyncio.Semaphore(max_concurrency)
        self._normal = asyncio.Semaphore(max_concurrency - reserved_urgent_slots)

    @asynccontextmanager
    async def acquire(self, priority: EventPriority) -> AsyncIterator[None]:
        if priority == "normal":
            async with self._normal, self._total:
                yield
        else:
            async with self._total:
                yield
