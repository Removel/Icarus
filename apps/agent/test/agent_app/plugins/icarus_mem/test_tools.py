import asyncio
import json
import logging
from uuid import UUID

import httpx
import pytest

from agent_app.contracts.memory import MemoryChannelBinding
from agent_app.plugins.icarus_mem.client import IcarusMemClient
from agent_app.plugins.icarus_mem.config import PluginConfig
from agent_app.plugins.icarus_mem.plugin import IcarusMemPlugin
from icarus.core.identity import SessionIdentity


CHANNEL, RULE, DOC, LINK = (str(UUID(int=i)) for i in range(1, 5))
RULE_REF, DOC_REF = f"rule:{RULE}", f"knowledge:{DOC}"
EMBEDDING_ERROR = {"code": 900002, "error": {"stage": "embedding"}}


def row(kind, value, channel=CHANNEL):
    return {
        "memory": {"id": value, "kind": kind, "status": "active"},
        "detail": {"memory_id": value, "content": "private"},
        "links": [{"category": "membership", "status": "active", "from_kind": "memory",
                   "from_ref": value, "to_kind": "channel", "to_ref": channel}],
    }


@pytest.fixture
def memory(tmp_path):
    requests, replies = [], []

    def respond(request):
        requests.append(request)
        reply = replies.pop(0)
        if isinstance(reply, Exception):
            raise reply
        return httpx.Response(503 if "code" in reply else 200,
                              json=reply if "code" in reply else {"code": 0, "data": reply})

    async def resolve(identity):
        return MemoryChannelBinding(UUID(CHANNEL))

    http = httpx.AsyncClient(base_url="http://memory.test", transport=httpx.MockTransport(respond))
    plugin = IcarusMemPlugin("icarus-mem", identity=SessionIdentity.create(tmp_path), client=IcarusMemClient(http),
                             resolve_binding=resolve, config=PluginConfig(), logger=logging.getLogger())
    tools = {tool.definition.name: tool for tool in plugin.build_tools()}

    def call(name, **kwargs):
        return asyncio.run(tools[name].ainvoke(kwargs, task_id="task"))

    yield plugin, call, requests, replies
    asyncio.run(plugin.stop())


def test_keyword_retry_keeps_search_filters_and_does_not_retry_empty_results(memory):
    plugin, call, requests, replies = memory
    replies.extend([EMBEDDING_ERROR, {"items": []}])
    result = call("memory_recall", query=" C21 ", kinds=["rule"], top_k=2)
    assert result.output == {"keyword_only": True, "items": []}
    assert [json.loads(r.content) for r in requests] == [
        {"channel_id": CHANNEL, "query": " C21 ", "kinds": ["rule"], "top_k": 2, "mode": mode}
        for mode in ("hybrid", "keyword")
    ]
    replies.append({"items": []})
    assert call("memory_recall", query="C21").output == {"keyword_only": False, "items": []}

    async def unbound(identity):
        return None

    plugin.resolve_binding = unbound
    assert call("memory_recall", query="C21").error == "session_unbound"
    assert len(requests) == 3


def test_keyword_failure_ends_the_tool_call(memory):
    _, call, requests, replies = memory
    replies.extend([EMBEDDING_ERROR, httpx.ConnectError("offline")])
    assert call("memory_recall", query="B17").error == "memory_unavailable"
    assert [json.loads(r.content)["mode"] for r in requests] == ["hybrid", "keyword"]


def test_knowledge_read_checks_membership_before_fetching_and_marks_truncation(memory):
    _, call, requests, replies = memory
    replies.append({"items": [row("knowledge", DOC, RULE)]})
    assert call("memory_read", ref=DOC_REF).error == "scope_unverified"
    assert len(requests) == 1
    replies.extend([{"items": [row("knowledge", DOC)]}, {"memory_id": DOC, "content": "x" * 30000}])
    result = call("knowledge_read", ref=DOC_REF)
    assert result.output["truncated"] and len(result.output["content"]) < 30000
    assert requests[-1].url.path == f"/api/app/knowledge/{DOC}/content"


def test_a_call_stops_when_the_channel_changes_before_the_second_request(memory):
    plugin, call, requests, replies = memory
    bindings = [MemoryChannelBinding(UUID(CHANNEL)), MemoryChannelBinding(UUID(int=2))]

    async def resolve(identity):
        return bindings.pop(0) if bindings else MemoryChannelBinding(UUID(int=2))

    plugin.resolve_binding = resolve
    replies.append({"items": [row("knowledge", DOC)]})
    assert call("knowledge_read", ref=DOC_REF).error == "channel_changed"
    assert len(requests) == 1
