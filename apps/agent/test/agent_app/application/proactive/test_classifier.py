import asyncio
from datetime import UTC, datetime
import json
from math import inf, nan

import pytest

from agent_app.application.proactive import (
    DEFAULT_ALLOWED_ACTIONS, CallbackRetryQueue, ChannelInfo, ChannelTaskRecord, IncomingEvent,
    LlmEventClassifier, MemorySnippet, ProactiveOrchestrator, RouteDecision, SessionInbox,
)
from agent_app.config import ConfigModel, LLMConfig, ModelSettings, ThinkMode
from agent_app.model_provider.factory import LLMFactory
from icarus.core.llm import BaseLLM
from icarus.core.models.messages import LLMResponse, Message, TextPart, ToolCall, Usage


class FakeLLM(BaseLLM):
    def __init__(self, outcome: LLMResponse | BaseException | None = None, *, delay_sec: float = 0.0) -> None:
        self.outcome = outcome
        self.delay_sec = delay_sec
        self.calls: list[tuple[list[Message], object]] = []
        self.closed = False
        self.aclosed = False

    def invoke(self, messages, tools=None):
        raise NotImplementedError

    async def ainvoke(self, messages, tools=None):
        self.calls.append((messages, tools))
        if self.delay_sec > 0:
            await asyncio.sleep(self.delay_sec)
        if isinstance(self.outcome, BaseException):
            raise self.outcome
        assert self.outcome is not None
        return self.outcome

    def stream(self, messages, tools=None):
        raise NotImplementedError

    async def astream(self, messages, tools=None):
        raise NotImplementedError
        if False:
            yield

    def close(self) -> None:
        self.closed = True

    async def aclose(self) -> None:
        self.aclosed = True


def _response(
    text: str, *, tool_calls: list[ToolCall] | None = None, finish_reason: str | None = "stop",
) -> LLMResponse:
    return LLMResponse(
        message=Message("assistant", [TextPart(text)], tool_calls=tool_calls or []),
        usage=Usage(10, 5),
        finish_reason=finish_reason,  # type: ignore[arg-type]
    )


def _event(tmp_path, event_id: str = "evt-1", **overrides) -> IncomingEvent:
    fields = {
        "event_id": event_id,
        "source": "qq",
        "priority": "normal",
        "content": "Check release status",
        "sender": "Alice",
        "workspace_path": str(tmp_path / "workspace"),
    }
    fields.update(overrides)
    return IncomingEvent(**fields)


def _task(
    tmp_path, task_id: str, channel_id: str, *, session_id: str | None = "sess-1",
    status: str = "running", title: str = "Active task", workspace_name: str = "workspace",
) -> ChannelTaskRecord:
    now = datetime.now(UTC)
    ws_path = str(tmp_path / workspace_name)
    ev = IncomingEvent(task_id, "qq", "normal", title, "Bob", ws_path, channel_id=channel_id)
    return ChannelTaskRecord(
        task_id=task_id,
        channel_id=channel_id,
        event_id=task_id,
        title=title,
        owner_session_id=session_id,
        status=status,  # type: ignore[arg-type]
        blocked_by=(),
        event=ev,
        summary=None,
        error=None,
        created_at=now,
        updated_at=now,
    )


def _factory(outcomes):
    queue = list(outcomes)
    created: list[FakeLLM] = []

    def provide() -> BaseLLM:
        item = queue.pop(0) if len(queue) > 1 else queue[0]
        llm = item if isinstance(item, FakeLLM) else FakeLLM(item)
        created.append(llm)
        return llm

    return provide, created


def test_constructor_rejects_invalid_bounds():
    provider, _ = _factory([_response("{}")])
    for bad_timeout in (0, -1, nan, inf, True):
        with pytest.raises(ValueError):
            LlmEventClassifier(provider, timeout_sec=bad_timeout)
    for kwarg in (
        "max_event_chars", "max_channels", "max_tasks", "max_rules", "max_rule_chars", "max_response_chars",
    ):
        for bad_val in (0, -5, True):
            with pytest.raises(ValueError):
                LlmEventClassifier(provider, **{kwarg: bad_val})


def test_rule_prefilter_skips_llm_for_blank_and_ignored_inputs(tmp_path):
    async def run():
        provider, created = _factory([_response("{}")])
        classifier = LlmEventClassifier(
            provider,
            ignored_sources=["  RSS ", ""],
            ignored_senders=["SpamBot"],
        )
        blank = _event(tmp_path, "e1", content="   \n\t ")
        src_hit = _event(tmp_path, "e2", source="rss")
        sender_hit = _event(tmp_path, "e3", sender=" spambot ")

        assert (await classifier.classify(blank, (), (), ())).action == "ignore"
        assert (await classifier.classify(src_hit, (), (), ())).action == "ignore"
        assert (await classifier.classify(sender_hit, (), (), ())).action == "ignore"
        assert created == []

    asyncio.run(run())


