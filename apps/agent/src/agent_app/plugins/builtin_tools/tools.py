"""内置 Agent 工具。"""

from pathlib import Path

from agent_app.plugins.builtin_tools.bash_tool import BashTool
from agent_app.plugins.builtin_tools.insert_tool import InsertTool
from agent_app.plugins.builtin_tools.read_tool import ReadTool
from agent_app.plugins.builtin_tools.view_image_tool import (
    DEFAULT_HIGH_BYTES,
    DEFAULT_HIGH_DIMENSION,
    DEFAULT_IMAGE_FORMAT,
    DEFAULT_LOW_BYTES,
    DEFAULT_LOW_DIMENSION,
    DEFAULT_MAX_CALLS_PER_IMAGE,
    DEFAULT_MAX_IMAGES_PER_RESULT,
    DEFAULT_MAX_SESSION_BYTES,
    DEFAULT_MAX_SESSION_IMAGES,
    DEFAULT_MAX_TASK_BYTES,
    DEFAULT_MAX_TASK_IMAGES,
    ImageImporter,
    ViewImageTool,
)
from agent_app.plugins.builtin_tools.write_tool import WriteTool


def create_builtin_tools(
    *,
    max_output_bytes: int = BashTool.DEFAULT_MAX_OUTPUT_BYTES,
    default_read_lines: int = 200,
    max_read_lines: int = 2000,
    image_importer: ImageImporter | None = None,
    image_workspace: Path | None = None,
    vision_enabled: bool = True,
    supports_vision: bool = True,
    image_allow_private_urls: bool = False,
    image_low_dimension: int = DEFAULT_LOW_DIMENSION,
    image_low_bytes: int = DEFAULT_LOW_BYTES,
    image_max_dimension: int = DEFAULT_HIGH_DIMENSION,
    image_max_bytes: int = DEFAULT_HIGH_BYTES,
    image_format: str = DEFAULT_IMAGE_FORMAT,
    image_lossless: str = "auto",
    image_max_per_result: int = DEFAULT_MAX_IMAGES_PER_RESULT,
    image_max_task_images: int = DEFAULT_MAX_TASK_IMAGES,
    image_max_task_bytes: int = DEFAULT_MAX_TASK_BYTES,
    image_max_session_images: int = DEFAULT_MAX_SESSION_IMAGES,
    image_max_session_bytes: int = DEFAULT_MAX_SESSION_BYTES,
    image_max_calls: int = DEFAULT_MAX_CALLS_PER_IMAGE,
) -> list[ReadTool | WriteTool | InsertTool | BashTool | ViewImageTool]:
    return [
        ReadTool(
            default_limit=default_read_lines,
            maximum_limit=max_read_lines,
        ),
        WriteTool(),
        InsertTool(),
        BashTool(max_output_bytes=max_output_bytes),
        # view_image 始终注册：assembly 要求工具集合与 manifest.provided_tools
        # 完全一致。关闭视觉或模型不支持图片时，工具描述改为"不可用"并在调用时拒绝。
        ViewImageTool(
            importer=image_importer,
            workspace=image_workspace,
            enabled=vision_enabled,
            supports_vision=supports_vision,
            allow_private_urls=image_allow_private_urls,
            low_dimension=image_low_dimension,
            low_bytes=image_low_bytes,
            max_dimension=image_max_dimension,
            max_bytes=image_max_bytes,
            image_format=image_format,
            lossless_policy=image_lossless,
            max_images_per_result=image_max_per_result,
            max_task_images=image_max_task_images,
            max_task_bytes=image_max_task_bytes,
            max_session_images=image_max_session_images,
            max_session_bytes=image_max_session_bytes,
            max_calls_per_image=image_max_calls,
        ),
    ]


__all__ = [
    "BashTool",
    "InsertTool",
    "ReadTool",
    "ViewImageTool",
    "WriteTool",
    "create_builtin_tools",
]
