"""Usage feedback and background extraction after a normal Turn."""

import asyncio
from copy import deepcopy
from dataclasses import dataclass, field
from functools import partial
import json
from typing import Any
from uuid import UUID, uuid4

import httpx
import pytest

from agent_app.application.controllers.session_api import SessionApi
from agent_app.application.session_runtime import SessionRuntime
from agent_app.contracts.memory import MemoryChannelBinding
from agent_app.plugins.icarus_mem import factory as memory_factory
from icarus.core.hooks import BaseHook
from icarus.core.hooks.values import LLMCallValue
from icarus.core.llm import BaseLLM
from icarus.core.models.messages import (
    LLMResponse,
    LLMStreamChunk,
    TextPart,
    ToolCall,
)

from apps.agent.test.agent_app.application.test_agent_runtime import make_config
from apps.agent.test.icarus.core.agents.test_react_agent_stream import final_stream


SESSION = "release-session"
CHANNEL = UUID(int=1)
CHANNEL_B = UUID(int=2)
A = UUID(int=11)
B = UUID(int=12)
OLD = UUID(int=14)
NEW = UUID(int=15)
LINK = UUID(int=16)


def _result_stream(call_id: str, name: str, arguments: dict) -> list[LLMStreamChunk]:
    return [LLMStreamChunk(tool_calls=[ToolCall(call_id, name, arguments)], finish_reason="tool_call")]


def _text_stream(text: str = "done") -> list[LLMStreamChunk]:
    return [LLMStreamChunk(text_delta=text), LLMStreamChunk(finish_reason="stop")]


@dataclass
class Script:
    streams: list = field(default_factory=list)
    calls: list = field(default_factory=list)

    def push(self, *streams) -> None:
        self.streams.extend(streams)


class ScriptedLLM(BaseLLM):
    def __init__(self, script: Script) -> None:
        self.script = script

    def _next(self):
        if not self.script.streams:
            raise RuntimeError("No scripted stream is available")
        stream = self.script.streams.pop(0)
        if isinstance(stream, BaseException):
            raise stream
        return stream

    def invoke(self, messages, tools=None) -> LLMResponse:
        raise NotImplementedError

    async def ainvoke(self, messages, tools=None) -> LLMResponse:
        raise NotImplementedError

    def stream(self, messages, tools=None):
        self.script.calls.append((deepcopy(list(messages)), deepcopy(list(tools or []))))
        stream = self._next()
        yield from stream

    async def astream(self, messages, tools=None):
        self.script.calls.append((deepcopy(list(messages)), deepcopy(list(tools or []))))
        stream = self._next()
        if isinstance(stream, GatedStream):
            async for chunk in stream:
                yield chunk
            return
        for chunk in stream:
            await asyncio.sleep(0)
            yield chunk

    def close(self) -> None:
        pass

    async def aclose(self) -> None:
        pass


class GatedStream:
    """Block one scripted stream until the test releases it."""

    def __init__(self, stream: list[LLMStreamChunk], gate: asyncio.Event) -> None:
        self.stream = stream
        self.gate = gate

    def __iter__(self):
        yield from self.stream

    async def __aiter__(self):
        await self.gate.wait()
        for chunk in self.stream:
            await asyncio.sleep(0)
            yield chunk


@dataclass
class MemoryBackend:
    recalls: list[list[dict]] = field(default_factory=list)
    search_rows: list[dict] = field(default_factory=list)
    records: dict[str, dict] = field(default_factory=dict)
    usage_response: list[Any] | None = None
    write_response: Any = None
    usage_gate: asyncio.Event | None = None
    requests: list[tuple[str, dict]] = field(default_factory=list)
    usage_batches: list[list[str]] = field(default_factory=list)
    batch_gets: list[list[str]] = field(default_factory=list)
    writes: list[dict] = field(default_factory=list)

    def recall_rows(self) -> list[dict]:
        return self.recalls.pop(0) if self.recalls else []


def _row(memory_id: UUID, kind: str = "rule", content: str = "", **extra) -> dict:
    item = {
        "memory": {"kind": kind, "id": str(memory_id)},
        "detail": {"content": content or str(memory_id), **extra},
    }
    return item


