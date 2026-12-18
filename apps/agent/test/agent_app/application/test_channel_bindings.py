import asyncio
from uuid import UUID, uuid4

import httpx

from agent_app.application.proactive import ChannelInfo, IcarusMemHttpAdapter, InMemoryBackendState, IncomingEvent, MemoryConclusion
from icarus.core.identity import SessionIdentity


def test_binding_uses_local_owner_or_routed_event_not_reported_user(tmp_path):
    from agent_app.application.services.channel_bindings import ChannelBindings

    class Channels:
        def __init__(self):
            self.channels = []

        async def list_channels(self):
            return self.channels

        async def create_channel(self, name, description):
            channel = ChannelInfo(str(uuid4()), name)
            self.channels.append(channel)
            return channel

    async def run():
        state = InMemoryBackendState()
        memory = Channels()
        first = SessionIdentity.create(tmp_path, 'first')
        other = SessionIdentity.create(tmp_path, 'second')
        alice = ChannelBindings(state, memory, 'alice')
        bob = ChannelBindings(state, memory, 'bob')
        assert await ChannelBindings(state, memory, '')(first) is None
        personal = await alice(first)
        assert personal.auto_recall_enabled and await alice(other) == personal
        assert await bob(first) != personal
        event = IncomingEvent('e', 'service', 'normal', 'hello', 'sender', str(tmp_path), user_id='alice')
        await state.reserve_run(event)
        channel = uuid4()
        await state.prepare_route('e', channel_id=str(channel), session_id=None, steer=False, title='', blocked_by=())
        await state.save_dispatch('e', 'peer', 'message', ())
        resolve = ChannelBindings(state, memory, 'alice')
        assert await resolve(first) == personal
        peer = await resolve(SessionIdentity.create(tmp_path, 'peer'))
        assert peer.channel_id == channel and not peer.auto_recall_enabled and not peer.auto_extract_enabled
        assert await resolve(SessionIdentity.create(tmp_path / 'other', 'peer')) == personal
        urgent = IncomingEvent('u', 'service', 'urgent', 'alert', 'sender', str(tmp_path))
        await state.reserve_run(urgent)
        await state.save_dispatch('u', 'urgent', 'alert', ())
        assert await resolve(SessionIdentity.create(tmp_path, 'urgent')) is None
        chat = IncomingEvent('c', 'webui', 'urgent', 'hello', 'webui', str(tmp_path),
                             kind='chat', session_id='first', submission_id='send-1', user_id='bob')
        await state.reserve_run(chat)
        assert await resolve(first) == personal
        restarted = ChannelBindings(InMemoryBackendState(), memory, 'alice')
        assert await restarted(first) == personal
        assert len(memory.channels) == 2
    asyncio.run(run())


def test_proxy_preserves_committed_ids_without_replaying_write():
    calls = []
    mid = str(uuid4())

    def handle(request):
        calls.append(request)
        return httpx.Response(500, json={'code': 900005, 'message': '图同步失败', 'data': None,
            'error': {'pg_outcome': 'committed', 'graph_outcome': 'unknown', 'memory_ids': [mid]}})

    async def run():
        async with httpx.AsyncClient(transport=httpx.MockTransport(handle)) as http:
            adapter = IcarusMemHttpAdapter('http://backend/proxy/mem', client=http)
            result = await adapter.write_conclusions(str(uuid4()), [MemoryConclusion('记住')], 'event')
            assert result.ids == (mid,) and result.status == 'unknown'
            assert 'committed' in result.conflict_reason
            assert len(calls) == 1 and calls[0].url.path == '/proxy/mem/api/app/records'
    asyncio.run(run())
