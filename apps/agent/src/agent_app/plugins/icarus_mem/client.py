"""Async HTTP client for Icarus-mem."""

from typing import Any, Literal
from uuid import UUID

import httpx


RecallMode = Literal["bootstrap", "turn"]


class IcarusMemReadError(ValueError):
    """The service failed the recall or returned an invalid response."""


class IcarusMemClient:
    def __init__(self, http: httpx.AsyncClient) -> None:
        self._http = http

    async def aclose(self) -> None:
        await self._http.aclose()

    async def shallow_recall(self, channel_id: UUID, query: str, *, mode: RecallMode) -> list[dict[str, Any]]:
        """Request direct matches only, including in turn mode where the service defaults to one hop."""
        channel = str(channel_id)
        response = await self._http.post(
            "/api/app/memories/recall/shallow",
            json={"channel_id": channel, "query": query, "mode": mode, "expand_hops": 0},
        )
        response.raise_for_status() # 状态码非2xx就抛异常
        envelope = response.json()
        if not isinstance(envelope, dict) or envelope.get("code") != 0:
            raise IcarusMemReadError("Icarus-mem shallow recall failed")
        data = envelope.get("data")
        if not isinstance(data, dict) or data.get("channel_id") != channel or data.get("mode") != mode:
            raise IcarusMemReadError("Icarus-mem shallow response does not match the request scope")
        items = data.get("items")
        if not isinstance(items, list) or any(not isinstance(item, dict) for item in items):
            raise IcarusMemReadError("Icarus-mem shallow response has invalid items")
        return items
