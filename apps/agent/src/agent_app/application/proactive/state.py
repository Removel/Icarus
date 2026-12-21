"""Backend state for local development and Agent-owned ephemeral queues."""

import asyncio
from dataclasses import dataclass, replace
from datetime import UTC, datetime, timedelta
from itertools import count
from secrets import randbits

from .errors import ApprovalAlreadyResolvedError, ApprovalNotFoundError
from .models import (
    ActiveRunRecord, ChannelTaskRecord, EventResult, ExtractedOutcome, InboxMessage,
    IncomingEvent, PendingCallbackRecord, RunStatus, TaskBoardStatus,
)


@dataclass(frozen=True)
class DispatchState:
    event: IncomingEvent
    routed: bool = False
    steer: bool = False
    blocked_by: tuple[str, ...] = ()
    prompt: str | None = None
    inbox_ids: tuple[int, ...] = ()
    steer_task_id: str | None = None
    memory_write_started: str | None = None


def _require_reportable(result: EventResult) -> None:
    expected = "waiting_approval" if result.approval_request is not None else "completed"
    if result.status != expected:
        raise ValueError("Expected a completed result or an approval request")


def _utc(value: datetime) -> datetime:
    return value.replace(tzinfo=UTC) if value.tzinfo is None else value.astimezone(UTC)


