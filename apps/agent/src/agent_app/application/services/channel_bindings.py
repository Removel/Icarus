"""主动会话使用调度结果，普通会话优先使用显式主题，否则使用个人频道。"""

import asyncio
from hashlib import sha256
import re
from uuid import UUID

from agent_app.application.errors import SessionChannelError
from agent_app.application.proactive import BackendStatePort, MemoryGateway
from agent_app.application.repositories.session_store import SessionStore
from agent_app.contracts.memory import MemoryChannelBinding
from icarus.core.identity import SessionIdentity


class ChannelBindings:
    def __init__(self, state: BackendStatePort, memory: MemoryGateway, owner: str,
                 store: SessionStore | None = None):
        self.state = state
        self.memory = memory
        self.owner = owner.strip()
        self.store = store
        self._personal: MemoryChannelBinding | None = None
        self._lock = asyncio.Lock()

    async def validate(self, channel_id: str) -> None:
        try:
            channel = await self.memory.get_channel(channel_id)
        except Exception:
            raise SessionChannelError('无法读取主题，请检查记忆服务或刷新主题列表。') from None
        if (channel.channel_id != channel_id or channel.status != 'active'
                or re.fullmatch(r'personal-[a-f0-9]{32}', channel.name)):
            raise SessionChannelError('主题不可用，请重新选择。')

    async def __call__(self, identity: SessionIdentity) -> MemoryChannelBinding | None:
        for run in reversed(await self.state.list_runs()):
            if run.kind == 'chat' or run.session_id != identity.session_id:
                continue
            if SessionIdentity.create(run.workspace_path, run.session_id) == identity:
                return self._routed(run.channel_id)

        if self.store is not None:
            channel_id, locked = await self.store.get_channel(identity)
            if locked:
                return self._routed(channel_id)
            if channel_id is not None:
                # 失效的显式选择不能回退到个人频道，否则会把项目内容写进个人记忆。
                try:
                    await self.validate(channel_id)
                except SessionChannelError:
                    return None
                return MemoryChannelBinding(UUID(channel_id))

        if not self.owner:
            return None
        async with self._lock:
            if self._personal is None:
                name = 'personal-' + sha256(self.owner.encode()).hexdigest()[:32]
                channel = next((c for c in await self.memory.list_channels()
                                if c.status == 'active' and c.name == name), None)
                if channel is None:
                    channel = await self.memory.create_channel(name, '个人会话记忆')
                self._personal = MemoryChannelBinding(UUID(channel.channel_id))
            return self._personal

    @staticmethod
    def _routed(channel_id: str | None) -> MemoryChannelBinding | None:
        if channel_id is None:
            return None
        return MemoryChannelBinding(UUID(channel_id), auto_recall_enabled=False, auto_extract_enabled=False)
