from pathlib import Path

from icarus.core.identity import SessionIdentity
from icarus.runtime import PluginRegistration
from icarus.runtime.assets import PersistenceRuntime, PersistenceSession
from agent_app.plugins.builtin_tools.plugin import (
    BuiltinToolsPlugin,
)
from agent_app.plugins.builtin_tools.tools import create_builtin_tools


def create_plugin(
    plugin_id, workspace_path, session_id, config, required_capabilities,
    logger,
):
    del session_id, required_capabilities
    del logger
    tools = create_builtin_tools(
        max_output_bytes=config.get("max_output_bytes", 16 * 1024 * 1024),
        default_read_lines=config.get("default_read_lines", 200),
        max_read_lines=config.get("max_read_lines", 2000),
        image_importer=_image_importer(config),
        image_workspace=Path(workspace_path) if workspace_path else None,
        vision_enabled=config.get("vision_enabled", True),
        supports_vision=config.get("supports_vision", True),
        image_allow_private_urls=config.get("image_allow_private_urls", False),
        image_low_dimension=config.get("image_low_dimension", 768),
        image_low_bytes=config.get("image_low_bytes", 98_304),
        image_max_dimension=config.get("image_max_dimension", 1568),
        image_max_bytes=config.get("image_max_bytes", 524_288),
        image_format=config.get("image_format", "jpeg"),
        image_lossless=config.get("image_lossless", "auto"),
        image_max_per_result=config.get("image_max_per_result", 1),
        image_max_task_images=_task_limit(config, "images", 24),
        image_max_task_bytes=_task_limit(config, "bytes", 1_572_864),
        image_max_session_images=config.get("image_max_session_images", 50),
        image_max_session_bytes=config.get("image_max_session_bytes", 104_857_600),
        image_max_calls=config.get("image_max_calls", 3),
    )
    plugin = BuiltinToolsPlugin(plugin_id)
    plugin._tools = tuple(tools)
    return PluginRegistration(plugin=plugin)


def _task_limit(config, kind: str, default: int) -> int:
    """task 级预算；兼容改名前的 ``image_max_turn_*`` 键。"""

    for key in (f"image_max_task_{kind}", f"image_max_turn_{kind}"):
        if key in config:
            return config[key]
    return default


def _image_importer(config) -> PersistenceSession | None:
    """运行时注入的 Session Asset 存储；独立构造工具时允许缺省。"""

    runtime = config.get("runtime")
    identity = config.get("identity")
    if isinstance(runtime, PersistenceRuntime) and isinstance(
        identity, SessionIdentity
    ):
        return PersistenceSession(runtime, identity)
    return None
