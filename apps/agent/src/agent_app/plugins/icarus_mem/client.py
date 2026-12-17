"""Async HTTP client for Icarus-mem."""

from collections.abc import Sequence
import json
from typing import Any, Literal
from uuid import UUID

import httpx


RecallMode = Literal["bootstrap", "turn"]


class IcarusMemReadError(ValueError):
    """The service failed a read or returned an invalid response."""


class QueryEmbeddingError(IcarusMemReadError):
    """The service could not generate the query embedding."""


def _items(data: dict) -> list[dict[str, Any]]:
    items = data.get("items")
    if not isinstance(items, list) or any(not isinstance(item, dict) for item in items):
        raise IcarusMemReadError("Invalid memory items") # 不合法的记忆条目items
    return items


class IcarusMemClient:
    def __init__(self, http: httpx.AsyncClient, *, owns_http: bool = True) -> None:
        self._owns_http = owns_http
        self._http = http

    async def aclose(self) -> None:
        if self._owns_http:
            await self._http.aclose()

    async def _read(self, method: str, path: str, **kwargs) -> dict:
        response = await self._http.request(method, "/api/app/" + path, **kwargs)
        try:
            envelope = response.json()
        except ValueError as exc:
            raise IcarusMemReadError("Invalid response") from exc
        if not isinstance(envelope, dict):
            raise IcarusMemReadError("Invalid response")
        error = envelope.get("error")
        if (envelope.get("code") in (900002, 900003)
                and isinstance(error, dict) and error.get("stage") == "embedding"):
            raise QueryEmbeddingError("Query embedding unavailable")
        data = envelope.get("data")
        code = envelope.get("code")
        if not response.is_success or type(code) is not int or code != 0 or not isinstance(data, dict):
            raise IcarusMemReadError("Memory read failed")
        return data

    async def shallow_recall(self, channel_id: UUID, query: str, *, mode: RecallMode) -> list[dict[str, Any]]:
        """Request direct matches only, including in turn mode where the service defaults to one hop."""
        channel = str(channel_id)
        data = await self._read(
            "POST", "memories/recall/shallow",
            json={"channel_id": channel, "query": query, "mode": mode, "expand_hops": 0},
        )
        if data.get("channel_id") != channel or data.get("mode") != mode:
            raise IcarusMemReadError("Icarus-mem shallow response does not match the request scope")
        return _items(data)

    async def search(
        self, channel_id: UUID, query: str, *, top_k: int, kinds: Sequence[str] | None = None,
        mode: Literal["hybrid", "keyword"] = "hybrid",
    ) -> list[dict]:
        body: dict = {"query": query, "channel_id": str(channel_id), "mode": mode, "top_k": top_k}
        if kinds:
            body["kinds"] = kinds
        return _items(await self._read("POST", "memories/search", json=body))

    async def batch_get(self, ids: list[str], *, archived: bool = False) -> list[dict]:
        return _items(await self._read("POST", "memories/batch-get", json={
            "ids": ids, "include_archived": archived, "include_links": True,
        }))

    async def search_evolution(self, memory_id: str) -> dict:
        data = await self._read(
            "POST", "memories/search/evolution", json={"memory_id": memory_id},
        )
        if (data.get("root_id") != memory_id or not isinstance(data.get("nodes"), list)
                or not isinstance(data.get("edges"), list)):
            raise IcarusMemReadError("Invalid evolution response")
        return data

    async def search_links(self, anchor_id: str) -> dict:
        data = await self._read(
            "POST", "memories/search/links",
            json={
                "anchor_kind": "memory", "anchor_id": anchor_id,
                "categories": ["related", "identity", "attribute", "evolution"],
            },
        )
        if (data.get("anchor_kind") != "memory" or data.get("anchor_id") != anchor_id
                or not isinstance(data.get("neighbors"), list)
                or not isinstance(data.get("edges"), list)):
            raise IcarusMemReadError("Invalid link search response")
        return data

    async def knowledge_content(self, memory_id: str) -> str:
        data = await self._read("GET", f"knowledge/{memory_id}/content")
        if data.get("memory_id") != memory_id or not isinstance(data.get("content"), str):
            raise IcarusMemReadError("Invalid knowledge content")
        return data["content"]

    async def report_usage(self, memory_ids: list[str]) -> list[dict[str, Any]]:
        """Report one batch once and verify every requested ID is acknowledged."""

        data = await self._read("POST", "memories/usage", json={"memory_ids": memory_ids})
        rows = _items(data)
        received = [row.get("memory_id") for row in rows]
        if len(received) != len(set(memory_ids)) or set(received) != set(memory_ids):
            raise IcarusMemReadError("Memory usage receipt does not match the request")
        return rows

    async def write(self, method: str, path: str, body: dict, *, files: dict | None = None) -> dict:
        # A non-2xx response can still confirm a database commit. Never replay a write.
        url = "/api/app/" + path
        try:
            if files:
                response = await self._http.post(url, data={"metadata": json.dumps(body)}, files=files)
            else:
                response = await self._http.request(method, url, json=body)
            envelope = response.json()
            if isinstance(envelope, dict) and (response.is_success or envelope.get("code")):
                return envelope
        except (httpx.HTTPError, ValueError):
            pass
        return {}
