"""Resolve the trusted Session scope before automatic recall."""

from typing import Any

from agent_app.contracts.memory import MemoryBindingResolver
from icarus.core.identity import SessionIdentity

from .client import IcarusMemClient, RecallMode


# `turn`按需浅召回, 判定依据
_CONTINUATIONS = {"继续", "继续吧", "接着做", "接着做吧", "接着", "继续做"}


def recall_mode(prompt: str, *, has_history: bool, has_materials: bool) -> RecallMode | None:
    if not has_history:
        return "bootstrap"
    if not has_materials and prompt.strip().rstrip("。．.!！?？") in _CONTINUATIONS:
        return None
    return "turn"


async def recall_for_session(
    client: IcarusMemClient,
    *,
    identity: SessionIdentity,
    resolve_binding: MemoryBindingResolver,
    query: str,
    mode: RecallMode,
) -> list[dict[str, Any]] | None:
    """Run a single shallow query, or return None when automatic recall is skipped."""
    binding = await resolve_binding(identity)
    if binding is None or not binding.auto_recall_enabled:
        return None
    return await client.shallow_recall(binding.channel_id, query, mode=mode)
