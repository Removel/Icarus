import asyncio
from contextlib import asynccontextmanager
import json
from uuid import UUID, uuid4

import httpx
import pytest

from agent_app.application.controllers.session_api import SessionApi
from agent_app.assembly import AgentFactory
from agent_app.contracts.memory import MemoryChannelBinding
from agent_app.plugins.icarus_mem import factory as memory_factory
from icarus.core.agents import ReActAgent
from icarus.core.resource_ref import ResourceRef
from icarus.core.tools import ToolExecutor

from apps.agent.test.agent_app.application.test_agent_runtime import make_config
from apps.agent.test.agent_app.plugins.blackboard.test_plugin import CompactorStub
from apps.agent.test.icarus.core.agents.test_react_agent_stream import StreamQueueLLM, final_stream, surface_stream


SESSION = "release-session"
CHANNEL = UUID(int=1)


async def _bound(identity):
    return MemoryChannelBinding(CHANNEL)


def _response(payload, items):
    return httpx.Response(200, json={"code": 0, "data": {
        "channel_id": payload["channel_id"], "mode": payload["mode"], "items": items,
    }})


async def _hit(payload):
    return _response(payload, [{
        "memory": {"kind": "rule", "id": "rule-1"},
        "detail": {"content": f"{payload['query']} memory"},
    }])


@asynccontextmanager
async def _session(
    workspace, monkeypatch, *, resolve=_bound, respond=_hit, endpoint="http://memory.test",
    handle_tool=None, **settings,
):
    config = make_config(workspace / "data")
    config.runtime.plugin_config["relationship"] = {"endpoint": "http://127.0.0.1:8767"}
    if endpoint:
        config.runtime.plugin_config["icarus-mem"] = {"endpoint": endpoint, **settings}
    config.get_model(config.model_roles.agent).context_window = 100_000
    llm = StreamQueueLLM([final_stream() for _ in range(3)])
    monkeypatch.setattr(
        AgentFactory, "get_agent", lambda factory, role: ReActAgent(role, llm, ToolExecutor(factory.tool_registry)),
    )

    payloads = []
    clients = []

    async def handle(request):
        if handle_tool and not request.url.path.endswith("/recall/shallow"):
            return handle_tool(request)
        assert request.url == "http://memory.test/api/app/memories/recall/shallow"
        payload = json.loads(request.content)
        payloads.append(payload)
        return await respond(payload)

    def create_http_client(**options):
        http = httpx.AsyncClient(**options, transport=httpx.MockTransport(handle))
        clients.append(http)
        return http

    monkeypatch.setattr(memory_factory, "AsyncClient", create_http_client)
    api = SessionApi(config_loader=lambda: config, memory_binding_resolver=resolve)
    await api.start()
    try:
        await api.create_session(workspace, SESSION)
        yield api, llm, payloads
    finally:
        await api.stop()
    assert bool(clients) == (endpoint is not None)
    assert all(http.is_closed for http in clients)


async def _wait_for_task(api, workspace, task_id, expected="completed"):
    async with asyncio.timeout(5):
        while True:
            status = api.get_task_status(workspace, SESSION, task_id)
            if status.lifecycle in {"completed", "failed", "cancelled"}:
                assert status.lifecycle == expected, status
                return
            await asyncio.sleep(0.01)


async def _submit(api, workspace, prompt, resources=()):
    accepted = await api.submit(workspace, SESSION, prompt, resources=resources, submission_id=uuid4().hex)
    await _wait_for_task(api, workspace, accepted.task_id)


