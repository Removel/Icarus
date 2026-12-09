"""Agent 工具层统一类型。"""

from dataclasses import dataclass, field
from typing import Any

from icarus.core.models.messages import ImagePart


@dataclass(frozen=True)
class ToolExecutionResult:
    """一次本地工具执行的统一结果。"""

    success: bool
    output: Any | None = None
    error: str | None = None
    images: tuple[ImagePart, ...] = ()
    metadata: dict[str, Any] = field(default_factory=dict, compare=False)
    # 机器可读的失败分类，UI 和上层据此区分"太大 / 不支持 / 被拒绝"。
    # 放在最后，避免破坏按位置构造的既有调用。
    error_code: str | None = None

    def as_dict(self) -> dict[str, Any]:
        value = {
            "success": self.success,
            "output": self.output,
            "error": self.error,
        }
        if self.error_code is not None:
            value["error_code"] = self.error_code
        if self.images:
            value["images"] = [
                {
                    "source": image.source,
                    "source_type": image.source_type,
                    "media_type": image.media_type,
                }
                for image in self.images
            ]
        return value