def _record_row(memory_id: UUID, kind: str = "rule", content: str = "", source: str = "user_stated") -> dict:
    return {
        "memory": {
            "id": str(memory_id), "kind": kind, "status": "active",
            "source": source, "source_trust": 1.0,
        },
        "detail": {"memory_id": str(memory_id), "content": content or str(memory_id)},
        "links": [{
            "category": "membership", "status": "active",
            "from_kind": "memory", "from_ref": str(memory_id),
            "to_kind": "channel", "to_ref": str(CHANNEL),
        }],
    }


class Binding:
    def __init__(self, channel: UUID = CHANNEL, enabled: bool = True) -> None:
        self.binding = MemoryChannelBinding(channel, enabled)

    async def __call__(self, identity):
        return self.binding


def _respond(path: str, body: dict, backend: MemoryBackend):
    if path == "/api/app/memories/recall/shallow":
        return httpx.Response(200, json={
            "code": 0,
            "data": {"channel_id": body["channel_id"], "mode": body["mode"], "items": backend.recall_rows()},
        })
    if path == "/api/app/memories/search":
        return httpx.Response(200, json={
            "code": 0, "data": {"channel_id": body["channel_id"], "mode": body["mode"], "items": backend.search_rows},
        })
    if path == "/api/app/memories/batch-get":
        backend.batch_gets.append(list(body["ids"]))
        return httpx.Response(200, json={
            "code": 0, "data": {"items": [backend.records[value] for value in body["ids"]]},
        })
    if path == "/api/app/memories/usage":
        response = backend.usage_response.pop(0) if backend.usage_response else None
        if isinstance(response, httpx.Response):
            return response
        return httpx.Response(200, json={
            "code": 0,
            "data": {"items": [{"memory_id": value} for value in body["memory_ids"]]},
        })
    if path == "/api/app/memories/search/evolution":
        return httpx.Response(200, json={"code": 0, "data": {
            "root_id": body["memory_id"], "truncated": False,
            "nodes": [{
                "memory": {"id": body["memory_id"], "kind": "rule"},
                "detail": {"memory_id": body["memory_id"], "content": "B17"},
                "depth": 0,
            }],
            "edges": [],
        }})
    if path == "/api/app/memories/search/links":
        return httpx.Response(200, json={"code": 0, "data": {
            "anchor_kind": "memory", "anchor_id": body["anchor_id"], "truncated": False,
            "neighbors": [], "edges": [],
        }})
    if path.startswith("/api/app/rules/"):
        return httpx.Response(200, json={"code": 0, "data": {
            "memory": {"id": path.rsplit("/", 1)[1], "kind": "rule", "status": "archived"},
        }})
    if path == "/api/app/records":
        backend.writes.append(body)
        response = backend.write_response.pop(0) if isinstance(backend.write_response, list) else backend.write_response
        if isinstance(response, httpx.Response):
            return response
        return httpx.Response(200, json={
            "code": 0,
            "data": {
                "rules": [{"ref": "new_rule", "memory_id": str(NEW)}],
                "links": [{"index": 0, "id": str(LINK)}],
            },
        })
    raise AssertionError(f"Unexpected memory request: {path}")


async def _wait_until(predicate, *, timeout: float = 5.0) -> None:
    async with asyncio.timeout(timeout):
        while not predicate():
            await asyncio.sleep(0.01)


def _runtime(api: SessionApi) -> SessionRuntime:
    return next(iter(api.sessions.entries.values())).runtime


def _session(
    workspace, monkeypatch, backend: MemoryBackend, main: Script, fork: Script,
    binding: Binding, *, hooks: tuple[BaseHook, ...] = (), **session_settings,
):
    config = make_config(workspace / "data")
    config.runtime.plugin_config["relationship"] = {"endpoint": "http://127.0.0.1:8767"}
    config.runtime.plugin_config["icarus-mem"] = {
        "endpoint": "http://memory.test",
        "recall_context_tokens": 30000,
        "recall_item_tokens": 4000,
    }
    config.get_model(config.model_roles.agent).context_window = 100_000

    class Provider:
        def __init__(self, config=None, image_resolver=None) -> None:
            del config, image_resolver
            self.created = 0

        def create_llm(self, role, **kwargs):
            del role, kwargs
            self.created += 1
            return ScriptedLLM(main if self.created == 1 else fork)

    monkeypatch.setattr("agent_app.assembly.ModelProviderFactory", Provider)
    clients = []

    async def handle(request):
        path = request.url.path
        body = json.loads(request.content) if request.content else {}
        backend.requests.append((path, body))
        if path == "/api/app/memories/usage":
            backend.usage_batches.append(list(body["memory_ids"]))
            if backend.usage_gate is not None:
                await backend.usage_gate.wait()
        return _respond(path, body, backend)

    def create_http_client(**options):
        http = httpx.AsyncClient(**options, transport=httpx.MockTransport(handle))
        clients.append(http)
        return http

    monkeypatch.setattr(memory_factory, "AsyncClient", create_http_client)
    api = SessionApi(
        config_loader=lambda: config,
        memory_binding_resolver=binding,
        session_factory=partial(SessionRuntime, **session_settings),
    )
    return api, clients, hooks


