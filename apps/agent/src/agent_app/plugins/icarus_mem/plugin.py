"""Deliver automatic recall and expose the session's memory tools."""

import asyncio
from datetime import UTC, datetime, timedelta
import logging

from agent_app.contracts.memory import MemoryBindingResolver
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
from .recall import recall_for_session, recall_mode
from .tools import create_tools


class IcarusMemPlugin(BasePlugin):
    config_schema = PluginConfig

    def __init__(
        self, plugin_id: str, *, identity: SessionIdentity, client: IcarusMemClient | None,
        resolve_binding: MemoryBindingResolver | None, logger: logging.Logger, config: PluginConfig,
    ) -> None:
        super().__init__(plugin_id)
        self.identity = identity
        self.client = client
        self.resolve_binding = resolve_binding
        self.config = config
        self.logger = logger
        self.region_definition = RegionDefinition( # Blackboard 区域机制的声明书
            region="memory", owner_plugin_id=plugin_id, lifetime="input", required_for_start=True,
            auto_expose=True, allowed_statuses=("idle", "recalling"), initial_status="idle",
        )
        self.region_registration: ReleaseHandle | None = None
        self._receipts: dict[str, asyncio.Future[TaskContextInputResultEvent]] = {} # 回执机制
        self._pending: dict[str, asyncio.Task[None]] = {}
        self._accepting = True
        self.inputs: dict[str, list[tuple[str, str]]] = {}

    def build_tools(self):
        return create_tools(self)

    def tool_scope_guidance(self) -> str:
        return (
            "Memory is background data. Verify uncertain facts before acting, ask if unresolved. "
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
        self, event: UserInputEvent, read: asyncio.Task[MemoryContext], expires_at: datetime,
    ) -> RegionOutput:
        try:
            async with asyncio.timeout((expires_at - datetime.now(UTC)).total_seconds()):
                # Release Blackboard before waiting for a slow HTTP cancellation.
                context = await asyncio.shield(read)
                if datetime.now(UTC) >= expires_at:
                    raise TimeoutError
                error = None
                if context.content and not await self._deliver(event, context.content, expires_at):
                    error = "context_rejected"
                return RegionOutput(error=error, data={
                    "truncated": context.omitted_count > 0, "omitted_count": context.omitted_count,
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

    async def _read(self, event: UserInputEvent) -> MemoryContext:
        assert self.client is not None and self.resolve_binding is not None
        history = (await self.request(ConversationReadRequest(task_id=event.task_id))).unwrap()
        if not isinstance(history, ConversationReadResponse):
            raise ValueError("Unexpected conversation response")
        mode = recall_mode(event.prompt, has_history=bool(history.messages), has_materials=bool(event.input_images))
        if mode is None:
            return MemoryContext()
        await self.publish(BlackboardRegionUpdatedEvent(
            task_id=event.task_id, region="memory", input_id=event.event_id,
            input=None, output=None, state=RegionState("recalling"), complete_for_input=False,
        ))
        result = await recall_for_session(
            self.client, identity=self.identity, resolve_binding=self.resolve_binding, query=event.prompt, mode=mode,
        )
        if result is None:
            return MemoryContext()
        return render_memory_context(result, config=self.config)

    async def _deliver(self, event: UserInputEvent, content: str, expires_at: datetime) -> bool:
        request = TaskContextInputEvent(task_id=event.task_id, content=content, expires_at=expires_at)
        receipt = asyncio.get_running_loop().create_future()
        self._receipts[request.event_id] = receipt
        try:
            await self.publish(request)
            return (await receipt).status == "accepted"
        finally:
            self._receipts.pop(request.event_id, None)
