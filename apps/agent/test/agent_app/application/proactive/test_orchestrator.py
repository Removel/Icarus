import asyncio
import json

import pytest

from agent_app.application.proactive import (
    DEFAULT_ALLOWED_ACTIONS, ApprovalAlreadyResolvedError, ApprovalNotFoundError, ApprovalReply,
    MemorySnippet, MemoryWriteResult, RouteDecision,
)
from agent_app.application.runtime_update_stream import RuntimeUpdateStream
from icarus.core.resource_ref import ResourceRef


def begin(orchestrator, event):
    return asyncio.create_task(orchestrator.handle_event(event))


def final(outcome="silent_noted", summary="Done", **fields):
    return json.dumps({"outcome": outcome, "summary": summary, **fields})


def test_chat_uses_existing_session_and_reports_task_without_interpreting_reply(harness):
    async def run():
        image = ResourceRef("client/input.png", "image/png")
        event = harness.event(
            "chat-1", kind="chat", source="webui", priority="urgent", session_id="my-session",
            submission_id="submit-1", content="请返回 JSON", resources=(image,), request_options={"web_search": True},
        )
        await harness.sessions.create_session(event.workspace_path, event.session_id, load_runtime=False)
        orchestrator = harness.orchestrator()
        await orchestrator.start()
        try:
            task = begin(orchestrator, event)
            turn = await harness.sessions.next_submission()
            assert (turn.session_id, turn.submission_id, turn.prompt) == ("my-session", "submit-1", "请返回 JSON")
            assert turn.resources == (image,) and turn.request_options == {"web_search": True}
            progress = await harness.callbacks.wait_for(event.event_id, None)
            assert (progress.status, progress.session_id, progress.task_id) == ("in_progress", "my-session", turn.task_id)
            assert (await orchestrator.handle_event(event)).task_id == turn.task_id
            reply = final("needs_user", "private", required_action="publish", draft_reply="draft")
            await harness.sessions.finish(turn, reply)
            result = await task
            assert (result.status, result.outcome, result.task_id) == ("completed", "replied", turn.task_id)
            assert result.approval_request is None and result.draft_reply is None and "private" not in result.summary
            assert harness.callbacks.delivered == [progress, result]
            assert await orchestrator.handle_event(event) == result
            assert len(harness.sessions.submissions) == 1
        finally:
            await orchestrator.stop()

    asyncio.run(run())


def test_chat_retry_tracks_submission_not_message_text(harness):
    async def run():
        def chat(event_id, submission_id):
            return harness.event(event_id, source="webui", kind="chat", session_id="mine",
                                 content="继续", submission_id=submission_id, priority="normal")

        first = chat("first", "same")
        await harness.sessions.create_session(first.workspace_path, "mine")
        harness.sessions.finish_on_submit = "answer"
        orchestrator = harness.orchestrator(task_timeout_sec=1)
        await orchestrator.start()
        try:
            completed = await orchestrator.handle_event(first)
            assert completed.outcome == "replied"
            retry = await orchestrator.handle_event(chat("retry", "same"))
            assert retry.outcome == "replied" and retry.task_id == completed.task_id
            again = await orchestrator.handle_event(chat("again", "new"))
            assert again.outcome == "replied" and again.task_id != completed.task_id
            assert len(harness.sessions.submissions) == 2
            assert not harness.classifier.seen and not harness.sessions.steers
        finally:
            await orchestrator.stop()

    asyncio.run(run())


def test_replayed_observation_recovers_route_for_preexisting_session(harness):
    from uuid import NAMESPACE_URL, uuid5

    async def run():
        event = harness.event('legacy', priority='urgent')
        sid = uuid5(NAMESPACE_URL, 'proactive:legacy').hex
        await harness.sessions.create_session(event.workspace_path, sid, load_runtime=False)
        orchestrator = harness.orchestrator(task_timeout_sec=2)
        await orchestrator.start()
        try:
            task = begin(orchestrator, event)
            turn = await harness.sessions.next_submission()
            await harness.sessions.finish(turn, 'notice')
            await task
            assert (await harness.sessions.get_session_status(event.workspace_path, sid)).channel_locked
        finally:
            await orchestrator.stop()
    asyncio.run(run())


