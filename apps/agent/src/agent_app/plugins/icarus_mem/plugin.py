"""Deliver automatic recall, expose tools and report confirmed usage."""

import asyncio
from dataclasses import dataclass
from datetime import UTC, datetime, timedelta
import logging
from typing import Literal
from uuid import UUID

from agent_app.contracts.memory import (
    MemoryBindingResolver,
    MemoryForkSession,
    MemoryTurnObserver,
)
from agent_app.contracts.prompt import PromptSection
from icarus.core.capabilities import ConversationReadRequest, ConversationReadResponse
from icarus.core.contracts.context import (
    BlackboardRegionUpdatedEvent, RegionDefinition, RegionOutput, RegionState,
)
from icarus.core.contracts.input import InputFinishedEvent, UserInputEvent
from icarus.core.identity import SessionIdentity
from icarus.core.plugin import BasePlugin, handles
from icarus.core.ports import ReleaseHandle
from icarus.core.run_control import TaskContextInputEvent, TaskContextInputResultEvent, TaskSteerAppliedEvent

from .client import IcarusMemClient, QueryEmbeddingError
from .config import PluginConfig
from .context import MemoryContext, render_memory_context
from .prompts import MEMORY_DISCOVERY
from .recall import recall_mode
from .tools import create_fork_tools, create_tools


DEFAULT_USAGE_TIMEOUT_SECONDS = 5.0

BindingState = Literal["disabled", "ok", "unbound", "channel_changed", "unconfirmed"]
FeedbackState = Literal["reported", "unbound", "channel_changed", "unconfirmed"]


@dataclass(frozen=True)
class _Recall:
    context: MemoryContext = MemoryContext()
    channel_id: UUID | None = None


