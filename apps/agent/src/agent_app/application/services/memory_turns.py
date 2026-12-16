"""Per-Session memory usage feedback and background extraction scheduling."""

from __future__ import annotations

import asyncio
from collections import deque
from collections.abc import Callable
from copy import deepcopy
from dataclasses import dataclass, field
import json
import logging
from typing import TYPE_CHECKING
from uuid import UUID

from agent_app.contracts.memory import MemoryTurnObserver
from agent_app.application.services.memory_extraction import (
    ExtractionDependencies,
    MemorySnapshot,
    run_extraction,
)
from icarus.core.hooks import get_hook_context
from icarus.core.models.messages import Message, TextPart, ToolCall, ToolDefinition
from icarus.core.run_control import TaskChannelRegistry
from icarus.core.tools.types import ToolExecutionResult

if TYPE_CHECKING:
    from agent_app.plugins.icarus_mem.plugin import IcarusMemPlugin
    from icarus.core.llm import BaseLLM
    from icarus.core.tools import ToolExecutionPolicy, ToolRegistry
    from icarus.core.tools.result_store import ToolResultStore


USAGE_BATCH_SIZE = 100
DEFAULT_USAGE_TIMEOUT_SECONDS = 5.0
DEFAULT_PENDING_LIMIT = 4
_MEMORY_READ_TOOLS = frozenset({
    "memory_recall", "rela_read", "memory_read", "knowledge_read",
})
# 这些工具的输出不能独立证明新事实，也可能只是目录或回执。
_NON_EVIDENCE_TOOLS = frozenset({
    "memory_recall", "rela_read", "memory_read", "knowledge_read",
    "memory_remember", "memory_archive", "knowledge_record", "rela_update", "tool_search",
})


def _canonical_id(value: object) -> str | None:
    if not isinstance(value, str):
        return None
    try:
        parsed = UUID(value)
    except (ValueError, AttributeError, TypeError):
        return None
    if not parsed.int:
        return None
    return str(parsed)


def _text(message: Message) -> str:
    return "".join(part.text for part in message.content if isinstance(part, TextPart))


@dataclass
class _Delivery:
    key: str
    kind: str
    ids: tuple[str, ...]
    content: str = ""


@dataclass
class _Turn:
    task_id: str
    input_event_id: str
    prompt: str
    channel_id: UUID
    run_id: str | None = None
    deliveries: list[_Delivery] = field(default_factory=list)
    scopes: dict[str, UUID] = field(default_factory=dict)
    evidence_call_ids: set[str] = field(default_factory=set)
    confirmed: tuple[str, ...] = ()
    observed_start: int | None = None
    messages: tuple[Message, ...] | None = None
    tools: tuple[ToolDefinition, ...] | None = None
    answer: Message | None = None
    model_role: str | None = None
    task_start: int | None = None
    corrections: tuple[tuple[str, str], ...] = ()


@dataclass
class _Job:
    snapshot: MemorySnapshot
    feedback: asyncio.Task[None]


