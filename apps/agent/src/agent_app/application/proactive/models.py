"""Values exchanged by the proactive event and team coordination ports."""

from dataclasses import dataclass, field
from datetime import datetime
from typing import Literal

from icarus.core.resource_ref import ResourceRef


EventKind = Literal["observation", "chat"]
EventPriority = Literal["urgent", "normal"]
OutcomeType = Literal["ignored", "silent_noted", "replied", "needs_user", "failed"]
EventResultStatus = Literal["completed", "waiting_approval", "blocked", "in_progress"]
ApprovalDecision = Literal["allow", "deny"]
RecallMode = Literal["bootstrap", "turn"]
TaskBoardStatus = Literal[
    "pending", "blocked", "running", "waiting_approval", "completed", "failed", "cancelled"
]
RunStatus = Literal["pending", "blocked", "running", "waiting_approval", "completed"]
CallbackStatus = Literal["pending", "delivered", "failed"]
DEFAULT_ALLOWED_ACTIONS = frozenset({"read", "reason", "silent_note"})


def _require_identifiers(**values: str) -> None:
    for name, value in values.items():
        if not isinstance(value, str) or not value.strip():
            raise ValueError(f"{name} cannot be empty")


@dataclass(frozen=True)
class IncomingEvent:
    event_id: str
    source: str
    priority: EventPriority
    content: str
    sender: str
    workspace_path: str
    channel_id: str | None = None
    session_id: str | None = None
    allowed_actions: frozenset[str] = DEFAULT_ALLOWED_ACTIONS
    metadata: dict[str, str] = field(default_factory=dict)
    occurred_at: datetime | None = None
    user_id: str | None = None
    kind: EventKind = "observation"
    submission_id: str | None = None
    resources: tuple[ResourceRef, ...] = ()
    request_options: dict[str, object] = field(default_factory=dict)

    def __post_init__(self) -> None:
        _require_identifiers(
            event_id=self.event_id, source=self.source, sender=self.sender,
            workspace_path=self.workspace_path,
        )
        if self.priority not in ("urgent", "normal"):
            raise ValueError("invalid event priority")
        if self.kind == "chat":
            _require_identifiers(session_id=self.session_id or "", submission_id=self.submission_id or "")
            if self.channel_id is not None or not (self.content.strip() or self.resources):
                raise ValueError("Chat requires user input and cannot specify a Channel")
        elif self.kind != "observation":
            raise ValueError("invalid event kind")
        if self.user_id is not None:
            _require_identifiers(user_id=self.user_id)


@dataclass(frozen=True)
class ApprovalReply:
    request_id: str
    decision: ApprovalDecision
    note: str | None = None
    decided_at: datetime | None = None

    def __post_init__(self) -> None:
        _require_identifiers(request_id=self.request_id)
        if self.decision not in ("allow", "deny"):
            raise ValueError("invalid approval decision")


@dataclass(frozen=True)
class ApprovalRequest:
    request_id: str
    event_id: str
    channel_id: str | None
    action: str
    summary: str
    draft_reply: str | None = None

    def __post_init__(self) -> None:
        _require_identifiers(request_id=self.request_id, event_id=self.event_id)


@dataclass(frozen=True)
class EventResult:
    event_id: str
    channel_id: str | None
    outcome: OutcomeType | None
    summary: str
    draft_reply: str | None = None
    approval_request: ApprovalRequest | None = None
    error: str | None = None
    session_id: str | None = None
    task_id: str | None = None
    status: EventResultStatus = "completed"

    def __post_init__(self) -> None:
        _require_identifiers(event_id=self.event_id)
        if self.status in ("completed", "waiting_approval"):
            if self.outcome not in ("ignored", "silent_noted", "replied", "needs_user", "failed"):
                raise ValueError(f"{self.status} results require a valid outcome")
        elif self.status in ("blocked", "in_progress"):
            if self.outcome is not None:
                raise ValueError(f"{self.status} results cannot have an outcome")
        else:
            raise ValueError("invalid event result status")


@dataclass(frozen=True)
class RouteDecision:
    action: Literal["ignore", "existing_channel", "new_channel"]
    channel_id: str | None = None
    new_channel_name: str | None = None
    new_channel_description: str = ""
    dispatch: Literal["new_session", "steer_session", "blocked_task"] = "new_session"
    target_session_id: str | None = None
    task_title: str = ""
    blocked_by: tuple[str, ...] = ()
    reason: str = ""


@dataclass(frozen=True)
class MemoryConclusion:
    content: str
    target_memory_id: str | None = None
    expected_content: str | None = None
    kind: Literal["event", "rule"] | None = None


@dataclass(frozen=True)
class ExtractedOutcome:
    outcome: OutcomeType
    summary: str
    draft_reply: str | None = None
    required_action: str | None = None
    conclusions: tuple[MemoryConclusion, ...] = ()
    error: str | None = None


@dataclass(frozen=True)
class ChannelInfo:
    channel_id: str
    name: str
    description: str = ""
    status: str = "active"


@dataclass(frozen=True)
class MemorySnippet:
    memory_id: str
    content: str
    kind: str | None = None
    channel_id: str | None = None


@dataclass(frozen=True)
class MemoryWriteResult:
    status: Literal["created", "updated", "unchanged", "conflict", "unknown", "failed"]
    current_content: str | None = None
    conflict_reason: str | None = None
    ids: tuple[str, ...] = ()


@dataclass(frozen=True)
class ActiveRunRecord:
    event_id: str
    source: str
    priority: EventPriority
    workspace_path: str
    channel_id: str | None
    session_id: str | None
    task_id: str | None
    sender: str
    allowed_actions: frozenset[str]
    status: RunStatus
    outcome: OutcomeType | None
    result: EventResult | None
    approval_request_id: str | None
    approval_request: ApprovalRequest | None
    created_at: datetime
    updated_at: datetime
    user_id: str | None = None
    kind: EventKind = "observation"


@dataclass(frozen=True)
class ChannelTaskRecord:
    """The board task ID is the event ID. The SessionApi task ID is on the run."""

    task_id: str
    channel_id: str | None
    event_id: str
    title: str
    owner_session_id: str | None
    status: TaskBoardStatus
    blocked_by: tuple[str, ...]
    event: IncomingEvent
    summary: str | None
    error: str | None
    created_at: datetime
    updated_at: datetime


@dataclass(frozen=True)
class InboxMessage:
    id: int
    channel_id: str
    from_session_id: str
    to_session_id: str
    content: str
    delivered_at: datetime | None
    created_at: datetime


@dataclass(frozen=True)
class PendingCallbackRecord:
    id: int
    event_id: str
    payload: EventResult
    status: CallbackStatus
    attempts: int
    next_retry_at: datetime
    last_error: str | None
    created_at: datetime
    updated_at: datetime