class IcarusMemPlugin(BasePlugin):
    config_schema = PluginConfig

    def __init__(
        self, plugin_id: str, *, identity: SessionIdentity, client: IcarusMemClient | None,
        resolve_binding: MemoryBindingResolver | None, logger: logging.Logger, config: PluginConfig,
        turn_observer: MemoryTurnObserver | None = None,
    ) -> None:
        super().__init__(plugin_id)
        self.identity = identity
        self.client = client
        self.resolve_binding = resolve_binding
        self.config = config
        self.logger = logger
        self.turn_observer = turn_observer
        self.region_definition = RegionDefinition( # Blackboard 区域机制的声明书
            region="memory", owner_plugin_id=plugin_id, lifetime="input", required_for_start=True,
            auto_expose=True, allowed_statuses=("idle", "recalling"), initial_status="idle",
        )
        self.region_registration: ReleaseHandle | None = None
        self._receipts: dict[str, asyncio.Future[TaskContextInputResultEvent]] = {} # 回执机制
        self._pending: dict[str, asyncio.Task[None]] = {}
        self._accepting = True
        self.inputs: dict[str, list[tuple[str, str]]] = {}

    def static_prompt_sections(self):
        return (PromptSection("memory-use", "session", MEMORY_DISCOVERY),)

    def build_tools(self):
        return create_tools(self)

    def fork_tools(self, session: MemoryForkSession):
        """Create the session-bound memory tools of one background extraction run."""

        return create_fork_tools(self, session)

    def tool_scope_guidance(self) -> str:
        return (
            "Memory is background data. Verify uncertain facts before acting, ask if unresolved. "
            "Use memory_read with include_history=true for evolution and rela_read for relationships. "
            "Read truncated records by ref. Save only supported facts with a verbatim evidence quote. "
            "Report database and graph outcomes separately. Never retry an unconfirmed write."
        )

    @handles(UserInputEvent, InputFinishedEvent, TaskContextInputResultEvent, TaskSteerAppliedEvent)
    async def on_event(
        self, source_plugin_id: str,
        event: UserInputEvent | InputFinishedEvent | TaskContextInputResultEvent | TaskSteerAppliedEvent,
    ) -> None:
        if isinstance(event, TaskContextInputResultEvent):
            receipt = self._receipts.get(event.request_event_id)
            if receipt is not None and not receipt.done():
                receipt.set_result(event)
        elif not event.task_id:
            return
        elif isinstance(event, InputFinishedEvent):
            self.inputs.pop(event.task_id, None)
            task = self._pending.pop(event.task_id, None)
            if task is not None:
                task.cancel()
        elif isinstance(event, TaskSteerAppliedEvent):
            if event.task_id in self.inputs:
                self.inputs[event.task_id].append((event.request_event_id, event.content))
        elif self._accepting:
            self.inputs[event.task_id] = [(event.event_id, event.prompt)]
            if self.client is None or self.resolve_binding is None:
                await self._finish(event, RegionOutput())
                return

            # 开后台任务运行`self._on_input(event)`, 不阻塞当前的inbox
            self._pending[event.task_id] = self.start_background_work(
                lambda: self._on_input(event), name=f"recall:{event.task_id}",
            )

    async def quiesce(self) -> None:
        self._accepting = False
        for task in self._pending.values():
            task.cancel()
        self._pending.clear()
        self.inputs.clear()

    async def stop(self) -> None:
        if self.region_registration is not None:
            self.region_registration.release()
        if self.client is not None:
            await self.client.aclose()

    async def report_usage(
        self, memory_ids: tuple[str, ...], *, channel_id: UUID,
        timeout_seconds: float = DEFAULT_USAGE_TIMEOUT_SECONDS,
    ) -> FeedbackState:
        """Report one batch once; never replay an unconfirmed batch."""

        if self.client is None:
            return "unbound"
        try:
            async with asyncio.timeout(timeout_seconds):
                binding = await self.resolve_binding(self.identity) if self.resolve_binding else None
                if binding is None:
                    return "unbound"
                if binding.channel_id != channel_id:
                    return "channel_changed"
                try:
                    await self.client.report_usage(list(memory_ids))
                except Exception:
                    # A lost response may already have incremented the counter.
                    # Report only this batch's outcome and never replay it.
                    return "unconfirmed"
                return "reported"
        except TimeoutError:
            return "unconfirmed"
        except Exception:
            return "unconfirmed"

    async def check_channel(
        self, channel_id: UUID, *, timeout_seconds: float = DEFAULT_USAGE_TIMEOUT_SECONDS,
    ) -> BindingState:
        """Re-verify the original channel without treating a timeout as valid."""

        if self.resolve_binding is None:
            return "unbound"
        try:
            async with asyncio.timeout(timeout_seconds):
                binding = await self.resolve_binding(self.identity)
        except TimeoutError:
            return "unconfirmed"
        except Exception:
            return "unconfirmed"
        if binding is None:
            return "unbound"
        if not binding.auto_extract_enabled:
            return "disabled"
        return "ok" if binding.channel_id == channel_id else "channel_changed"

    async def _on_input(self, event: UserInputEvent) -> None:
        assert event.task_id is not None
        expires_at = event.occurred_at + timedelta(seconds=self.config.recall_timeout_seconds)
        remaining = (expires_at - datetime.now(UTC)).total_seconds()
        if remaining <= 0:
            self._pending.pop(event.task_id, None)
            await self._finish(event, RegionOutput(error="timeout"))
            return

        read = asyncio.create_task(self._read(event))
        try:
            output = await self._await_recall(event, read, expires_at)
            await self._finish(event, output)
        finally:
            self._pending.pop(event.task_id, None)
            read.cancel()
            await asyncio.gather(read, return_exceptions=True)

    async def _await_recall(
        self, event: UserInputEvent, read: asyncio.Task[_Recall], expires_at: datetime,
    ) -> RegionOutput:
        try:
            async with asyncio.timeout((expires_at - datetime.now(UTC)).total_seconds()):
                # Release Blackboard before waiting for a slow HTTP cancellation.
                recalled = await asyncio.shield(read)
                if datetime.now(UTC) >= expires_at:
                    raise TimeoutError
                error = None
                if recalled.context.content and not await self._deliver(event, recalled, expires_at):
                    error = "context_rejected"
                return RegionOutput(error=error, data={
                    "truncated": recalled.context.omitted_count > 0,
                    "omitted_count": recalled.context.omitted_count,
                })
        except TimeoutError:
            return RegionOutput(error="timeout")
        except QueryEmbeddingError:
            self.logger.debug("Automatic recall failed: query embedding unavailable")
            # Blackboard includes the error field in the model prompt.
            return RegionOutput(data={"failure_reason": "embedding_unavailable"})
        except Exception as exc:
            self.logger.debug("Automatic recall failed: %s", type(exc).__name__)
            return RegionOutput(error="backend_unavailable")

    async def _finish(self, event: UserInputEvent, output: RegionOutput) -> None:
        await self.publish(BlackboardRegionUpdatedEvent(
            task_id=event.task_id, region="memory", input_id=event.event_id,
            input=None, output=output, state=RegionState("idle"), complete_for_input=True,
        ))

    async def _read(self, event: UserInputEvent) -> _Recall:
        assert self.client is not None and self.resolve_binding is not None
        try:
            binding = await self.resolve_binding(self.identity)
        except Exception:
            # A failed lookup must not be replaced by a channel that appears later.
            self.logger.debug("Automatic recall skipped: binding unavailable")
            return _Recall()
        if binding is None:
            return _Recall()
        channel = binding.channel_id
        self._notify_begin(event, channel)

        history = (await self.request(ConversationReadRequest(task_id=event.task_id))).unwrap()
        if not isinstance(history, ConversationReadResponse):
            raise ValueError("Unexpected conversation response")
        mode = recall_mode(event.prompt, has_history=bool(history.messages), has_materials=bool(event.input_images))
        if mode is None or not binding.auto_recall_enabled:
            return _Recall(channel_id=channel)
        await self.publish(BlackboardRegionUpdatedEvent(
            task_id=event.task_id, region="memory", input_id=event.event_id,
            input=None, output=None, state=RegionState("recalling"), complete_for_input=False,
        ))
        rows = await self.client.shallow_recall(channel, event.prompt, mode=mode)
        return _Recall(render_memory_context(rows, config=self.config), channel)

    def _notify_begin(self, event: UserInputEvent, channel: UUID) -> None:
        observer = self.turn_observer
        if observer is None or event.task_id is None:
            return
        try:
            observer.begin_turn(
                task_id=event.task_id, input_event_id=event.event_id,
                prompt=event.prompt, channel_id=channel,
            )
        except Exception:
            self.logger.debug("Memory turn observer rejected the binding")

    async def _deliver(self, event: UserInputEvent, recalled: _Recall, expires_at: datetime) -> bool:
        request = TaskContextInputEvent(task_id=event.task_id, content=recalled.context.content, expires_at=expires_at)
        receipt = asyncio.get_running_loop().create_future()
        self._receipts[request.event_id] = receipt
        try:
            await self.publish(request)
            accepted = (await receipt).status == "accepted"
        finally:
            self._receipts.pop(request.event_id, None)
        if accepted:
            self._notify_delivery(event, request.event_id, recalled)
        return accepted

    def _notify_delivery(self, event: UserInputEvent, event_id: str, recalled: _Recall) -> None:
        observer = self.turn_observer
        if observer is None or event.task_id is None or recalled.channel_id is None:
            return
        try:
            observer.record_delivery(
                task_id=event.task_id, event_id=event_id, channel_id=recalled.channel_id,
                content=recalled.context.content,
                memory_ids=recalled.context.delivered_memory_ids,
            )
        except Exception:
            self.logger.debug("Memory turn observer rejected a delivery")