def test_chat_rejects_observation_session_and_reports_cancellation(harness):
    async def run():
        orchestrator = harness.orchestrator(task_timeout_sec=1)
        await orchestrator.start()
        try:
            background = begin(orchestrator, harness.event("sensor", priority="urgent"))
            peer = await harness.sessions.next_submission()
            await harness.sessions.finish(peer, "notice")
            assert (await background).status == "waiting_approval"
            rejected = await orchestrator.handle_event(harness.event(
                "wrong", source="webui", kind="chat", priority="urgent", session_id=peer.session_id,
                submission_id="bad",
            ))
            assert rejected.outcome == "failed" and len(harness.sessions.submissions) == 1
            event = harness.event("chat", source="webui", kind="chat", priority="urgent",
                                  session_id="mine", submission_id="new")
            await harness.sessions.create_session(event.workspace_path, "mine")
            task = begin(orchestrator, event)
            turn = await harness.sessions.next_submission()
            await harness.sessions.finish(turn, status="cancelled")
            result = await task
            assert (result.outcome, result.error, result.task_id) == ("failed", "cancelled", turn.task_id)
            assert [item.status for item in harness.callbacks.delivered if item.event_id == "chat"] == [
                "in_progress", "completed",
            ]
        finally:
            await orchestrator.stop()

    asyncio.run(run())


def test_unbound_urgent_bypasses_classifier_when_normal_slots_are_full(harness):
    async def run():
        channel = harness.memory.add_channel("Release")
        orchestrator = harness.orchestrator(max_concurrency=2, reserved_urgent_slots=1)
        await orchestrator.start()
        try:
            normal = begin(orchestrator, harness.event("background", channel_id=channel.channel_id))
            background = await harness.sessions.next_submission()
            urgent = begin(orchestrator, harness.event(
                "interactive", priority="urgent", source="tui", user_id="operator",
                allowed_actions=DEFAULT_ALLOWED_ACTIONS | {"send_reply"},
            ))
            interactive = await harness.sessions.next_submission()
            assert 'source="tui"' in interactive.prompt
            assert 'user_id="operator"' in interactive.prompt
            assert not normal.done()
            await harness.sessions.finish(interactive, "Direct answer")
            result = await urgent
            assert (result.channel_id, result.outcome, result.draft_reply) == (None, "replied", "Direct answer")
            assert result.status == "completed"
            assert result.approval_request is None
            assert harness.callbacks.delivered == [result]
            assert [event.event_id for event, *_ in harness.classifier.seen] == ["background"]
            await harness.sessions.finish(background)
            assert (await normal).outcome == "silent_noted"
        finally:
            await orchestrator.stop()
        assert all(subscription.closed for subscription in harness.sessions.subscriptions)

    asyncio.run(run())


def test_urgent_plain_text_requires_permission_to_reply(harness):
    async def run():
        orchestrator = harness.orchestrator()
        await orchestrator.start()
        try:
            event = harness.event("interactive", priority="urgent", source="tui", user_id="visitor")
            task = begin(orchestrator, event)
            submission = await harness.sessions.next_submission()
            await harness.sessions.finish(submission, "Plain text answer")
            result = await task
            assert (result.status, result.outcome) == ("waiting_approval", "needs_user")
            assert result.approval_request.action == "send_reply"
            assert result.approval_request.draft_reply == "Plain text answer"
            assert (await harness.backend_state.get_run(event.event_id)).user_id == "visitor"
            assert await orchestrator.handle_event(event) == result
            assert harness.callbacks.delivered == [result]
        finally:
            await orchestrator.stop()

    asyncio.run(run())