class MemoryTurns(MemoryTurnObserver):
    """Own one Session's turn facts; never wait for network inside the update loop."""

    def __init__(
        self,
        *,
        task_channels: TaskChannelRegistry,
        logger: logging.Logger,
        usage_timeout_seconds: float = DEFAULT_USAGE_TIMEOUT_SECONDS,
        fork_timeout_seconds: float = 120.0,
        fork_max_steps: int = 8,
        pending_limit: int = DEFAULT_PENDING_LIMIT,
        usage_batch_size: int = USAGE_BATCH_SIZE,
    ) -> None:
        if not 1 <= usage_batch_size <= USAGE_BATCH_SIZE:
            raise ValueError("usage_batch_size must be between 1 and 100")
        if pending_limit < 0:
            raise ValueError("pending_limit cannot be negative")
        self._channels = task_channels
        self.logger = logger
        self._usage_timeout = usage_timeout_seconds
        self._fork_timeout = fork_timeout_seconds
        self._fork_max_steps = fork_max_steps
        self._pending_limit = pending_limit
        self._batch_size = usage_batch_size
        self._turns: dict[str, _Turn] = {}
        self._feedback: dict[str, asyncio.Task[None]] = {}
        self._queue: deque[_Job] = deque()
        self._consumer: asyncio.Task[None] | None = None
        self._closing = False
        self._memory: IcarusMemPlugin | None = None
        self._create_llm: Callable[[str], BaseLLM] | None = None
        self._tool_policy: Callable[[str], ToolExecutionPolicy] | None = None
        self._tool_registry: ToolRegistry | None = None
        self._result_store: ToolResultStore | None = None

    @property
    def pending_extractions(self) -> int:
        return len(self._queue)

    def bind(
        self,
        *,
        memory: IcarusMemPlugin,
        create_llm: Callable[[str], BaseLLM],
        tool_policy: Callable[[str], ToolExecutionPolicy],
        tool_registry: "ToolRegistry | None" = None,
        result_store: "ToolResultStore | None" = None,
    ) -> None:
        self._memory = memory
        self._create_llm = create_llm
        self._tool_policy = tool_policy
        self._tool_registry = tool_registry
        self._result_store = result_store

    # ---- 运行侧回调：只登记事实，不做 I/O ----

    def begin_turn(
        self, *, task_id: str, input_event_id: str, prompt: str, channel_id: UUID,
    ) -> None:
        if self._closing or task_id in self._turns:
            return
        self._turns[task_id] = _Turn(
            task_id=task_id, input_event_id=input_event_id,
            prompt=prompt, channel_id=channel_id,
        )

    def record_delivery(
        self, *, task_id: str, event_id: str, channel_id: UUID,
        content: str, memory_ids: tuple[str, ...],
    ) -> None:
        state = self._turns.get(task_id)
        if state is None:
            return
        ids = tuple(value for value in (map(_canonical_id, memory_ids)) if value is not None)
        if not ids:
            return
        for value in ids:
            state.scopes[value] = channel_id
        state.deliveries.append(_Delivery(key=event_id, kind="context", ids=ids, content=content))

    def record_tool_scope(
        self, *, task_id: str, channel_id: UUID, memory_ids: tuple[str, ...],
    ) -> None:
        state = self._turns.get(task_id)
        if state is None:
            return
        for value in memory_ids:
            canonical = _canonical_id(value)
            if canonical is not None:
                state.scopes[canonical] = channel_id

    def on_tool_completed(
        self,
        task_id: str,
        tool_call: ToolCall,
        target: ToolCall,
        result: ToolExecutionResult,
    ) -> None:
        state = self._turns.get(task_id)
        if state is None:
            return
        if result.success and target.name not in _NON_EVIDENCE_TOOLS:
            state.evidence_call_ids.add(tool_call.id)
        if not result.success or target.name not in _MEMORY_READ_TOOLS:
            return
        raw = result.metadata.get("delivered_memory_ids")
        if not isinstance(raw, list):
            return
        ids = tuple(value for value in (map(_canonical_id, raw)) if value is not None)
        if ids:
            state.deliveries.append(_Delivery(key=tool_call.id, kind="tool", ids=ids))

    def on_run_completed(
        self,
        task_id: str,
        *,
        run_id: str | None,
        model_role: str,
        message: Message,
        task_message_start: int | None,
    ) -> None:
        state = self._turns.get(task_id)
        if state is None:
            return
        if state.run_id is not None and run_id != state.run_id:
            return
        state.run_id = run_id
        state.answer = deepcopy(message)
        state.model_role = model_role
        state.task_start = task_message_start
        channel = self._channels.get(task_id)
        if channel is None:
            return
        corrections = [
            (record.event_id, record.content)
            for batch in channel.applied_batches
            for record in batch.records
            if record.kind == "user_correction" and record.content.strip()
        ]
        state.corrections = tuple(corrections)

    def observe_request(
        self,
        messages: list[Message],
        tools: list[ToolDefinition] | None,
    ) -> None:
        context = get_hook_context()
        task_id = context.data.get("task_id") if context is not None else None
        # 没有可信的任务与运行标识时跳过，不套用最近任务。
        if context is None or context.run_id is None or not isinstance(task_id, str):
            return
        state = self._turns.get(task_id)
        if state is None:
            return
        if state.run_id is not None and state.run_id != context.run_id:
            return
        state.run_id = context.run_id
        state.messages = tuple(deepcopy(messages))
        state.tools = tuple(deepcopy(tools or []))
        if state.observed_start is None:
            # The first request always ends with this turn's user message.
            # If it cannot be located, prefer under-counting over matching history.
            state.observed_start = next(
                (index for index in range(len(messages) - 1, -1, -1)
                 if messages[index].role == "user"),
                len(messages),
            )
        state.confirmed = self._confirmed(state)

    # ---- 终态移交与后台调度 ----

    def finish(self, task_id: str, run_id: str | None, status: str) -> None:
        state = self._turns.pop(task_id, None)
        if state is None or state.run_id != run_id or self._closing:
            return
        feedback = self._start_feedback(state)
        ready = status == "completed" and self._snapshot_ready(state)
        self.logger.info(
            "Memory turn finished: task=%s status=%s confirmed=%d snapshot=%s",
            task_id, status, len(state.confirmed), ready,
        )
        if not ready:
            return
        if len(self._queue) >= self._pending_limit:
            self.logger.info("Memory extraction skipped: reason=queue_full")
            return
        self._queue.append(_Job(
            snapshot=self._snapshot(state),
            feedback=feedback,
        ))
        self._ensure_consumer()

    def abandon(self, task_id: str) -> None:
        self._turns.pop(task_id, None)

    async def shutdown(self) -> None:
        self._closing = True
        tasks = [task for task in self._feedback.values() if not task.done()]
        if self._consumer is not None and not self._consumer.done():
            tasks.append(self._consumer)
        for task in tasks:
            task.cancel()
        if tasks:
            await asyncio.gather(*tasks, return_exceptions=True)
        self._feedback.clear()
        self._queue.clear()
        self._turns.clear()
        self._consumer = None

    def _start_feedback(self, state: _Turn) -> asyncio.Task[None]:
        task = asyncio.create_task(
            self._report_usage(state.task_id, state.confirmed, state.channel_id),
            name=f"memory-usage:{state.task_id}",
        )
        self._feedback[state.task_id] = task

        def done(completed: asyncio.Task[None], task_id: str = state.task_id) -> None:
            if self._feedback.get(task_id) is completed:
                self._feedback.pop(task_id, None)
            if completed.cancelled():
                return
            error = completed.exception()
            if error is not None:
                self.logger.debug(
                    "Memory usage feedback failed: %s", type(error).__name__,
                )

        task.add_done_callback(done)
        return task

    async def _report_usage(
        self, task_id: str, ids: tuple[str, ...], channel_id: UUID,
    ) -> None:
        if not ids or self._memory is None:
            return
        for index in range(0, len(ids), self._batch_size):
            batch = ids[index:index + self._batch_size]
            outcome = await self._memory.report_usage(
                batch, channel_id=channel_id, timeout_seconds=self._usage_timeout,
            )
            self.logger.info(
                "Memory usage feedback: task=%s batch=%d size=%d outcome=%s",
                task_id, index // self._batch_size, len(batch), outcome,
            )
            if outcome in {"unbound", "channel_changed"}:
                return

    def _ensure_consumer(self) -> None:
        if self._closing or (self._consumer is not None and not self._consumer.done()):
            return
        self._consumer = asyncio.create_task(
            self._consume_extractions(), name="memory-extraction-queue",
        )

    async def _consume_extractions(self) -> None:
        try:
            while self._queue and not self._closing:
                job = self._queue[0]
                try:
                    await job.feedback
                except asyncio.CancelledError:
                    raise
                except Exception:
                    self.logger.debug("Memory usage feedback failed", exc_info=True)
                if self._closing:
                    return
                try:
                    await self._extract(job.snapshot)
                except asyncio.CancelledError:
                    raise
                except Exception:
                    self.logger.debug("Memory extraction failed", exc_info=True)
                finally:
                    if self._queue and self._queue[0] is job:
                        self._queue.popleft()
        finally:
            self._consumer = None

    async def _extract(self, snapshot: MemorySnapshot) -> None:
        if (
            self._memory is None
            or self._create_llm is None
            or self._tool_policy is None
            or self._tool_registry is None
        ):
            return
        state = await self._memory.check_channel(
            snapshot.channel_id, timeout_seconds=self._usage_timeout,
        )
        if state != "ok":
            self.logger.info("Memory extraction skipped: reason=%s", state)
            return
        outcome = await run_extraction(
            snapshot,
            ExtractionDependencies(
                memory=self._memory,
                create_llm=self._create_llm,
                tool_policy=self._tool_policy,
                tool_registry=self._tool_registry,
                result_store=self._result_store,
                max_steps=self._fork_max_steps,
                timeout_seconds=self._fork_timeout,
            ),
            logger=self.logger,
        )
        self.logger.info("Memory extraction finished: outcome=%s", outcome)

    # ---- 交付核对 ----

    def _snapshot_ready(self, state: _Turn) -> bool:
        return bool(
            state.messages
            and state.tools is not None
            and state.answer is not None
            and state.model_role is not None
            and state.task_start is not None
            and 0 <= state.task_start < len(state.messages)
        )

    def _snapshot(self, state: _Turn) -> MemorySnapshot:
        assert (
            state.messages is not None
            and state.tools is not None
            and state.answer is not None
            and state.model_role is not None
            and state.task_start is not None
        )
        messages = state.messages
        start = state.task_start
        evidence = tuple(
            message
            for message in messages[start:]
            if message.role == "tool" and message.tool_call_id in state.evidence_call_ids
        )
        return MemorySnapshot(
            channel_id=state.channel_id,
            task_id=state.task_id,
            run_id=state.run_id,
            model_role=state.model_role,
            messages=messages,
            tools=state.tools,
            answer=state.answer,
            task_start=start,
            prompt=state.prompt,
            input_event_id=state.input_event_id,
            corrections=state.corrections,
            evidence_messages=evidence,
        )

    def _confirmed(self, state: _Turn) -> tuple[str, ...]:
        messages = state.messages or ()
        start = state.observed_start if state.observed_start is not None else len(messages)
        # Never match a reused call ID or an old block from earlier turns.
        current = messages[start:]
        # A later request may omit a memory the model already received this turn.
        confirmed = dict.fromkeys(state.confirmed)
        for delivery in state.deliveries:
            if delivery.kind == "context":
                visible = _context_visible(current, delivery.content, delivery.ids)
            else:
                visible = _tool_visible(current, delivery.key, delivery.ids)
            for value in delivery.ids:
                if value not in visible or state.scopes.get(value) is None:
                    continue
                confirmed[value] = None
        return tuple(confirmed)