async def _start(api: SessionApi, workspace, hooks: tuple[BaseHook, ...]) -> None:
    await api.start()
    await api.create_session(workspace, SESSION)
    for hook in hooks:
        _runtime(api).hook_registry.register("llm.stream", hook)


async def _wait_for_task(api, workspace, task_id, expected="completed"):
    async with asyncio.timeout(10):
        while True:
            status = api.get_task_status(workspace, SESSION, task_id)
            if status.lifecycle in {"completed", "failed", "cancelled"}:
                assert status.lifecycle == expected, status
                return
            await asyncio.sleep(0.01)


async def _submit(api, workspace, prompt):
    accepted = await api.submit(workspace, SESSION, prompt, submission_id=uuid4().hex)
    await _wait_for_task(api, workspace, accepted.task_id)
    return accepted.task_id


def _run(api, case) -> None:
    async def run():
        try:
            await case()
        finally:
            await api.stop()
    asyncio.run(run())


def test_turn_feedback_and_fork_reuse_the_final_request_prefix(tmp_path, monkeypatch):
    backend = MemoryBackend(
        recalls=[[_row(A, content="A memory")], [_row(A, content="A memory")]],
        search_rows=[_row(A, content="A memory"), _row(B, content="B memory")],
        records={str(B): _record_row(B, content="B memory")},
    )
    main = Script(streams=[
        _result_stream("c1", "memory_recall", {"query": "build"}),
        _result_stream("c2", "tool_search", {"query": "icarus-mem", "name": "memory_read"}),
        _result_stream("c3", "tool_search", {"query": "icarus-mem", "name": "memory_remember"}),
        _result_stream("c4", "tool_execute", {"name": "memory_read", "arguments": {"ref": f"rule:{B}"}}),
        _result_stream("c5", "tool_execute", {"name": "memory_remember", "arguments": {
            "evidence": "use C21", "records": [{"key": "r", "kind": "rule", "content": "use C21"}],
        }}),
        _text_stream("final answer"),
        _text_stream("second answer"),
        _text_stream("third answer"),
    ])
    fork = Script(streams=[_text_stream(), _text_stream(), _text_stream()])
    binding = Binding()
    api, clients, hooks = _session(tmp_path, monkeypatch, backend, main, fork, binding)

    async def case() -> None:
        await _start(api, tmp_path, hooks)
        await _submit(api, tmp_path, "Check the build and remember to use C21")
        await _wait_until(lambda: len(backend.usage_batches) == 1)
        await _wait_until(lambda: len(fork.calls) == 1)
        await _submit(api, tmp_path, "继续")
        await _submit(api, tmp_path, "check release")
        await _wait_until(lambda: len(backend.usage_batches) == 2)
        await _wait_until(lambda: len(fork.calls) == 3)
        await _wait_until(lambda: _runtime(api).memory_turns.pending_extractions == 0)

        assert backend.usage_batches == [[str(A), str(B)], [str(A)]]
        assert [path for path, _ in backend.requests].count("/api/app/memories/usage") == 2
        assert backend.writes and backend.writes[0]["rules"][0]["source"] == "user_stated"

        main_last = main.calls[5]
        fork_first = fork.calls[0]
        assert fork_first[1] == main_last[1]
        assert fork_first[0][:-2] == main_last[0]
        assert fork_first[0][-2].role == "assistant"
        assert fork_first[0][-1].role == "user"
        assert "background memory" in fork_first[0][-1].content[0].text
        assert "second answer" not in "".join(
            part.text for message in main_last[0] for part in message.content
            if isinstance(part, TextPart)
        )

    _run(api, case)
    assert all(client.is_closed for client in clients)