def test_ignore_and_duplicate_lookup_do_not_start_work(harness):
    async def run():
        channel = harness.memory.add_channel("Release")
        harness.memory.channel_snippets[(channel.channel_id, "bootstrap")] = [
            MemorySnippet("rule-1", "Ignore joining notices", "rule"),
        ]
        harness.classifier.routes["noise"] = RouteDecision("ignore", reason="Joining notice")
        orchestrator = harness.orchestrator()
        await orchestrator.start()
        try:
            result = await orchestrator.handle_event(harness.event("noise"))
            assert (result.outcome, result.summary) == ("ignored", "Joining notice")
            assert await orchestrator.handle_event(harness.event("noise", priority="urgent")) == result
            assert harness.sessions.creates == []
            assert len(harness.classifier.seen) == 1
            assert harness.classifier.seen[0][3][0].content == "Ignore joining notices"
            assert harness.callbacks.delivered == [result]
        finally:
            await orchestrator.stop()

    asyncio.run(run())


def test_running_duplicate_uses_original_permissions_and_persisted_result(harness):
    async def run():
        channel_id = harness.memory.add_channel("Release").channel_id
        orchestrator = harness.orchestrator()
        await orchestrator.start()
        try:
            event = harness.event("dedupe", channel_id=channel_id, user_id="original-user")
            first = begin(orchestrator, event)
            submission = await harness.sessions.next_submission()
            replacement = harness.event(
                "dedupe", channel_id=channel_id, user_id="another-user", allowed_actions=frozenset({"send_reply"}),
            )
            current = await orchestrator.handle_event(replacement)
            assert current.summary == "Event is in progress."
            assert current.status == "in_progress"
            assert current.outcome is None
            assert harness.retry_queue.list_callbacks() == ()
            run = await harness.backend_state.get_run("dedupe")
            assert run.allowed_actions == DEFAULT_ALLOWED_ACTIONS
            assert run.user_id == "original-user"
            await harness.sessions.finish(submission, final("replied", draft_reply="draft"))
            result = await first
            assert result.outcome == "needs_user"
            assert result.status == "waiting_approval"
            assert await orchestrator.handle_event(replacement) == result
            assert len(harness.sessions.submissions) == 1
        finally:
            await orchestrator.stop()

    asyncio.run(run())


@pytest.mark.parametrize(("priority", "extracted", "required_action", "approval_action"), [
    ("normal", "replied", None, None),
    ("normal", "needs_user", None, "send_reply"),
    ("urgent", "needs_user", None, "send_reply"),
    ("urgent", "replied", "publish", "publish"),
])
def test_reply_permissions_and_explicit_approval(harness, priority, extracted, required_action, approval_action):
    async def run():
        channel_id = harness.memory.add_channel("Release").channel_id if priority == "normal" else None
        actions = DEFAULT_ALLOWED_ACTIONS | {"send_reply"}
        orchestrator = harness.orchestrator()
        await orchestrator.start()
        try:
            event = harness.event("reply", priority=priority, channel_id=channel_id, allowed_actions=actions)
            task = begin(orchestrator, event)
            submission = await harness.sessions.next_submission()
            await harness.sessions.finish(submission, final(
                extracted, required_action=required_action, draft_reply="Draft",
            ))
            result = await task
            if approval_action is None:
                assert (result.status, result.outcome, result.draft_reply) == ("completed", "replied", "Draft")
                assert result.approval_request is None
                assert harness.callbacks.delivered == [result]
            else:
                assert (result.status, result.outcome) == ("waiting_approval", "needs_user")
                assert result.approval_request.action == approval_action
                allowed = await orchestrator.handle_approval_reply(
                    ApprovalReply(result.approval_request.request_id, "allow"),
                )
                assert (allowed.status, allowed.outcome, allowed.draft_reply) == ("completed", "replied", "Draft")
                assert harness.callbacks.delivered == [result, allowed]
        finally:
            await orchestrator.stop()

    asyncio.run(run())