def _memory_block_refs(messages: tuple[Message, ...]) -> set[str]:
    refs: set[str] = set()
    for message in messages:
        if message.role != "user":
            continue
        body = _text(message)
        for block in body.split("<memory_context>")[1:]:
            payload = block.split("</memory_context>")[0].strip()
            line = payload.splitlines()[-1] if payload else ""
            try:
                data = json.loads(line)
            except ValueError:
                continue
            items = data.get("items") if isinstance(data, dict) else None
            if not isinstance(items, list):
                continue
            for item in items:
                if not isinstance(item, dict):
                    continue
                value = _canonical_id(str(item.get("ref", "")).partition(":")[2])
                if value is not None:
                    refs.add(value)
    return refs


def _context_visible(
    messages: tuple[Message, ...], content: str, ids: tuple[str, ...],
) -> set[str]:
    if not content:
        return set()
    for message in messages:
        if message.role == "user" and content in _text(message):
            return set(ids)
    refs = _memory_block_refs(messages)
    return {value for value in ids if value in refs}


def _tool_visible(
    messages: tuple[Message, ...], call_id: str, ids: tuple[str, ...],
) -> set[str]:
    for message in messages:
        if message.role != "tool" or message.tool_call_id != call_id or not message.content:
            continue
        part = message.content[0]
        if not isinstance(part, TextPart):
            continue
        try:
            data = json.loads(part.text)
        except ValueError:
            continue
        if not isinstance(data, dict) or data.get("success") is not True:
            continue
        return set(ids) & _output_refs(data.get("output"))
    return set()


def _output_refs(value: object) -> set[str]:
    refs: set[str] = set()
    stack = [value]
    while stack:
        item = stack.pop()
        if isinstance(item, dict):
            ref = item.get("ref")
            if isinstance(ref, str):
                canonical = _canonical_id(ref.partition(":")[2])
                if canonical is not None:
                    refs.add(canonical)
            stack.extend(item.values())
        elif isinstance(item, list):
            stack.extend(item)
    return refs
