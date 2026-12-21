"""Removing an explicit required override allows tier-based startup degradation."""

import asyncio

from agent_app.application.session_runtime import SessionRuntime
from apps.agent.test.agent_app.application.test_session_runtime import make_config
from icarus.core.identity import SessionIdentity


def test_optional_process_failure_leaves_no_tools_or_memory_disruption(tmp_path, monkeypatch):
    async def fail_start(self):
        raise RuntimeError("process self-check failed")

    monkeypatch.setattr("agent_app.plugins.process.plugin.ProcessPlugin.start", fail_start)

    async def run():
        config = make_config(tmp_path / "data")
        config.runtime.required_plugin_ids.remove("process")
        runtime = SessionRuntime(SessionIdentity.create(tmp_path, "optional"), config=config,
                                 publish_update=lambda update: asyncio.sleep(0))
        await runtime.start()
        try:
            assert "process" not in runtime.runtime_host.graph.registrations
            assert "background_process" not in runtime.tool_registry.names()
            board = runtime.runtime_host.get_plugin("blackboard")
            assert board.region_registry.get("memory").owner_plugin_id == "icarus-mem"
            assert runtime.is_running
        finally:
            await runtime.stop("test")
    asyncio.run(run())
