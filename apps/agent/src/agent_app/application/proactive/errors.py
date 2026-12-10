"""Errors exposed to callers of proactive orchestration."""


class ApprovalNotFoundError(LookupError):
    pass


class ApprovalAlreadyResolvedError(ValueError):
    pass


class IcarusMemError(RuntimeError):
    def __init__(
        self, code: int, message: str, *, outcome: str | None = None, ids: tuple[str, ...] = (),
    ) -> None:
        super().__init__(f"icarus-mem {code}: {message}")
        self.code = code
        self.outcome = outcome
        self.ids = ids
