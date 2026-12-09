"""User configuration; runtime resources are injected separately."""

from typing import Literal

from pydantic import AliasChoices, BaseModel, ConfigDict, Field, StrictBool, StrictInt


class PluginConfig(BaseModel):
    model_config = ConfigDict(extra="forbid")
    max_output_bytes: StrictInt = Field(default=16 * 1024 * 1024, ge=1)
    default_read_lines: StrictInt = Field(default=200, ge=1)
    max_read_lines: StrictInt = Field(default=2000, ge=1)
    # 视觉输入预算：detail=high 档位的长边与字节上限。
    vision_enabled: StrictBool = True
    image_max_dimension: StrictInt = Field(default=1568, ge=64, le=4096)
    image_max_bytes: StrictInt = Field(default=524_288, ge=16 * 1024)
    # detail=low 档位：便宜、够判断图里有没有内容。
    image_low_dimension: StrictInt = Field(default=768, ge=64, le=4096)
    image_low_bytes: StrictInt = Field(default=98_304, ge=16 * 1024)
    # 入站统一重编码的格式；两者都会去掉 alpha、EXIF 与其它元数据。
    image_format: Literal["jpeg", "webp"] = "jpeg"
    # 文字截图优先走无损：auto 按颜色数与边缘密度判断，always/never 强制。
    image_lossless: Literal["auto", "always", "never"] = "auto"
    # 单个 tool result 的图片数上限（当前实现固定返回 1 张，留作契约）。
    image_max_per_result: StrictInt = Field(default=1, ge=1)
    # 每个 task（一次用户输入触发的完整 agent 运行）跨 tool result 的图片数与总字节硬上限。
    # 旧键 image_max_turn_* 仍可读取，含义不变。
    image_max_task_images: StrictInt = Field(
        default=24,
        ge=1,
        validation_alias=AliasChoices("image_max_task_images", "image_max_turn_images"),
    )
    image_max_task_bytes: StrictInt = Field(
        default=1_572_864,
        ge=16 * 1024,
        validation_alias=AliasChoices("image_max_task_bytes", "image_max_turn_bytes"),
    )
    # 每会话（跨 task）的图片数与总字节配额。
    image_max_session_images: StrictInt = Field(default=50, ge=1)
    image_max_session_bytes: StrictInt = Field(default=104_857_600, ge=16 * 1024)
    image_max_calls: StrictInt = Field(default=3, ge=1, le=20)
    # 允许 view_image 抓取内网/回环地址；云元数据地址始终拒绝。
    image_allow_private_urls: StrictBool = False
    # 运行时注入，值固定等于 Agent 角色模型的 supports_vision；
    # 用户在此处写入的值会被覆盖。关闭工具请用 vision_enabled。
    supports_vision: StrictBool = True
