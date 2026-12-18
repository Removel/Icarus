"""Route proactive events, run Agent Team tasks and publish outcomes."""

import asyncio
import logging
from collections.abc import Mapping, Sequence
from dataclasses import replace
from datetime import UTC, datetime
from math import isfinite
from uuid import uuid4

from agent_app.application.models.status import TaskLifecycle, TaskStatus
from agent_app.application.runtime_update_stream import RuntimeUpdateOverflowError
from icarus.core.identity import SessionIdentity
from icarus.core.runtime_update import RuntimeUpdate

from .coordinator import TeamCoordinator
from .models import (
    ActiveRunRecord, ApprovalReply, ApprovalRequest, EventResult, ExtractedOutcome,
    IncomingEvent, MemorySnippet, OutcomeType, TaskBoardStatus,
)
from .ports import (
    BackendStatePort, CallbackSink, DefaultOutcomeExtractor, EventClassifier, MemoryGateway,
    OutcomeExtractor, SessionFacade,
)
from .slots import ConcurrencySlots
from .state import CallbackRetryQueue, DispatchState, SessionInbox


_logger = logging.getLogger(__name__)


class _TaskUpdates:
    def __init__(self, identity: SessionIdentity, task_id: str) -> None:
        self._identity = identity
        self._task_id = task_id
        self.cursor = 0
        self._message = ""
        self._deltas: dict[int, list[str]] = {}
        self._error_code: str | None = None
        self.terminal: RuntimeUpdate | None = None

    def add(self, update: RuntimeUpdate) -> None:
        if (update.workspace_key, update.session_id, update.task_id) != (
            self._identity.workspace_key, self._identity.session_id, self._task_id,
        ):
            return
        if update.sequence is not None:
            if update.sequence <= self.cursor:
                return
            self.cursor = update.sequence
        content = update.payload.get("text")
        if update.type == "assistant.message" and not update.payload.get("has_tool_calls"):
            if isinstance(content, str):
                self._message = content
        elif update.type == "assistant.text_delta" and isinstance(content, str):
            step = update.payload.get("step")
            self._deltas.setdefault(step if isinstance(step, int) else 0, []).append(content)
        elif update.type == "task.error" and update.payload.get("fatal"):
            code = update.payload.get("code")
            if isinstance(code, str):
                self._error_code = code
        elif update.type == "task.finished":
            self.terminal = update

    def result(self) -> tuple[str, TaskStatus, Mapping[str, object]]:
        update = self.terminal
        assert update is not None and update.task_id is not None
        status = update.payload.get("status")
        lifecycle: TaskLifecycle
        if status == "completed":
            lifecycle = "completed"
        elif status == "cancelled":
            lifecycle = "cancelled"
        elif status == "interrupted":
            lifecycle = "interrupted"
        else:
            lifecycle = "failed"
        run_id = update.payload.get("run_id")
        error = update.payload.get("error_code")
        message = self._message
        if not message and self._deltas:
            message = "".join(self._deltas[max(self._deltas)])
        return message, TaskStatus(
            update.workspace_key, update.session_id, update.task_id, lifecycle,
            run_id=run_id if isinstance(run_id, str) else None,
            error_code=error if isinstance(error, str) else self._error_code,
            updated_at=update.occurred_at,
        ), update.payload


