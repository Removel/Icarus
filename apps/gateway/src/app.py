"""FastAPI application for the local Icarus Agent Gateway."""

from __future__ import annotations

import re

from icarus.runtime.fanout import DEFAULT_QUEUE_CAPACITY

from contextlib import asynccontextmanager

from fastapi import FastAPI, HTTPException, Query, Response, WebSocket

from agent_app.application import AgentRuntime
from apps.gateway.src.connection import (
    ConnectionHub,
    GatewayConnection,
    RuntimeUpdatePump,
)
from apps.gateway.src.protocol.methods import GatewayMethods

_ASSET_PATH = re.compile(r"assets/[A-Za-z0-9._-]+")


def create_app(
    runtime: AgentRuntime | None = None,
    *,
    connection_queue_capacity: int | None = None,
) -> FastAPI:
    runtime = runtime or AgentRuntime()
    hub = ConnectionHub()
    methods = GatewayMethods(runtime)
    pump = RuntimeUpdatePump(runtime, hub)

    @asynccontextmanager
    async def lifespan(app: FastAPI):
        del app
        await runtime.start()
        pump.start()
        try:
            yield
        finally:
            await hub.close_all()
            await pump.stop()
            await runtime.stop()

    app = FastAPI(lifespan=lifespan)
    app.state.agent_runtime = runtime

    @app.get("/health")
    async def health():
        return {"status": "ready" if runtime.is_running else "stopped"}

    @app.get("/i/{session_id}/{asset:path}")
    async def image(
        session_id: str,
        asset: str,
        workspace: str = Query(..., min_length=1),
    ):
        """按 asset id 直接返回图片字节；内容寻址，可长期缓存。"""

        if not _ASSET_PATH.fullmatch(asset):
            raise HTTPException(status_code=404)
        try:
            media_type, data = await runtime.read_session_asset(
                workspace, session_id, asset
            )
        except Exception:
            raise HTTPException(status_code=404) from None
        return Response(
            content=data,
            media_type=media_type,
            headers={
                "Cache-Control": "public, max-age=31536000, immutable",
                "ETag": f'"{asset}"',
                "X-Content-Type-Options": "nosniff",
            },
        )

    @app.websocket("/rpc")
    async def rpc(websocket: WebSocket):
        connection = GatewayConnection(
            websocket, methods, send_capacity=(connection_queue_capacity
                if connection_queue_capacity is not None
                else getattr(runtime, "update_queue_capacity", DEFAULT_QUEUE_CAPACITY))
        )
        hub.add(connection)
        try:
            await connection.run()
        finally:
            hub.remove(connection)

    return app
