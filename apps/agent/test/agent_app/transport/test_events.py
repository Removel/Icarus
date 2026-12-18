import asyncio
import json
from datetime import UTC, datetime, timedelta

import httpx
from fastapi import FastAPI

from agent_app.application.proactive import InMemoryBackendState, ProactiveOrchestrator, RouteDecision


EVENT = {
    'event_id': '550e8400-e29b-41d4-a716-446655440000',
    'service_id': '550e8400-e29b-41d4-a716-446655440001', 'identity_type': 'service',
    'sender': 'sensor', 'source': 'office', 'priority': 'normal', 'content': '温度过高',
    'occurred_at': '2026-12-17T12:00:00Z', 'metadata': {'room': 'A'},
}


def test_ack_deduplicates_and_retries_callback_in_memory(tmp_path):
    from agent_app.transport.events import BackendClient, event_routes

    async def run():
        seen = []
        release = asyncio.Event()
        finished = asyncio.Event()
        requests = []

        class Memory:
            async def list_channels(self):
                return ()

        class Classifier:
            async def classify(self, event, *args, **kwargs):
                seen.append(event)
                await release.wait()
                return RouteDecision('ignore', reason='ignored')

        def backend(request):
            assert request.headers['authorization'] == 'Bearer test-service'
            requests.append((request.url.path, json.loads(request.content)))
            if requests[-1][1].get('status') == 'completed':
                if not finished.is_set():
                    finished.set()
                    return httpx.Response(200, json={'code': 900002})
            return httpx.Response(200, json={'code': 0})

        async with httpx.AsyncClient(transport=httpx.MockTransport(backend)) as http:
            client = BackendClient(http, 'http://events', 'http://services', 'test-service')
            await client.heartbeat()
            assert requests == [('/services/status', {'capabilities': []})]
            worker = ProactiveOrchestrator(None, InMemoryBackendState(), Memory(), Classifier(), client)
            app = FastAPI()
            app.include_router(event_routes(worker, str(tmp_path), 'test-user'))
            await worker.start()
            async with httpx.AsyncClient(transport=httpx.ASGITransport(app=app), base_url='http://agent') as api:
                for _ in range(2):
                    ack = await asyncio.wait_for(api.post('/events', json=EVENT), 2)
                    assert ack.json() == {'event_id': EVENT['event_id'], 'accepted': True}
                assert (await api.post('/events', json={**EVENT, 'workspace_path': '/other'})).status_code == 422
                assert (await api.post('/events/approval', json={'request_id': 'x', 'decision': 'allow'})).status_code == 403
                assert (await api.post('/events/approval', headers={'Authorization': 'Bearer test-user'},
                                       json={'request_id': 'x', 'decision': 'allow'})).status_code == 404
                release.set()
                await asyncio.wait_for(finished.wait(), 2)
            assert await worker.flush_pending_callbacks(datetime.now(UTC) + timedelta(minutes=2)) == 1
            assert await worker.flush_pending_callbacks(datetime.now(UTC) + timedelta(minutes=3)) == 0
            await worker.stop()
            assert len(seen) == 1 and seen[0].workspace_path == str(tmp_path)
            assert requests[-2] == requests[-1] and requests[-1][0] == '/events/result'
            assert requests[-1][1]['outcome'] == 'ignored' and 'channel_id' not in requests[-1][1]
    asyncio.run(run())


def test_chat_delivery_requires_trusted_user_and_preserves_session_input(tmp_path):
    from agent_app.transport.events import event_routes
    from icarus.core.identity import SessionIdentity
    from icarus.core.resource_ref import ResourceRef

    received = []

    class Receiver:
        async def accept_event(self, event):
            received.append(event)

    async def run():
        app = FastAPI()
        app.include_router(event_routes(Receiver(), str(tmp_path), 'test-user'))
        identity = SessionIdentity.create(tmp_path, 'existing')
        chat = {
            **EVENT, 'kind': 'chat', 'identity_type': 'user', 'source': 'webui', 'priority': 'urgent',
            'workspace_key': identity.workspace_key, 'session_id': 'existing', 'submission_id': 'submit-1',
            'content': '', 'resources': [{'resource_id': 'client/input.png', 'media_type': 'image/png'}],
            'request_options': {'web_search': True, 'time_zone': 'Asia/Shanghai'},
        }
        async with httpx.AsyncClient(transport=httpx.ASGITransport(app=app), base_url='http://agent') as api:
            response = await api.post('/events', json=chat)
            assert response.json() == {'event_id': EVENT['event_id'], 'accepted': True}
            for invalid in ({'identity_type': 'service'}, {'source': 'sensor'}, {'workspace_key': 'other'}):
                assert (await api.post('/events', json=chat | invalid)).status_code == 403
            for invalid in ({'kind': 'observation'}, {'session_id': None}, {'submission_id': ' '},
                            {'resources': []}, {'resources': [{'resource_id': '../input.png'}]},
                            {'request_options': {'web_search': 'yes'}}):
                assert (await api.post('/events', json=chat | invalid)).status_code == 422
            assert (await api.post('/events', json=EVENT | {'session_id': 'existing'})).status_code == 422
        event, = received
        assert (event.kind, event.priority, event.session_id, event.submission_id) == ('chat', 'urgent', 'existing', 'submit-1')
        assert event.workspace_path == str(tmp_path) and event.content == ''
        assert event.resources == (ResourceRef('client/input.png', 'image/png'),)
        assert event.request_options == {'web_search': True, 'time_zone': 'Asia/Shanghai'}

    asyncio.run(run())


def test_agent_lifespan_uses_two_keys_and_serves_both_protocols(tmp_path, monkeypatch):
    from fastapi.testclient import TestClient
    from agent_app.transport.main import build_app
    from icarus.core.identity import SessionIdentity

    monkeypatch.setenv('ICARUS_DATA_DIR', str(tmp_path))
    monkeypatch.setenv('ICARUS_AGENT_SERVICE_KEY', 'test-service')
    monkeypatch.setenv('ICARUS_AGENT_USER_KEY', 'test-user')
    monkeypatch.setenv('ICARUS_AGENT_OWNER', 'owner')
    monkeypatch.setenv('ICARUS_AGENT_WORKSPACE', str(tmp_path))
    monkeypatch.setenv('ICARUS_SERVICES_URL', 'http://services')
    monkeypatch.setenv('ICARUS_MEMORY_SERVICE', 'mem')
    calls = []

    def handle(request):
        calls.append((request.url.path, request.headers['authorization']))
        if request.method == 'GET':
            return httpx.Response(200, json={'code': 0, 'data': {'items': [], 'total': 0}})
        return httpx.Response(200, json={'code': 0, 'data': {'channel': {
            'id': EVENT['service_id'], 'name': 'personal', 'description': '个人', 'status': 'active'}}})

    app = build_app(transport=httpx.MockTransport(handle))
    with TestClient(app) as web:
        assert web.get('/health').json() == {'status': 'ready'}
        assert '/events' in web.get('/openapi.json').json()['paths']
        identity = SessionIdentity.create(tmp_path, 'main')
        binding = web.portal.call(app.state.bindings, identity)
        assert str(binding.channel_id) == EVENT['service_id']
    assert not (tmp_path / 'events.sqlite3').exists()
    assert calls == [('/services/status', 'Bearer test-service'),
                     ('/proxy/mem/api/domain/channels', 'Bearer test-user'),
                     ('/proxy/mem/api/app/channels', 'Bearer test-user'),
                     ('/services/offline', 'Bearer test-service')]