class InMemoryBackendState:
    """Development implementation of the backend state port."""

    def __init__(self) -> None:
        self._lock = asyncio.Lock()
        self._runs: dict[str, ActiveRunRecord] = {}
        self._tasks: dict[str, ChannelTaskRecord] = {}
        self._dispatch: dict[str, DispatchState] = {}
        self._approval_events: dict[str, str] = {}
        self._deferred: dict[str, ExtractedOutcome] = {}

    async def reserve_run(self, event: IncomingEvent) -> tuple[ActiveRunRecord, bool]:
        async with self._lock:
            event_id = event.event_id
            if event_id in self._runs:
                return self._runs[event_id], False
            now = datetime.now(UTC)
            event = replace(event, allowed_actions=frozenset(event.allowed_actions),
                            metadata=dict(event.metadata), request_options=dict(event.request_options))
            run = self._runs[event_id] = ActiveRunRecord(
                event_id=event_id, kind=event.kind, source=event.source, priority=event.priority,
                workspace_path=event.workspace_path, channel_id=event.channel_id,
                session_id=event.session_id, task_id=None, sender=event.sender,
                allowed_actions=event.allowed_actions, status="pending", outcome=None, result=None,
                approval_request_id=None, approval_request=None, created_at=now, updated_at=now,
                user_id=event.user_id,
            )
            self._tasks[event_id] = ChannelTaskRecord(
                task_id=event_id, channel_id=event.channel_id, event_id=event_id, title=event_id,
                owner_session_id=event.session_id, status="pending", blocked_by=(), event=event,
                summary=None, error=None, created_at=now, updated_at=now,
            )
            self._dispatch[event_id] = DispatchState(event)
            return run, True

    async def get_run(self, event_id: str) -> ActiveRunRecord | None:
        async with self._lock:
            return self._runs.get(event_id)

    async def list_runs(self, *statuses: RunStatus) -> tuple[ActiveRunRecord, ...]:
        async with self._lock:
            return tuple(run for run in self._runs.values() if not statuses or run.status in statuses)

    async def list_channel_tasks(
        self, channel_id: str | None = None, *, active_only: bool = False,
    ) -> tuple[ChannelTaskRecord, ...]:
        async with self._lock:
            return tuple(
                replace(task, event=replace(task.event, metadata=dict(task.event.metadata),
                                           request_options=dict(task.event.request_options)))
                for task in self._tasks.values()
                if task.channel_id is not None
                and (channel_id is None or task.channel_id == channel_id)
                and (not active_only or task.status in ("pending", "blocked", "running", "waiting_approval"))
            )

    async def dispatch_state(self, event_id: str) -> DispatchState:
        async with self._lock:
            run, dispatch = self._runs[event_id], self._dispatch[event_id]
            return replace(dispatch, event=replace(
                dispatch.event, channel_id=run.channel_id, session_id=run.session_id,
                metadata=dict(dispatch.event.metadata), request_options=dict(dispatch.event.request_options),
            ))

    async def prepare_route(
        self, event_id: str, *, channel_id: str | None, session_id: str | None,
        steer: bool, title: str, blocked_by: tuple[str, ...],
    ) -> tuple[str, ...]:
        async with self._lock:
            run, task = self._runs[event_id], self._tasks[event_id]
            dispatch = self._dispatch[event_id]
            dependencies = self._dependencies(event_id, channel_id, blocked_by)
            now = datetime.now(UTC)
            self._runs[event_id] = replace(
                run, channel_id=channel_id, session_id=session_id, updated_at=now,
                status="blocked" if dependencies else run.status,
            )
            self._tasks[event_id] = replace(
                task, channel_id=channel_id, owner_session_id=session_id,
                title=title or event_id, blocked_by=dependencies, updated_at=now,
                status="blocked" if dependencies else task.status,
            )
            self._dispatch[event_id] = replace(dispatch, routed=True, steer=steer, blocked_by=dependencies)
            return self._advance(channel_id) if dependencies else (event_id,)

    def _dependencies(
        self, event_id: str, channel_id: str | None, blocked_by: tuple[str, ...],
    ) -> tuple[str, ...]:
        if not blocked_by:
            return ()
        if channel_id is None:
            raise ValueError("A blocked task requires a Channel")
        board = {task.task_id: task for task in self._tasks.values() if task.channel_id == channel_id}
        aliases: dict[str, str] = {}
        for run in self._runs.values():
            if run.channel_id == channel_id and run.task_id is not None:
                aliases.setdefault(run.task_id, run.event_id)
        dependencies = tuple(dict.fromkeys(
            ref if ref == event_id or ref in board else aliases.get(ref, ref) for ref in blocked_by
        ))
        pending = list(dependencies)
        visited: set[str] = set()
        while pending:
            dependency = pending.pop()
            if dependency == event_id:
                raise ValueError("Channel task dependency cycle")
            if dependency not in board:
                raise ValueError(f"Unknown prerequisite in Channel: {dependency}")
            if dependency not in visited:
                visited.add(dependency)
                pending.extend(board[dependency].blocked_by)
        return dependencies

    async def save_dispatch(
        self, event_id: str, session_id: str, prompt: str | None, inbox_ids: tuple[int, ...],
        *, steer_task_id: str | None = None,
    ) -> None:
        async with self._lock:
            now = datetime.now(UTC)
            self._runs[event_id] = replace(self._runs[event_id], session_id=session_id, updated_at=now)
            self._tasks[event_id] = replace(self._tasks[event_id], owner_session_id=session_id, updated_at=now)
            self._dispatch[event_id] = replace(
                self._dispatch[event_id], prompt=prompt, inbox_ids=inbox_ids, steer_task_id=steer_task_id,
            )

    async def mark_running(self, event_id: str, session_id: str, task_id: str) -> None:
        async with self._lock:
            now = datetime.now(UTC)
            self._runs[event_id] = replace(
                self._runs[event_id], session_id=session_id, task_id=task_id, status="running", updated_at=now,
            )
            self._tasks[event_id] = replace(
                self._tasks[event_id], owner_session_id=session_id, status="running", updated_at=now,
            )

    async def mark_memory_write_started(self, event_id: str, attempt: str) -> None:
        async with self._lock:
            self._dispatch[event_id] = replace(self._dispatch[event_id], memory_write_started=attempt)

    async def get_waiting_approval(
        self, request_id: str,
    ) -> tuple[ActiveRunRecord, ExtractedOutcome | None]:
        async with self._lock:
            event_id = self._approval_events.get(request_id)
            if event_id is None:
                raise ApprovalNotFoundError(request_id)
            run = self._runs[event_id]
            if run.status != "waiting_approval" or run.approval_request_id != request_id:
                raise ApprovalAlreadyResolvedError(request_id)
            return run, self._deferred.get(event_id)

    async def complete_run(
        self, result: EventResult, *, task_status: TaskBoardStatus = "completed",
        approval_id: str | None = None, deferred: ExtractedOutcome | None = None,
    ) -> tuple[str, ...]:
        _require_reportable(result)
        async with self._lock:
            run = self._runs[result.event_id]
            if approval_id is not None and (
                run.status != "waiting_approval" or run.approval_request_id != approval_id
            ):
                raise ApprovalAlreadyResolvedError(approval_id)
            if approval_id is None and run.status in ("completed", "waiting_approval"):
                return ()
            self._complete(run, result, task_status, deferred=deferred)
            return self._advance(result.channel_id)

    def _complete(
        self, run: ActiveRunRecord, result: EventResult,
        task_status: TaskBoardStatus, *, deferred: ExtractedOutcome | None = None,
    ) -> None:
        event_id, approval, now = result.event_id, result.approval_request, datetime.now(UTC)
        if approval is not None:
            if approval.request_id in self._approval_events:
                raise ValueError("Approval request ID already exists")
            self._approval_events[approval.request_id] = event_id
        self._deferred.pop(event_id, None)
        if approval is not None and deferred is not None:
            self._deferred[event_id] = deferred
        self._runs[event_id] = replace(
            run, channel_id=result.channel_id, session_id=result.session_id, task_id=result.task_id,
            status="waiting_approval" if approval is not None else "completed",
            outcome=result.outcome, result=result, updated_at=now, approval_request=approval,
            approval_request_id=approval.request_id if approval is not None else run.approval_request_id,
        )
        self._tasks[event_id] = replace(
            self._tasks[event_id], channel_id=result.channel_id, owner_session_id=result.session_id,
            status="waiting_approval" if approval is not None else task_status,
            summary=result.summary, error=result.error, updated_at=now,
        )

    def _advance(self, channel_id: str | None) -> tuple[str, ...]:
        if channel_id is None:
            return ()
        changed: list[str] = []
        blocked = [
            task for task in self._tasks.values() if task.channel_id == channel_id and task.status == "blocked"
        ]
        while blocked:
            remaining = []
            for task in blocked:
                prerequisites = [self._tasks[ref] for ref in task.blocked_by]
                bad = next((item for item in prerequisites if item.status in ("failed", "cancelled")), None)
                run = self._runs[task.event_id]
                if bad is not None:
                    reason = f"Prerequisite {bad.task_id} {bad.status}."
                    self._complete(run, EventResult(
                        run.event_id, run.channel_id, "failed", reason, error=reason,
                        session_id=run.session_id, task_id=run.task_id,
                    ), "failed")
                elif all(item.status == "completed" for item in prerequisites):
                    now = datetime.now(UTC)
                    self._runs[run.event_id] = replace(run, status="pending", updated_at=now)
                    self._tasks[task.task_id] = replace(task, status="pending", updated_at=now)
                else:
                    remaining.append(task)
                    continue
                changed.append(run.event_id)
            if len(remaining) == len(blocked):
                break
            blocked = remaining
        return tuple(changed)


