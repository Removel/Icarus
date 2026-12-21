"""FastAPI application for the local Icarus Agent Gateway."""

from __future__ import annotations

from icarus.runtime.fanout import DEFAULT_QUEUE_CAPACITY

from contextlib import asynccontextmanager, nullcontext
from pathlib import Path

from fastapi import FastAPI, WebSocket

from agent_app.application import AgentRuntime
from agent_app.transport.connection import (
    ConnectionHub,
    GatewayConnection,
    RuntimeUpdatePump,
)
from agent_app.transport.protocol.methods import GatewayMethods
from agent_app.transport.resources import image_routes


def create_app(
    runtime: AgentRuntime | None = None,
    *,
    connection_queue_capacity: int | None = None,
    resource_data_dir: str | Path | None = None,
    event_lifespan=None,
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
            async with event_lifespan() if event_lifespan else nullcontext():
                yield
        finally:
            await hub.close_all()
            await pump.stop()
            await runtime.stop()

    app = FastAPI(lifespan=lifespan)
    app.state.agent_runtime = runtime
    app.include_router(image_routes(runtime, data_dir=resource_data_dir))

    @app.get("/health")
    async def health():
        return {"status": "ready" if runtime.is_running else "stopped"}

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
