"""Resolve the trusted Session channel before exposing or changing records."""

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


def _belongs_to(row: dict, kind: str, value: str, channel: str, archived: bool) -> bool:
    memory, detail, links = row.get("memory"), row.get("detail"), row.get("links")
    if not isinstance(memory, dict) or not isinstance(detail, dict) or not isinstance(links, list):
        return False
    if memory.get("id") != value or detail.get("memory_id") != value or memory.get("kind") != kind:
        return False
    if memory.get("status") not in (("active", "archived") if archived else ("active",)):
        return False
    membership = {
        "category": "membership", "status": "active", "from_kind": "memory",
        "from_ref": value, "to_kind": "channel", "to_ref": channel,
    }
    return any(isinstance(edge, dict) and membership.items() <= edge.items() for edge in links)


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
            raise MemoryDenied("scope_unverified") from exc
        self.channel_id = binding.channel_id
        return binding.channel_id

    async def records(self, refs: tuple[str, ...], *, archived: bool = False) -> list[dict]:
        targets = [split_ref(ref) for ref in refs]
        ids = [value for _, value in targets]
        if len(set(ids)) != len(ids) or not 1 <= len(ids) <= 100:
            raise ValueError("Invalid target list")
        channel = str(await self.check())
        try:
            rows = await self.client.batch_get(ids, archived=archived)
        except IcarusMemReadError as exc:
            raise MemoryDenied("scope_unverified") from exc
        if len(rows) != len(ids):
            raise MemoryDenied("scope_unverified")
        for (kind, value), row in zip(targets, rows):
            if not _belongs_to(row, kind, value, channel, archived):
                raise MemoryDenied("scope_unverified")
        return rows