class SessionInbox:
    """Process-local mailbox. Delivery removes each acknowledged message."""

    def __init__(self) -> None:
        self._messages: dict[int, InboxMessage] = {}

    def enqueue(self, channel_id: str, from_session_id: str, to_session_id: str, content: str) -> InboxMessage:
        # Saved dispatches may acknowledge these IDs after a new mailbox has started.
        message_id = randbits(53)
        while message_id in self._messages:
            message_id = randbits(53)
        message = InboxMessage(message_id, channel_id, from_session_id, to_session_id, content, None, datetime.now(UTC))
        self._messages[message.id] = message
        return message

    def unread(self, channel_id: str, session_id: str) -> tuple[InboxMessage, ...]:
        return tuple(
            message for message in self._messages.values()
            if message.channel_id == channel_id and message.to_session_id == session_id
        )

    def mark_delivered(self, ids: tuple[int, ...]) -> None:
        for message_id in ids:
            self._messages.pop(message_id, None)


class CallbackRetryQueue:
    """Process-local delivery retries, keyed by event and removed on success."""

    def __init__(self) -> None:
        self._callbacks: dict[str, PendingCallbackRecord] = {}
        self._ids = count(1)

    def enqueue(self, result: EventResult, *, now: datetime | None = None) -> None:
        previous = self._callbacks.get(result.event_id)
        if result.status == "in_progress" and result.session_id and result.task_id and result.approval_request is None:
            if previous is not None and previous.payload.status != "in_progress":
                return
        else:
            _require_reportable(result)
        if previous is not None and previous.payload == result:
            return
        now = _utc(now) if now is not None else datetime.now(UTC)
        self._callbacks[result.event_id] = PendingCallbackRecord(
            previous.id if previous is not None else next(self._ids), result.event_id, result,
            "pending", 0, now, None, previous.created_at if previous is not None else now, now,
        )

    def due(self, now: datetime) -> tuple[PendingCallbackRecord, ...]:
        now = _utc(now)
        return tuple(
            callback for callback in self._callbacks.values()
            if callback.status == "pending" and callback.next_retry_at <= now
        )

    def list_callbacks(self, *, due_at: datetime | None = None) -> tuple[PendingCallbackRecord, ...]:
        return tuple(self._callbacks.values()) if due_at is None else self.due(due_at)

    def record_attempt(
        self, callback: PendingCallbackRecord, now: datetime, *,
        error: str | None, max_attempts: int, backoff_sec: float,
    ) -> None:
        # Sending yields control. An approval response may have replaced this callback meanwhile.
        if self._callbacks.get(callback.event_id) is not callback or callback.status != "pending":
            return
        if error is None:
            del self._callbacks[callback.event_id]
            return
        now = _utc(now)
        attempts = callback.attempts + 1
        self._callbacks[callback.event_id] = replace(
            callback, status="failed" if attempts >= max_attempts else "pending", attempts=attempts,
            next_retry_at=now + timedelta(seconds=backoff_sec * 2 ** min(attempts - 1, 20)),
            last_error=error, updated_at=now,
        )
