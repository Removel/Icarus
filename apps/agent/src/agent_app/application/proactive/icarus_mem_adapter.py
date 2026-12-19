"""HTTP implementation of the icarus-mem Channel and memory port."""

from collections.abc import Sequence
from typing import Any
from uuid import UUID

import httpx

from .errors import IcarusMemError
from .models import ChannelInfo, MemoryConclusion, MemorySnippet, MemoryWriteResult, RecallMode


def _channel(data: dict[str, Any]) -> ChannelInfo:
    return ChannelInfo(data["id"], data["name"], data["description"], data["status"])


def _content(detail: dict[str, Any]) -> str | None:
    for field in ("content", "description", "name", "attr_key"):
        value = detail.get(field)
        if isinstance(value, str) and value:
            return value
    return None


class IcarusMemHttpAdapter:
    def __init__(
        self, base_url: str = "http://127.0.0.1:8081", *,
        client: httpx.AsyncClient | None = None, transport: httpx.AsyncBaseTransport | None = None,
    ) -> None:
        if client is not None and transport is not None:
            raise ValueError("Specify either client or transport")
        self._base_url = base_url.rstrip("/")
        self._client = client if client is not None else httpx.AsyncClient(transport=transport)
        self._owns_client = client is None

    async def aclose(self) -> None:
        if self._owns_client:
            await self._client.aclose()

    async def _request(
        self, method: str, path: str, *, payload: dict[str, Any] | None = None,
        params: dict[str, str | int] | None = None,
    ) -> Any:
        response = await self._client.request(
            method, self._base_url + path, json=payload, params=params,
        )
        if method == 'GET':
            response.raise_for_status()
        envelope = response.json()
        if envelope["code"] != 0:
            error = envelope.get("error") or {}
            raise IcarusMemError(
                envelope["code"], envelope["message"], outcome=error.get("pg_outcome", error.get("outcome")),
                ids=tuple(error.get("memory_ids") or error.get("ids") or ()),
            )
        response.raise_for_status()
        return envelope["data"]

    async def get_channel(self, channel_id: str) -> ChannelInfo:
        return _channel(await self._request('GET', f'/api/domain/channels/{UUID(channel_id)}'))

    async def list_channels(self) -> tuple[ChannelInfo, ...]:
        channels: list[ChannelInfo] = []
        page = 1
        while True:
            data = await self._request("GET", "/api/domain/channels", params={
                "status": "active", "page": page, "limit": 100,
            })
            rows = data["items"]
            channels.extend(_channel(item) for item in rows)
            if not rows or len(channels) >= data["total"]:
                return tuple(channel for channel in channels if channel.status == "active")
            page += 1

    async def create_channel(self, name: str, description: str) -> ChannelInfo:
        name = name.strip()
        try:
            data = await self._request("POST", "/api/app/channels", payload={
                "name": name, "description": description.strip() or name,
            })
        except IcarusMemError as error:
            if error.code == 100005 and error.outcome != "unknown":
                for channel in await self.list_channels():
                    if channel.name == name:
                        return channel
            raise
        return _channel(data["channel"])

    async def recall_shallow(
        self, channel_id: str, mode: RecallMode = "bootstrap", query: str | None = None,
        limit: int | None = None,
    ) -> tuple[MemorySnippet, ...]:
        payload: dict[str, Any] = {"channel_id": channel_id, "mode": mode}
        if query is not None:
            payload["query"] = query
        if limit is not None:
            payload["top_k"] = limit
        data = await self._request("POST", "/api/app/memories/recall/shallow", payload=payload)
        return tuple(
            MemorySnippet(item["memory"]["id"], content, item["memory"]["kind"], channel_id)
            for item in data["items"]
            if (content := _content(item["detail"])) is not None
        )

    async def _get_memory(self, memory_id: str, *, include_links: bool) -> dict[str, Any] | None:
        try:
            data = await self._request("POST", "/api/app/memories/batch-get", payload={
                "ids": [memory_id], "include_links": include_links,
            })
        except IcarusMemError as error:
            if error.code == 200001:
                return None
            raise
        return dict(data["items"][0]) if data["items"] else None

    async def get_memory_content(self, memory_id: str) -> str | None:
        item = await self._get_memory(memory_id, include_links=False)
        return _content(item["detail"]) if item is not None else None

    async def write_conclusions(
        self, channel_id: str, conclusions: Sequence[MemoryConclusion], source_event_id: str,
    ) -> MemoryWriteResult:
        records: dict[str, list[dict[str, Any]]] = {"events": [], "rules": []}
        updates: list[tuple[str, str, str]] = []
        ids: list[str] = []
        created = False
        try:
            targets: set[str] = set()
            for index, conclusion in enumerate(conclusions):
                memory_id = conclusion.target_memory_id
                if memory_id is None:
                    records["rules" if conclusion.kind == "rule" else "events"].append({
                        "ref": f"conclusion-{index}", "content": conclusion.content,
                        "importance": 0.5, "source_trust": 0.5, "source": "harness",
                    })
                    continue
                memory_id = str(UUID(memory_id))
                if memory_id in targets:
                    return MemoryWriteResult("failed", conflict_reason="Duplicate memory update target.")
                targets.add(memory_id)
                item = await self._get_memory(memory_id, include_links=True)
                if item is None or not any(
                    link["category"] == "membership" and link["status"] == "active"
                    and link["from_kind"] == "memory" and link["from_ref"] == memory_id
                    and link["to_kind"] == "channel" and link["to_ref"] == channel_id
                    for link in item.get("links", ())
                ):
                    return MemoryWriteResult(
                        "failed", conflict_reason="Memory update target is outside the active Channel.",
                    )
                kind = item["memory"]["kind"]
                if kind not in ("event", "rule") or conclusion.kind not in (None, kind):
                    return MemoryWriteResult("failed", conflict_reason="Memory update kind mismatch.")
                current = _content(item["detail"])
                if current == conclusion.content:
                    continue
                if current is None or current != conclusion.expected_content:
                    return MemoryWriteResult(
                        "conflict", current_content=current, conflict_reason="Memory content changed.",
                        ids=(memory_id,),
                    )
                updates.append((kind, memory_id, conclusion.content))

            # The API supports a compare-before-write read, but no conditional PATCH.
            for kind, memory_id, content in updates:
                await self._request("PATCH", f"/api/app/{kind}s/{memory_id}", payload={
                    "content": content, "source_ref": source_event_id,
                })
                ids.append(memory_id)
            if any(records.values()):
                data = await self._request("POST", "/api/app/records", payload={
                    "channel_id": channel_id, "source_ref": source_event_id,
                    **{key: items for key, items in records.items() if items},
                })
                ids.extend(item["memory_id"] for key in records for item in data.get(key, ()))
                created = True
        except IcarusMemError as error:
            if error.outcome in ("committed", "partial", "pg_committed"):
                return MemoryWriteResult("unknown", conflict_reason=f"PG {error.outcome}; {error}",
                                         ids=(*ids, *error.ids))
            if error.outcome == "unknown":
                return MemoryWriteResult("unknown", conflict_reason=str(error), ids=(*ids, *error.ids))
            if error.code in (100005, 200002):
                return MemoryWriteResult("conflict", conflict_reason=str(error), ids=error.ids)
            return MemoryWriteResult("failed", conflict_reason=str(error), ids=tuple(ids))
        except (httpx.HTTPError, ValueError, KeyError, TypeError) as error:
            # A lost or malformed response can hide a committed mutation.
            return MemoryWriteResult("unknown", conflict_reason=type(error).__name__, ids=tuple(ids))
        if created:
            return MemoryWriteResult("created", ids=tuple(ids))
        return MemoryWriteResult("updated" if updates else "unchanged", ids=tuple(ids))