def test_search_after_empty_recall_and_save_from_current_input(tmp_path, monkeypatch):
    requests = []
    record_id = str(UUID(int=3))

    async def empty(payload):
        return _response(payload, [])

    def handle(request):
        body = json.loads(request.content)
        requests.append((request.url.path, body))
        if request.url.path.endswith("/search"):
            return _response(body, [{"memory": {"kind": "rule", "id": record_id}, "detail": {"content": "B17"}}])
        return httpx.Response(200, json={"code": 0, "data": {"rules": [{"ref": "r", "memory_id": str(UUID(int=4))}]}})

    async def run():
        async with _session(tmp_path, monkeypatch, respond=empty, handle_tool=handle) as (api, llm, auto):
            llm.streams = [
                surface_stream("a", "memory_recall", {"query": "build"}),
                surface_stream("b", "tool_search", {"query": "icarus-mem", "name": "memory_remember"}),
                surface_stream("c", "tool_execute", {"name": "memory_remember", "arguments": {
                    "evidence": "use C21", "records": [{"key": "r", "kind": "rule", "content": "use C21"}],
                }}),
                final_stream(),
            ]
            await _submit(api, tmp_path, "Check the build and remember to use C21")
            assert len(auto) == 1
            names = {tool.name for tool in llm.calls[0][1]}
            assert "memory_recall" in names and "memory_remember" not in names
            assert "B17" in llm.calls[1][0][-1].content[0].text
            receipt = json.loads(llm.calls[-1][0][-1].content[0].text)["output"]
            assert receipt["pg_outcome"] == "committed" and receipt["refs"]["r"] == f"rule:{UUID(int=4)}"
            assert [path for path, _ in requests] == ["/api/app/memories/search", "/api/app/records"]
            assert all(body["channel_id"] == str(CHANNEL) for _, body in requests)
            assert requests[1][1]["rules"][0]["source"] == "user_stated"

    asyncio.run(run())


def test_default_session_loads_only_icarus_mem_and_skips_recall_without_resolver(tmp_path, monkeypatch):
    async def run():
        async with _session(tmp_path, monkeypatch, resolve=None) as (api, llm, payloads):
            runtime = next(iter(api.sessions.entries.values())).runtime
            host = runtime.runtime_host
            assert "icarus-mem" in host.graph.registrations
            legacy = {"memory", "knowledge", "relationship"}
            assert legacy.isdisjoint(host.graph.registrations)
            assert legacy.isdisjoint(host.graph.discovered)
            board = host.get_plugin("blackboard")
            assert board.region_registry.get("memory").owner_plugin_id == "icarus-mem"
            assert {name for name, owner in host.graph_snapshot.tools if owner == "icarus-mem"} == {
                "memory_recall", "memory_read", "rela_read", "knowledge_read",
                "memory_remember", "memory_archive", "knowledge_record", "rela_update",
            }
            await _submit(api, tmp_path, "plan release")
            assert payloads == []
            system = llm.calls[0][0][0]
            assert system.role == "system"
            assert "## session/icarus-mem/memory-use" in system.content[0].text
            assert "knowledge_read only for knowledge refs" in system.content[0].text
            assert "<memory_context>" not in llm.calls[0][0][-1].content[0].text

    asyncio.run(run())


@pytest.mark.parametrize("case", ["no_endpoint", "unbound", "empty", "unavailable"])
def test_session_continues_without_memory(tmp_path, monkeypatch, case):
    async def resolve(identity):
        return None if case == "unbound" else await _bound(identity)

    async def respond(payload):
        return httpx.Response(503) if case == "unavailable" else _response(payload, [])

    async def run():
        endpoint = None if case == "no_endpoint" else "http://memory.test"
        async with _session(
            tmp_path, monkeypatch, resolve=resolve, respond=respond, endpoint=endpoint,
        ) as (api, llm, payloads):
            await _submit(api, tmp_path, "plan release")
            assert len(payloads) == (0 if case in {"no_endpoint", "unbound"} else 1)
            assert "<memory_context>" not in llm.calls[0][0][-1].content[0].text

    asyncio.run(run())


def test_embedding_failure_skips_automatic_search_and_continues_the_session(tmp_path, monkeypatch):
    searches = []

    async def fail_embedding(payload):
        return httpx.Response(503, json={"code": 900002, "error": {"stage": "embedding"}})

    def record_search(request):
        searches.append(request.url.path)
        return httpx.Response(200, json={"code": 0, "data": {"items": []}})

    async def run():
        async with _session(
            tmp_path, monkeypatch, respond=fail_embedding, handle_tool=record_search,
        ) as (api, llm, payloads):
            runtime = next(iter(api.sessions.entries.values())).runtime
            board = runtime.runtime_host.get_plugin("blackboard")
            for prompt in ("plan release", "check build B17"):
                await _submit(api, tmp_path, prompt)
                assert board.region_store.get("memory").output.data["failure_reason"] == "embedding_unavailable"
                message = llm.calls[-1][0][-1].content[0].text
                assert "<memory_context>" not in message and "embedding_unavailable" not in message
            assert [p["mode"] for p in payloads] == ["bootstrap", "turn"]
            assert searches == []

    asyncio.run(run())


