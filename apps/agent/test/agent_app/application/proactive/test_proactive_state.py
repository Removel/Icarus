import asyncio
from dataclasses import replace
from datetime import UTC, datetime, timedelta

import pytest

from agent_app.application.proactive import (
    DEFAULT_ALLOWED_ACTIONS, ApprovalAlreadyResolvedError, ApprovalNotFoundError,
    ApprovalRequest, BackendStatePort, CallbackRetryQueue, EventResult, ExtractedOutcome,
    InMemoryBackendState, SessionInbox,
)


@pytest.mark.parametrize(("status", "outcome"), [
    ("blocked", "silent_noted"),
    ("in_progress", "failed"),
    ("completed", None),
    ("waiting_approval", None),
])
def test_result_status_and_outcome_must_agree(status, outcome):
    with pytest.raises(ValueError, match=status):
        EventResult("event", None, outcome, "Status", status=status)


def test_reservation_deduplicates_and_locks_identity_and_actions(harness):
    async def run():
        backend: BackendStatePort = InMemoryBackendState()
        event = harness.event("event", user_id="original-user", metadata={"source": "original"})
        reservations = await asyncio.gather(*(backend.reserve_run(event) for _ in range(4)))
        assert sum(inserted for _, inserted in reservations) == 1
        duplicate, inserted = await backend.reserve_run(replace(
            event, user_id="another-user", allowed_actions=frozenset({"send_reply"}),
        ))
        assert not inserted
        assert (duplicate.user_id, duplicate.allowed_actions) == ("original-user", DEFAULT_ALLOWED_ACTIONS)

        await backend.prepare_route("event", channel_id="channel", session_id="peer", steer=False, title="Task", blocked_by=())
        await backend.save_dispatch("event", "peer", "Prepared prompt", (42,))
        await backend.mark_running("event", "peer", "runtime")
        event.metadata["source"] = "changed by caller"
        dispatch = await backend.dispatch_state("event")
        assert dispatch.event.metadata == {"source": "original"}
        dispatch.event.metadata.clear()
        assert (await backend.dispatch_state("event")).event.metadata == {"source": "original"}
        assert dispatch.event.user_id == "original-user"
        assert dispatch.event.allowed_actions == DEFAULT_ALLOWED_ACTIONS
        assert (dispatch.prompt, dispatch.inbox_ids) == ("Prepared prompt", (42,))
        running, = await backend.list_runs("running")
        assert (running.task_id, running.user_id, running.allowed_actions) == (
            "runtime", "original-user", DEFAULT_ALLOWED_ACTIONS,
        )

    asyncio.run(run())


def test_dependencies_validate_before_mutation_and_resolve_runtime_aliases(harness):
    async def run():
        backend = InMemoryBackendState()
        for event_id, channel in (("first", "channel"), ("second", "channel"), ("elsewhere", "other")):
            await backend.reserve_run(harness.event(event_id, channel_id=channel))

        async def route(event_id, *depends):
            return await backend.prepare_route(
                event_id, channel_id="channel", session_id=None, steer=False, title=event_id, blocked_by=depends,
            )

        with pytest.raises(ValueError, match="Unknown prerequisite"):
            await route("first", "elsewhere")
        with pytest.raises(ValueError, match="cycle"):
            await route("first", "first")
        assert await route("second", "first") == ()
        with pytest.raises(ValueError, match="cycle"):
            await route("first", "second")
        assert not (await backend.dispatch_state("first")).routed
        assert await route("first") == ("first",)
        await backend.mark_running("first", "peer", "runtime-first")
        assert await route("second", "runtime-first", "first") == ()
        assert (await backend.dispatch_state("second")).blocked_by == ("first",)
        assert await backend.complete_run(EventResult("first", "channel", "silent_noted", "Done")) == ("second",)
        assert (await backend.get_run("second")).status == "pending"

    asyncio.run(run())


def test_failure_cascade_returns_each_completed_dependent(harness):
    async def run():
        backend = InMemoryBackendState()
        for event_id in ("first", "second", "third"):
            await backend.reserve_run(harness.event(event_id, channel_id="channel"))
        for event_id, dep in (("third", "second"), ("second", "first")):
            assert await backend.prepare_route(
                event_id, channel_id="channel", session_id=None, steer=False, title=event_id, blocked_by=(dep,),
            ) == ()
        assert await backend.complete_run(
            EventResult("first", "channel", "failed", "Stopped"), task_status="cancelled",
        ) == ("second", "third")
        second = await backend.get_run("second")
        third = await backend.get_run("third")
        assert second.result.error == "Prerequisite first cancelled."
        assert third.result.error == "Prerequisite second failed."
        assert await backend.list_channel_tasks("channel", active_only=True) == ()

    asyncio.run(run())