class ProactiveOrchestrator:
    """Own one worker set for a backend state port and a running SessionFacade."""

    def __init__(
        self, sessions: SessionFacade, backend_state: BackendStatePort, memory: MemoryGateway,
        classifier: EventClassifier, callback_sink: CallbackSink, *,
        inbox: SessionInbox | None = None, callbacks: CallbackRetryQueue | None = None,
        outcome_extractor: OutcomeExtractor | None = None, max_concurrency: int = 4,
        reserved_urgent_slots: int = 1, task_timeout_sec: float = 300,
        max_callback_attempts: int = 5, callback_backoff_sec: float = 1,
        callback_timeout_sec: float = 10,
        max_rule_recall_concurrency: int = 8, rule_recall_timeout_sec: float = 2,
    ) -> None:
        timings = (task_timeout_sec, callback_backoff_sec, callback_timeout_sec, rule_recall_timeout_sec)
        if max_callback_attempts < 1 or any(not isfinite(value) or value <= 0 for value in timings):
            raise ValueError("Timeouts, backoff and callback attempts must be positive")
        if max_rule_recall_concurrency < 1:
            raise ValueError("Rule recall concurrency must be positive")
        self._sessions = sessions
        self._backend_state = backend_state
        self._callbacks = callbacks if callbacks is not None else CallbackRetryQueue()
        self._memory = memory
        self._classifier = classifier
        self._callback_sink = callback_sink
        self._extractor = outcome_extractor if outcome_extractor is not None else DefaultOutcomeExtractor()
        self.coordinator = TeamCoordinator(
            sessions, backend_state, memory, inbox if inbox is not None else SessionInbox(),
        )
        self._slots = ConcurrencySlots(max_concurrency, reserved_urgent_slots)
        self._task_timeout = task_timeout_sec
        self._max_callback_attempts = max_callback_attempts
        self._callback_backoff = callback_backoff_sec
        self._callback_timeout = callback_timeout_sec
        self._rule_recall_slots = asyncio.Semaphore(max_rule_recall_concurrency)
        self._rule_recall_timeout = rule_recall_timeout_sec
        self._lifecycle_lock = asyncio.Lock()
        self._channel_lock = asyncio.Lock()
        self._approval_lock = asyncio.Lock()
        self._callback_lock = asyncio.Lock()
        self._workers: dict[str, asyncio.Task[EventResult]] = {}
        self._reschedule: set[str] = set()
        self._started = False

    async def start(self) -> None:
        async with self._lifecycle_lock:
            if self._started:
                return
            recoverable = await self._backend_state.list_runs("pending", "running")
            self._started = True
            for run in recoverable:
                self._schedule(run.event_id)
        await self.flush_pending_callbacks()

    async def stop(self) -> None:
        async with self._lifecycle_lock:
            if not self._started:
                return
            self._started = False
            self._reschedule.clear()
            workers = tuple(self._workers.values())
            for worker in workers:
                worker.cancel()
            await asyncio.gather(*workers, return_exceptions=True)
            async with self._approval_lock, self._callback_lock:
                self._workers.clear()

    def _require_started(self) -> None:
        if not self._started:
            raise RuntimeError("ProactiveOrchestrator is not running")

    def _schedule(self, event_id: str) -> asyncio.Task[EventResult] | None:
        if not self._started:
            return None
        worker = self._workers.get(event_id)
        if worker is None:
            worker = asyncio.create_task(self._process(event_id))
            self._workers[event_id] = worker
            worker.add_done_callback(lambda finished: self._worker_done(event_id, finished))
        return worker

    def _worker_done(self, event_id: str, worker: asyncio.Task[EventResult]) -> None:
        if self._workers.get(event_id) is worker:
            del self._workers[event_id]
            if event_id in self._reschedule:
                self._reschedule.remove(event_id)
                self._schedule(event_id)
        if not worker.cancelled() and (error := worker.exception()) is not None:
            _logger.error("Proactive worker failed for %s", event_id, exc_info=error)

    async def _accept(self, event: IncomingEvent) -> tuple[ActiveRunRecord, asyncio.Task[EventResult] | None]:
        async with self._lifecycle_lock:
            self._require_started()
            run, inserted = await self._backend_state.reserve_run(event)
            worker = self._schedule(event.event_id) if inserted else None
        return run, worker

    async def accept_event(self, event: IncomingEvent) -> None:
        """投递接口只等待内存登记，执行结果走回调。"""
        await self._accept(event)

    async def handle_event(self, event: IncomingEvent) -> EventResult:
        run, worker = await self._accept(event)
        if worker is not None:
            return await asyncio.shield(worker)
        return self._current(run)

    def _current(self, run: ActiveRunRecord) -> EventResult:
        if run.result is not None:
            return run.result
        blocked = run.status == "blocked"
        return EventResult(
            run.event_id, run.channel_id, None,
            "Event is blocked on Channel prerequisites."
            if blocked else "Event is in progress.",
            session_id=run.session_id, task_id=run.task_id,
            status="blocked" if blocked else "in_progress",
        )

    async def _run(self, event_id: str) -> ActiveRunRecord:
        run = await self._backend_state.get_run(event_id)
        if run is None:
            raise KeyError(event_id)
        return run

    async def _recall_rules(self, channel_id: str) -> tuple[MemorySnippet, ...]:
        try:
            async with self._rule_recall_slots, asyncio.timeout(self._rule_recall_timeout):
                snippets = await self._memory.recall_shallow(channel_id, mode="bootstrap", limit=5)
        except Exception as error:
            _logger.warning("Skipping rules for Channel %s (%s)", channel_id, type(error).__name__)
            return ()
        return tuple(replace(item, channel_id=channel_id) for item in snippets if item.kind == "rule")

    async def _route(self, event: IncomingEvent) -> EventResult | None:
        channel_id, session_id = event.channel_id, event.session_id
        route_observation = event.kind == "observation" and event.priority == "normal"
        steer = route_observation and channel_id is not None and session_id is not None
        title = ""
        dependencies: tuple[str, ...] = ()
        if route_observation and (channel_id is None or session_id is None):
            channels = tuple(
                channel for channel in await self._memory.list_channels()
                if channel.status == "active" and not channel.name.startswith("personal-")
                and (channel_id is None or channel.channel_id == channel_id)
            )
            if channel_id is not None and not channels:
                raise ValueError("Event specified an inactive or unknown Channel")
            rule_groups = await asyncio.gather(*(self._recall_rules(channel.channel_id) for channel in channels))
            rules = tuple(rule for group in rule_groups for rule in group)
            decision = await self._classifier.classify(
                event, channels,
                await self._backend_state.list_channel_tasks(channel_id=channel_id, active_only=True), rules,
            )
            if decision.action == "ignore":
                return self._result(await self._run(event.event_id), "ignored", decision.reason or "Event ignored.")
            if channel_id is not None:
                if decision.action == "new_channel" or decision.channel_id not in (None, channel_id):
                    raise ValueError("Classifier tried to reroute an event with a specified Channel")
            elif decision.action == "new_channel":
                name = (decision.new_channel_name or "").strip()
                if not name:
                    raise ValueError("New Channel name is required")
                if name.startswith("personal-"):
                    raise ValueError("个人频道不参与主动事件分类")
                async with self._channel_lock:
                    existing = next((channel for channel in await self._memory.list_channels()
                                     if channel.status == "active" and channel.name == name), None)
                    if existing is None:
                        existing = await self._memory.create_channel(name, decision.new_channel_description or name)
                    channel_id = existing.channel_id
            else:
                channel_id = decision.channel_id
                if channel_id not in {channel.channel_id for channel in channels}:
                    raise ValueError("Classifier selected an inactive or unknown Channel")
            session_id = decision.target_session_id or session_id
            steer = decision.dispatch == "steer_session"
            title = decision.task_title
            if decision.dispatch == "blocked_task":
                dependencies = decision.blocked_by
        if session_id is not None:
            await self.coordinator.validate_target(event, channel_id, session_id)
        elif steer:
            raise ValueError("Steering requires a target session")
        affected = await self._backend_state.prepare_route(
            event.event_id, channel_id=channel_id, session_id=session_id,
            steer=steer, title=title, blocked_by=dependencies,
        )
        await self._handle_task_transitions(affected, current=event.event_id)
        return None

    async def _process(self, event_id: str) -> EventResult:
        try:
            return await self._execute(event_id)
        except Exception as error:
            run = await self._run(event_id)
            if run.status in ("completed", "waiting_approval"):
                return self._current(run)
            message = str(error) or type(error).__name__
            return await self._finish(self._result(
                run, "failed", "Event processing failed.", error=message,
            ), task_status="failed")

    async def _execute(self, event_id: str) -> EventResult:
        state = await self._backend_state.dispatch_state(event_id)
        if not state.routed:
            ignored = await self._route(state.event)
            if ignored is not None:
                return await self._finish(ignored)
            state = await self._backend_state.dispatch_state(event_id)
        run = await self._run(event_id)
        if run.status in ("blocked", "completed", "waiting_approval"):
            if run.status == "completed":
                await self.flush_pending_callbacks()
            return self._current(run)
        if state.steer and (state.prompt is None or state.steer_task_id is not None):
            steered = await self.coordinator.steer_event(state)
            if steered is not None:
                session_id, task_id = steered
                return await self._finish(self._result(
                    replace(run, session_id=session_id, task_id=task_id),
                    "silent_noted", "Follow-up delivered to the active Channel task.",
                ))
            state = await self._backend_state.dispatch_state(event_id)
        try:
            async with self._slots.acquire(run.priority):
                final_text, task_status, payload = await self._run_turn(run, state)
        except TimeoutError:
            run = await self._run(event_id)
            if run.session_id is not None and run.task_id is not None:
                await self.coordinator.stop_task(
                    run.workspace_path, run.session_id, run.task_id, "proactive_timeout",
                )
            return await self._finish(self._result(
                run, "failed", "Agent task timed out.", error="task_timeout",
            ), task_status="failed")
        run = await self._run(event_id)
        if run.kind == "chat":
            # The session stream already delivered the answer, even when it looks like an action JSON.
            if task_status.lifecycle == "completed":
                return await self._finish(self._result(run, "replied", "Chat turn completed."))
            return await self._finish(self._result(
                run, "failed", f"Chat turn {task_status.lifecycle}.",
                error=task_status.error_code or task_status.lifecycle,
            ), task_status="cancelled" if task_status.lifecycle == "cancelled" else "failed")
        extracted = await self._extractor.extract(state.event, final_text, task_status, payload)
        if task_status.lifecycle != "completed" or extracted.outcome == "failed":
            status: TaskBoardStatus = "cancelled" if task_status.lifecycle == "cancelled" else "failed"
            return await self._finish(self._result(
                run, "failed", extracted.summary, error=extracted.error or task_status.error_code or status,
            ), task_status=status)
        return await self._apply_outcome(run, extracted)

    async def _run_turn(
        self, run: ActiveRunRecord, state: DispatchState,
    ) -> tuple[str, TaskStatus, Mapping[str, object]]:
        subscription = self._sessions.subscribe_updates()
        try:
            if run.session_id is not None and run.task_id is not None:
                session_id, task_id, replay = run.session_id, run.task_id, True
            elif run.kind == "chat":
                session_id, task_id, replay = await self.coordinator.start_chat_task(state.event)
                self._callbacks.enqueue(self._current(await self._run(run.event_id)))
                await self.flush_pending_callbacks()
            else:
                instruction = (
                    self._extractor.instruction
                    if run.priority == "normal" and isinstance(self._extractor, DefaultOutcomeExtractor)
                    else ""
                )
                session_id, task_id, replay = await self.coordinator.start_peer_task(state, instruction=instruction)
            updates = _TaskUpdates(SessionIdentity.create(run.workspace_path, session_id), task_id)
            async with asyncio.timeout(self._task_timeout):
                while updates.terminal is None:
                    if replay:
                        history, _ = await self._sessions.get_session_history(
                            run.workspace_path, session_id, after_sequence=updates.cursor,
                        )
                        for update in history:
                            updates.add(update)
                    try:
                        while updates.terminal is None:
                            updates.add(await subscription.next_update())
                    except RuntimeUpdateOverflowError:
                        subscription.close()
                        subscription = self._sessions.subscribe_updates()
                        replay = True
            return updates.result()
        finally:
            subscription.close()

    async def _apply_outcome(
        self, run: ActiveRunRecord, outcome: ExtractedOutcome, *, approval_id: str | None = None,
        approved_action: str | None = None, note: str | None = None,
    ) -> EventResult:
        channel_id = run.channel_id
        if channel_id is not None and outcome.conclusions:
            if "silent_note" not in run.allowed_actions and approved_action not in (
                "silent_note", "resolve_memory_conflict",
            ):
                return await self._request_approval(
                    run, "silent_note", outcome.summary, outcome, approval_id,
                )
            attempt = approval_id or "initial"
            state = await self._backend_state.dispatch_state(run.event_id)
            if state.memory_write_started == attempt:
                return await self._request_approval(
                    run, "review_memory_write", "Channel memory write outcome needs reconciliation.",
                    replace(outcome, conclusions=()), approval_id,
                )
            await self._backend_state.mark_memory_write_started(run.event_id, attempt)
            write = await self._memory.write_conclusions(channel_id, outcome.conclusions, run.event_id)
            if write.status == "conflict":
                remaining = []
                differences = []
                for item in outcome.conclusions:
                    if item.target_memory_id is None:
                        remaining.append(item)
                        continue
                    current = await self._memory.get_memory_content(item.target_memory_id)
                    if current != item.content:
                        differences.append(f"{item.target_memory_id}: {current!r} → {item.content!r}")
                        remaining.append(replace(item, expected_content=current))
                if remaining:
                    details = "\n".join(differences) or write.conflict_reason or "Channel memory changed."
                    return await self._request_approval(
                        run, "resolve_memory_conflict", f"Confirm the Channel memory change.\n{details}",
                        replace(outcome, conclusions=tuple(remaining)), approval_id,
                    )
            elif write.status in ("unknown", "failed"):
                details = write.conflict_reason or write.status
                if write.ids:
                    details += f" IDs: {', '.join(write.ids)}."
                return await self._request_approval(
                    run, "review_memory_write", f"Channel memory write needs review. {details}",
                    replace(outcome, conclusions=()), approval_id,
                )
        outcome = replace(outcome, conclusions=())
        action = outcome.required_action
        if action is not None and action not in run.allowed_actions and action != approved_action:
            deferred = replace(outcome, required_action=None)
            if deferred.outcome == "needs_user":
                deferred = replace(deferred, outcome="replied" if deferred.draft_reply else "silent_noted")
            return await self._request_approval(run, action, outcome.summary, deferred, approval_id)
        if outcome.outcome == "needs_user":
            # Older persisted approvals may still have a deferred needs_user outcome.
            resolved: OutcomeType = "replied" if outcome.draft_reply is not None else "silent_noted"
            outcome = replace(outcome, outcome=resolved)
            if approved_action not in ("review", "send_reply"):
                return await self._request_approval(
                    run, "send_reply" if resolved == "replied" else "review",
                    outcome.summary, outcome, approval_id,
                )
        if (
            outcome.outcome == "replied"
            and "send_reply" not in run.allowed_actions and approved_action != "send_reply"
        ):
            return await self._request_approval(run, "send_reply", outcome.summary, outcome, approval_id)
        final: OutcomeType = "replied" if approved_action == "send_reply" else outcome.outcome
        return await self._finish(self._result(
            run, final, self._with_note(outcome.summary, note),
            draft_reply=outcome.draft_reply if final == "replied" else None, error=outcome.error,
        ), approval_id=approval_id)

    async def _request_approval(
        self, run: ActiveRunRecord, action: str, summary: str,
        deferred: ExtractedOutcome, approval_id: str | None,
    ) -> EventResult:
        approval = ApprovalRequest(
            uuid4().hex, run.event_id, run.channel_id, action, summary, deferred.draft_reply,
        )
        return await self._finish(replace(self._result(
            run, "needs_user", summary, draft_reply=deferred.draft_reply,
        ), approval_request=approval, status="waiting_approval"), deferred=deferred, approval_id=approval_id)

    async def handle_approval_reply(self, reply: ApprovalReply) -> EventResult:
        async with self._approval_lock:
            self._require_started()
            run, deferred = await self._backend_state.get_waiting_approval(reply.request_id)
            assert run.result is not None and run.approval_request is not None
            if reply.decision == "deny":
                summary = self._with_note("Approval denied.", reply.note)
                result = await self._finish(self._result(
                    run, "silent_noted", summary, error=summary,
                ), task_status="failed", approval_id=reply.request_id)
            else:
                result = await self._apply_outcome(
                    run, deferred or ExtractedOutcome("replied", run.result.summary, run.result.draft_reply),
                    approval_id=reply.request_id, approved_action=run.approval_request.action, note=reply.note,
                )
        return result

    async def record_task_completion(
        self, task_id: str, *, status: TaskBoardStatus = "completed",
        summary: str = "Background task completed.",
    ) -> EventResult:
        """Record a terminal result reported by an external worker for a board task."""
        if status not in ("completed", "failed", "cancelled"):
            raise ValueError("Background completion requires a terminal status")
        async with self._lifecycle_lock:
            self._require_started()
            worker = self._workers.get(task_id)
            if worker is not None:
                worker.cancel()
                await asyncio.gather(worker, return_exceptions=True)
            run = await self._run(task_id)
            if run.status in ("completed", "waiting_approval"):
                return self._current(run)
            result = self._result(
                run, "silent_noted" if status == "completed" else "failed", summary,
                error=summary if status != "completed" else None,
            )
            return await self._finish(result, task_status=status)

    async def _handle_task_transitions(self, affected: Sequence[str], *, current: str) -> None:
        for event_id in affected:
            run = await self._run(event_id)
            if run.status == "completed" and run.result is not None:
                self._callbacks.enqueue(run.result)
            elif run.status == "pending" and event_id != current:
                if event_id in self._workers:
                    self._reschedule.add(event_id)
                else:
                    self._schedule(event_id)

    async def _finish(
        self, result: EventResult, *, task_status: TaskBoardStatus = "completed",
        approval_id: str | None = None, deferred: ExtractedOutcome | None = None,
    ) -> EventResult:
        affected = await self._backend_state.complete_run(
            result, task_status=task_status, approval_id=approval_id, deferred=deferred,
        )
        self._callbacks.enqueue(result)
        await self._handle_task_transitions(affected, current=result.event_id)
        await self.flush_pending_callbacks()
        return result

    async def flush_pending_callbacks(self, now: datetime | None = None) -> int:
        async with self._callback_lock:
            if not self._started:
                return 0
            current = now if now is not None else datetime.now(UTC)
            delivered = 0
            for callback in self._callbacks.due(current):
                error: str | None = None
                try:
                    async with asyncio.timeout(self._callback_timeout):
                        await self._callback_sink.send(callback.payload)
                except Exception as failure:
                    error = str(failure) or type(failure).__name__
                else:
                    delivered += 1
                self._callbacks.record_attempt(
                    callback, current, error=error, max_attempts=self._max_callback_attempts,
                    backoff_sec=self._callback_backoff,
                )
            return delivered

    @staticmethod
    def _result(
        run: ActiveRunRecord, outcome: OutcomeType, summary: str, *,
        draft_reply: str | None = None, error: str | None = None,
    ) -> EventResult:
        return EventResult(
            run.event_id, run.channel_id, outcome, summary, draft_reply,
            error=error, session_id=run.session_id, task_id=run.task_id,
        )

    @staticmethod
    def _with_note(summary: str, note: str | None) -> str:
        return f"{summary}\n{note}" if note else summary
