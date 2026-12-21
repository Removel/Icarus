import asyncio
import json

import pytest

from icarus.core.agents import (
    AgentCompletedEvent,
    AgentMessageCompletedEvent,
    AgentResponse,
    AgentTextDeltaEvent,
)
from agent_app.plugins.persistence import (
    SessionIdentity,
)
from agent_app.application.session_runtime import (
    DEFAULT_SYSTEM_PROMPT,
    SessionRuntime,
)
from agent_app.config import (
    ConfigModel,
    LLMConfig,
    ModelSettings,
    ThinkMode,
)
from icarus.core.models.messages import ImagePart, Message, TextPart, ToolCall, Usage


def make_config(data_dir) -> ConfigModel:
    model = LLMConfig(
        model_name="test-model",
        context_window=128000,
        max_tokens=1024,
        temperature=0,
        default_think_level=ThinkMode.LOW,
    )
    return ConfigModel(
        openai_base_url="https://openai.example.com/v1",
        anthropic_base_url="https://anthropic.example.com",
        icarus_data_dir=data_dir,
        model_settings=ModelSettings(thinking=model, perception=model),
    )


def test_prompt_plugin_is_initialized_with_private_instructions_and_frozen_workspace(tmp_path):
    async def run():
        (tmp_path / "AGENTS.md").write_text("WORKSPACE-OLD")
        runtime = SessionRuntime(SessionIdentity.create(tmp_path, "prompt-test"),
            config=make_config(tmp_path / "data"), publish_update=lambda update: asyncio.sleep(0), instructions="CALLER-PRIVATE")
        await runtime.start()
        try:
            prompt = runtime.runtime_host.get_plugin("prompt")
            board = runtime.runtime_host.get_plugin("blackboard")
            assert "WORKSPACE-OLD" in prompt._system_prompt
            assert "CALLER-PRIVATE" in prompt._system_prompt
            assert "prompt" in board.required_context_sources
            assert "prompt" in board.fatal_context_sources
            before = prompt._system_prompt
            (tmp_path / "AGENTS.md").write_text("WORKSPACE-NEW")
            assert prompt._system_prompt == before
        finally:
            await runtime.stop("test")
    asyncio.run(run())


def test_default_system_prompt保留通用约束而不绑定业务插件():
    assert "authorization" in DEFAULT_SYSTEM_PROMPT
    assert "Verify completion" in DEFAULT_SYSTEM_PROMPT
    assert "Never invent" in DEFAULT_SYSTEM_PROMPT
    assert "长期记忆" not in DEFAULT_SYSTEM_PROMPT
    assert "memory_recall" not in DEFAULT_SYSTEM_PROMPT
    assert "tool_search" in DEFAULT_SYSTEM_PROMPT
    assert "tool_execute" in DEFAULT_SYSTEM_PROMPT
    assert "each Run" in DEFAULT_SYSTEM_PROMPT


def test_session_reports_missing_resident_tools_before_ready(tmp_path, caplog):
    async def run():
        runtime = SessionRuntime(SessionIdentity.create(tmp_path, "resident-diagnostics"),
            config=make_config(tmp_path / "data"), publish_update=lambda update: asyncio.sleep(0))
        finalize = runtime.runtime_host.before_ready

        async def without_insert(host):
            runtime.tool_registry.unregister("insert")
            await finalize(host)

        runtime.runtime_host.before_ready = without_insert
        await runtime.start()
        try:
            assert "Session resident tools missing: names=insert;" in caplog.text
            assert runtime.tool_registry.get("insert") is None
            assert runtime.is_running
        finally:
            await runtime.stop("test")
    asyncio.run(run())


def test_default_system_prompt要求普通聊天简短自然():
    assert "Be natural, concise and direct" in DEFAULT_SYSTEM_PROMPT
    assert "give full steps, risks and evidence when needed" in DEFAULT_SYSTEM_PROMPT
    assert "Reply in the user's language" in DEFAULT_SYSTEM_PROMPT


