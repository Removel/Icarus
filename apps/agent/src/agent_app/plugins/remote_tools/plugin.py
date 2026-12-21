"""Session-scoped remote tools backed by Service Manage."""

import asyncio

import httpx

from agent_app.contracts.prompt import PromptSection
from icarus.core.plugin import BasePlugin
from icarus.core.tools import BaseTool, ToolExecutionResult

from .catalog import ToolCatalog, list_page, search
from .client import RemoteToolClient, ServiceError
from .config import PluginConfig
from .prompts import REMOTE_GUIDANCE
from .tools import ExecuteTool, ListTools, SearchTools, create_tools


_STALE = "Remote tool unavailable. Use remote_tool_search to refresh the catalog."
_UNKNOWN = "Remote tool outcome unknown. Do not retry automatically."


class RemoteToolPlugin(BasePlugin):
    config_schema = PluginConfig

    def __init__(self, plugin_id: str, client: RemoteToolClient | None, config: PluginConfig):
        super().__init__(plugin_id)
        self.client = client
        self.catalog = ToolCatalog()
        self.timeout = config.timeout_seconds

    def build_tools(self) -> tuple[BaseTool, ...]:
        return create_tools(self)

    def static_prompt_sections(self):
        if self.client is None:
            return ()
        return (PromptSection("remote-tool-use", "session", REMOTE_GUIDANCE),)

    async def stop(self) -> None:
        self.catalog.routes.clear()
        self.client = None

    async def run(self, args: ListTools | SearchTools | ExecuteTool, call_id: str | None,
                  timeout_seconds: float | None) -> ToolExecutionResult:
        if self.client is None:
            return ToolExecutionResult(False, error="Remote tools are not configured.")
        # Finish before the outer executor deadline so an uncertain result stays explicit.
        timeout = min(self.timeout, timeout_seconds * 0.95) if timeout_seconds is not None else self.timeout
        try:
            async with asyncio.timeout(timeout):
                if isinstance(args, ExecuteTool):
                    target = self.catalog.routes.get(args.tool_ref)
                    if target is None:
                        return ToolExecutionResult(False, error=_STALE)
                    if not call_id:
                        return ToolExecutionResult(False, error="Missing tool call ID.")
                    return await self.client.call_tool(call_id, *target, args.arguments)
                tools = self.catalog.refresh(await self.client.list_tools(), args.service)
                if isinstance(args, ListTools):
                    return ToolExecutionResult(True, list_page(tools, args.page, args.page_size))
                return ToolExecutionResult(True, search(tools, args.query, args.limit))
        except ServiceError as exc:
            if exc.code in (100001, 100002, 100003):
                return ToolExecutionResult(False, error="Invalid arguments. Check the schema with remote_tool_search.")
            if exc.code in (100006, 100007):
                return ToolExecutionResult(False, error="Remote tool request denied.")
            if isinstance(args, ExecuteTool) and exc.code in (300001, 300003):
                self.catalog.routes.pop(args.tool_ref, None)
                return ToolExecutionResult(False, error=_STALE)
        except (httpx.HTTPError, TimeoutError, ValueError):
            # Never include backend response bodies, URLs or credentials in diagnostics.
            pass
        error = _UNKNOWN if isinstance(args, ExecuteTool) else "Remote tool catalog unavailable."
        return ToolExecutionResult(False, error=error)
