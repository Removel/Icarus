"""本地 Agent 入口。未配置后端时保留独立会话协议。"""

import argparse
import asyncio
from contextlib import asynccontextmanager
from functools import partial
import logging
import os
from pathlib import Path
import re

import httpx
import uvicorn
from fastapi import FastAPI

from agent_app.application import AgentRuntime, SessionRuntime
from agent_app.application.proactive import (
    IcarusMemHttpAdapter, InMemoryBackendState, LlmEventClassifier, ProactiveOrchestrator,
)
from agent_app.application.repositories.session_store import SessionStore
from agent_app.application.services.channel_bindings import ChannelBindings
from agent_app.config import get_config
from agent_app.plugins.icarus_mem.client import IcarusMemClient
from agent_app.plugins.remote_tools.client import RemoteToolClient
from agent_app.transport.app import create_app
from agent_app.transport.events import BackendClient, event_routes


logger = logging.getLogger(__name__)


def build_app(*, transport: httpx.AsyncBaseTransport | None = None) -> FastAPI:
    service_key = os.getenv('ICARUS_AGENT_SERVICE_KEY')
    if not service_key:
        return create_app()
    user_key = os.environ['ICARUS_AGENT_USER_KEY']
    workspace = Path(os.environ['ICARUS_AGENT_WORKSPACE']).expanduser().resolve(strict=True)
    config = get_config()
    if not user_key or not workspace.is_dir() or not config.icarus_data_dir:
        raise ValueError('请配置 Agent 用户凭据、工作区和数据目录')
    services = os.getenv('ICARUS_SERVICES_URL', 'http://127.0.0.1:18090').rstrip('/')
    events = os.getenv('ICARUS_EVENTS_URL', 'http://127.0.0.1:18092')
    name = os.getenv('ICARUS_MEMORY_SERVICE', 'mem')
    if not re.fullmatch(r'[a-z0-9_-]{1,128}', name):
        raise ValueError('记忆服务名称不合法')
    proxy = f'{services}/proxy/{name}'
    http = httpx.AsyncClient(transport=transport, trust_env=False)
    backend = BackendClient(http, events, services, service_key)
    memory_http = httpx.AsyncClient(base_url=proxy, headers={'Authorization': f'Bearer {user_key}'},
                                    transport=transport, trust_env=False, timeout=httpx.Timeout(35, connect=5))
    memory = IcarusMemHttpAdapter(proxy, client=memory_http)
    state = InMemoryBackendState()
    store = SessionStore(config.icarus_data_dir)
    bindings = ChannelBindings(state, memory, os.getenv('ICARUS_AGENT_OWNER', ''), store)
    sessions = AgentRuntime(
        session_store=store, memory_binding_resolver=bindings, channel_validator=bindings.validate,
        session_factory=partial(
            SessionRuntime, memory_client=IcarusMemClient(memory_http, owns_http=False),
            remote_tool_client=RemoteToolClient(http, services, service_key),
        ),
    )
    worker = ProactiveOrchestrator(sessions, state, memory, LlmEventClassifier.from_config(config), backend)

    async def periodic(action, interval: int) -> None:
        while True:
            try:
                await action()
            except Exception as exc:
                logger.warning('%s: %s', action.__name__, type(exc).__name__)
            await asyncio.sleep(interval)

    @asynccontextmanager
    async def lifecycle():
        try:
            await worker.start()
            jobs = [asyncio.create_task(periodic(backend.heartbeat, 30)),
                    asyncio.create_task(periodic(worker.flush_pending_callbacks, 1))]
            try:
                yield
            finally:
                for job in jobs:
                    job.cancel()
                await asyncio.gather(*jobs, return_exceptions=True)
                await worker.stop()
                try:
                    await backend.offline()
                except Exception as exc:
                    logger.warning('下线上报失败: %s', type(exc).__name__)
        finally:
            await http.aclose()
            await memory_http.aclose()

    app = create_app(sessions, event_lifespan=lifecycle)
    app.state.bindings = bindings
    app.include_router(event_routes(worker, str(workspace), user_key,
                                    os.getenv('ICARUS_EVENT_SOURCE_IP', '127.0.0.1')))
    return app


def main(argv: list[str] | None = None) -> None:
    parser = argparse.ArgumentParser(description='Icarus Agent')
    parser.add_argument('--host', default='127.0.0.1')
    parser.add_argument('--port', type=int, default=8765)
    args = parser.parse_args(argv)
    uvicorn.run(build_app(), host=args.host, port=args.port, proxy_headers=False)


if __name__ == '__main__':
    main()
