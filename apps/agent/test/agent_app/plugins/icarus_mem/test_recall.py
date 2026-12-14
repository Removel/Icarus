import asyncio
import json
from uuid import UUID

import httpx

from agent_app.contracts.memory import MemoryChannelBinding
from agent_app.plugins.icarus_mem.client import IcarusMemClient
from agent_app.plugins.icarus_mem.recall import recall_bootstrap
from icarus.core.identity import SessionIdentity


def test_bootstrap_uses_current_authorized_binding_for_the_whole_session_identity(tmp_path):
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
            assert await recall_bootstrap(client, identity=first, resolve_binding=resolve, query=" plan ") == []
            assert await recall_bootstrap(client, identity=second, resolve_binding=resolve, query=" plan ") is None
            bindings[first] = MemoryChannelBinding(channel_id, can_recall=False)
            assert await recall_bootstrap(client, identity=first, resolve_binding=resolve, query=" plan ") is None

    asyncio.run(run())
    assert lookups == [first, second, first]
    assert requests == [{
        "channel_id": str(channel_id), "query": " plan ", "mode": "bootstrap", "expand_hops": 0,
    }]
