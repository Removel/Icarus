"""主动会话沿用调度结果，普通会话按本地所有者查找个人频道。"""

import asyncio
from hashlib import sha256
from uuid import UUID

from agent_app.application.proactive import BackendStatePort, MemoryGateway
from agent_app.contracts.memory import MemoryChannelBinding
from icarus.core.identity import SessionIdentity


class ChannelBindings:
    def __init__(self, state: BackendStatePort, memory: MemoryGateway, owner: str):
        self.state = state
        self.memory = memory
        self.owner = owner.strip()
        self._personal: MemoryChannelBinding | None = None
        self._lock = asyncio.Lock()

    async def __call__(self, identity: SessionIdentity) -> MemoryChannelBinding | None:
        for run in reversed(await self.state.list_runs()):
            # 通过事件投递的用户输入不改变会话原有的记忆归属。
            if run.kind == 'chat' or run.session_id != identity.session_id:
                continue
            if SessionIdentity.create(run.workspace_path, run.session_id) != identity:
                continue
            # 未分类的紧急事件不使用个人频道。主动事件由调度器召回和写回。
            if run.channel_id is None:
                return None
            return MemoryChannelBinding(UUID(run.channel_id), auto_recall_enabled=False,
                                        auto_extract_enabled=False)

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