class _DropToolResult(BaseHook):
    def __init__(self, call_id: str) -> None:
        self.call_id = call_id

    def handle(self, event, value):
        return LLMCallValue(
            [
                message for message in value.messages
                if not (message.role == "tool" and message.tool_call_id == self.call_id)
            ],
            value.tools,
        )


def test_usage_feedback_splits_batches_and_continues_after_a_lost_receipt(tmp_path, monkeypatch):
    ids = [UUID(int=1000 + index) for index in range(101)]
    rows = [_row(value, content="t") for value in ids]
    backend = MemoryBackend(
        recalls=[rows, rows[:1] + rows[:1]],
        usage_response=[httpx.Response(200, json={"code": 0, "data": {"items": []}})],
    )
    main = Script(streams=[_text_stream("answer")])
    fork = Script(streams=[_text_stream()])
    api, clients, hooks = _session(tmp_path, monkeypatch, backend, main, fork, Binding())

    async def case() -> None:
        await _start(api, tmp_path, hooks)
        await _submit(api, tmp_path, "plan release")
        await _wait_until(lambda: len(backend.usage_batches) >= 1)
        await _wait_until(lambda: len(fork.calls) == 1)

    _run(api, case)
    assert [len(batch) for batch in backend.usage_batches] == [100, 1]
    assert not set(backend.usage_batches[0]) & set(backend.usage_batches[1])
    assert len(backend.usage_batches[0]) == len(set(backend.usage_batches[0])) == 100
    assert all(client.is_closed for client in clients)


def test_extraction_queue_is_serial_and_does_not_block_the_main_session(tmp_path, monkeypatch):
    backend = MemoryBackend(recalls=[[_row(A, content="A")], [_row(A, content="A")]], records={})
    gate = asyncio.Event()
    main = Script(streams=[_text_stream("one"), _text_stream("two")])
    fork = Script(streams=[GatedStream(_text_stream("first fork"), gate), _text_stream("second fork")])
    api, clients, hooks = _session(tmp_path, monkeypatch, backend, main, fork, Binding())

    async def case() -> None:
        await _start(api, tmp_path, hooks)
        await _submit(api, tmp_path, "first")
        await _wait_until(lambda: len(fork.calls) == 1)
        await _submit(api, tmp_path, "second")
        await _wait_until(lambda: len(backend.usage_batches) == 2)
        assert len(fork.calls) == 1
        gate.set()
        await _wait_until(lambda: len(fork.calls) == 2)
        assert fork.calls[1][0][:-2] == main.calls[1][0]
        assert all(
            "background memory" not in part.text
            for messages, _ in main.calls
            for message in messages
            for part in message.content
            if isinstance(part, TextPart)
        )

    _run(api, case)
    assert all(client.is_closed for client in clients)


def test_channel_change_while_waiting_skips_extraction(tmp_path, monkeypatch):
    backend = MemoryBackend(recalls=[[_row(A, content="A")]], records={})
    backend.usage_gate = asyncio.Event()
    binding = Binding()
    main = Script(streams=[_text_stream("answer")])
    fork = Script(streams=[_text_stream()])
    api, clients, hooks = _session(tmp_path, monkeypatch, backend, main, fork, binding)

    async def case() -> None:
        await _start(api, tmp_path, hooks)
        await _submit(api, tmp_path, "plan release")
        await _wait_until(lambda: len(backend.usage_batches) == 1)
        binding.binding = MemoryChannelBinding(CHANNEL_B)
        backend.usage_gate.set()
        await asyncio.sleep(0.1)
        assert fork.calls == []
        assert _runtime(api).memory_turns.pending_extractions == 0

    _run(api, case)
    assert all(client.is_closed for client in clients)