class AgentStub:
    async def astream(self, **kwargs):
        prompt = kwargs["input_prompt"]
        message = Message("assistant", [TextPart(f"answer:{prompt}")])
        yield AgentTextDeltaEvent(step=1, text="answer")
        yield AgentMessageCompletedEvent(step=1, message=message)
        yield AgentCompletedEvent(
            step=1,
            response=AgentResponse(
                message=message,
                usage=Usage(10, 2),
                last_usage=Usage(10, 2),
                finish_reason="stop",
                steps=1,
                messages=[Message("user", [TextPart(prompt)]), message],
                task_message_start=0,
            ),
        )


def test_session_static_guidance_is_in_system_not_each_user_prompt(tmp_path):
    async def run():
        captured = []

        class CaptureAgent:
            async def astream(self, **kwargs):
                captured.append((kwargs["system_prompt"], kwargs["input_prompt"]))
                message = Message("assistant", [TextPart("ok")])
                yield AgentCompletedEvent(
                    step=1,
                    response=AgentResponse(
                        message=message, usage=Usage(10, 2), last_usage=Usage(10, 2),
                        finish_reason="stop", steps=1,
                        messages=[Message("user", [TextPart(kwargs["input_prompt"])]), message],
                        task_message_start=0,
                    ),
                )

        updates = []
        async def publish(update):
            updates.append(update)

        runtime = SessionRuntime(
            SessionIdentity.create(tmp_path, "static-guidance"),
            config=make_config(tmp_path / "data"),
            publish_update=publish,
        )
        await runtime.start()
        runtime.runtime_host.get_plugin("agent").agent_factory.get_agent = (
            lambda role: CaptureAgent()
        )
        try:
            for prompt in ("first", "second"):
                accepted = await runtime.submit(prompt)
                for _ in range(200):
                    if any(
                        update.type == "task.finished"
                        and update.task_id == accepted.task_id
                        for update in updates
                    ) and not runtime.snapshot().has_work:
                        break
                    await asyncio.sleep(0.01)
                else:
                    raise AssertionError("task did not finish")
        finally:
            await runtime.stop("test", timeout=1)
        return captured

    captured = asyncio.run(run())
    assert len(captured) == 2
    assert captured[0][0] == captured[1][0]
    for system, user in captured:
        assert "## session/" in system
        for section in ("builtin-tool-use", "process-use", "skill-discovery"):
            assert section in system
            assert section not in user


def test_scope_rules_are_delivered_only_with_tool_search(tmp_path):
    async def run():
        runtime = SessionRuntime(SessionIdentity.create(tmp_path, "scope-guidance"),
            config=make_config(tmp_path / "data"), publish_update=lambda update: asyncio.sleep(0))
        await runtime.start()
        try:
            system = runtime.runtime_host.get_plugin("prompt")._system_prompt
            guidance = "start means spawned, not application readiness"
            assert guidance not in system
            result = runtime.tool_search.invoke({"query": "process", "name": "background_process"})
            assert result.success
            assert guidance in result.output["scope_guidance"]
            assert runtime.tool_search.finalize_loaded_tools(result).metadata["tools_loaded"] == ["background_process"]
            for name in runtime.tool_registry.names():
                definition = runtime.tool_registry.get(name).definition
                owned_text = definition.description + json.dumps(definition.input_schema, ensure_ascii=False)
                assert not any('\u4e00' <= char <= '\u9fff' for char in owned_text), name
            for scope in ("skill", "process"):
                scope_guidance = runtime.tool_search.invoke({"query": scope}).output["scope_guidance"]
                assert not any('\u4e00' <= char <= '\u9fff' for char in scope_guidance), scope
        finally:
            await runtime.stop("test", timeout=1)
    asyncio.run(run())