def test_restored_session_skips_continuation_unless_an_image_is_attached(tmp_path, monkeypatch):
    async def run():
        async with _session(tmp_path, monkeypatch) as (api, llm, payloads):
            assert payloads == []
            await _submit(api, tmp_path, "继续")
            first = llm.calls[0][0][-1]
            prompt = first.content[0].text
            assert prompt.index("继续 memory") < prompt.index("<user_request>")
            assert (await api.unload_session(tmp_path, SESSION)).status == "unloaded"

            await _submit(api, tmp_path, "继续")
            messages = llm.calls[1][0]
            assert first in messages[:-1]
            assert "<memory_context>" not in messages[-1].content[0].text
            assert len(payloads) == 1

            incoming = tmp_path / "data" / "incoming"
            incoming.mkdir(exist_ok=True)
            (incoming / "build.png").write_bytes(b"\x89PNG\r\n\x1a\n")
            await _submit(api, tmp_path, "继续", (ResourceRef("build.png"),))
            assert "继续 memory" in llm.calls[2][0][-1].content[0].text
            assert [(p["mode"], p["query"]) for p in payloads] == [("bootstrap", "继续"), ("turn", "继续")]

    asyncio.run(run())


def test_compaction_preserves_current_turn_recall(tmp_path, monkeypatch):
    async def run():
        async with _session(tmp_path, monkeypatch) as (api, llm, payloads):
            await _submit(api, tmp_path, "first")
            runtime = next(iter(api.sessions.entries.values())).runtime
            board = runtime.runtime_host.get_plugin("blackboard")
            board.history_compactor = CompactorStub()
            board.context_window = board.context_tokens
            await _submit(api, tmp_path, "继续核对发版方案")
            messages = llm.calls[-1][0]
            assert "<conversation_summary>" in messages[-2].content[0].text
            prompt = messages[-1].content[0].text
            assert "继续核对发版方案 memory" in prompt and "first memory" not in prompt
            assert [p["mode"] for p in payloads] == ["bootstrap", "turn"]

    asyncio.run(run())


def test_session_uses_current_channel_and_stops_recalling_when_the_switch_is_off(tmp_path, monkeypatch):
    async def run():
        binding = MemoryChannelBinding(CHANNEL)

        async def resolve(identity):
            return binding

        async with _session(tmp_path, monkeypatch, resolve=resolve) as (api, llm, payloads):
            await _submit(api, tmp_path, "first")
            binding = MemoryChannelBinding(UUID(int=2))
            await _submit(api, tmp_path, "second")
            assert "second memory" in llm.calls[1][0][-1].content[0].text
            binding = MemoryChannelBinding(UUID(int=2), auto_recall_enabled=False)
            await _submit(api, tmp_path, "third")
            assert "<memory_context>" not in llm.calls[2][0][-1].content[0].text
            assert [p["channel_id"] for p in payloads] == [str(CHANNEL), str(UUID(int=2))]

    asyncio.run(run())