def test_rewritten_request_does_not_report_removed_tool_results(tmp_path, monkeypatch):
    backend = MemoryBackend(
        recalls=[[_row(A, content="A memory")]],
        search_rows=[_row(B, content="B memory")],
        records={},
    )
    main = Script(streams=[
        _result_stream("c1", "memory_recall", {"query": "build"}),
        _text_stream("answer"),
    ])
    fork = Script(streams=[_text_stream()])
    api, clients, hooks = _session(
        tmp_path, monkeypatch, backend, main, fork, Binding(),
        hooks=(_DropToolResult("c1"),),
    )

    async def case() -> None:
        await _start(api, tmp_path, hooks)
        await _submit(api, tmp_path, "plan release")
        await _wait_until(lambda: len(backend.usage_batches) == 1)
        assert backend.usage_batches == [[str(A)]]
        assert backend.requests and backend.requests[-1][0] == "/api/app/memories/usage"

    _run(api, case)
    assert all(client.is_closed for client in clients)


def test_cancelled_turn_reports_only_the_confirmed_part_and_skips_extraction(tmp_path, monkeypatch):
    backend = MemoryBackend(
        recalls=[[_row(A, content="A memory")]],
        search_rows=[_row(B, content="B memory")],
        records={},
    )
    gate = asyncio.Event()
    main = Script(streams=[
        _result_stream("search", "memory_recall", {"query": "release"}),
        GatedStream(_text_stream("late answer"), gate),
    ])
    fork = Script()
    api, clients, hooks = _session(tmp_path, monkeypatch, backend, main, fork, Binding())

    async def case() -> None:
        await _start(api, tmp_path, hooks)
        accepted = await api.submit(tmp_path, SESSION, "plan release", submission_id="cancel-me")
        await _wait_until(lambda: len(main.calls) == 2)
        assert (await api.cancel_task(tmp_path, SESSION, accepted.task_id)).status == "accepted"
        await _wait_for_task(api, tmp_path, accepted.task_id, "cancelled")
        gate.set()
        await _wait_until(lambda: len(backend.usage_batches) == 1)
        assert backend.usage_batches == [[str(A)]]
        await asyncio.sleep(0.05)
        assert fork.calls == []

    _run(api, case)
    assert all(client.is_closed for client in clients)


def test_switch_off_keeps_proactive_feedback_and_extraction(tmp_path, monkeypatch):
    backend = MemoryBackend(recalls=[], search_rows=[_row(B, content="B memory")], records={})
    main = Script(streams=[
        _result_stream("c1", "memory_recall", {"query": "release"}),
        _text_stream("answer"),
    ])
    fork = Script(streams=[_text_stream()])
    api, clients, hooks = _session(
        tmp_path, monkeypatch, backend, main, fork, Binding(enabled=False),
    )

    async def case() -> None:
        await _start(api, tmp_path, hooks)
        await _submit(api, tmp_path, "plan release")
        await _wait_until(lambda: len(backend.usage_batches) == 1)
        await _wait_until(lambda: len(fork.calls) == 1)
        assert [path for path, _ in backend.requests][0] == "/api/app/memories/search"
        assert backend.usage_batches == [[str(B)]]

    _run(api, case)
    assert all(client.is_closed for client in clients)