def test_classifying_pretagged_noise_only_reads_its_channel_rules_and_tasks(harness):
    async def run():
        pinned = harness.memory.add_channel("Release")
        other = harness.memory.add_channel("Unrelated")
        for channel in (pinned, other):
            harness.memory.channel_snippets[(channel.channel_id, "bootstrap")] = [
                MemorySnippet(channel.channel_id, channel.name, "rule"),
            ]
        harness.classifier.routes["noise"] = RouteDecision("ignore")
        orchestrator = harness.orchestrator()
        await orchestrator.start()
        try:
            await harness.backend_state.reserve_run(harness.event("other-task", channel_id=other.channel_id))
            result = await orchestrator.handle_event(harness.event("noise", channel_id=pinned.channel_id))
            assert (result.status, result.outcome, result.channel_id) == ("completed", "ignored", pinned.channel_id)
            _, channels, tasks, rules = harness.classifier.seen[0]
            assert channels == (pinned,)
            assert [rule.content for rule in rules] == [pinned.name]
            assert all(task.channel_id == pinned.channel_id for task in tasks)
            assert harness.memory.recalls == [(pinned.channel_id, "bootstrap", None, 5)]
            assert harness.sessions.creates == []
        finally:
            await orchestrator.stop()

    asyncio.run(run())


@pytest.mark.parametrize("action", ["existing_channel", "new_channel"])
def test_classifier_cannot_reroute_pretagged_channel(harness, action):
    async def run():
        pinned = harness.memory.add_channel("Release").channel_id
        other = harness.memory.add_channel("Unrelated").channel_id
        harness.classifier.routes["pinned"] = RouteDecision(action, other, new_channel_name="Different")
        orchestrator = harness.orchestrator()
        await orchestrator.start()
        try:
            result = await orchestrator.handle_event(harness.event("pinned", channel_id=pinned))
            assert result.outcome == "failed"
            assert result.channel_id == pinned
            assert "reroute" in result.error
            assert harness.memory.creates == harness.sessions.creates == []
        finally:
            await orchestrator.stop()

    asyncio.run(run())


def test_rule_recall_is_bounded_and_skips_failed_and_timed_out_channels(harness, monkeypatch, caplog):
    async def run():
        first, second, broken, stuck, last = [
            harness.memory.add_channel(name).channel_id
            for name in ("first", "second", "broken", "stuck", "last")
        ]
        active, entered = set(), []
        first_pair = asyncio.Event()
        proceed = asyncio.Event()
        peak = 0

        async def recall(channel_id, mode, limit):
            nonlocal peak
            assert (mode, limit) == ("bootstrap", 5)
            active.add(channel_id)
            entered.append(channel_id)
            peak = max(peak, len(active))
            try:
                if channel_id in (first, second):
                    if len(active) == 2:
                        first_pair.set()
                    await proceed.wait()
                if channel_id == broken:
                    raise OSError("rules backend down")
                if channel_id == stuck:
                    await asyncio.Future()
                return [MemorySnippet(channel_id, f"Rule from {channel_id}", "rule")]
            finally:
                active.remove(channel_id)

        monkeypatch.setattr(harness.memory, "recall_shallow", recall)
        harness.classifier.routes["noise"] = RouteDecision("ignore")
        orchestrator = harness.orchestrator(max_rule_recall_concurrency=2, rule_recall_timeout_sec=0.5)
        await orchestrator.start()
        try:
            pending = begin(orchestrator, harness.event("noise"))
            await asyncio.wait_for(first_pair.wait(), 3)
            assert set(entered) == {first, second}
            proceed.set()
            assert (await asyncio.wait_for(pending, 3)).outcome == "ignored"
            assert peak == 2
            assert not active
            _, channels, _, rules = harness.classifier.seen[0]
            assert [channel.channel_id for channel in channels] == [first, second, broken, stuck, last]
            assert [rule.channel_id for rule in rules] == [first, second, last]
            assert f"Channel {broken} (OSError)" in caplog.text
            assert f"Channel {stuck} (TimeoutError)" in caplog.text
        finally:
            await orchestrator.stop()

    asyncio.run(run())


