"""发往模型前的图片整理：编码缓存与超限退役。

两个适配器共用：
- ``ImageEncoder``：按 ``(路径, mtime_ns, size)`` 做 LRU 缓存，避免每轮请求重读、
  重编码整段历史里的图片。
- ``prepare_outbound_images``：模型不支持视觉时把图片降级为文本占位；
  否则在超出 Provider 图片上限时从最旧的图片开始按整批退役。

退役策略参照 Hermes ``agent/image_eviction_policy.py``：只在超限时触发，
并按固定批量退役，使退役边界只在跨批时移动，尽量保住前缀的 prompt cache。
"""

from __future__ import annotations

import base64
import dataclasses
import math
import threading
from collections import OrderedDict
from collections.abc import Callable
from pathlib import Path

from icarus.core.models.messages import (
    ImageAssetUnavailableError,
    ImagePart,
    Message,
    TextPart,
)
from agent_app.model_provider.image_lifecycle import apply_plan, plan_tiers
from icarus.runtime.image_codec import probe_max_dimension

# Anthropic 单请求最多 100 张图、请求体 32MB；预算留出文本与 base64 余量。
OUTBOUND_IMAGE_HARD_LIMIT = 100
# 只要有一张图长边超过 2000px（或尺寸未知），Anthropic 收紧到 20 张。
OUTBOUND_IMAGE_LIMIT = 20
MANY_IMAGE_DIMENSION_LIMIT = 2000
OUTBOUND_IMAGE_BUDGET_BYTES = 24_000_000
# OpenAI 协议没有"大图收紧到 20 张"的规则，但兼容网关上限各异，
# 张数与预算仍取各家都能接受的保守值。
OPENAI_IMAGE_LIMIT = 100
OPENAI_IMAGE_BUDGET_BYTES = 24_000_000
IMAGE_EVICTION_BATCH = 8
OUTBOUND_IMAGE_FLOOR = 3

ENCODE_CACHE_ENTRIES = 128
ENCODE_CACHE_BYTES = 64 * 1024 * 1024

RETIRED_IMAGE_TEXT = (
    "[image omitted: retired from the request to stay within provider image limits]"
)
NO_VISION_IMAGE_TEXT = (
    "[image omitted: the current model does not accept image input]"
)


@dataclasses.dataclass(frozen=True)
class EncodedImage:
    media_type: str
    data: str
    """base64 文本。"""
    max_dimension: int | None
    """长边像素；无法从文件头读出时为 None。"""

    @property
    def payload_bytes(self) -> int:
        return len(self.data)


class ImageEncoder:
    """解析 asset 图片并缓存 base64 编码结果；线程安全。"""

    def __init__(
        self,
        *,
        max_entries: int = ENCODE_CACHE_ENTRIES,
        max_bytes: int = ENCODE_CACHE_BYTES,
    ) -> None:
        self._max_entries = max_entries
        self._max_bytes = max_bytes
        self._cache: OrderedDict[tuple[str, int, int], EncodedImage] = OrderedDict()
        self._cached_bytes = 0
        self._lock = threading.Lock()

    def encode(
        self, image: ImagePart, resolver: Callable[[ImagePart], Path] | None
    ) -> EncodedImage:
        if resolver is None:
            raise ImageAssetUnavailableError("image asset resolver is unavailable")
        path = resolver(image)
        if image.media_type is None:
            raise ImageAssetUnavailableError("image asset media type is unavailable")
        try:
            stat = path.stat()
        except OSError as error:
            raise ImageAssetUnavailableError("image asset is unavailable") from error
        key = (str(path), stat.st_mtime_ns, stat.st_size)
        with self._lock:
            cached = self._cache.get(key)
            if cached is not None and cached.media_type == image.media_type:
                self._cache.move_to_end(key)
                return cached
        try:
            raw = path.read_bytes()
        except OSError as error:
            raise ImageAssetUnavailableError("image asset is unavailable") from error
        encoded = EncodedImage(
            media_type=image.media_type,
            data=base64.b64encode(raw).decode("ascii"),
            max_dimension=probe_max_dimension(path),
        )
        with self._lock:
            previous = self._cache.pop(key, None)
            if previous is not None:
                self._cached_bytes -= previous.payload_bytes
            self._cache[key] = encoded
            self._cached_bytes += encoded.payload_bytes
            while self._cache and (
                len(self._cache) > self._max_entries
                or self._cached_bytes > self._max_bytes
            ):
                _, evicted = self._cache.popitem(last=False)
                self._cached_bytes -= evicted.payload_bytes
        return encoded

    def data_url(
        self, image: ImagePart, resolver: Callable[[ImagePart], Path] | None
    ) -> str:
        encoded = self.encode(image, resolver)
        return f"data:{encoded.media_type};base64,{encoded.data}"


