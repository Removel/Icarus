"""Explicit JSON-RPC method adapters for AgentRuntime."""

from __future__ import annotations

from dataclasses import asdict, is_dataclass
from datetime import datetime
import logging
from pathlib import Path
from typing import Any

from uuid import UUID

from pydantic import Field, StrictStr, StrictBool, ValidationError
from agent_app.application.errors import SessionChannelError
from agent_app.config.settings_service import EditableSettings, SettingsConflictError, SettingsService

from agent_app.application import (
    AgentRuntime,
    PromptError,
    AgentRuntimeStoppingError,
    ConversationHistoryCorruptError,
    InvalidResourceError,
    ResourceRef,
    ResourceUnavailableError,
    SessionAlreadyExistsError,
    SessionNotFoundError,
    SubmissionConflictError,
)
from agent_app.transport.protocol.responses import (
    SessionStatusModel, TaskStatusModel, UnloadResultModel, PersonaConsolidationRequestModel,
)
from agent_app.transport.protocol.errors import (
    BUSINESS_ERROR,
    INTERNAL_ERROR,
    INVALID_PARAMS,
    METHOD_NOT_FOUND,
    GatewayRpcError,
)
from agent_app.transport.protocol.models import (
    ResourceRefModel,
    RuntimeUpdateModel,
    StrictModel,
)
from packages.gateway_protocol import (
    DiscardEmptySessionResultModel,
    SessionListModel,
    SessionHistoryModel,
    SessionSummaryModel,
)


class WorkspaceParams(StrictModel):
    workspace_path: str = Field(min_length=1, pattern=r".*\S.*")


class MemoryContextParams(StrictModel):
    workspace_path: str | None = Field(default=None, min_length=1, pattern=r".*\S.*")


class SessionParams(WorkspaceParams):
    session_id: str = Field(min_length=1, pattern=r"^[A-Za-z0-9._-]+$")


class SetChannelParams(SessionParams):
    channel_id: UUID | None


class CreateSessionParams(WorkspaceParams):
    channel_id: UUID | None = None
    instructions: StrictStr | None = None
    load_runtime: bool = True
    session_id: str | None = Field(
        default=None, min_length=1, pattern=r"^[A-Za-z0-9._-]+$"
    )


class RenameSessionParams(SessionParams):
    title: StrictStr = Field(min_length=1, max_length=80, pattern=r".*\S.*")


class UpdateSettingsParams(StrictModel):
    revision: str = Field(min_length=1)
    settings: EditableSettings


class RequestOptions(StrictModel):
    web_search: StrictBool = False
    deep_search: StrictBool = False
    local_time: str = Field(default="", max_length=100)
    time_zone: str = Field(default="", max_length=100)


class SubmitParams(SessionParams):
    prompt: str
    display_text: str | None = None
    submission_id: str = Field(min_length=1, pattern=r".*\S.*")
    resources: tuple[ResourceRefModel, ...] = ()
    request_options: RequestOptions | None = None


class SteerParams(SessionParams):
    task_id: str = Field(min_length=1, pattern=r".*\S.*")
    prompt: str
    display_text: str | None = None
    submission_id: str | None = Field(
        default=None, min_length=1, pattern=r".*\S.*"
    )
    resources: tuple[ResourceRefModel, ...] = ()


class CancelParams(SessionParams):
    task_id: str
    reason: str | None = None


class TaskParams(SessionParams):
    task_id: str


class HistoryParams(SessionParams):
    after_sequence: int = Field(default=0, ge=0)
    limit: int = Field(default=200, ge=1, le=500)


class SubscriptionParams(StrictModel):
    workspace_key: str
    session_id: str