@pytest.mark.parametrize("value", [None, "x" * 8193])
def test_invalid_scope_rules_fail_assembly_without_logging_content(tmp_path, monkeypatch, caplog, value):
    from agent_app.contracts.prompt import PromptError
    from agent_app.plugins.process.plugin import ProcessPlugin
    monkeypatch.setattr(ProcessPlugin, "tool_scope_guidance", lambda self: value)
    async def run():
        runtime = SessionRuntime(SessionIdentity.create(tmp_path, "invalid-rules"),
            config=make_config(tmp_path / "data"), publish_update=lambda update: asyncio.sleep(0))
        try:
            with pytest.raises(PromptError, match="Tool scope guidance"):
                await runtime.start()
        finally:
            await runtime.stop("test")
    asyncio.run(run())
    assert "x" * 100 not in caplog.text


def test_scope_guidance_is_not_sampled_without_registered_deferred_tools(tmp_path, monkeypatch):
    from agent_app.plugins.process.plugin import ProcessPlugin
    def unexpected(self):
        raise AssertionError("Unavailable tool scope must not be sampled")
    monkeypatch.setattr(ProcessPlugin, "tool_scope_guidance", unexpected)
    async def run():
        runtime = SessionRuntime(SessionIdentity.create(tmp_path, "missing-scope"),
            config=make_config(tmp_path / "data"), publish_update=lambda update: asyncio.sleep(0))
        finalize = runtime.runtime_host.before_ready
        async def without_process_tool(host):
            runtime.tool_registry.unregister("background_process")
            await finalize(host)
        runtime.runtime_host.before_ready = without_process_tool
        await runtime.start()
        try:
            assert runtime.tool_search._catalog.search("background_process") == ()
            assert runtime.tool_search._catalog.guidance("process") == ""
        finally:
            await runtime.stop("test")
    asyncio.run(run())


def test_session_runtime使用runtime_update并保留单session行为(tmp_path):
    async def run():
        updates = []

        async def publish(update):
            updates.append(update)

        identity = SessionIdentity.create(tmp_path, "session-1")
        runtime = SessionRuntime(
            identity,
            config=make_config(tmp_path / "data"),
            publish_update=publish,
        )
        await runtime.start()
        runtime.runtime_host.get_plugin("agent").agent_factory.get_agent = (
            lambda role: AgentStub()
        )
        accepted = await runtime.submit("hello")
        for _ in range(100):
            if any(
                update.type == "task.finished"
                and update.task_id == accepted.task_id
                for update in updates
            ) and not runtime.snapshot().has_work:
                break
            await asyncio.sleep(0.01)
        before_stop = runtime.snapshot()
        graph = runtime.runtime_host.graph_snapshot
        await runtime.stop("test", timeout=1)
        return runtime, updates, before_stop, graph

    runtime, updates, snapshot, graph = asyncio.run(run())

    assert [update.type for update in updates] == [
        "task.accepted",
        "task.started",
        "assistant.text_delta",
        "assistant.message",
        "task.usage",
        "task.finished",
    ]
    assert all(update.session_id == "session-1" for update in updates)
    assert snapshot.has_work is False
    assert graph is not None
    assert "runtime-update" in {item.plugin_id for item in graph.plugins}
    assert "mcp" in {item.plugin_id for item in graph.plugins}
    assert "icarus-mem" in {item.plugin_id for item in graph.plugins}
    assert "process" in {item.plugin_id for item in graph.plugins}
    assert "background_process" in runtime.tool_registry.names()
    assert runtime.is_running is False


def test_session_runtime将mcp作为标准内置plugin并透传配置(tmp_path):
    config = make_config(tmp_path / "data")
    config.mcp_servers = {
        "blender": {"url": "http://127.0.0.1:9876/mcp"}
    }
    identity = SessionIdentity.create(tmp_path, "session-1")
    runtime = SessionRuntime(
        identity,
        config=config,
        publish_update=lambda update: asyncio.sleep(0),
    )

    assert "mcp" in runtime.runtime_host.required_plugin_ids
    assert runtime.runtime_host.graph.plugin_configs["mcp"]["servers"] == (
        config.mcp_servers
    )


