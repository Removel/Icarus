from agent_app.assembly import AgentFactory
from icarus.core.hooks import HookDispatcher
from icarus.runtime import (
    PluginRegistration,
    ProvidedCapability,
)
from agent_app.plugins.agent.plugin import AgentPlugin
from icarus.runtime.assets import (
    PersistenceRuntime,
    PersistenceSession,
)
from icarus.core.identity import (
    SessionIdentity,
)
from icarus.core.run_control import TaskChannelRegistry
from icarus.core.tools import ToolRegistry
from icarus.core.tools.result_store import ToolResultStore
from agent_app.config import ConfigModel


def create_plugin(
    plugin_id, workspace_path, session_id, config, required_capabilities,
    logger,
):
    del logger
    hook_registry = config.get("hook_registry")
    if hook_registry is None:
        raise ValueError("agent config requires hook_registry")
    config_model = config.get("config_model")
    if not isinstance(config_model, ConfigModel):
        raise ValueError("agent config requires config_model")
    tool_registry = config.get("tool_registry")
    if not isinstance(tool_registry, ToolRegistry):
        raise ValueError("agent config requires tool_registry")
    persistence_runtime = config["runtime"]
    identity = config["identity"]
    if not isinstance(persistence_runtime, PersistenceRuntime):
        raise ValueError("agent requires persistence runtime")
    if not isinstance(identity, SessionIdentity):
        raise ValueError("agent requires persistence session")
    session = PersistenceSession(persistence_runtime, identity)
    tool_result_store = ToolResultStore(
        persistence_runtime.resolver.tool_results_dir(identity),
        max_file_bytes=config_model.agent.tool_execution.max_result_file_bytes,
    )
    agent_factory = AgentFactory(
        config=config_model,
        tool_registry=tool_registry,
        hook_registry=hook_registry,
        register_builtin_tools=False,
        image_resolver=session.resolve_image,
        image_demoter=_warm_demoter(session, config_model),
        image_warm_turns=config_model.images.warm_turns,
        tool_result_store=tool_result_store,
    )
    task_channels = config.get("task_channels") or TaskChannelRegistry(
        max_steps=config_model.agent.max_steps
    )
    try:
        plugin = AgentPlugin(
            plugin_id,
            agent_factory,
            task_channels=task_channels,
            hook_dispatcher=HookDispatcher(hook_registry),
        )
    except BaseException:
        agent_factory.close()
        raise
    return PluginRegistration(
        plugin=plugin,
        capabilities=(
            ProvidedCapability("task.control", "1.0.0", plugin),
        ),
    )


def _warm_demoter(session, config_model):
    """把配置里的 warm 档尺寸/字节固定到降级函数上。"""

    def demote(image):
        return session.demote_image(
            image,
            max_dimension=config_model.images.warm_dimension,
            max_bytes=config_model.images.warm_bytes,
        )

    return demote