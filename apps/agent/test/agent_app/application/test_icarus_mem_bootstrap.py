import asyncio
from datetime import timedelta
from functools import partial
import json
from uuid import UUID

import httpx
import pytest

from agent_app.application.controllers.session_api import SessionApi
from agent_app.application.session_runtime import SessionRuntime
from agent_app.assembly import AgentFactory
from agent_app.contracts.memory import MemoryChannelBinding
from agent_app.plugins.icarus_mem import factory as memory_factory, plugin
from icarus.core.agents import ReActAgent
from icarus.core.tools import ToolExecutor

from apps.agent.test.agent_app.application.test_agent_runtime import make_config
from apps.agent.test.icarus.core.agents.test_react_agent_stream import StreamQueueLLM, final_stream


@pytest.mark.parametrize("case", ["default", "no_endpoint", "hit", "unbound", "denied", "empty", "unavailable", "timeout"])
def test_session_submit_delivers_bootstrap_or_continues_without_memory(tmp_path, monkeypatch, case):
    channel = UUID(int=1)
    payloads = []
    clients = []
    llm = StreamQueueLLM([final_stream(), final_stream()])

    async def resolve_binding(identity):
        if case == "unbound":
            return None
        assert identity.session_id == "release-session"
        return MemoryChannelBinding(channel, can_recall=case != "denied")

    async def respond(request):
        assert request.url == "http://memory.test/api/app/memories/recall/shallow"
        payloads.append(json.loads(request.content))
        if case == "timeout":
            await asyncio.Event().wait()
        if case == "unavailable":
            return httpx.Response(503)
        rows = [
            {"memory": {"id": "build-rule", "kind": "rule", "tier": "private-tier"},
             "detail": {"content": "Check the release build number"}},
            {"memory": {"id": "runbook", "kind": "knowledge"},
             "detail": {"title": "Release runbook", "document_path": "private-storage-path"}},
            {"memory": {"id": "release-team", "kind": "entity"},
             "detail": {"node_type": "entity", "name": "Release Operations"}},
        ]
        return httpx.Response(200, json={
            "code": 0,
            "data": {"channel_id": str(channel), "mode": "bootstrap", "items": rows if case == "hit" else []},
        })

    config = make_config(tmp_path / "data")
    config.runtime.plugin_config["relationship"] = {"endpoint": "http://127.0.0.1:8767"}
    if case != "no_endpoint":
        config.runtime.plugin_config["icarus-mem"] = {"endpoint": "http://memory.test"}
    config.get_model(config.model_roles.agent).context_window = 100_000
    if case == "timeout":
        monkeypatch.setattr(plugin, "_BOOTSTRAP_TIMEOUT", timedelta(milliseconds=350))
    monkeypatch.setattr(
        AgentFactory, "get_agent", lambda factory, role: ReActAgent(role, llm, ToolExecutor(factory.tool_registry)),
    )

    def create_http_client(*, base_url):
        http = httpx.AsyncClient(base_url=base_url, transport=httpx.MockTransport(respond))
        clients.append(http)
        return http

    monkeypatch.setattr(memory_factory, "AsyncClient", create_http_client)

    async def run():
        session_factory = SessionRuntime if case == "default" else partial(
            SessionRuntime, memory_binding_resolver=resolve_binding,
        )
        api = SessionApi(config_loader=lambda: config, session_factory=session_factory)
        await api.start()
        try:
            session_id = await api.create_session(tmp_path, "release-session")
            runtime = next(iter(api.sessions.entries.values())).runtime
            assert runtime is not None
            graph = runtime.runtime_host.graph.registrations
            assert "icarus-mem" in graph
            legacy_plugins = {"memory", "knowledge", "relationship"}
            assert legacy_plugins.isdisjoint(graph)
            assert legacy_plugins.isdisjoint(runtime.runtime_host.graph.discovered)
            board = runtime.runtime_host.get_plugin("blackboard")
            assert board.region_registry.get("memory").owner_plugin_id == "icarus-mem"
            assert not any(
                name.startswith(("memory_", "knowledge_", "relationship_"))
                for name in runtime.tool_registry.names()
            )
            for prompt in (" plan a release ", "next input"):
                accepted = await api.submit(tmp_path, session_id, prompt, submission_id=prompt)
                async with asyncio.timeout(5):
                    while True:
                        status = api.get_task_status(tmp_path, session_id, accepted.task_id)
                        if status.lifecycle in {"completed", "failed", "cancelled"}:
                            assert status.lifecycle == "completed", status
                            break
                        await asyncio.sleep(0.01)
        finally:
            await api.stop()

    asyncio.run(run())
    assert len(clients) == (0 if case == "no_endpoint" else 1)
    assert all(http.is_closed for http in clients)
    assert payloads == ([] if case in {"default", "no_endpoint", "unbound", "denied"} else [{
        "channel_id": str(channel), "query": " plan a release ", "mode": "bootstrap", "expand_hops": 0,
    }])
    messages, _ = llm.calls[0]
    prompt = messages[-1].content[0].text
    assert ("<memory_context>" in prompt) == (case == "hit")
    assert "private-tier" not in prompt
    assert "private-storage-path" not in prompt
    if case == "hit":
        for value in ("Check the release build number", "Release runbook", "Release Operations"):
            assert prompt.index(value) < prompt.index("<user_request>")
        assert messages[-1] in llm.calls[1][0][:-1]
    assert "<memory_context>" not in llm.calls[1][0][-1].content[0].text
