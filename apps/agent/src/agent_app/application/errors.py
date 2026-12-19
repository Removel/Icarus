"""Application failures exported through the stable facade."""

class SubmissionConflictError(ValueError):
    pass

class AgentRuntimeStoppingError(RuntimeError):
    pass

class SessionChannelError(ValueError):
    """Safe to display to a caller attempting to change a session topic."""


class SessionNotFoundError(KeyError):
    pass

class SessionAlreadyExistsError(ValueError):
    pass

class ConversationHistoryCorruptError(RuntimeError):
    pass
