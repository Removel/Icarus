"""Exercise the managed Agent with the Service Manage HTTP boundary replaced."""

import asyncio
import json
from uuid import UUID

import httpx
import pytest
from fastapi.testclient import TestClient

from agent_app.application.session_runtime import SessionRuntime
from agent_app.transport.main import build_app
from apps.agent.test.agent_app.application.test_session_runtime import make_config
from icarus.core.identity import SessionIdentity
from icarus.core.models.messages import ToolCall
from icarus.core.tools import RESIDENT_TOOLS, ToolExecutor


SCHEMA = {"type": "object", "properties": {"id": {"type": "integer"}}, "required": ["id"]}


def meter(number, name):
    return {"service_id": str(UUID(int=number)), "service_name": name, "capabilities": [
        {"name": "read", "description": "读取温度", "parameters": SCHEMA},
    ]}


@pytest.fixture
def managed(tmp_path, monkeypatch):
    settings = tmp_path / "settings.json"
    settings.write_text(make_config(tmp_path).model_dump_json())
    monkeypatch.setenv("ICARUS_SETTINGS_PATH", str(settings))
    monkeypatch.setenv("ICARUS_DATA_DIR", str(tmp_path / "data"))
    monkeypatch.setenv("ICARUS_AGENT_WORKSPACE", str(tmp_path))
    monkeypatch.setenv("ICARUS_AGENT_SERVICE_KEY", "fixture-service")
    monkeypatch.setenv("ICARUS_AGENT_USER_KEY", "fixture-user")
    monkeypatch.setenv("ICARUS_SERVICES_URL", "http://services")
    requests, replies = [], []

    def handle(request):
        if request.url.path in ("/services/status", "/services/offline"):
            return httpx.Response(200, json={"code": 0, "data": None})
        requests.append(request)
        response = replies.pop(0)
        if isinstance(response, Exception):
            raise response
        return httpx.Response(200, json=response)

    app = build_app(transport=httpx.MockTransport(handle))
    with TestClient(app) as web:
        api = app.state.agent_runtime

        def session(name):
            web.portal.call(api.create_session, tmp_path, name)
            runtime = next(e.runtime for e in api.sessions.entries.values() if e.runtime.identity.session_id == name)
            return ToolExecutor(runtime.tool_registry)

        yield session, web.portal, requests, replies


def test_live_catalog_session_refs_and_execution(managed):
    session, portal, requests, replies = managed
    first = session("first")
    assert not requests
    names = {t.name for t in first.definitions(list(RESIDENT_TOOLS))}
    assert {"remote_tool_list", "remote_tool_search", "remote_tool_execute"} <= names
    assert "read" in names  # a remote read must not replace the local tool
    # Calling the synchronous adapter on its owner loop cannot dispatch a request.
    unavailable = portal.call(first.execute, ToolCall("early", "remote_tool_list", {}))
    assert not unavailable.success and "catalog unavailable" in unavailable.error and not requests
    a, b = meter(1, "meter-a"), meter(2, "meter-b")
    catalog = {"code": 0, "data": {"items": [b, a]}}
    replies.extend([catalog, catalog])
    listed = first.execute(ToolCall("list", "remote_tool_list", {"page": 2, "page_size": 1}))
    assert listed.success and listed.output["total"] == 2
    assert listed.output["services"][0]["service_name"] == "meter-b"
    assert "parameters" not in listed.output["services"][0]["tools"][0]
    found = portal.call(first.aexecute, ToolCall("search", "remote_tool_search", {"query": "温度"}))
    left, right = found.output["tools"]
    assert left["tool_ref"] != right["tool_ref"] and right["parameters"] == SCHEMA
    assert [item["service_name"] for item in (left, right)] == ["meter-a", "meter-b"]
    assert all(r.method == "GET" and str(r.url) == "http://services/tools" for r in requests)
    assert len(requests) == 2 and "fixture-service" not in str(found.output)

    args = {"tool_ref": right["tool_ref"], "arguments": {"id": 9007199254740993, " key ": " value "}}
    call = ToolCall("call-42", "remote_tool_execute", args)
    assert not first.can_run_parallel(call)
    assert not session("second").execute(call).success
    assert len(requests) == 2
    replies.append({"code": 0, "data": {"success": True, "output": [False, 5], "error": ""}})
    result = portal.call(first.aexecute, call)
    assert result.success and result.output == [False, 5]
    assert str(requests[-1].url) == "http://services/tools/call" and requests[-1].method == "POST"
    assert json.loads(requests[-1].content) == {
        "id": "call-42", "service_id": b["service_id"], "tool_name": "read", "arguments": args["arguments"],
    }
    replies.append({"code": 0, "data": {"success": True, "output": 0, "error": ""}})
    sync_result = first.execute(ToolCall("call-43", "remote_tool_execute", args))
    assert sync_result.success and sync_result.output == 0
    assert json.loads(requests[-1].content)["id"] == "call-43"
    assert all(r.headers["authorization"] == "Bearer fixture-service" for r in requests)

    replies.append({"code": 0, "data": {"items": [meter(3, "meter-b")]}})
    new = first.execute(ToolCall("again", "remote_tool_search", {"query": "read", "service": "meter-b"}))
    assert new.output["tools"][0]["tool_ref"] != right["tool_ref"]
    assert not first.execute(call).success and len(requests) == 5


def test_remote_errors_do_not_retry_or_expose_connection_details(managed):
    session, _, requests, replies = managed
    executor = session("errors")
    replies.append({"code": 0, "data": {"items": [meter(1, "meter")]}})
    search = ToolCall("find", "remote_tool_search", {"query": "read"})
    ref = executor.execute(search).output["tools"][0]["tool_ref"]
    call = ToolCall("call", "remote_tool_execute", {"tool_ref": ref, "arguments": {"id": 1}})
    replies.extend([
        {"code": 0, "data": {"success": False, "output": None, "error": "设备繁忙"}},
        httpx.ReadTimeout("private"), {"code": 900003, "message": "private"},
        {"code": 0, "data": {"success": True}}, {"code": 300001, "message": "private"},
    ])
    result = executor.execute(call)
    assert not result.success and result.error == "设备繁忙"
    for _ in range(3):
        result = executor.execute(call)
        assert not result.success and "unknown" in result.error and "private" not in result.error
    result = executor.execute(call)
    assert not result.success and "remote_tool_search" in result.error
    assert not executor.execute(call).success
    assert len(requests) == 6


def test_no_backend_is_offline_and_does_not_block_session(tmp_path):
    async def run():
        runtime = SessionRuntime(SessionIdentity.create(tmp_path, "offline"),
                                 config=make_config(tmp_path / "data"), publish_update=lambda update: asyncio.sleep(0))
        await runtime.start()
        try:
            result = await ToolExecutor(runtime.tool_registry).aexecute(ToolCall("list", "remote_tool_list", {}))
            assert not result.success and "not configured" in result.error
            assert runtime.is_running
        finally:
            await runtime.stop("test")
    asyncio.run(run())
