"""Deliver automatic recall **before the first model request** of each eligible input."""

import asyncio
from datetime import UTC, datetime, timedelta
import logging

from agent_app.contracts.memory import MemoryBindingResolver
from icarus.core.capabilities import ConversationReadRequest, ConversationReadResponse
from icarus.core.contracts.context import (
    BlackboardRegionUpdatedEvent, RegionDefinition, RegionOutput, RegionState,
)
from icarus.core.contracts.input import UserInputEvent
from icarus.core.identity import SessionIdentity
from icarus.core.plugin import BasePlugin, handles
from icarus.core.ports import ReleaseHandle
from icarus.core.run_control import TaskContextInputEvent, TaskContextInputResultEvent

from .client import IcarusMemClient
from .config import PluginConfig
from .context import render_memory_context
from .recall import recall_for_session, recall_mode


_RECALL_TIMEOUT = timedelta(seconds=5) # 5秒召回等待期


class IcarusMemPlugin(BasePlugin):
    config_schema = PluginConfig

    def __init__(
        self, plugin_id: str, *, identity: SessionIdentity, client: IcarusMemClient | None,
        resolve_binding: MemoryBindingResolver | None, logger: logging.Logger,
    ) -> None:
        super().__init__(plugin_id)
        self.identity = identity
        self.client = client
        self.resolve_binding = resolve_binding
        self.logger = logger
        self.region_definition = RegionDefinition( # Blackboard 区域机制的声明书
            region="memory", owner_plugin_id=plugin_id, lifetime="input", required_for_start=True,
            auto_expose=True, allowed_statuses=("idle", "recalling"), initial_status="idle",
        )
        self.region_registration: ReleaseHandle | None = None
        self._receipts: dict[str, asyncio.Future[TaskContextInputResultEvent]] = {} # 回执机制
        self._accepting = True

    @handles(UserInputEvent, TaskContextInputResultEvent)
    async def on_event(
        self, source_plugin_id: str, event: UserInputEvent | TaskContextInputResultEvent,
    ) -> None:
        if isinstance(event, TaskContextInputResultEvent):
            receipt = self._receipts.get(event.request_event_id)
            if receipt is not None and not receipt.done():
                receipt.set_result(event)
        elif self._accepting: # 开后台任务运行`self._on_input(event)`, 不阻塞当前的inbox
            self.start_background_work(lambda: self._on_input(event), name=f"recall:{event.task_id}")

    async def quiesce(self) -> None:
        self._accepting = False

    async def stop(self) -> None:
        if self.region_registration is not None:
            self.region_registration.release()
        if self.client is not None:
            await self.client.aclose()

    async def _on_input(self, event: UserInputEvent) -> None:
        expires_at = event.occurred_at + _RECALL_TIMEOUT
        remaining = (expires_at - datetime.now(UTC)).total_seconds()
        error = None
        try:
            if remaining <= 0:
                raise TimeoutError
            async with asyncio.timeout(remaining):
                if not await self._recall_and_deliver(event, expires_at):
                    error = "context_rejected"
        except TimeoutError:
            error = "timeout"
        except Exception as exc:
            self.logger.debug("Automatic recall failed: %s", type(exc).__name__)
            error = "backend_unavailable"
        await self.publish(BlackboardRegionUpdatedEvent(
            task_id=event.task_id, region="memory", input_id=event.event_id,
            input=None, output=RegionOutput(error=error), state=RegionState("idle"), complete_for_input=True,
        ))

    async def _recall_and_deliver(self, event: UserInputEvent, expires_at: datetime) -> bool:
        if self.client is None or self.resolve_binding is None:
            return True
        history = (await self.request(ConversationReadRequest(task_id=event.task_id))).unwrap()
        if not isinstance(history, ConversationReadResponse):
            raise ValueError("Unexpected conversation response")
        mode = recall_mode(event.prompt, has_history=bool(history.messages), has_materials=bool(event.input_images))
        if mode is None:
            return True
        await self.publish(BlackboardRegionUpdatedEvent(
            task_id=event.task_id, region="memory", input_id=event.event_id,
            input=None, output=None, state=RegionState("recalling"), complete_for_input=False,
        ))
        rows = await recall_for_session(
            self.client, identity=self.identity, resolve_binding=self.resolve_binding, query=event.prompt, mode=mode,
        )
        content = render_memory_context(rows) if rows else ""
        if not content:
            return True
        request = TaskContextInputEvent(task_id=event.task_id, content=content, expires_at=expires_at)
        receipt = asyncio.get_running_loop().create_future()
        self._receipts[request.event_id] = receipt
        try:
            await self.publish(request)
            return (await receipt).status == "accepted"
        finally:
            self._receipts.pop(request.event_id, None)