def test_concurrent_channel_creation_rechecks_active_names(harness):
    async def run():
        harness.classifier.barrier = asyncio.Barrier(2)
        harness.classifier.routes.update(
            (event_id, RouteDecision("new_channel", new_channel_name="Friday v1.2 Release"))
            for event_id in ("first", "second")
        )
        harness.sessions.finish_on_submit = "Done"
        orchestrator = harness.orchestrator()
        await orchestrator.start()
        try:
            results = await asyncio.gather(
                orchestrator.handle_event(harness.event("first")),
                orchestrator.handle_event(harness.event("second")),
            )
            assert len({result.channel_id for result in results}) == 1
            assert harness.memory.creates == ["Friday v1.2 Release"]
            assert len(harness.sessions.creates) == 2
            assert all(not channels for _, channels, _, _ in harness.classifier.seen)
        finally:
            await orchestrator.stop()

    asyncio.run(run())


def test_friday_release_peers_steering_dependencies_and_approval(harness):
    async def run():
        harness.classifier.routes["changelog"] = RouteDecision(
            "new_channel", new_channel_name="Friday v1.2 Release", task_title="Write changelog",
        )
        orchestrator = harness.orchestrator(max_concurrency=3, reserved_urgent_slots=1)
        await orchestrator.start()
        try:
            a = begin(orchestrator, harness.event("changelog", source="feishu", content="Write the changelog"))
            peer_a = await harness.sessions.next_submission()
            channel = next(iter(harness.memory.channels))
            harness.route_to("login", channel, task_title="Investigate login")
            b = begin(orchestrator, harness.event("login", content="Login is broken"))
            peer_b = await harness.sessions.next_submission()
            assert peer_a.session_id != peer_b.session_id
            assert "Login is broken" not in peer_a.prompt
            assert "Write the changelog" not in peer_b.prompt
            assert 'source="feishu"' in peer_a.prompt and 'source="qq"' in peer_b.prompt

            harness.route_to("redis", channel, dispatch="steer_session", target_session_id=peer_b.session_id)
            followup = await asyncio.wait_for(orchestrator.handle_event(harness.event(
                "redis", channel_id=channel, content="Redis password changed",
                allowed_actions=DEFAULT_ALLOWED_ACTIONS | {"send_reply", "rotate_password"},
            )), timeout=3)
            assert (followup.session_id, followup.task_id) == (peer_b.session_id, peer_b.task_id)
            assert "Redis password changed" in harness.sessions.steers[0][2]
            assert 'source="qq"' in harness.sessions.steers[0][2]
            assert (await harness.backend_state.get_run("login")).allowed_actions == DEFAULT_ALLOWED_ACTIONS

            harness.route_to(
                "notice", channel, dispatch="blocked_task", blocked_by=("changelog", peer_b.task_id),
                task_title="Draft release notice",
            )
            c_event = harness.event(
                "notice", channel_id=channel, source="feishu", content="Send release notice after both finish",
            )
            blocked = await orchestrator.handle_event(c_event)
            assert (blocked.status, blocked.outcome) == ("blocked", None)
            assert await orchestrator.handle_event(c_event) == blocked
            assert all(callback.event_id != "notice" for callback in harness.retry_queue.list_callbacks())
            assert len(harness.sessions.submissions) == 2
            tasks = {task.task_id: task for task in await harness.backend_state.list_channel_tasks(channel)}
            assert tasks["notice"].blocked_by == ("changelog", "login")
            assert tasks["notice"].status == "blocked"

            await harness.sessions.finish(peer_a, final(conclusions=[{"content": "Changelog published"}]))
            assert (await a).outcome == "silent_noted"
            assert harness.memory.writes[0][2] == "changelog"
            assert (await harness.backend_state.get_run("notice")).status == "blocked"
            await harness.sessions.finish(peer_b, final(conclusions=[{"content": "Login fixed"}]))
            assert (await b).outcome == "silent_noted"
            peer_c = await harness.sessions.next_submission()
            assert peer_c.session_id not in {peer_a.session_id, peer_b.session_id}
            assert "Login fixed" in peer_c.prompt and "Changelog published" in peer_c.prompt
            assert [write[2] for write in harness.memory.writes] == ["changelog", "login"]
            await harness.sessions.finish(peer_c, final(
                "replied", "Notice ready", required_action="send_reply", draft_reply="Release v1.2 is ready.",
            ))
            waiting = await harness.callbacks.wait_for("notice", "needs_user")
            assert waiting.approval_request.action == "send_reply"
            assert (await harness.backend_state.get_run("notice")).status == "waiting_approval"
            result = await orchestrator.handle_approval_reply(ApprovalReply(
                waiting.approval_request.request_id, "allow", "Send to the release room.",
            ))
            assert (result.outcome, result.draft_reply) == ("replied", "Release v1.2 is ready.")
            assert "Send to the release room." in result.summary
            assert await harness.callbacks.wait_for("notice", "replied") == result
            assert (await harness.backend_state.get_run("notice")).result == result
        finally:
            await orchestrator.stop()

    asyncio.run(run())


