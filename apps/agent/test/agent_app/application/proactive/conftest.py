import asyncio
from dataclasses import dataclass
from datetime import UTC, datetime
from pathlib import Path

import pytest

from agent_app.application.errors import SessionAlreadyExistsError, SessionNotFoundError
from agent_app.application.models.status import SessionStatus, TaskStatus
from agent_app.application.proactive import (
    CallbackRetryQueue, ChannelInfo, InMemoryBackendState, IncomingEvent, MemorySnippet, MemoryWriteResult,
    ProactiveOrchestrator, RouteDecision, SessionFacade, SessionInbox,
)
from agent_app.application.runtime_update_stream import RuntimeUpdateStream
from icarus.core.contracts.input import InputAccepted
from icarus.core.identity import SessionIdentity
from icarus.core.run_control import TaskOperationResult
from icarus.core.runtime_update import RuntimeUpdate


@dataclass
class Submission:
    identity: SessionIdentity
    task_id: str
    prompt: str
    submission_id: str
    resources: tuple = ()
    request_options: dict | None = None

    @property
    def session_id(self):
        return self.identity.session_id


class Sessions:
    def __init__(self):
        self.stream = RuntimeUpdateStream()
        self.submissions = []
        self.arrivals = asyncio.Queue()
        self.creates = []
        self.steers = []
        self.cancellations = []
        self.statuses = {}
        self.channel_bindings = {}
        self.tasks = {}
        self.history = {}
        self.subscriptions = []
        self.steer_status = "accepted"
        self.finish_on_submit = None

    def subscribe_updates(self):
        subscription = self.stream.subscribe()
        self.subscriptions.append(subscription)
        return subscription

    async def create_session(self, workspace_path, session_id=None, *, load_runtime=True, instructions=None,
                             channel_id=None, channel_locked=False):
        assert instructions is None
        identity = SessionIdentity.create(workspace_path, session_id)
        if identity in self.statuses:
            raise SessionAlreadyExistsError(identity.session_id)
        self.creates.append(identity.session_id)
        self.channel_bindings[identity] = (channel_id, channel_locked)
        self.statuses[identity] = "ready" if load_runtime else "unloaded"
        self.history[identity] = []
        return identity.session_id

    async def get_session_status(self, workspace_path, session_id):
        identity = SessionIdentity.create(workspace_path, session_id)
        if identity not in self.statuses:
            raise SessionNotFoundError(session_id)
        active = tuple(task_id for task_id, (owner, status) in self.tasks.items()
                       if owner == identity and status in ("accepted", "running"))
        channel_id, locked = self.channel_bindings.get(identity, (None, False))
        return SessionStatus(identity.workspace_key, session_id, self.statuses[identity], active,
                             channel_id=channel_id, channel_locked=locked)

    async def set_session_channel(self, workspace_path, session_id, channel_id, *, channel_locked=False):
        self.channel_bindings[SessionIdentity.create(workspace_path, session_id)] = (channel_id, channel_locked)

    def get_task_status(self, workspace_path, session_id, task_id):
        identity = SessionIdentity.create(workspace_path, session_id)
        return TaskStatus(identity.workspace_key, session_id, task_id, self.tasks[task_id][1])

    async def get_session_history(self, workspace_path, session_id, *, after_sequence=0):
        identity = SessionIdentity.create(workspace_path, session_id)
        history = self.history[identity]
        return tuple(update for update in history if update.sequence > after_sequence), len(history)

    async def submit(self, workspace_path, session_id, prompt, *, submission_id, **options):
        identity = SessionIdentity.create(workspace_path, session_id)
        for earlier in self.submissions:
            if (earlier.identity, earlier.submission_id) == (identity, submission_id):
                assert earlier.prompt == prompt
                return InputAccepted(earlier.task_id, 0)
        task_id = f"runtime-task-{len(self.submissions) + 1}"
        submission = Submission(identity, task_id, prompt, submission_id,
                                options.get("resources", ()), options.get("request_options"))
        self.submissions.append(submission)
        self.statuses[identity] = "running"
        self.tasks[task_id] = (identity, "running")
        await self.publish(submission, "user.message", {"text": prompt, "submission_id": submission_id})
        self.arrivals.put_nowait(submission)
        if self.finish_on_submit is not None:
            await self.finish(submission, self.finish_on_submit)
        return InputAccepted(task_id, 0)

    async def steer_task(self, workspace_path, session_id, task_id, content, *, submission_id=None, **options):
        self.steers.append((session_id, task_id, content, submission_id))
        if self.steer_status == "accepted":
            submission = next(item for item in self.submissions if item.task_id == task_id)
            await self.publish(submission, "user.correction", {"text": content, "submission_id": submission_id})
        return TaskOperationResult(task_id, self.steer_status)

    async def cancel_task(self, workspace_path, session_id, task_id, reason=None):
        self.cancellations.append((session_id, task_id, reason))
        submission = next(item for item in self.submissions if item.task_id == task_id)
        await self.finish(submission, status="cancelled")
        return TaskOperationResult(task_id, "accepted")

    async def publish(self, submission, kind, payload):
        history = self.history[submission.identity]
        update = RuntimeUpdate(
            submission.identity.workspace_key, submission.session_id, submission.task_id,
            kind, payload, datetime.now(UTC), sequence=len(history) + 1,
        )
        history.append(update)
        await self.stream.publish(update)

    async def finish(self, submission, text="", *, status="completed"):
        if text:
            await self.publish(submission, "assistant.message", {"text": text, "has_tool_calls": False, "step": 2})
        self.tasks[submission.task_id] = (submission.identity, status)
        self.statuses[submission.identity] = "ready"
        await self.publish(submission, "task.finished", {"status": status, "run_id": "run"})

    async def next_submission(self):
        return await asyncio.wait_for(self.arrivals.get(), timeout=3)


