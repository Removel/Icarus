"""事件投递、审批和 Backend 出站协议。"""

from dataclasses import asdict
from secrets import compare_digest
from typing import Literal
from uuid import UUID

import httpx
from fastapi import APIRouter, HTTPException, Request
from fastapi.encoders import jsonable_encoder
from pydantic import AwareDatetime, BaseModel, ConfigDict, Field

from agent_app.application import ResourceRef
from agent_app.application.proactive import (
    ApprovalAlreadyResolvedError, ApprovalNotFoundError, ApprovalReply,
    EventPriority, EventResult, IncomingEvent, ProactiveOrchestrator,
)
from agent_app.application.proactive.models import EventKind
from agent_app.transport.protocol.methods import RequestOptions
from agent_app.transport.protocol.models import ResourceRefModel
from icarus.core.identity import SessionIdentity


class Delivery(BaseModel):
    model_config = ConfigDict(extra='forbid')
    event_id: UUID
    service_id: UUID
    identity_type: Literal['service', 'user']
    source: str = Field(pattern=r'\S')
    priority: EventPriority
    kind: EventKind = 'observation'
    content: str
    workspace_key: str | None = Field(default=None, pattern=r'\S')
    session_id: str | None = Field(default=None, pattern=r'^[A-Za-z0-9._-]+$')
    submission_id: str | None = Field(default=None, pattern=r'\S')
    resources: tuple[ResourceRefModel, ...] = ()
    request_options: RequestOptions | None = None
    sender: str = Field(pattern=r'\S')
    user_id: str | None = Field(default=None, pattern=r'\S')
    metadata: dict[str, str] = Field(default_factory=dict)
    occurred_at: AwareDatetime


class Decision(BaseModel):
    model_config = ConfigDict(extra='forbid')
    request_id: str = Field(pattern=r'\S')
    decision: Literal['allow', 'deny']
    note: str | None = None


def event_routes(worker: ProactiveOrchestrator, workspace: str, user_key: str,
                 backend_ip: str = '127.0.0.1') -> APIRouter:
    router = APIRouter()

    @router.post('/events')
    async def receive(request: Request, body: Delivery):
        # Go 投递器不携带用户凭据。仅接收指定的直连对端，拒绝通过用户代理伪造投递。
        if not request.client or request.client.host != backend_ip or 'authorization' in request.headers:
            raise HTTPException(403)
        if body.kind == 'chat':
            # 来源和身份由 Backend 鉴权确定，不能用 sender、metadata 或优先级授权。
            if body.identity_type != 'user' or body.source != 'webui':
                raise HTTPException(403)
            if not body.workspace_key or not body.session_id:
                raise HTTPException(422, 'Chat requires workspace_key and session_id')
            if body.workspace_key != SessionIdentity.create(workspace, body.session_id).workspace_key:
                raise HTTPException(403)
        elif (not body.content.strip() or body.workspace_key or body.session_id or body.submission_id
              or body.resources or body.request_options is not None):
            raise HTTPException(422, 'Observations require text and cannot specify chat fields')
        try:
            event = IncomingEvent(
                str(body.event_id), body.source, body.priority, body.content, body.sender, workspace,
                kind=body.kind, session_id=body.session_id, submission_id=body.submission_id,
                resources=tuple(ResourceRef(item.resource_id, item.media_type) for item in body.resources),
                request_options=body.request_options.model_dump(exclude_unset=True) if body.request_options else {},
                occurred_at=body.occurred_at, user_id=body.user_id,
                metadata={**body.metadata, 'service_id': str(body.service_id), 'identity_type': body.identity_type},
            )
        except ValueError as exc:
            raise HTTPException(422, str(exc)) from exc
        await worker.accept_event(event)
        return {'event_id': event.event_id, 'accepted': True}

    @router.post('/events/approval')
    async def approve(request: Request, body: Decision):
        auth = request.headers.get('authorization', '')
        if not user_key or not compare_digest(auth.encode(), f'Bearer {user_key}'.encode()):
            raise HTTPException(403)
        try:
            result = await worker.handle_approval_reply(ApprovalReply(body.request_id, body.decision, body.note))
        except ApprovalNotFoundError as exc:
            raise HTTPException(404) from exc
        except ApprovalAlreadyResolvedError as exc:
            raise HTTPException(409) from exc
        return jsonable_encoder(asdict(result), exclude_none=True)

    return router


class BackendClient:
    def __init__(self, http: httpx.AsyncClient, events_url: str, services_url: str, service_key: str):
        self.http = http
        self.events_url = events_url.rstrip('/')
        self.services_url = services_url.rstrip('/')
        self._headers = {'Authorization': f'Bearer {service_key}'}

    async def _post(self, url: str, body: dict) -> None:
        response = await self.http.post(url, headers=self._headers, json=body)
        response.raise_for_status()
        code = response.json().get('code')
        if code != 0:
            raise RuntimeError(f'Backend code={code}')

    async def heartbeat(self) -> None:
        await self._post(self.services_url + '/services/status', {'capabilities': []})

    async def offline(self) -> None:
        await self._post(self.services_url + '/services/offline', {})

    async def send(self, result: EventResult) -> None:
        await self._post(self.events_url + '/events/result', jsonable_encoder(asdict(result), exclude_none=True))
