import asyncio
import json
from uuid import UUID

import httpx
import pytest

from agent_app.plugins.icarus_mem.client import IcarusMemClient, IcarusMemReadError


CHANNEL = UUID("019b6fc0-0000-7000-8000-000000000001")
QUERY = "  plan the release  "


async def _bootstrap(handler):
    async with httpx.AsyncClient(
        base_url="http://memory.test", transport=httpx.MockTransport(handler)
    ) as http:
        return await IcarusMemClient(http).bootstrap_recall(CHANNEL, QUERY)


@pytest.mark.parametrize("items", [
    [],
    [{"memory": {"id": "record", "kind": "rule"}, "detail": {"content": "review the build"}}],
])
def test_bootstrap_preserves_scope_and_query(items):
    # 创建一个假的handler
    def respond(request):
        assert request.method == "POST"
        assert request.url.path == "/api/app/memories/recall/shallow"
        assert json.loads(request.content) == {
            "channel_id": str(CHANNEL), "query": QUERY, "mode": "bootstrap", "expand_hops": 0,
        }
        return httpx.Response(200, json={
            "code": 0, "data": {"channel_id": str(CHANNEL), "mode": "bootstrap", "items": items},
        })

    assert asyncio.run(_bootstrap(respond)) == items


@pytest.mark.parametrize("code, changes", [
    (900002, {}),
    (0, {"channel_id": str(UUID(int=2))}),
    (0, {"mode": "turn"}),
    (0, {"items": ["invalid"]}),
])
def test_bootstrap_rejects_failed_or_mismatched_responses(code, changes):
    def respond(request):
        data = {"channel_id": str(CHANNEL), "mode": "bootstrap", "items": [], **changes}
        return httpx.Response(200, json={"code": code, "data": data if code == 0 else None})

    with pytest.raises(IcarusMemReadError):
        asyncio.run(_bootstrap(respond))
