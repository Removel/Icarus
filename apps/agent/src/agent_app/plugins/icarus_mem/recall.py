"""Resolve the trusted Session scope before automatic recall."""

from typing import Any

from agent_app.contracts.memory import MemoryBindingResolver
from icarus.core.identity import SessionIdentity

from .client import IcarusMemClient


async def recall_bootstrap(
    client: IcarusMemClient,
    *,
    identity: SessionIdentity,
    resolve_binding: MemoryBindingResolver,
    query: str,
) -> list[dict[str, Any]] | None:
    """Return the recalled rows, or None if this Session cannot recall."""
    binding = await resolve_binding(identity)
    if binding is None or not binding.can_recall:
        return None
    return await client.bootstrap_recall(binding.channel_id, query)
