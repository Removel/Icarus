"""Resolve the trusted Session channel and fetch records for the memory tools."""

from dataclasses import dataclass
from uuid import UUID

from agent_app.contracts.memory import MemoryBindingResolver
from icarus.core.identity import SessionIdentity

from .client import IcarusMemClient, IcarusMemReadError


class MemoryDenied(ValueError):
    """A safe reason that can be shown to the model."""


def split_ref(ref: str, *, link: bool = False) -> tuple[str, str]:
    kind, _, value = ref.partition(":")
    kinds = ("link",) if link else ("rule", "event", "entity", "knowledge")
    parsed = UUID(value)
    if kind not in kinds or not parsed.int or str(parsed) != value:
        raise ValueError("Invalid memory reference")
    return kind, value


@dataclass
class Access:
    identity: SessionIdentity
    resolve: MemoryBindingResolver
    client: IcarusMemClient
    channel_id: UUID | None = None

    async def check(self) -> UUID:
        try:
            binding = await self.resolve(self.identity)
            if binding is None:
                raise MemoryDenied("session_unbound")
            if self.channel_id is not None and self.channel_id != binding.channel_id:
                raise MemoryDenied("channel_changed")
        except MemoryDenied:
            raise
        except Exception as exc:
            raise MemoryDenied("binding_unavailable") from exc
        self.channel_id = binding.channel_id
        return binding.channel_id

    async def records(self, refs: tuple[str, ...], *, archived: bool = False) -> list[dict]:
        targets = [split_ref(ref) for ref in refs]
        ids = [value for _, value in targets]
        if len(set(ids)) != len(ids) or not 1 <= len(ids) <= 100:
            raise ValueError("Invalid target list")
        rows = await self.client.batch_get(ids, archived=archived)
        if len(rows) != len(ids):
            raise IcarusMemReadError("Invalid memory items")
        return rows