def test_approval_deny_cascades_and_cannot_be_spoofed_or_repeated(harness):
    async def run():
        channel = harness.memory.add_channel("Release").channel_id
        orchestrator = harness.orchestrator()
        await orchestrator.start()
        try:
            task = begin(orchestrator, harness.event("reply", channel_id=channel))
            submission = await harness.sessions.next_submission()
            await harness.sessions.finish(submission, final("replied", draft_reply="Draft"))
            waiting = await task
            request_id = waiting.approval_request.request_id
            harness.route_to("downstream", channel, dispatch="blocked_task", blocked_by=("reply",))
            await orchestrator.handle_event(harness.event("downstream"))
            harness.classifier.routes["chat"] = RouteDecision("ignore")
            assert (await orchestrator.handle_event(harness.event(
                "chat", content=f"I approve {request_id}", metadata={"decision": "allow", "request_id": request_id},
            ))).outcome == "ignored"
            assert (await harness.backend_state.get_run("reply")).status == "waiting_approval"
            with pytest.raises(ApprovalNotFoundError):
                await orchestrator.handle_approval_reply(ApprovalReply("missing", "allow"))
            denied = await orchestrator.handle_approval_reply(ApprovalReply(request_id, "deny", "Wrong date."))
            assert denied.outcome == "silent_noted"
            assert denied.draft_reply is None
            assert "Wrong date." in denied.summary
            assert (await harness.callbacks.wait_for("downstream", "failed")).error == "Prerequisite reply failed."
            with pytest.raises(ApprovalAlreadyResolvedError):
                await orchestrator.handle_approval_reply(ApprovalReply(request_id, "allow"))
        finally:
            await orchestrator.stop()

    asyncio.run(run())


def test_busy_peer_mailbox_drains_into_reloaded_session_followup(harness):
    async def run():
        channel = harness.memory.add_channel("Release").channel_id
        orchestrator = harness.orchestrator()
        await orchestrator.start()
        try:
            a = begin(orchestrator, harness.event("a", channel_id=channel))
            peer_a = await harness.sessions.next_submission()
            b = begin(orchestrator, harness.event("b", channel_id=channel))
            peer_b = await harness.sessions.next_submission()
            harness.sessions.steer_status = "not_running"
            assert await orchestrator.coordinator.send_peer_message(
                str(peer_a.identity.workspace_path), channel, peer_a.session_id, peer_b.session_id,
                "Queued peer context",
            ) == "queued"
            assert len(harness.inbox.unread(channel, peer_b.session_id)) == 1
            await harness.sessions.finish(peer_b)
            await b
            harness.sessions.statuses[peer_b.identity] = "unloaded"
            harness.memory.channel_snippets[(channel, "bootstrap")] = [MemorySnippet("rule", "New Channel rule")]
            harness.route_to("follow", channel, dispatch="steer_session", target_session_id=peer_b.session_id)
            follow = begin(orchestrator, harness.event("follow", content="Continue the work"))
            continuation = await harness.sessions.next_submission()
            assert continuation.session_id == peer_b.session_id
            assert "Queued peer context" in continuation.prompt and "New Channel rule" in continuation.prompt
            assert 'source="session_inbox"' in continuation.prompt
            assert harness.memory.recalls[-1][:2] == (channel, "bootstrap")
            await harness.sessions.finish(continuation)
            await follow
            assert harness.inbox.unread(channel, peer_b.session_id) == ()
            await harness.sessions.finish(peer_a)
            await a
        finally:
            await orchestrator.stop()

    asyncio.run(run())


