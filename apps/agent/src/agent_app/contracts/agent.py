"""Application-owned notifications of facts observed during a main Agent run."""

from typing import Protocol

from icarus.core.models.messages import Message, ToolCall
from icarus.core.tools.types import ToolExecutionResult


class AgentRunObserver(Protocol):
    """主 Agent 执行中的通用事实通知；实现必须同步返回，不等待网络。"""

    def on_tool_completed(
        self,
        task_id: str,
        tool_call: ToolCall,
        target: ToolCall,
        result: ToolExecutionResult,
    ) -> None:
        ...

    def on_run_completed(
        self,
        task_id: str,
        *,
        run_id: str | None,
        model_role: str,
        message: Message,
        task_message_start: int | None,
    ) -> None:
        ...