def test_switch_off_skips_recall_but_keeps_search_and_save_available(tmp_path, monkeypatch):
    requests = []
    record_id = str(UUID(int=3))

    async def resolve(identity):
        return MemoryChannelBinding(CHANNEL, auto_recall_enabled=False)

    def handle(request):
        body = json.loads(request.content)
        requests.append((request.url.path, body))
        if request.url.path.endswith("/search"):
            return _response(body, [{"memory": {"kind": "rule", "id": record_id}, "detail": {"content": "B17"}}])
        return httpx.Response(200, json={"code": 0, "data": {"rules": [{"ref": "r", "memory_id": str(UUID(int=4))}]}})

    async def run():
        async with _session(tmp_path, monkeypatch, resolve=resolve, handle_tool=handle) as (api, llm, auto):
            llm.streams = [
                surface_stream("a", "memory_recall", {"query": "build"}),
                surface_stream("b", "tool_search", {"query": "icarus-mem", "name": "memory_remember"}),
                surface_stream("c", "tool_execute", {"name": "memory_remember", "arguments": {
                    "evidence": "use C21", "records": [{"key": "r", "kind": "rule", "content": "use C21"}],
                }}),
                final_stream(),
            ]
            await _submit(api, tmp_path, "Check the build and remember to use C21")
            assert auto == []
            assert "B17" in llm.calls[1][0][-1].content[0].text
            receipt = json.loads(llm.calls[-1][0][-1].content[0].text)["output"]
            assert receipt["pg_outcome"] == "committed" and receipt["refs"]["r"] == f"rule:{UUID(int=4)}"
            assert [path for path, _ in requests] == ["/api/app/memories/search", "/api/app/records"]
            assert all(body["channel_id"] == str(CHANNEL) for _, body in requests)

    asyncio.run(run())


def test_session_applies_configured_item_and_context_budgets(tmp_path, monkeypatch):
    async def respond(payload):
        return _response(payload, [
            {"memory": {"kind": "rule", "id": key}, "detail": {"content": key * 1000}}
            for key in ("first", "second")
        ])

    async def run():
        async with _session(
            tmp_path, monkeypatch, respond=respond, recall_context_tokens=600, recall_item_tokens=250,
        ) as (api, llm, _):
            await _submit(api, tmp_path, "plan release")
            await _submit(api, tmp_path, "check release")
        assert len(llm.calls) == 2
        for messages, _ in llm.calls:
            prompt = messages[-1].content[0].text
            block = prompt.split("<memory_context>")[1].split("</memory_context>")[0]
            item, = json.loads(block.splitlines()[-1])["items"]
            assert item["ref"] == "rule:first" and item["truncated"]
            assert len(json.dumps(item)) <= 250

    asyncio.run(run())


@pytest.mark.parametrize("case", ["steer", "cancel", "timeout"])
def test_inflight_recall_stays_with_its_task(tmp_path, monkeypatch, case):
    started = asyncio.Event()
    cancelled = asyncio.Event()
    release = asyncio.Event()

    async def respond(payload):
        if payload["query"] == "first":
            started.set()
            try:
                await release.wait()
            except asyncio.CancelledError:
                # Simulate a backend that still returns data after cancellation.
                cancelled.set()
                await release.wait()
        else:
            release.set()
        return await _hit(payload)

    async def run():
        timeout = 0.35 if case == "timeout" else 5
        async with _session(
            tmp_path, monkeypatch, respond=respond, recall_timeout_seconds=timeout,
        ) as (api, llm, payloads):
            try:
                first = await api.submit(tmp_path, SESSION, "first", submission_id="1")
                await asyncio.wait_for(started.wait(), 2)
                if case == "steer":
                    result = await api.steer_task(tmp_path, SESSION, first.task_id, "also verify version")
                    assert result.status == "accepted"
                    release.set()
                elif case == "cancel":
                    result = await api.cancel_task(tmp_path, SESSION, first.task_id)
                    assert result.status == "accepted"
                if case != "steer":
                    await asyncio.wait_for(cancelled.wait(), 2)
                expected = "cancelled" if case == "cancel" else "completed"
                await _wait_for_task(api, tmp_path, first.task_id, expected)
                await _submit(api, tmp_path, "second")
            finally:
                release.set()

        assert [p["query"] for p in payloads] == ["first", "second"]
        assert payloads[1]["mode"] == ("bootstrap" if case == "cancel" else "turn")
        assert len(llm.calls) == (1 if case == "cancel" else 2)
        if case == "steer":
            prompt = llm.calls[0][0][-1].content[0].text
            assert "also verify version" in prompt and "first memory" in prompt
            assert prompt.count("<memory_context>") == 1
        elif case == "timeout":
            assert "<memory_context>" not in llm.calls[0][0][-1].content[0].text
        prompt = llm.calls[-1][0][-1].content[0].text
        assert "second memory" in prompt and "first memory" not in prompt

    asyncio.run(run())
