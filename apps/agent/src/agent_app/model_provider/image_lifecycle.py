"""图片生命周期：按轮次分级，和文本 compaction 解耦。

位置判定是安全的依据：更早的图片一定在更早的请求里完整发过，模型已经看过，
所以它们可以被替换成占位符而不丢信息。边界由 user 消息确定；一旦确认不了
（没有任何 user 消息，或结构异常），返回 ``None``，调用方必须原样保留——
fail-open，不做猜测。
"""

from __future__ import annotations

import dataclasses
from collections.abc import Callable
from enum import Enum

from icarus.core.models.messages import ImagePart, Message, TextPart


class ImageTier(str, Enum):
    HOT = "hot"
    """本轮图片，保持原样。"""

    WARM = "warm"
    """最近若干轮内的图片，可以降一档后再发。"""

    COLD = "cold"
    """更早的图片，只保留占位符。"""


def plan_tiers(
    messages: list[Message] | tuple[Message, ...],
    *,
    warm_turns: int = 2,
) -> list[ImageTier] | None:
    """按位置给每条消息定档；无法确定轮次边界时返回 ``None``。

    轮次以 user 消息为界：最后一条 user 消息及其之后的消息属于本轮。
    """

    if warm_turns < 0:
        raise ValueError("warm_turns must be non-negative")
    boundaries = [index for index, message in enumerate(messages) if message.role == "user"]
    if not boundaries:
        return None

    current_start = boundaries[-1]
    tiers: list[ImageTier] = []
    turn = -1
    for index, message in enumerate(messages):
        if message.role == "user":
            turn += 1
        if index >= current_start:
            tiers.append(ImageTier.HOT)
        elif turn >= 0 and (len(boundaries) - 1 - turn) <= warm_turns:
            tiers.append(ImageTier.WARM)
        else:
            tiers.append(ImageTier.COLD)
    return tiers


def placeholder_text(image: ImagePart, tier: ImageTier) -> str:
    """确定性占位文本；带 asset id，模型可以重新打开。"""

    identifier = image.source
    return (
        f"[image {identifier} omitted: {tier.value} tier; "
        f're-open with view_image image_id="{identifier}" detail=low]'
    )


def apply_plan(
    messages: list[Message],
    tiers: list[ImageTier],
    *,
    demoter: Callable[[ImagePart], ImagePart | None] | None = None,
) -> list[Message]:
    """按定档结果重写图片；返回新列表，不修改入参。"""

    if len(tiers) != len(messages):
        raise ValueError("tiers must match messages")

    result: list[Message] = []
    for message, tier in zip(messages, tiers, strict=True):
        if tier is ImageTier.HOT or not any(
            isinstance(part, ImagePart) for part in message.content
        ):
            result.append(message)
            continue
        content = []
        for part in message.content:
            if not isinstance(part, ImagePart):
                content.append(part)
                continue
            replacement: TextPart | ImagePart
            if tier is ImageTier.WARM and demoter is not None:
                try:
                    demoted = demoter(part)
                except Exception:
                    demoted = None
                replacement = demoted if demoted is not None else TextPart(
                    placeholder_text(part, tier)
                )
            else:
                replacement = TextPart(placeholder_text(part, tier))
            content.append(replacement)
        result.append(dataclasses.replace(message, content=content))
    return result


def demote_all_for_compaction(
    messages: list[Message],
    *,
    demoter: Callable[[ImagePart], ImagePart | None] | None = None,
) -> list[Message]:
    """压缩前把图片全部降到占位符（或 warm 形态），摘要请求不再携带原图。"""

    return [
        _rewrite(message, ImageTier.COLD, demoter)
        if any(isinstance(part, ImagePart) for part in message.content)
        else message
        for message in messages
    ]


def _rewrite(
    message: Message,
    tier: ImageTier,
    demoter: Callable[[ImagePart], ImagePart | None] | None,
) -> Message:
    content = []
    for part in message.content:
        if not isinstance(part, ImagePart):
            content.append(part)
            continue
        demoted = None
        if demoter is not None:
            try:
                demoted = demoter(part)
            except Exception:
                demoted = None
        content.append(demoted if demoted is not None else TextPart(placeholder_text(part, tier)))
    return dataclasses.replace(message, content=content)