def test_multistage_approval_retains_resolved_ids(harness):
    async def run():
        backend = InMemoryBackendState()
        await backend.reserve_run(harness.event("event", user_id="requester"))
        with pytest.raises(ApprovalNotFoundError):
            await backend.get_waiting_approval("unknown")

        def awaiting(request_id, action):
            approval = ApprovalRequest(request_id, "event", None, action, "Review")
            return EventResult("event", None, "needs_user", "Review",
                               approval_request=approval, status="waiting_approval")

        first = awaiting("approval-1", "publish")
        await backend.complete_run(first, deferred=ExtractedOutcome("silent_noted", "Deferred"))
        waiting, deferred = await backend.get_waiting_approval("approval-1")
        assert waiting.result == first
        assert deferred.summary == "Deferred"
        second = awaiting("approval-2", "send_reply")
        await backend.complete_run(second, approval_id="approval-1")
        with pytest.raises(ApprovalAlreadyResolvedError):
            await backend.get_waiting_approval("approval-1")
        waiting, deferred = await backend.get_waiting_approval("approval-2")
        assert waiting.result == second
        assert waiting.user_id == "requester"
        assert deferred is None
        final = EventResult("event", None, "replied", "Done")
        with pytest.raises(ApprovalAlreadyResolvedError):
            await backend.complete_run(final, approval_id="approval-1")
        await backend.complete_run(final, approval_id="approval-2")
        with pytest.raises(ApprovalAlreadyResolvedError):
            await backend.get_waiting_approval("approval-2")

    asyncio.run(run())


def test_inbox_removes_delivered_messages():
    inbox = SessionInbox()
    first = inbox.enqueue("channel", "from", "to", "first")
    second = inbox.enqueue("channel", "from", "to", "second")
    other = inbox.enqueue("other", "from", "to", "third")
    assert inbox.unread("channel", "to") == (first, second)
    assert inbox.unread("channel", "from") == ()
    inbox.mark_delivered((first.id,))
    assert inbox.unread("channel", "to") == (second,)
    inbox.mark_delivered((first.id, second.id))
    assert inbox.unread("channel", "to") == ()
    assert inbox.unread("other", "to") == (other,)
    assert SessionInbox().unread("other", "to") == ()


def test_callback_queue_deduplicates_replaces_and_removes_success():
    now = datetime(2026, 12, 9, tzinfo=UTC)
    queue = CallbackRetryQueue()
    result = EventResult("event", None, "silent_noted", "first")
    progress = EventResult("event", None, None, "Accepted", status="in_progress",
                           session_id="chat", task_id="task-1")
    queue.enqueue(progress, now=now)
    pending, = queue.due(now)
    queue.enqueue(result, now=now)
    queue.enqueue(progress, now=now)
    assert queue.list_callbacks()[0].payload == result
    queue.record_attempt(pending, now, error="offline", max_attempts=3, backoff_sec=2)
    queue.enqueue(result, now=now)
    first, = queue.due(now)
    assert first.payload == result
    latest = replace(result, summary="final")
    queue.enqueue(latest, now=now)
    queue.record_attempt(first, now, error=None, max_attempts=3, backoff_sec=2)
    current, = queue.list_callbacks()
    assert current.payload == latest
    queue.record_attempt(current, now, error=None, max_attempts=3, backoff_sec=2)
    assert queue.list_callbacks() == ()
    with pytest.raises(ValueError, match="completed result"):
        queue.enqueue(EventResult("event", None, None, "Running", status="in_progress"))


def test_callback_queue_exponential_backoff_and_attempt_limit():
    now = datetime(2026, 12, 9, tzinfo=UTC)
    queue = CallbackRetryQueue()
    result = EventResult("event", None, "ignored", "Noise")
    queue.enqueue(result, now=now)
    initial, = queue.due(now)
    queue.record_attempt(initial, now, error="offline", max_attempts=3, backoff_sec=2)
    queue.enqueue(result, now=now)
    assert queue.due(now + timedelta(seconds=1)) == ()
    first, = queue.list_callbacks(due_at=now + timedelta(seconds=2))
    assert (first.status, first.attempts, first.last_error) == ("pending", 1, "offline")
    queue.record_attempt(first, first.next_retry_at, error="retry failed", max_attempts=3, backoff_sec=2)
    second, = queue.list_callbacks()
    assert second.next_retry_at - first.next_retry_at == timedelta(seconds=4)
    queue.record_attempt(second, second.next_retry_at, error="still offline", max_attempts=3, backoff_sec=2)
    failed, = queue.list_callbacks()
    assert (failed.status, failed.attempts, failed.last_error) == ("failed", 3, "still offline")
    assert queue.due(now + timedelta(days=1)) == ()
