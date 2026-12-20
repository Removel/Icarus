from icarus.runtime import PluginRegistration

from .config import PluginConfig
from .plugin import RemoteToolPlugin


def create_plugin(plugin_id, workspace_path, session_id, config, required_capabilities, logger):
    settings = PluginConfig.model_validate(config.get("_user_config", {}))
    return PluginRegistration(plugin=RemoteToolPlugin(plugin_id, config.get("remote_tool_client"), settings))
