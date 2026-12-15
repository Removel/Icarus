import asyncio
import json
from uuid import UUID

import httpx

from agent_app.contracts.memory import MemoryChannelBinding
from agent_app.plugins.icarus_mem.client import IcarusMemClient
from agent_app.plugins.icarus_mem.recall import recall_for_session, recall_mode
from icarus.core.identity import SessionIdentity


def test_only_bare_continuations_with_history_skip_recall():
    for phrase in ("继续", "继续吧", "接着做", "接着做吧", "接着", "继续做"):
        assert recall_mode(phrase, has_history=True, has_materials=False) is None
    assert recall_mode("  继续。．.!！?？  ", has_history=True, has_materials=False) is None
    assert recall_mode("继续", has_history=False, has_materials=False) == "bootstrap"
    assert recall_mode("继续", has_history=True, has_materials=True) == "turn"
    assert recall_mode("继续核对发版方案", has_history=True, has_materials=False) == "turn"


def test_recall_uses_current_authorized_binding_for_the_whole_session_identity(tmp_path):
    first = SessionIdentity.create(tmp_path / "first", "same-id")
    second = SessionIdentity.create(tmp_path / "second", "same-id")
    channel_id = UUID(int=1)
    bindings = {first: MemoryChannelBinding(channel_id, can_recall=True)}
    lookups = []
    requests = []

    async def resolve(identity):
        lookups.append(identity)
        return bindings.get(identity)

    def respond(request):
        requests.append(json.loads(request.content))
        return httpx.Response(200, json={
            "code": 0,
            "data": {"channel_id": str(channel_id), "mode": "bootstrap", "items": []},
        })

    async def run():
        async with httpx.AsyncClient(
            base_url="http://memory.test", transport=httpx.MockTransport(respond)
        ) as http:
            client = IcarusMemClient(http)
            async def recall(identity, mode):
                return await recall_for_session(client, identity=identity, resolve_binding=resolve, query=" plan ", mode=mode)

            assert await recall(first, "bootstrap") == []
            assert await recall(second, "bootstrap") is None
            bindings[first] = MemoryChannelBinding(channel_id, can_recall=False)
            assert await recall(first, "turn") is None

    asyncio.run(run())
    assert lookups == [first, second, first]
    assert requests == [{
        "channel_id": str(channel_id), "query": " plan ", "mode": "bootstrap", "expand_hops": 0,
    }]
