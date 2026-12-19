"""Dispatch peer work and deliver same-Channel messages through SessionApi."""

import asyncio
from collections.abc import Sequence
from dataclasses import replace
from typing import Literal
from uuid import NAMESPACE_URL, uuid4, uuid5
from weakref import WeakValueDictionary

from agent_app.application.errors import SessionAlreadyExistsError, SessionNotFoundError
from agent_app.application.models.status import SessionStatus
from icarus.core.identity import SessionIdentity
from icarus.core.run_control import TaskOperationResult

from .models import InboxMessage, IncomingEvent, MemorySnippet
from .ports import BackendStatePort, MemoryGateway, SessionFacade
from .prompt_format import compose_event_prompt
from .state import DispatchState, SessionInbox


def _submission_id(event_id: str) -> str:
    return f"proactive:{event_id}"


class TeamCoordinator:
    def __init__(
        self, sessions: SessionFacade, backend_state: BackendStatePort, memory: MemoryGateway, inbox: SessionInbox,
    ) -> None:
        self._sessions = sessions
        self._backend_state = backend_state
        self._memory = memory
        self._inbox = inbox
        self._session_locks: WeakValueDictionary[SessionIdentity, asyncio.Lock] = WeakValueDictionary()
        self._bootstrapped: set[tuple[SessionIdentity, str]] = set()

    def _lock(self, workspace_path: str, session_id: str) -> asyncio.Lock:
        identity = SessionIdentity.create(workspace_path, session_id)
        lock = self._session_locks.get(identity)
        if lock is None:
            lock = self._session_locks[identity] = asyncio.Lock()
        return lock

    async def _validate_target_unlocked(
        self, event: IncomingEvent, channel_id: str | None, session_id: str,
    ) -> None:
        identity = SessionIdentity.create(event.workspace_path, session_id)
        observations = (
            run for run in await self._backend_state.list_runs()
            if run.kind == "observation" and run.event_id != event.event_id
            and run.session_id == session_id
            and SessionIdentity.create(run.workspace_path, session_id) == identity
        )
        if event.kind == "chat":
            if any(observations):
                raise ValueError("Chat cannot target an observation session")
            return
        memberships = {
            run.channel_id for run in observations if run.channel_id is not None
            and (run.task_id is not None or run.status in ("running", "waiting_approval"))
        }
        if channel_id is not None and memberships - {channel_id}:
            raise ValueError("Target session belongs to another Channel")
        if session_id != event.session_id and channel_id not in memberships:
            raise ValueError("Target session is not a peer in this Channel")

    async def validate_target(
        self, event: IncomingEvent, channel_id: str | None, session_id: str,
    ) -> None:
        async with self._lock(event.workspace_path, session_id):
            await self._validate_target_unlocked(event, channel_id, session_id)

    async def _running_peer(self, event: IncomingEvent, status: SessionStatus) -> str | None:
        for run in await self._backend_state.list_runs("running"):
            if (
                run.channel_id == event.channel_id and run.session_id == status.session_id
                and run.task_id is not None and run.task_id in status.active_task_ids
                and SessionIdentity.create(run.workspace_path, status.session_id).workspace_key
                == status.workspace_key
            ):
                return run.task_id
        return None

    async def _context(
        self, event: IncomingEvent, status: SessionStatus, *, include_recent: bool = False,
    ) -> tuple[tuple[MemorySnippet, ...], tuple[InboxMessage, ...], bool]:
        if event.channel_id is None:
            return (), (), False
        channel_id = event.channel_id
        key = (SessionIdentity.create(event.workspace_path, status.session_id), channel_id)
        bootstrap = key not in self._bootstrapped or status.lifecycle not in ("ready", "running")
        if bootstrap:
            self._bootstrapped.discard(key)
        snippets = list(await self._memory.recall_shallow(
            channel_id, mode="bootstrap" if bootstrap else "turn",
            query=None if bootstrap else event.content,
        ))
        if bootstrap and include_recent:
            snippets.extend(await self._memory.recall_shallow(channel_id, mode="turn"))
        inbox = self._inbox.unread(channel_id, status.session_id)
        return tuple({item.memory_id: item for item in snippets}.values()), inbox, bootstrap

    async def start_chat_task(self, event: IncomingEvent) -> tuple[str, str, bool]:
        """Submit user input unchanged. Only an existing session can receive a chat turn."""
        session_id = event.session_id
        assert session_id is not None and event.submission_id is not None
        async with self._lock(event.workspace_path, session_id):
            status = await self._sessions.get_session_status(event.workspace_path, session_id)
            if status.channel_locked:
                raise ValueError('Chat cannot target an observation session')
            accepted = await self._sessions.submit(
                event.workspace_path, session_id, event.content, submission_id=event.submission_id,
                resources=event.resources, request_options=event.request_options,
            )
            task_id = accepted.task_id
            await self._backend_state.mark_running(event.event_id, session_id, task_id)
            # An idempotent submit may return a task that finished before this subscription.
            try:
                task = self._sessions.get_task_status(event.workspace_path, session_id, task_id)
            except KeyError:
                return session_id, task_id, True
            return session_id, task_id, task.lifecycle not in ("accepted", "running")

    async def start_peer_task(
        self, state: DispatchState, *, instruction: str = "",
    ) -> tuple[str, str, bool]:
        """Submit a new turn and return its session ID, task ID and replay flag."""
        event = state.event
        event_session = uuid5(NAMESPACE_URL, _submission_id(event.event_id)).hex
        session_id = event.session_id or event_session
        async with self._lock(event.workspace_path, session_id):
            if event.session_id is None:
                try:
                    await self._sessions.create_session(
                        event.workspace_path, session_id, load_runtime=False,
                        channel_id=event.channel_id, channel_locked=True,
                    )
                except SessionAlreadyExistsError:
                    # An earlier dispatch can be interrupted after creating the deterministic session.
                    pass
            status = await self._sessions.get_session_status(event.workspace_path, session_id)
            if not status.channel_locked and session_id == event_session:
                # Trusted replay of an event whose deterministic session predates topic storage.
                await self._sessions.set_session_channel(
                    event.workspace_path, session_id, event.channel_id, channel_locked=True,
                )
            if state.prompt is not None and state.steer_task_id is None:
                history, _ = await self._sessions.get_session_history(event.workspace_path, session_id)
                for update in reversed(history):
                    if (
                        update.type == "user.message" and update.task_id is not None
                        and update.payload.get("text") == state.prompt
                    ):
                        await self._backend_state.mark_running(event.event_id, session_id, update.task_id)
                        self._inbox.mark_delivered(state.inbox_ids)
                        return session_id, update.task_id, True
                prompt, inbox_ids, bootstrap = state.prompt, state.inbox_ids, False
            else:
                snippets, inbox, bootstrap = await self._context(
                    event, status, include_recent=bool(state.blocked_by),
                )
                prompt = compose_event_prompt(event, memory_snippets=snippets, inbox_messages=inbox)
                if instruction:
                    prompt = f"{instruction}\n\n{prompt}"
                inbox_ids = tuple(message.id for message in inbox)
                await self._backend_state.save_dispatch(event.event_id, session_id, prompt, inbox_ids)
            accepted = await self._sessions.submit(
                event.workspace_path, session_id, prompt, submission_id=_submission_id(event.event_id),
            )
            await self._backend_state.mark_running(event.event_id, session_id, accepted.task_id)
            self._inbox.mark_delivered(inbox_ids)
            if bootstrap and event.channel_id is not None:
                identity = SessionIdentity.create(event.workspace_path, session_id)
                self._bootstrapped.add((identity, event.channel_id))
            return session_id, accepted.task_id, False

    async def steer_event(self, state: DispatchState) -> tuple[str, str] | None:
        """Add context to a running peer. Its original run owns the outcome and permissions."""
        event = state.event
        session_id = event.session_id
        if session_id is None:
            raise ValueError("Steering requires a target session")
        async with self._lock(event.workspace_path, session_id):
            status = await self._sessions.get_session_status(event.workspace_path, session_id)
            if state.steer_task_id is not None and state.prompt is not None:
                task_id, prompt, inbox_ids = state.steer_task_id, state.prompt, state.inbox_ids
                history, _ = await self._sessions.get_session_history(event.workspace_path, session_id)
                if any(
                    update.task_id == task_id and update.type == "user.correction"
                    and update.payload.get("text") == prompt for update in history
                ):
                    self._inbox.mark_delivered(inbox_ids)
                    return session_id, task_id
                bootstrap = False
            else:
                running_task = await self._running_peer(event, status)
                if running_task is None:
                    return None
                task_id = running_task
                snippets, inbox, bootstrap = await self._context(event, status)
                prompt = compose_event_prompt(event, memory_snippets=snippets, inbox_messages=inbox)
                inbox_ids = tuple(message.id for message in inbox)
                await self._backend_state.save_dispatch(
                    event.event_id, session_id, prompt, inbox_ids, steer_task_id=task_id,
                )
            result = await self._sessions.steer_task(
                event.workspace_path, session_id, task_id, prompt,
                submission_id=_submission_id(event.event_id),
            )
            if result.status != "accepted":
                await self._backend_state.save_dispatch(event.event_id, session_id, None, ())
                return None
            self._inbox.mark_delivered(inbox_ids)
            if bootstrap and event.channel_id is not None:
                self._bootstrapped.add((SessionIdentity.create(event.workspace_path, session_id), event.channel_id))
            return session_id, task_id

    async def send_peer_message(
        self, workspace_path: str, channel_id: str, from_session_id: str, to_session_id: str, content: str,
    ) -> Literal["steered", "queued"]:
        event = IncomingEvent(
            uuid4().hex, "session_inbox", "normal", content, from_session_id,
            workspace_path, channel_id, to_session_id,
        )
        await self.validate_target(replace(event, session_id=None), channel_id, from_session_id)
        async with self._lock(workspace_path, to_session_id):
            await self._validate_target_unlocked(replace(event, session_id=None), channel_id, to_session_id)
            try:
                status = await self._sessions.get_session_status(workspace_path, to_session_id)
            except SessionNotFoundError:
                status = None
            if status is not None and (task_id := await self._running_peer(event, status)) is not None:
                snippets, inbox, bootstrap = await self._context(event, status)
                prompt = compose_event_prompt(event, memory_snippets=snippets, inbox_messages=inbox)
                result = await self._sessions.steer_task(
                    workspace_path, to_session_id, task_id, prompt,
                    submission_id=_submission_id(event.event_id),
                )
                if result.status == "accepted":
                    self._inbox.mark_delivered(tuple(message.id for message in inbox))
                    if bootstrap:
                        self._bootstrapped.add((
                            SessionIdentity.create(workspace_path, to_session_id), channel_id,
                        ))
                    return "steered"
            self._inbox.enqueue(channel_id, from_session_id, to_session_id, content)
            return "queued"

    async def stop_task(
        self, workspace_path: str, session_id: str, task_id: str, reason: str | None = None,
    ) -> TaskOperationResult:
        return await self._sessions.cancel_task(workspace_path, session_id, task_id, reason)