class InMemoryMemoryGateway:
    def __init__(self):
        self.channels = {}
        self.creates = []
        self.recalls = []
        self.writes = []
        self.reads = []
        self.contents = {}
        self.channel_snippets = {}
        self.write_override = None

    def add_channel(self, name, description=""):
        channel = ChannelInfo(f"channel-{len(self.channels) + 1}", name, description)
        self.channels[channel.channel_id] = channel
        return channel

    async def list_channels(self):
        return tuple(self.channels.values())

    async def create_channel(self, name, description):
        await asyncio.sleep(0)
        self.creates.append(name)
        return self.add_channel(name, description)

    async def recall_shallow(self, channel_id, mode="bootstrap", query=None, limit=None):
        self.recalls.append((channel_id, mode, query, limit))
        return tuple(self.channel_snippets.get((channel_id, mode), ()))

    async def write_conclusions(self, channel_id, conclusions, source_event_id):
        self.writes.append((channel_id, conclusions, source_event_id))
        if self.write_override is not None:
            return self.write_override
        for item in conclusions:
            memory_id = item.target_memory_id or f"memory-{len(self.contents) + 1}"
            self.contents[memory_id] = item.content
            mode = "bootstrap" if item.kind == "rule" else "turn"
            self.channel_snippets.setdefault((channel_id, mode), []).append(
                MemorySnippet(memory_id, item.content, item.kind, channel_id),
            )
        return MemoryWriteResult("created")

    async def get_memory_content(self, memory_id):
        self.reads.append(memory_id)
        return self.contents.get(memory_id)


class Classifier:
    def __init__(self):
        self.seen = []
        self.routes = {}
        self.barrier = None

    async def classify(self, event, channels, active_tasks, rules_or_context):
        self.seen.append((event, channels, active_tasks, rules_or_context))
        if self.barrier is not None:
            await self.barrier.wait()
        if event.event_id in self.routes:
            return self.routes[event.event_id]
        if event.channel_id is not None:
            return RouteDecision("existing_channel", channel_id=event.channel_id)
        raise KeyError(event.event_id)


class Callbacks:
    def __init__(self):
        self.calls = []
        self.delivered = []
        self.outage = False
        self.changed = asyncio.Condition()

    async def send(self, result):
        self.calls.append(result)
        if self.outage:
            raise OSError("backend offline")
        async with self.changed:
            self.delivered.append(result)
            self.changed.notify_all()

    async def wait_for(self, event_id, outcome):
        async with self.changed, asyncio.timeout(3):
            while True:
                for result in self.delivered:
                    if result.event_id == event_id and result.outcome == outcome:
                        return result
                await self.changed.wait()


class Harness:
    def __init__(self, tmp_path):
        self.path = tmp_path
        self.sessions = Sessions()
        self.memory = InMemoryMemoryGateway()
        self.classifier = Classifier()
        self.callbacks = Callbacks()
        self.backend_state = InMemoryBackendState()

    def orchestrator(self, **options):
        self.inbox = SessionInbox()
        self.retry_queue = CallbackRetryQueue()
        sessions: SessionFacade = self.sessions
        return ProactiveOrchestrator(
            sessions, self.backend_state, self.memory, self.classifier, self.callbacks,
            inbox=self.inbox, callbacks=self.retry_queue, **options,
        )

    def event(self, event_id, **fields):
        return IncomingEvent(**{
            "event_id": event_id, "source": "qq", "priority": "normal", "content": event_id,
            "sender": "Alice", "workspace_path": str(self.path / "workspace"), **fields,
        })

    def route_to(self, event_id, channel_id, **fields):
        self.classifier.routes[event_id] = RouteDecision("existing_channel", channel_id, **fields)


@pytest.fixture
def harness(tmp_path: Path):
    return Harness(tmp_path)