@pytest.mark.parametrize("terminal", ["failed", "cancelled", "interrupted"])
def test_failed_prerequisite_cascades_through_multiple_blocked_tasks(harness, terminal):
    async def run():
        channel = harness.memory.add_channel("Release").channel_id
        orchestrator = harness.orchestrator()
        await orchestrator.start()
        try:
            first = begin(orchestrator, harness.event("first", channel_id=channel))
            submission = await harness.sessions.next_submission()
            for event_id, dependency in (("second", "first"), ("third", "second")):
                harness.route_to(event_id, channel, dispatch="blocked_task", blocked_by=(dependency,))
                assert "blocked" in (await orchestrator.handle_event(harness.event(event_id))).summary
            if terminal == "cancelled":
                cancelled = await orchestrator.coordinator.stop_task(
                    str(submission.identity.workspace_path), submission.session_id, submission.task_id, "test",
                )
                assert cancelled.status == "accepted"
            else:
                await harness.sessions.finish(submission, status=terminal)
            assert (await first).outcome == "failed"
            assert (await harness.callbacks.wait_for("third", "failed")).error == "Prerequisite second failed."
            assert len(harness.sessions.submissions) == 1
            tasks = {task.task_id: task for task in await harness.backend_state.list_channel_tasks(channel)}
            assert tasks["second"].status == tasks["third"].status == "failed"
        finally:
            await orchestrator.stop()

    asyncio.run(run())


def test_external_task_completion_unblocks_after_restart(harness):
    async def run():
        channel = harness.memory.add_channel("Release").channel_id
        orchestrator = harness.orchestrator()
        await orchestrator.start()
        # Register a task dispatched by a background worker.
        await harness.backend_state.reserve_run(harness.event("external", channel_id=channel))
        await harness.backend_state.prepare_route(
            "external", channel_id=channel, session_id=None, steer=False, title="External", blocked_by=(),
        )
        harness.route_to("follow", channel, dispatch="blocked_task", blocked_by=("external",))
        event = harness.event("follow")
        assert "blocked" in (await orchestrator.handle_event(event)).summary
        await orchestrator.record_task_completion("external")
        follow = await harness.sessions.next_submission()
        await orchestrator.stop()
        assert all(subscription.closed for subscription in harness.sessions.subscriptions)
        await harness.sessions.finish(follow, final(summary="Finished during restart"))

        restarted = harness.orchestrator()
        await restarted.start()
        try:
            result = await harness.callbacks.wait_for("follow", "silent_noted")
            assert result.summary == "Finished during restart"
            assert len(harness.sessions.submissions) == 1
            assert await restarted.handle_event(event) == result
        finally:
            await restarted.stop()

    asyncio.run(run())


@pytest.mark.parametrize("current", ["desired", "changed in parallel"])
def test_memory_conflict_rechecks_value_and_requires_confirmation_only_for_difference(harness, current):
    async def run():
        channel = harness.memory.add_channel("Release").channel_id
        harness.memory.contents["mem"] = current
        harness.memory.write_override = MemoryWriteResult("conflict")
        orchestrator = harness.orchestrator()
        await orchestrator.start()
        try:
            task = begin(orchestrator, harness.event("conclusion", channel_id=channel))
            submission = await harness.sessions.next_submission()
            await harness.sessions.finish(submission, final(conclusions=[{
                "target_memory_id": "mem", "content": "desired", "expected_content": "previous",
            }]))
            result = await task
            assert harness.memory.reads == ["mem"]
            if current == "desired":
                assert result.outcome == "silent_noted"
                assert result.approval_request is None
                assert len(harness.memory.writes) == 1
            else:
                assert result.outcome == "needs_user"
                assert current in result.summary and "desired" in result.summary
                assert result.approval_request.action == "resolve_memory_conflict"
                harness.memory.write_override = None
                allowed = await orchestrator.handle_approval_reply(
                    ApprovalReply(result.approval_request.request_id, "allow"),
                )
                assert allowed.outcome == "silent_noted"
                assert harness.memory.writes[-1][1][0].expected_content == current
                assert harness.memory.contents["mem"] == "desired"
        finally:
            await orchestrator.stop()

    asyncio.run(run())