def test_valid_llm_decisions_and_code_fence_parsing(tmp_path):
    async def run():
        channels = (
            ChannelInfo("ch-1", "Release", "Friday release"),
            ChannelInfo("ch-inactive", "Old", "Archived", status="archived"),
        )
        tasks = (
            _task(tmp_path, "t-run", "ch-1", session_id="sess-run", status="running"),
            _task(tmp_path, "t-wait", "ch-1", session_id="sess-wait", status="waiting_approval"),
        )
        rules = (MemorySnippet("mem-1", "Confirm before posting", kind="rule", channel_id="ch-1"),)

        provider, created = _factory([
            _response(json.dumps({"action": "ignore", "reason": "Casual thanks"})),
            _response(json.dumps({
                "action": "existing_channel",
                "channel_id": "ch-1",
                "dispatch": "new_session",
                "task_title": "Investigate 502",
                "reason": "Matches release",
            })),
            _response(json.dumps({
                "action": "existing_channel",
                "channel_id": "ch-1",
                "dispatch": "steer_session",
                "target_session_id": "sess-run",
                "task_title": "Abort build",
                "reason": "Follow-up",
            })),
            _response("```json\n" + json.dumps({
                "action": "existing_channel",
                "channel_id": "ch-1",
                "dispatch": "blocked_task",
                "blocked_by": ["t-run", "t-wait"],
                "task_title": "Verify deploy",
                "reason": "Needs active task",
            }) + "\n```"),
            _response(json.dumps({
                "action": "new_channel",
                "new_channel_name": "Incident A",
                "new_channel_description": "Login outage",
                "dispatch": "steer_session",
                "target_session_id": "sess-run",
                "blocked_by": ["t-run"],
                "task_title": "Triage",
                "reason": "New topic",
            })),
        ])
        classifier = LlmEventClassifier(provider)
        ev = _event(tmp_path)

        d1 = await classifier.classify(ev, channels, tasks, rules)
        assert d1 == RouteDecision(action="ignore", reason="Casual thanks")

        d2 = await classifier.classify(ev, channels, tasks, rules)
        assert d2 == RouteDecision(
            action="existing_channel", channel_id="ch-1", dispatch="new_session",
            task_title="Investigate 502", reason="Matches release",
        )

        d3 = await classifier.classify(ev, channels, tasks, rules)
        assert d3 == RouteDecision(
            action="existing_channel", channel_id="ch-1", dispatch="steer_session",
            target_session_id="sess-run", task_title="Abort build", reason="Follow-up",
        )

        d4 = await classifier.classify(ev, channels, tasks, rules)
        assert d4 == RouteDecision(
            action="existing_channel", channel_id="ch-1", dispatch="blocked_task",
            blocked_by=("t-run", "t-wait"), task_title="Verify deploy", reason="Needs active task",
        )

        d5 = await classifier.classify(ev, channels, tasks, rules)
        assert d5 == RouteDecision(
            action="new_channel", new_channel_name="Incident A", new_channel_description="Login outage",
            dispatch="new_session", target_session_id=None, task_title="Triage",
            blocked_by=(), reason="New topic",
        )
        assert all(model.aclosed for model in created)

    asyncio.run(run())


def test_pretagged_event_channel_constraints(tmp_path):
    async def run():
        channels = (ChannelInfo("ch-1", "Release"), ChannelInfo("ch-2", "Billing"))
        ev = _event(tmp_path, channel_id="ch-1")

        p_ok, _ = _factory([_response(json.dumps({
            "action": "existing_channel", "channel_id": None, "dispatch": "new_session", "reason": "ok",
        }))])
        decision = await LlmEventClassifier(p_ok).classify(ev, channels, (), ())
        assert decision.channel_id == "ch-1"

        p_new, _ = _factory([_response(json.dumps({
            "action": "new_channel", "new_channel_name": "Other",
        }))])
        with pytest.raises(ValueError):
            await LlmEventClassifier(p_new).classify(ev, channels, (), ())

        p_reroute, _ = _factory([_response(json.dumps({
            "action": "existing_channel", "channel_id": "ch-2",
        }))])
        with pytest.raises(ValueError):
            await LlmEventClassifier(p_reroute).classify(ev, channels, (), ())

    asyncio.run(run())


