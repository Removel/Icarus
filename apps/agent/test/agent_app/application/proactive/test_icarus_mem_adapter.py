import asyncio
import json

import httpx
import pytest

from agent_app.application.proactive import IcarusMemError, IcarusMemHttpAdapter, MemoryConclusion


CHANNEL_ID = "019b6fc0-0000-7000-8000-000000000001"
MEMORY_ID = "019b6fc0-0000-7000-8000-000000000011"
CHANNEL = {"id": CHANNEL_ID, "name": "Release", "description": "Release notes", "status": "active"}


def ok(data):
    return httpx.Response(200, json={"code": 0, "message": "success", "data": data})


def failure(code, *, outcome="not_applied", ids=()):
    return httpx.Response(200, json={
        "code": code, "message": "business error", "data": None,
        "error": {"stage": "validate", "outcome": outcome, "issues": [], "ids": ids},
    })


def test_exact_channel_recall_and_record_contracts():
    calls = []

    def handler(request):
        calls.append((request.method, request.url.path))
        assert request.url.host == "127.0.0.1" and request.url.port == 8081
        if request.url.path == "/api/domain/channels":
            assert request.method == "GET"
            assert dict(request.url.params) == {"status": "active", "page": "1", "limit": "100"}
            return ok({"items": [CHANNEL], "total": 1})
        body = json.loads(request.content)
        assert request.method == "POST"
        if request.url.path == "/api/app/channels":
            assert body == {"name": "Release", "description": "Release notes"}
            return ok({"channel": CHANNEL})
        if request.url.path == "/api/app/memories/recall/shallow":
            assert body == {"channel_id": CHANNEL_ID, "mode": "turn", "query": "release", "top_k": 3}
            return ok({"channel_id": CHANNEL_ID, "mode": "turn", "items": [
                {"memory": {"id": MEMORY_ID, "kind": "event", "tier": "short"},
                 "detail": {"content": "Current date"}, "score": 0.72, "hop": 0},
            ]})
        assert request.url.path == "/api/app/records"
        assert body == {
            "channel_id": CHANNEL_ID, "source_ref": "release-event",
            "events": [{"ref": "conclusion-0", "content": "Changelog ready",
                        "importance": 0.5, "source_trust": 0.5, "source": "harness"}],
            "rules": [{"ref": "conclusion-1", "content": "Get signoff first",
                       "importance": 0.5, "source_trust": 0.5, "source": "harness"}],
        }
        return ok({"events": [{"ref": "conclusion-0", "memory_id": MEMORY_ID}]})

    async def run():
        async with httpx.AsyncClient(transport=httpx.MockTransport(handler)) as client:
            adapter = IcarusMemHttpAdapter(client=client)
            channel, = await adapter.list_channels()
            assert await adapter.create_channel("Release", "Release notes") == channel
            snippet, = await adapter.recall_shallow(CHANNEL_ID, "turn", "release", 3)
            assert (snippet.memory_id, snippet.content, snippet.kind) == (MEMORY_ID, "Current date", "event")
            result = await adapter.write_conclusions(CHANNEL_ID, (
                MemoryConclusion("Changelog ready"), MemoryConclusion("Get signoff first", kind="rule"),
            ), "release-event")
            assert (result.status, result.ids) == ("created", (MEMORY_ID,))
            await adapter.aclose()
            assert not client.is_closed

    asyncio.run(run())
    assert calls == [
        ("GET", "/api/domain/channels"), ("POST", "/api/app/channels"),
        ("POST", "/api/app/memories/recall/shallow"), ("POST", "/api/app/records"),
    ]


def test_duplicate_active_channel_is_reloaded_and_unknown_write_is_never_repeated():
    requests = []

    def handler(request):
        requests.append(request.url.path)
        if request.url.path == "/api/app/channels":
            assert json.loads(request.content) == {"name": "Release", "description": "Release"}
            return failure(100005)
        if request.url.path == "/api/domain/channels":
            return ok({"items": [CHANNEL], "total": 1})
        assert request.url.path == "/api/app/records"
        return failure(900004, outcome="unknown", ids=[MEMORY_ID])

    async def run():
        adapter = IcarusMemHttpAdapter(transport=httpx.MockTransport(handler))
        try:
            assert (await adapter.create_channel(" Release ", "")).channel_id == CHANNEL_ID
            result = await adapter.write_conclusions(CHANNEL_ID, (MemoryConclusion("fact"),), "event")
            assert (result.status, result.ids) == ("unknown", (MEMORY_ID,))
        finally:
            await adapter.aclose()

    asyncio.run(run())
    assert requests == ["/api/app/channels", "/api/domain/channels", "/api/app/records"]


def test_http_200_business_failure_is_exposed():
    async def run():
        adapter = IcarusMemHttpAdapter(transport=httpx.MockTransport(lambda _: failure(100003)))
        try:
            with pytest.raises(IcarusMemError) as caught:
                await adapter.recall_shallow(CHANNEL_ID)
            assert caught.value.code == 100003
            assert caught.value.outcome == "not_applied"
            result = await adapter.write_conclusions(CHANNEL_ID, (MemoryConclusion("fact"),), "event")
            assert result.status == "failed"
            assert "100003" in result.conflict_reason
        finally:
            await adapter.aclose()

    asyncio.run(run())


def test_update_reads_membership_and_expected_content_before_patch():
    calls = []

    def handler(request):
        body = json.loads(request.content)
        calls.append(request.url.path)
        if request.url.path == "/api/app/memories/batch-get":
            assert body["ids"] == [MEMORY_ID]
            item = {
                "memory": {"id": MEMORY_ID, "kind": "rule"}, "detail": {"content": "old"},
            }
            if body["include_links"]:
                item["links"] = [{
                    "category": "membership", "status": "active", "from_kind": "memory",
                    "from_ref": MEMORY_ID, "to_kind": "channel", "to_ref": CHANNEL_ID,
                }]
            return ok({"items": [item]})
        assert request.method == "PATCH"
        assert request.url.path == f"/api/app/rules/{MEMORY_ID}"
        assert body == {"content": "new", "source_ref": "event"}
        return ok(None)

    async def run():
        adapter = IcarusMemHttpAdapter(transport=httpx.MockTransport(handler))
        try:
            assert await adapter.get_memory_content(MEMORY_ID) == "old"
            stale = MemoryConclusion("new", MEMORY_ID, "stale", "rule")
            assert (await adapter.write_conclusions(CHANNEL_ID, (stale,), "event")).status == "conflict"
            assert (await adapter.write_conclusions("other", (stale,), "event")).status == "failed"
            actual = MemoryConclusion("new", MEMORY_ID, "old", "rule")
            assert (await adapter.write_conclusions(CHANNEL_ID, (actual,), "event")).status == "updated"
        finally:
            await adapter.aclose()

    asyncio.run(run())
    assert calls.count(f"/api/app/rules/{MEMORY_ID}") == 1