def test_session_runtime无mcp_server时仍注册稳定入口(tmp_path):
    async def run():
        runtime = SessionRuntime(
            SessionIdentity.create(tmp_path, "session-empty-mcp"),
            config=make_config(tmp_path / "data"),
            publish_update=lambda update: asyncio.sleep(0),
        )
        await runtime.start()
        names = runtime.tool_registry.names()
        await runtime.stop("test", timeout=1)
        return names

    names = asyncio.run(run())
    assert "mcp_tool_list" in names
    assert "mcp_tool_search" in names
    assert "mcp_tool_execute" in names
    assert "tool_search" in names
    assert "tool_execute" in names
    assert "blackboard_list" in names
    assert "blackboard_read" in names


def test_session_runtime_ready前绑定工具面catalog和全量registry(tmp_path):
    async def run():
        runtime = SessionRuntime(
            SessionIdentity.create(tmp_path, "session-tool-surface"),
            config=make_config(tmp_path / "data"),
            publish_update=lambda update: asyncio.sleep(0),
        )
        await runtime.start()
        search = runtime.tool_registry.get("tool_search")
        execute = runtime.tool_registry.get("tool_execute")
        description = search.definition.description
        blackboard = search.invoke({"query": "blackboard"})
        resident = search.invoke({"query": "builtin-tools"})
        snapshot = runtime.runtime_host.graph_snapshot
        await runtime.stop("test", timeout=1)
        return description, blackboard, resident, execute, runtime, snapshot

    description, blackboard, resident, execute, runtime, snapshot = asyncio.run(run())
    assert "blackboard(2): blackboard_list, blackboard_read" in description
    assert blackboard.success is True
    assert blackboard.metadata["tools_loaded"] == [
        "blackboard_list",
        "blackboard_read",
    ]
    assert "tools_loaded" not in resident.metadata
    assert execute._registry is runtime.tool_registry
    assert snapshot is not None
    assert ("blackboard_list", "blackboard") in snapshot.tools


def test_session_runtime配置mcp后注册三个固定工具(tmp_path):
    config = make_config(tmp_path / "data")
    config.mcp_servers = {
        "blender": {"url": "http://127.0.0.1:9876/mcp"}
    }

    async def run():
        runtime = SessionRuntime(
            SessionIdentity.create(tmp_path, "session-mcp"),
            config=config,
            publish_update=lambda update: asyncio.sleep(0),
        )
        await runtime.start()
        plugin = runtime.runtime_host.get_plugin("mcp")
        names = runtime.tool_registry.names()
        bridge_started = plugin.bridge.is_running
        await runtime.stop("test", timeout=1)
        return names, bridge_started

    names, bridge_started = asyncio.run(run())
    assert "mcp_tool_list" in names
    assert "mcp_tool_search" in names
    assert "mcp_tool_execute" in names
    assert bridge_started is False


def test_session_runtime_stop可重复调用(tmp_path):
    async def run():
        identity = SessionIdentity.create(tmp_path, "session-1")
        runtime = SessionRuntime(
            identity,
            config=make_config(tmp_path / "data"),
            publish_update=lambda update: asyncio.sleep(0),
        )
        await runtime.start()
        await runtime.stop("first", timeout=1)
        await runtime.stop("second", timeout=1)
        return runtime

    assert asyncio.run(run()).is_running is False


def test_session_runtime向当前task追加用户steer(tmp_path):
    async def run():
        runtime = SessionRuntime(
            SessionIdentity.create(tmp_path, "session-steer"),
            config=make_config(tmp_path / "data"),
            publish_update=lambda update: asyncio.sleep(0),
        )
        before_start = await runtime.steer_task("task-1", "before start")
        await runtime.start()
        agent = runtime.runtime_host.get_plugin("agent")
        channel = agent.task_channels.create("task-1")
        channel.mark_preparing_context()
        channel.start_run("run-1")

        image = ImagePart("assets/image.png", "asset", "image/png")
        accepted = await runtime.steer_task(
            "task-1", "only tests", [image],
            display_text="only [#image1]", submission_id="steer-1"
        )
        batch = channel.drain_context(applied_before_step=2)
        await runtime.stop("test", timeout=1)
        return before_start, accepted, batch

    before_start, accepted, batch = asyncio.run(run())

    assert before_start.status == "not_running"
    assert accepted.status == "accepted"
    assert accepted.run_id == "run-1"
    assert batch is not None
    assert batch.records[0].kind == "user_correction"
    assert batch.records[0].content == "only tests"
    assert batch.records[0].input_images == (
        ImagePart("assets/image.png", "asset", "image/png"),
    )
    assert batch.records[0].display_text == "only [#image1]"
    assert batch.records[0].event_id == "steer-1"