class GatewayMethods:
    def __init__(
        self,
        runtime: AgentRuntime,
        *,
        logger: logging.Logger | None = None,
        settings_service: SettingsService | None = None,
    ) -> None:
        self.runtime = runtime
        self.settings_service = settings_service or SettingsService()
        self.logger = logger or logging.getLogger("icarus.gateway.methods")

    async def dispatch(
        self,
        method: str,
        params: dict[str, Any],
        subscriptions: set[tuple[str, str]],
    ) -> Any:
        handlers = {
            "memory.get_context": self._memory_context,
            "runtime.get_status": self._runtime_status,
            "settings.get": self._settings_get,
            "settings.update": self._settings_update,
            "session.create": self._session_create,
            "session.consolidate_persona": self._session_consolidate_persona,
            "session.list": self._session_list,
            "session.generate_title": self._session_generate_title,
            "session.rename": self._session_rename,
            "session.set_channel": self._session_set_channel,
            "session.discard_empty": self._session_discard_empty,
            "session.delete": self._session_delete,
            "session.get": self._session_get,
            "session.submit": self._session_submit,
            "session.steer": self._session_steer,
            "session.cancel": self._session_cancel,
            "session.unload": self._session_unload,
            "session.get_history": self._session_history,
            "task.get_status": self._task_get,
        }
        if method == "session.subscribe":
            value = self._validate(SubscriptionParams, params)
            subscriptions.add((value.workspace_key, value.session_id))
            return {"subscribed": True}
        if method == "session.unsubscribe":
            value = self._validate(SubscriptionParams, params)
            subscriptions.discard((value.workspace_key, value.session_id))
            return {"subscribed": False}
        handler = handlers.get(method)
        if handler is None:
            raise GatewayRpcError(METHOD_NOT_FOUND, "Method not found")
        try:
            return await handler(params)
        except GatewayRpcError:
            raise
        except PromptError as error:
            raise _business(error.code, str(error)) from None
        except SessionChannelError as error:
            raise _business('session_channel_unavailable', str(error)) from None
        except SessionNotFoundError as error:
            raise _business("session_not_found", "Session is not found") from error
        except SessionAlreadyExistsError as error:
            raise _business("session_exists", "Session already exists") from error
        except SubmissionConflictError as error:
            raise _business("submission_conflict", "Submission ID conflicts with another request") from error
        except AgentRuntimeStoppingError as error:
            raise _business("runtime_stopping", "Runtime is not accepting calls") from error
        except ConversationHistoryCorruptError as error:
            raise _business(
                "history_corrupt", "Session history is corrupt"
            ) from error
        except KeyError as error:
            raise _business("task_status_unavailable", "Task status is unavailable") from error
        except Exception as error:
            cause = error.__cause__
            while cause is not None:
                if isinstance(cause, PromptError):
                    raise _business(cause.code, str(cause)) from None
                cause = cause.__cause__
            self.logger.exception("Gateway method failed: method=%s", method)
            raise GatewayRpcError(INTERNAL_ERROR, "Internal error") from error

    async def _memory_context(self, params):
        value = self._validate(MemoryContextParams, params)
        try:
            return self.runtime.get_memory_context(value.workspace_path)
        except ValueError as error:
            raise GatewayRpcError(INVALID_PARAMS, str(error)) from error

    async def _runtime_status(self, params):
        self._validate(StrictModel, params)
        return {"status": "ready" if self.runtime.is_running else "stopped"}

    async def _settings_get(self, params):
        self._validate(StrictModel, params)
        try:
            return self.settings_service.get()
        except (ValueError, OSError):
            raise _business("settings_unavailable", "无法读取配置，请检查服务端 ICARUS_SETTINGS_PATH。") from None

    async def _settings_update(self, params):
        value = self._validate(UpdateSettingsParams, params)
        try:
            return self.settings_service.update(value.revision, value.settings)
        except SettingsConflictError as error:
            raise _business("settings_conflict", str(error)) from None
        except ValidationError:
            raise GatewayRpcError(INVALID_PARAMS, "配置无效，请检查模型角色、工具超时与输出预算。") from None
        except (ValueError, OSError):
            raise _business("settings_unavailable", "保存配置失败，请检查配置文件及写入权限。") from None

    async def _session_create(self, params):
        value = self._validate(CreateSessionParams, params)
        try:
            self.runtime.validate_session_instructions(value.instructions)
        except PromptError:
            raise GatewayRpcError(INVALID_PARAMS, "Invalid session instructions") from None
        session_id = await self.runtime.create_session(
            value.workspace_path, value.session_id, load_runtime=value.load_runtime,
            instructions=value.instructions,
            channel_id=str(value.channel_id) if value.channel_id is not None else None,
        )
        return SessionStatusModel.model_validate(
            await self.runtime.get_session_status(value.workspace_path, session_id)
        ).model_dump(mode="json")

    async def _session_consolidate_persona(self, params):
        value = self._validate(SessionParams, params)
        result = await self.runtime.request_persona_consolidation(value.workspace_path, value.session_id)
        return PersonaConsolidationRequestModel.model_validate(result).model_dump(mode="json")

    async def _session_list(self, params):
        value = self._validate(WorkspaceParams, params)
        result = SessionListModel(
            sessions=tuple(
                SessionSummaryModel.from_domain(item)
                for item in await self.runtime.list_session_summaries(
                    value.workspace_path
                )
            )
        )
        return result.model_dump(mode="json")

    async def _session_generate_title(self, params):
        value = self._validate(SessionParams, params)
        return {"title": await self.runtime.generate_session_title(
            value.workspace_path, value.session_id
        )}

    async def _session_set_channel(self, params):
        value = self._validate(SetChannelParams, params)
        channel_id = str(value.channel_id) if value.channel_id is not None else None
        await self.runtime.set_session_channel(value.workspace_path, value.session_id, channel_id)
        return {'channel_id': channel_id}

    async def _session_rename(self, params):
        value = self._validate(RenameSessionParams, params)
        return {"title": await self.runtime.rename_session(
            value.workspace_path, value.session_id, value.title
        )}

    async def _session_discard_empty(self, params):
        value = self._validate(SessionParams, params)
        result = await self.runtime.discard_empty_session(
            value.workspace_path, value.session_id
        )
        return DiscardEmptySessionResultModel.from_domain(result).model_dump(
            mode="json"
        )

    async def _session_get(self, params):
        value = self._validate(SessionParams, params)
        return SessionStatusModel.model_validate(
            await self.runtime.get_session_status(value.workspace_path, value.session_id)
        ).model_dump(mode="json")

    async def _session_delete(self, params):
        value = self._validate(SessionParams, params)
        result = await self.runtime.delete_session(value.workspace_path, value.session_id)
        return DiscardEmptySessionResultModel.from_domain(result).model_dump(mode="json")

    async def _session_submit(self, params):
        value = self._validate(SubmitParams, params)
        try:
            resources = tuple(
                ResourceRef(item.resource_id, item.media_type)
                for item in value.resources
            )
            accepted = await self.runtime.submit(
                value.workspace_path,
                value.session_id,
                value.prompt,
                submission_id=value.submission_id,
                resources=resources,
                display_text=value.display_text,
                **({"request_options": value.request_options.model_dump(exclude_unset=True)} if value.request_options else {}),
            )
        except ResourceUnavailableError as error:
            raise _business(
                "resource_unavailable", "Resource is unavailable"
            ) from error
        except InvalidResourceError as error:
            raise _business("invalid_resource", "Resource is invalid") from error
        return _wire(accepted)

    async def _session_cancel(self, params):
        value = self._validate(CancelParams, params)
        return _wire(
            await self.runtime.cancel_task(
                value.workspace_path,
                value.session_id,
                value.task_id,
                value.reason,
            )
        )

    async def _session_steer(self, params):
        value = self._validate(SteerParams, params)
        try:
            resources = tuple(
                ResourceRef(item.resource_id, item.media_type)
                for item in value.resources
            )
            result = await self.runtime.steer_task(
                value.workspace_path,
                value.session_id,
                value.task_id,
                value.prompt,
                resources=resources,
                display_text=value.display_text,
                submission_id=value.submission_id,
            )
        except ResourceUnavailableError as error:
            raise _business(
                "resource_unavailable", "Resource is unavailable"
            ) from error
        except InvalidResourceError as error:
            raise _business("invalid_resource", "Resource is invalid") from error
        return _wire(result)

    async def _session_unload(self, params):
        value = self._validate(SessionParams, params)
        return UnloadResultModel.model_validate(
            await self.runtime.unload_session(value.workspace_path, value.session_id)
        ).model_dump(mode="json")

    async def _task_get(self, params):
        value = self._validate(TaskParams, params)
        return TaskStatusModel.model_validate(
            self.runtime.get_task_status(value.workspace_path, value.session_id, value.task_id)
        ).model_dump(mode="json")

    async def _session_history(self, params):
        value = self._validate(HistoryParams, params)
        page = await self.runtime.get_session_history_page(
            value.workspace_path, value.session_id,
            after_sequence=value.after_sequence, limit=value.limit,
        )
        return SessionHistoryModel(
            records=tuple(RuntimeUpdateModel.from_domain(item) for item in page.records),
            history_cursor=page.history_cursor,
            next_after_sequence=page.next_after_sequence,
            has_more=page.has_more,
        ).model_dump(mode="json")

    @staticmethod
    def _validate(model, params):
        try:
            return model.model_validate(params)
        except ValidationError as error:
            raise GatewayRpcError(INVALID_PARAMS, "Invalid params") from error


def _business(code: str, message: str) -> GatewayRpcError:
    return GatewayRpcError(BUSINESS_ERROR, message, data={"code": code})


def _wire(value):
    if is_dataclass(value) and not isinstance(value, type):
        return _wire(asdict(value))
    if isinstance(value, datetime):
        return value.isoformat()
    if isinstance(value, Path):
        return str(value)
    if isinstance(value, dict):
        return {str(key): _wire(item) for key, item in value.items()}
    if isinstance(value, (tuple, list)):
        return [_wire(item) for item in value]
    return value