def test_callback_retries_after_sink_outage_and_is_removed_on_success(harness):
    async def run():
        event = harness.event("noise")
        harness.classifier.routes["noise"] = RouteDecision("ignore")
        harness.callbacks.outage = True
        orchestrator = harness.orchestrator(callback_backoff_sec=60)
        await orchestrator.start()
        try:
            result = await orchestrator.handle_event(event)
            pending, = harness.retry_queue.list_callbacks()
            assert (pending.status, pending.attempts, pending.last_error) == ("pending", 1, "backend offline")
            harness.callbacks.outage = False
            assert await orchestrator.flush_pending_callbacks(now=pending.next_retry_at) == 1
            assert harness.callbacks.delivered == [result]
            assert harness.retry_queue.list_callbacks() == ()
        finally:
            await orchestrator.stop()

    asyncio.run(run())


def test_agent_restart_recovers_approval_and_blocked_task_with_fresh_queues(harness):
    async def run():
        channel = harness.memory.add_channel("Release").channel_id
        event = harness.event("reply", channel_id=channel, user_id="requester")
        follow = harness.event("follow", channel_id=channel)
        harness.route_to("follow", channel, dispatch="blocked_task", blocked_by=("reply",))
        harness.callbacks.outage = True
        orchestrator = harness.orchestrator(callback_backoff_sec=60)
        await orchestrator.start()
        try:
            initial = begin(orchestrator, event)
            submission = await harness.sessions.next_submission()
            await harness.sessions.finish(submission, final("replied", draft_reply="Draft"))
            waiting = await initial
            assert waiting.status == "waiting_approval"
            blocked = await orchestrator.handle_event(follow)
            assert (blocked.status, blocked.outcome) == ("blocked", None)
            harness.inbox.enqueue(channel, "peer", submission.session_id, "Transient peer message")
            assert harness.inbox.unread(channel, submission.session_id)
            assert harness.retry_queue.list_callbacks()[0].payload == waiting
        finally:
            await orchestrator.stop()

        harness.callbacks.outage = False
        restarted = harness.orchestrator()
        await restarted.start()
        try:
            assert harness.inbox.unread(channel, submission.session_id) == ()
            assert harness.retry_queue.list_callbacks() == ()
            assert await restarted.handle_event(event) == waiting
            assert await restarted.handle_event(follow) == blocked
            assert harness.callbacks.delivered == []
            approved = await restarted.handle_approval_reply(ApprovalReply(waiting.approval_request.request_id, "allow"))
            assert (approved.outcome, approved.draft_reply) == ("replied", "Draft")
            continuation = await harness.sessions.next_submission()
            await harness.sessions.finish(continuation, "Ready")
            assert (await harness.callbacks.wait_for("follow", "silent_noted")).summary == "Ready"
            assert {task.status for task in await harness.backend_state.list_channel_tasks(channel)} == {"completed"}
        finally:
            await restarted.stop()

    asyncio.run(run())


def test_runtime_update_overflow_recovers_final_text_from_public_history(harness):
    async def run():
        harness.sessions.stream = RuntimeUpdateStream(capacity=1)
        harness.sessions.finish_on_submit = "Synchronous result"
        orchestrator = harness.orchestrator()
        await orchestrator.start()
        try:
            result = await orchestrator.handle_event(harness.event("fast", priority="urgent"))
            assert result.summary == "Synchronous result"
            assert len(harness.sessions.subscriptions) == 2
            assert all(subscription.closed for subscription in harness.sessions.subscriptions)
        finally:
            await orchestrator.stop()

    asyncio.run(run())