def test_session_runtime旧steer调用生成非空唯一event_id(tmp_path):
    async def run():
        runtime = SessionRuntime(
            SessionIdentity.create(tmp_path, "session-steer-legacy"),
            config=make_config(tmp_path / "data"),
            publish_update=lambda update: asyncio.sleep(0),
        )
        await runtime.start()
        agent = runtime.runtime_host.get_plugin("agent")
        channel = agent.task_channels.create("task-1")
        channel.mark_preparing_context()
        channel.start_run("run-1")
        await runtime.steer_task("task-1", "first")
        await runtime.steer_task("task-1", "second")
        batch = channel.drain_context(applied_before_step=2)
        await runtime.stop("test", timeout=1)
        return batch

    batch = asyncio.run(run())

    assert batch is not None
    event_ids = [record.event_id for record in batch.records]
    assert all(event_ids)
    assert len(set(event_ids)) == 2


def test_session_runtime_e2e持久化完整agent_run历史(tmp_path):
    class ToolTranscriptAgent:
        async def astream(self, **kwargs):
            prompt = kwargs["input_prompt"]
            tool_call = ToolCall("call-1", "read", {"path": "settings.json"})
            final = Message("assistant", [TextPart("final answer")])
            yield AgentCompletedEvent(
                step=2,
                response=AgentResponse(
                    message=final,
                    last_usage=Usage(999, 100),
                    messages=[
                        Message("user", [TextPart(prompt)]),
                        Message("assistant", [], tool_calls=[tool_call]),
                        Message("tool", [TextPart("tool result")], tool_call_id="call-1"),
                        Message("user", [TextPart("<runtime_context>secret context</runtime_context>")]),
                        final,
                    ],
                    task_message_start=0,
                    steps=2,
                ),
            )

    async def run():
        identity = SessionIdentity.create(tmp_path, "session-product")
        runtime = SessionRuntime(
            identity,
            config=make_config(tmp_path / "data"),
            publish_update=lambda update: asyncio.sleep(0),
        )
        await runtime.start()
        runtime.runtime_host.get_plugin("agent").agent_factory.get_agent = (
            lambda role: ToolTranscriptAgent()
        )
        accepted = await runtime.submit("original user text")
        for _ in range(200):
            if not runtime.snapshot().has_work:
                break
            await asyncio.sleep(0.01)
        await runtime.checkpoint()
        state_path = (
            runtime.persistence.resolver.session_dir(identity)
            / "plugin-state"
            / "blackboard.json"
        )
        state = json.loads(state_path.read_text(encoding="utf-8"))
        messages = runtime.runtime_host.get_plugin("blackboard").get_messages()
        tools = set(runtime.tool_registry.names())
        await runtime.stop("test", timeout=1)
        return accepted, messages, state, tools

    accepted, messages, state, tools = asyncio.run(run())
    assert accepted.task_id
    assert [message.role for message in messages] == [
        "user", "assistant", "tool", "user", "assistant"
    ]
    assert "original user text" in messages[0].content[0].text
    assert messages[1].tool_calls[0].id == "call-1"
    assert messages[2].tool_call_id == "call-1"
    assert messages[2].content == [TextPart("tool result")]
    assert "secret context" in messages[3].content[0].text
    assert messages[-1] == Message("assistant", [TextPart("final answer")])
    stored = state["state"]["messages"]
    assert [item["role"] for item in stored] == [
        "user", "assistant", "tool", "user", "assistant"
    ]
    serialized = json.dumps(state, ensure_ascii=False)
    assert "tool result" in serialized
    assert "secret context" in serialized
    assert {"blackboard_list", "blackboard_read"}.issubset(tools)