# 进程内所有 LLM 实例共用同一份缓存：键含绝对路径与 mtime/size，
# 与 Provider 无关，多角色、多实例不再各占一份内存。
_SHARED_ENCODER = ImageEncoder()


def shared_image_encoder() -> ImageEncoder:
    return _SHARED_ENCODER


def prepare_outbound_images(
    messages: list[Message],
    *,
    supports_vision: bool,
    encoder: ImageEncoder,
    resolver: Callable[[ImagePart], Path] | None,
    image_limit: int = OUTBOUND_IMAGE_HARD_LIMIT,
    large_image_limit: int | None = None,
    budget_bytes: int = OUTBOUND_IMAGE_BUDGET_BYTES,
    demoter: Callable[[ImagePart], ImagePart | None] | None = None,
    warm_turns: int | None = None,
) -> list[Message]:
    """返回可直接转换为 Provider 请求的消息；不修改入参。

    ``large_image_limit`` 为 Provider 在出现大图（或尺寸未知）时收紧的张数上限；
    ``None`` 表示该 Provider 没有此规则。

    ``warm_turns`` 开启按轮次的生命周期：本轮图片原样保留，最近若干轮降档，
    更早的只留占位符。轮次边界无法确定时不做任何降级（fail-open）。
    """

    if warm_turns is not None:
        tiers = plan_tiers(messages, warm_turns=warm_turns)
        if tiers is not None:
            messages = apply_plan(messages, tiers, demoter=demoter)

    positions = [
        (message_index, part_index)
        for message_index, message in enumerate(messages)
        for part_index, part in enumerate(message.content)
        if isinstance(part, ImagePart)
    ]
    if not positions:
        return messages
    if not supports_vision:
        return _replace(messages, set(positions), NO_VISION_IMAGE_TEXT)

    sizes: list[int] = []
    many_image_safe = True
    for message_index, part_index in positions:
        image = messages[message_index].content[part_index]
        assert isinstance(image, ImagePart)
        if image.source_type == "url":
            sizes.append(0)
            many_image_safe = False
            continue
        try:
            encoded = encoder.encode(image, resolver)
        except ImageAssetUnavailableError:
            # 交给适配器在真正转换时报出原始错误；尺寸未知按大图处理，
            # 避免之后报错时退役边界意外放宽。
            sizes.append(0)
            many_image_safe = False
            continue
        sizes.append(encoded.payload_bytes)
        if (
            encoded.max_dimension is None
            or encoded.max_dimension > MANY_IMAGE_DIMENSION_LIMIT
        ):
            many_image_safe = False

    limit = (
        image_limit
        if many_image_safe or large_image_limit is None
        else min(image_limit, large_image_limit)
    )
    retire = retire_count(sizes, limit=limit, budget_bytes=budget_bytes)
    if retire == 0:
        return messages
    return _replace(messages, set(positions[:retire]), RETIRED_IMAGE_TEXT)


def retire_count(
    sizes: list[int],
    *,
    limit: int,
    budget_bytes: int = OUTBOUND_IMAGE_BUDGET_BYTES,
    batch: int = IMAGE_EVICTION_BATCH,
    floor: int = OUTBOUND_IMAGE_FLOOR,
) -> int:
    """从最旧开始需要退役的图片数；按整批取整，至少保留 ``floor`` 张。"""

    total = len(sizes)
    if total <= limit and sum(sizes) <= budget_bytes:
        return 0
    quantum = max(1, min(batch, limit - floor))
    max_retire = max(0, total - floor)
    retire = 0
    if total > limit:
        retire = math.ceil((total - limit) / quantum) * quantum
    while retire < max_retire and sum(sizes[retire:]) > budget_bytes:
        retire += quantum
    return min(retire, max_retire)


def _replace(
    messages: list[Message],
    positions: set[tuple[int, int]],
    text: str,
) -> list[Message]:
    result: list[Message] = []
    for message_index, message in enumerate(messages):
        if not any(index == message_index for index, _ in positions):
            result.append(message)
            continue
        content = [
            TextPart(text) if (message_index, part_index) in positions else part
            for part_index, part in enumerate(message.content)
        ]
        result.append(dataclasses.replace(message, content=content))
    return result
