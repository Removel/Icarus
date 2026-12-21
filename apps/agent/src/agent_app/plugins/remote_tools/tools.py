"""Fixed tool surface for a changing set of registered services."""

from typing import TYPE_CHECKING, Any

from pydantic import BaseModel, ConfigDict, Field, ValidationError

from icarus.core.models.messages import ToolDefinition
from icarus.core.tools import BaseTool, ToolExecutionResult

if TYPE_CHECKING:
    from .plugin import RemoteToolPlugin


class _Discovery(BaseModel):
    model_config = ConfigDict(extra="forbid", strict=True, str_strip_whitespace=True)

    service: str | None = Field(default=None, min_length=1)


class ListTools(_Discovery):
    page: int = Field(default=1, ge=1)
    page_size: int = Field(default=20, ge=1, le=200)


class SearchTools(_Discovery):
    query: str = Field(min_length=1)
    limit: int = Field(default=5, ge=1, le=200)


class ExecuteTool(BaseModel):
    model_config = ConfigDict(extra="forbid", strict=True)

    tool_ref: str = Field(min_length=1)
    arguments: dict[str, Any] = Field(default_factory=dict)


class RemoteTool(BaseTool):
    def __init__(self, plugin: "RemoteToolPlugin", name: str, description: str,
                 model: type[ListTools] | type[SearchTools] | type[ExecuteTool]):
        self.plugin = plugin
        self.model = model
        self._definition = ToolDefinition(name, description, model.model_json_schema())

    @property
    def definition(self) -> ToolDefinition:
        return self._definition

    def invoke(self, arguments, **execution) -> ToolExecutionResult:
        runner = self.plugin._loop_runner
        if runner is None:
            return ToolExecutionResult(False, error="Remote tools require a running session.")
        try:
            return runner.run(lambda: self.ainvoke(arguments, **execution))
        except (RuntimeError, TimeoutError):
            if self.model is not ExecuteTool:
                return ToolExecutionResult(False, error="Remote tool catalog unavailable.")
            return ToolExecutionResult(False, error="Remote tool runtime unavailable; outcome unknown. Do not retry.")

    async def ainvoke(self, arguments, *, tool_call_id=None, timeout_seconds=None, **execution) -> ToolExecutionResult:
        try:
            values = self.model.model_validate(arguments)
        except ValidationError as exc:
            return ToolExecutionResult(False, error="Invalid remote tool arguments: " + exc.errors()[0]["msg"])
        return await self.plugin.run(values, tool_call_id, timeout_seconds)


def create_tools(plugin: "RemoteToolPlugin") -> tuple[BaseTool, ...]:
    return (
        RemoteTool(plugin, "remote_tool_list",
                   "List live remote tools by service. Paginate by tool; service filters by exact name. "
                   "Use remote_tool_search for full schemas.", ListTools),
        RemoteTool(plugin, "remote_tool_search",
                   "Search live remote tools by name, service or description. Returns tool_ref and complete "
                   "parameter schemas. Optionally filter by exact service name.", SearchTools),
        RemoteTool(plugin, "remote_tool_execute",
                   "Run one remote tool using the exact tool_ref from this session and an arguments object "
                   "matching its schema. Do not retry an unknown outcome.", ExecuteTool),
    )
