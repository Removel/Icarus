import asyncio
import json
from uuid import UUID

import httpx
import pytest

from agent_app.plugins.icarus_mem.client import IcarusMemClient, IcarusMemReadError


CHANNEL = UUID("019b6fc0-0000-7000-8000-000000000001")
QUERY = "  plan the release  "
FIRST = "019b6fc0-0000-7000-8000-000000000011"
SECOND = "019b6fc0-0000-7000-8000-000000000012"


async def _recall(handler, mode):
    async with httpx.AsyncClient(
        base_url="http://memory.test", transport=httpx.MockTransport(handler)
    ) as http:
        return await IcarusMemClient(http).shallow_recall(CHANNEL, QUERY, mode=mode)


@pytest.mark.parametrize("mode, items", [
    ("bootstrap", []),
    ("turn", [{"memory": {"id": "record", "kind": "rule"}, "detail": {"content": "review the build"}}]),
])
def test_shallow_recall_preserves_scope_and_query(items, mode):
    # 创建一个假的handler
    def respond(request):
        assert request.method == "POST"
        assert request.url.path == "/api/app/memories/recall/shallow"
        assert json.loads(request.content) == {
            "channel_id": str(CHANNEL), "query": QUERY, "mode": mode, "expand_hops": 0,
        }
        return httpx.Response(200, json={
            "code": 0, "data": {"channel_id": str(CHANNEL), "mode": mode, "items": items},
        })

    assert asyncio.run(_recall(respond, mode)) == items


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
        asyncio.run(_recall(respond, "bootstrap"))


async def _usage(handler, ids):
    async with httpx.AsyncClient(
        base_url="http://memory.test", transport=httpx.MockTransport(handler)
    ) as http:
        return await IcarusMemClient(http).report_usage(ids)


def test_usage_posts_one_batch_and_verifies_each_acknowledged_id():
    ids = [FIRST, SECOND]

    def respond(request):
        assert request.url.path == "/api/app/memories/usage"
        assert json.loads(request.content) == {"memory_ids": ids}
        return httpx.Response(200, json={"code": 0, "data": {"items": [
            {"memory_id": SECOND, "use_count": 2},
            {"memory_id": FIRST, "use_count": 1},
        ]}})

    rows = asyncio.run(_usage(respond, ids))
    assert {row["memory_id"] for row in rows} == set(ids)


@pytest.mark.parametrize("items", [
    [{"memory_id": FIRST}],
    [{"memory_id": FIRST}, {"memory_id": FIRST}],
    [{"memory_id": FIRST}, {"memory_id": SECOND}, {"memory_id": str(UUID(int=9))}],
    [{"memory_id": FIRST}, "invalid"],
])
def test_usage_rejects_an_incomplete_or_corrupted_receipt(items):
    def respond(request):
        del request
        return httpx.Response(200, json={"code": 0, "data": {"items": items}})

    with pytest.raises(IcarusMemReadError):
        asyncio.run(_usage(respond, [FIRST, SECOND]))


def test_usage_does_not_treat_a_business_error_as_confirmation():
    def respond(request):
        del request
        return httpx.Response(200, json={"code": 200001, "error": {"stage": "validation"}})

    with pytest.raises(IcarusMemReadError):
        asyncio.run(_usage(respond, [FIRST]))
