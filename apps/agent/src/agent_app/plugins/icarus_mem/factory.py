"""Create the Icarus-mem plugin and its HTTP client."""

from httpx import AsyncClient

from icarus.runtime import PluginRegistration

from .client import IcarusMemClient
from .config import PluginConfig
from .plugin import IcarusMemPlugin


def create_plugin(plugin_id, workspace_path, session_id, config, required_capabilities, logger):
    # icarus_mem 依赖的memory_binding_resolver由调用方(SessionRuntime)提供, 放到config的附加字段
    settings = PluginConfig.model_validate(config.get("_user_config", {}))
    client = config.get("memory_client")
    if client is None and settings.endpoint is not None:
        # Automatic recall and tool calls enforce their own end-to-end deadlines.
        client = IcarusMemClient(AsyncClient(base_url=str(settings.endpoint), timeout=None))
    # 会话应用层提供可信频道绑定查询并接收本轮交付事实。
    return PluginRegistration(plugin=IcarusMemPlugin(
        plugin_id, identity=config["identity"], client=client,
        config=settings,
        resolve_binding=config.get("resolve_binding"), logger=logger,
        turn_observer=config.get("turn_observer"),
    ))