def test_invalid_steer_and_blocked_task_downgrade_safely(tmp_path):
    async def run():
        channels = (ChannelInfo("ch-1", "Release"), ChannelInfo("ch-2", "Other"))
        tasks = (
            _task(tmp_path, "t-run", "ch-1", session_id="sess-run", status="running"),
            _task(tmp_path, "t-pending", "ch-1", session_id="sess-pending", status="pending"),
            _task(tmp_path, "t-wait", "ch-1", session_id="sess-wait", status="waiting_approval"),
            _task(tmp_path, "t-done", "ch-1", session_id="sess-done", status="completed"),
            _task(tmp_path, "t-other-ch", "ch-2", session_id="sess-other-ch", status="running"),
            _task(
                tmp_path, "t-other-ws", "ch-1", session_id="sess-other-ws",
                status="running", workspace_name="other-workspace",
            ),
        )
        ev = _event(tmp_path, event_id="evt-cur")

        bad_steers = [
            "sess-unknown",
            "sess-pending",
            "sess-wait",
            "sess-other-ch",
            "sess-other-ws",
        ]
        provider, _ = _factory([
            _response(json.dumps({
                "action": "existing_channel",
                "channel_id": "ch-1",
                "dispatch": "steer_session",
                "target_session_id": bad_sid,
            }))
            for bad_sid in bad_steers
        ] + [
            _response(json.dumps({
                "action": "existing_channel",
                "channel_id": "ch-1",
                "dispatch": "blocked_task",
                "blocked_by": ["evt-cur", "missing", "t-done", "t-other-ch"],
            })),
            _response(json.dumps({
                "action": "existing_channel",
                "channel_id": "ch-1",
                "dispatch": "blocked_task",
                "blocked_by": ["t-done", "t-run", "t-other-ch", "t-run"],
            })),
        ])
        classifier = LlmEventClassifier(provider)

        for _ in bad_steers:
            d = await classifier.classify(ev, channels, tasks, ())
            assert (d.dispatch, d.target_session_id, d.blocked_by) == ("new_session", None, ())

        downgraded_blocked = await classifier.classify(ev, channels, tasks, ())
        assert (downgraded_blocked.dispatch, downgraded_blocked.blocked_by) == ("new_session", ())

        kept_valid = await classifier.classify(ev, channels, tasks, ())
        assert (kept_valid.dispatch, kept_valid.blocked_by) == ("blocked_task", ("t-run",))

    asyncio.run(run())


def test_invalid_responses_rejected_and_model_always_closed(tmp_path):
    async def run():
        channels = (
            ChannelInfo("ch-1", "Release"),
            ChannelInfo("ch-archived", "Old", status="archived"),
        )
        ev = _event(tmp_path)
        bad_responses = [
            _response("not json at all"),
            _response(json.dumps(["not", "an", "object"])),
            _response(json.dumps({"action": "delete_everything"})),
            _response(json.dumps({"action": "new_channel", "new_channel_name": "   "})),
            _response(json.dumps({"action": "existing_channel", "channel_id": "unknown"})),
            _response(json.dumps({"action": "existing_channel", "channel_id": "ch-archived"})),
            _response(
                json.dumps({"action": "ignore"}),
                tool_calls=[ToolCall("tc-1", "shell", {"cmd": "ls"})],
            ),
            _response(json.dumps({"action": "ignore"}), finish_reason="length"),
            _response("x" * 200),
            _response(json.dumps({
                "action": "existing_channel", "channel_id": "ch-1",
                "dispatch": "blocked_task", "blocked_by": "t-1",
            })),
        ]
        provider, created = _factory(bad_responses)
        classifier = LlmEventClassifier(provider, max_response_chars=100)

        for _ in bad_responses:
            with pytest.raises(ValueError):
                await classifier.classify(ev, channels, (), ())

        assert len(created) == len(bad_responses)
        assert all(model.aclosed for model in created)

    asyncio.run(run())


def test_timeout_raises_and_closes_model(tmp_path):
    async def run():
        slow_model = FakeLLM(_response(json.dumps({"action": "ignore"})), delay_sec=0.5)
        classifier = LlmEventClassifier(lambda: slow_model, timeout_sec=0.02)
        with pytest.raises(TimeoutError):
            await classifier.classify(_event(tmp_path), (), (), ())
        assert slow_model.aclosed is True

    asyncio.run(run())


