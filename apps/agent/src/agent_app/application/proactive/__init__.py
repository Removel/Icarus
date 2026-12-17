"""Agent-side proactive event orchestration and Channel team coordination."""

from .classifier import LlmEventClassifier
from .coordinator import TeamCoordinator
from .errors import ApprovalAlreadyResolvedError, ApprovalNotFoundError, IcarusMemError
from .icarus_mem_adapter import IcarusMemHttpAdapter
from .models import (
    DEFAULT_ALLOWED_ACTIONS, ActiveRunRecord, ApprovalDecision, ApprovalReply, ApprovalRequest,
    CallbackStatus, ChannelInfo, ChannelTaskRecord, EventPriority, EventResult, EventResultStatus, ExtractedOutcome,
    InboxMessage, IncomingEvent, MemoryConclusion, MemorySnippet, MemoryWriteResult, OutcomeType,
    PendingCallbackRecord, RecallMode, RouteDecision, RunStatus, TaskBoardStatus,
)
from .orchestrator import ProactiveOrchestrator
from .ports import (
    BackendStatePort, CallbackSink, DefaultOutcomeExtractor, EventClassifier, MemoryGateway,
    OutcomeExtractor, SessionFacade,
)
from .prompt_format import compose_event_prompt, wrap_event
from .slots import ConcurrencySlots
from .state import CallbackRetryQueue, DispatchState, InMemoryBackendState, SessionInbox

__all__ = [
    "DEFAULT_ALLOWED_ACTIONS", "ActiveRunRecord", "ApprovalAlreadyResolvedError", "ApprovalDecision",
    "ApprovalNotFoundError", "ApprovalReply", "ApprovalRequest", "BackendStatePort",
    "CallbackRetryQueue", "CallbackSink", "CallbackStatus",
    "ChannelInfo", "ChannelTaskRecord", "ConcurrencySlots", "DefaultOutcomeExtractor", "DispatchState",
    "EventClassifier", "EventPriority", "EventResult", "EventResultStatus", "ExtractedOutcome", "IcarusMemError",
    "IcarusMemHttpAdapter", "InMemoryBackendState", "InboxMessage", "IncomingEvent", "LlmEventClassifier", "MemoryConclusion", "MemoryGateway",
    "MemorySnippet", "MemoryWriteResult", "OutcomeExtractor", "OutcomeType", "PendingCallbackRecord",
    "ProactiveOrchestrator", "RecallMode", "RouteDecision", "RunStatus",
    "SessionFacade", "SessionInbox", "TaskBoardStatus", "TeamCoordinator", "compose_event_prompt", "wrap_event",
]