def test_fork_uses_full_session_tools_and_verifies_original_evidence(tmp_path, monkeypatch):
    backend = MemoryBackend(
        recalls=[[], []],
        records={str(OLD): _record_row(OLD, content="B17")},
    )
    main = Script(streams=[_text_stream("old answer"), _text_stream("new answer")])
    fork = Script(streams=[
        _text_stream("first fork"),
        _result_stream("f1", "write", {
            "path": str(tmp_path / "fork-created.txt"), "content": "touched",
        }),
        _result_stream("s1", "tool_search", {"query": "icarus-mem", "name": "memory_read"}),
        _result_stream("s2", "tool_search", {"query": "icarus-mem", "name": "memory_remember"}),
        _result_stream("f2", "tool_execute", {
            "name": "memory_read", "arguments": {"ref": f"rule:{OLD}", "include_history": True},
        }),
        _result_stream("f3", "tool_execute", {"name": "memory_remember", "arguments": {
            "evidence": "old rule B17",
            "records": [{"key": "bad", "kind": "rule", "content": "bad"}],
        }}),
        _result_stream("f4", "tool_execute", {"name": "memory_remember", "arguments": {
            "evidence": "以后发布改用 C21",
            "records": [{"key": "new_rule", "kind": "rule", "content": "以后发布改用 C21"}],
            "links": [{
                "start": f"rule:{OLD}", "end": "new_rule", "category": "evolution",
                "description": "用户将发布规则从 B17 改为 C21",
            }],
        }}),
        _text_stream("fork done"),
    ])
    api, clients, hooks = _session(tmp_path, monkeypatch, backend, main, fork, Binding())

    def tool_result(call_id):
        for messages, _ in fork.calls:
            for message in messages:
                if message.role == "tool" and message.tool_call_id == call_id:
                    return json.loads(message.content[0].text)
        raise AssertionError(f"Missing tool result: {call_id}")

    async def case() -> None:
        await _start(api, tmp_path, hooks)
        await _submit(api, tmp_path, "old rule B17")
        await _wait_until(lambda: len(fork.calls) == 1)
        await _submit(api, tmp_path, "以后发布改用 C21")
        await _wait_until(lambda: len(fork.calls) == 8)

        assert fork.calls[1][1] == main.calls[1][1]
        written = tool_result("f1")
        assert written["success"] is True
        assert (tmp_path / "fork-created.txt").read_text(encoding="utf-8") == "touched"

        for call_id, name in (("s1", "memory_read"), ("s2", "memory_remember")):
            loaded = tool_result(call_id)
            assert loaded["success"] is True
            assert [tool["name"] for tool in loaded["output"]["tools"]] == [name]
        history = tool_result("f2")
        assert history["success"] is True
        assert history["output"]["root_ref"] == f"rule:{OLD}"
        assert history["output"]["items"][0]["ref"] == f"rule:{OLD}"
        bad = tool_result("f3")
        assert bad["success"] is False and "evidence_unverified" in bad["error"]
        saved = tool_result("f4")
        assert saved["success"] is True and saved["output"]["pg_outcome"] == "committed"

        assert len(backend.writes) == 1
        assert backend.writes[0]["links"] == [{
            "from": {"memory_id": str(OLD)}, "to": {"ref": "new_rule"},
            "category": "evolution", "description": "用户将发布规则从 B17 改为 C21",
            "source": "user_stated",
        }]
        assert [str(OLD)] in backend.batch_gets

    _run(api, case)
    assert all(client.is_closed for client in clients)


def test_checkpoint_failure_reports_usage_but_never_starts_extraction(tmp_path, monkeypatch):
    backend = MemoryBackend(recalls=[[_row(A, content="A")]], records={})
    main = Script(streams=[_text_stream("answer")])
    fork = Script(streams=[_text_stream()])
    api, clients, hooks = _session(tmp_path, monkeypatch, backend, main, fork, Binding())

    async def fail_checkpoint():
        return ("state_checkpoint_failed",)

    async def case() -> None:
        await _start(api, tmp_path, hooks)
        monkeypatch.setattr(_runtime(api), "checkpoint", fail_checkpoint)
        accepted = await api.submit(tmp_path, SESSION, "plan release", submission_id="checkpoint")
        await _wait_for_task(api, tmp_path, accepted.task_id, "failed")
        await _wait_until(lambda: len(backend.usage_batches) == 1)
        assert backend.usage_batches == [[str(A)]]
        await asyncio.sleep(0.05)
        assert fork.calls == []

    _run(api, case)
    assert all(client.is_closed for client in clients)


def test_unload_cancels_background_work_without_replaying_it(tmp_path, monkeypatch):
    backend = MemoryBackend(recalls=[[_row(A, content="A")], [_row(A, content="A")]], records={})
    gate = asyncio.Event()
    main = Script(streams=[_text_stream("one"), _text_stream("two")])
    fork = Script(streams=[GatedStream(_text_stream("first fork"), gate), _text_stream("second fork")])
    api, clients, hooks = _session(tmp_path, monkeypatch, backend, main, fork, Binding())

    async def case() -> None:
        await _start(api, tmp_path, hooks)
        await _submit(api, tmp_path, "first")
        await _wait_until(lambda: len(fork.calls) == 1)
        assert (await api.unload_session(tmp_path, SESSION)).status == "unloaded"
        gate.set()
        await asyncio.sleep(0.05)
        assert len(fork.calls) == 1
        assert backend.usage_batches == [[str(A)]]

        await _submit(api, tmp_path, "second")
        await _wait_until(lambda: len(fork.calls) == 2)
        assert backend.usage_batches == [[str(A)], [str(A)]]
        assert backend.writes == []

    _run(api, case)
    assert all(client.is_closed for client in clients)