def test_prompt_payload_truncation_untrusted_warning_and_workspace_isolation(tmp_path):
    async def run():
        channels = (
            ChannelInfo("ch-1", "Release"),
            ChannelInfo("ch-off", "Archived", status="archived"),
        )
        tasks = (
            _task(tmp_path, "t-same", "ch-1", session_id="sess-same", status="running"),
            _task(
                tmp_path, "t-other-ws", "ch-1", session_id="sess-secret",
                status="running", workspace_name="foreign-ws",
            ),
        )
        rules = (MemorySnippet("r-1", "rule-" + "Z" * 100, kind="rule", channel_id="ch-1"),)
        ev = _event(tmp_path, content="A" * 100 + "TAIL")
        model = FakeLLM(_response(json.dumps({"action": "ignore", "reason": "ok"})))
        classifier = LlmEventClassifier(lambda: model, max_event_chars=25, max_rule_chars=15)

        await classifier.classify(ev, channels, tasks, rules)
        messages, tools = model.calls[0]
        assert tools is None
        system_text = messages[0].content[0].text
        assert "untrusted" in system_text.lower()

        user_payload = json.loads(messages[1].content[0].text)
        assert user_payload["event"]["content"] == "A" * 25
        assert [c["channel_id"] for c in user_payload["channels"]] == ["ch-1"]
        assert user_payload["rules"][0]["content"] == ("rule-" + "Z" * 100)[:15]
        by_task = {item["task_id"]: item for item in user_payload["active_tasks"]}
        assert by_task["t-same"]["owner_session_id"] == "sess-same"
        assert by_task["t-same"]["can_steer"] is True
        assert by_task["t-other-ws"]["owner_session_id"] is None
        assert by_task["t-other-ws"]["can_steer"] is False

    asyncio.run(run())


def test_from_config_uses_perception_role_by_default(monkeypatch, tmp_path):
    async def run():
        fake_llm = FakeLLM(_response(json.dumps({"action": "ignore", "reason": "from config"})))
        requested_roles: list[str] = []

        def fake_create_llm(self, role, **kwargs):
            requested_roles.append(role)
            return fake_llm

        monkeypatch.setattr(LLMFactory, "create_llm", fake_create_llm)
        cfg = ConfigModel(
            openai_base_url="https://openai.example.com/v1",
            anthropic_base_url="https://anthropic.example.com",
            model_settings=ModelSettings(
                thinking=LLMConfig(
                    model_name="m-think", context_window=8192, max_tokens=1024,
                    temperature=0.0, default_think_level=ThinkMode.LOW,
                ),
                perception=LLMConfig(
                    model_name="m-fast", context_window=8192, max_tokens=512,
                    temperature=0.0, default_think_level=ThinkMode.LOW,
                ),
            ),
        )
        classifier = LlmEventClassifier.from_config(cfg)
        decision = await classifier.classify(_event(tmp_path), (), (), ())
        assert decision == RouteDecision(action="ignore", reason="from config")
        assert requested_roles == ["perception"]
        assert fake_llm.aclosed is True

    asyncio.run(run())


def test_orchestrator_end_to_end_with_llm_classifier(harness):
    async def run():
        channel = harness.memory.add_channel("Release", "Weekly release")
        provider, _ = _factory([
            _response(json.dumps({"action": "ignore", "reason": "Chatter"})),
            _response(json.dumps({
                "action": "existing_channel",
                "channel_id": channel.channel_id,
                "dispatch": "new_session",
                "task_title": "Check failing test",
                "reason": "Actionable issue",
            })),
            _response("not valid json"),
        ])
        classifier = LlmEventClassifier(provider)
        orchestrator = ProactiveOrchestrator(
            harness.sessions, harness.backend_state, harness.memory, classifier, harness.callbacks,
            inbox=SessionInbox(), callbacks=CallbackRetryQueue(),
        )
        await orchestrator.start()
        try:
            res_ignore = await orchestrator.handle_event(harness.event("evt-ignore", content="haha ok"))
            assert res_ignore.outcome == "ignored"
            assert harness.sessions.submissions == []

            task = asyncio.create_task(orchestrator.handle_event(
                harness.event(
                    "evt-work",
                    content="CI failed on login test",
                    allowed_actions=DEFAULT_ALLOWED_ACTIONS | {"send_reply"},
                )
            ))
            sub = await harness.sessions.next_submission()
            await harness.sessions.finish(sub, json.dumps({
                "outcome": "replied", "summary": "Reported CI failure", "draft_reply": "Login test failed.",
            }))
            res_work = await task
            assert res_work.channel_id == channel.channel_id
            assert res_work.outcome == "replied"
            assert res_work.draft_reply == "Login test failed."

            res_bad = await orchestrator.handle_event(harness.event("evt-bad", content="Broken route"))
            assert res_bad.outcome == "failed"
            assert res_bad.error is not None
            assert harness.callbacks.delivered[-1] == res_bad
        finally:
            await orchestrator.stop()

    asyncio.run(run())
