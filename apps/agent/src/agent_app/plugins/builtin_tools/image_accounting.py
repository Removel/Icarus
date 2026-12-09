"""view_image 的附着记账：同图去重次数、task 用量与会话配额。

两种实现，由工具在构造时选定一次，``invoke`` 里不再分支：

- :class:`LedgerAccounting`：importer 实现了 :class:`LedgerImporter`（生产环境的
  ``PersistenceSession``），用 SQLite 账本做索引查询，跨进程重启可靠；
- :class:`HistoryAccounting`：没有账本时（独立构造、测试）退回扫描当前 task
  消息里的 tool result JSON，并兼容升级前没有 ``dedupe_key`` 的旧结果。

预算按 **task** 累计：一个 task 是一次用户输入触发的完整 agent 运行。
"""

from __future__ import annotations

import json
from dataclasses import dataclass
from typing import Any, Protocol, runtime_checkable

from icarus.core.models.messages import ImagePart, Message


@dataclass(frozen=True)
class Usage:
    count: int
    bytes: int


@dataclass(frozen=True)
class AttachKey:
    """一次附着请求的身份。"""

    dedupe_key: str
    source_key: str
    """源字节的 sha256；兼容旧历史时使用。"""
    image_id: str | None
    detail: str
    image_format: str
    cropped: bool = False
    """带 region 的请求：只按完整 dedupe_key 比对，不走旧历史的宽松匹配。"""


@runtime_checkable
class LedgerImporter(Protocol):
    """带账本的 importer 需要提供的读写接口。"""

    def seen_image(self, render_key: str, task_id: str | None) -> int: ...

    def image_usage(self, task_id: str | None) -> Any: ...

    def session_image_usage(self) -> Any: ...

    def render_key_for(self, image_id: str) -> str | None: ...

    def record_image_ref(
        self,
        *,
        render_key: str,
        image: ImagePart,
        size_bytes: int,
        width: int | None = None,
        height: int | None = None,
        task_id: str | None = None,
    ) -> None: ...


class ImageAccounting(Protocol):
    durable: bool
    """计数是否跨进程可靠；为 ``False`` 时工具额外叠加进程内计数。"""

    def render_key_for(self, image_id: str) -> str | None: ...

    def seen(
        self, key: AttachKey, *, task_id: str | None, history: tuple[Message, ...]
    ) -> int: ...

    def task_usage(
        self, *, task_id: str | None, history: tuple[Message, ...]
    ) -> Usage: ...

    def session_usage(self) -> Usage | None: ...

    def record(
        self,
        *,
        dedupe_key: str,
        image: ImagePart,
        size_bytes: int,
        width: int,
        height: int,
        task_id: str | None,
    ) -> None: ...


def accounting_for(importer: object) -> ImageAccounting:
    if isinstance(importer, LedgerImporter):
        return LedgerAccounting(importer)
    return HistoryAccounting()


class LedgerAccounting:
    durable = True

    def __init__(self, ledger: LedgerImporter) -> None:
        self._ledger = ledger

    def render_key_for(self, image_id: str) -> str | None:
        stored = self._ledger.render_key_for(image_id)
        return stored if isinstance(stored, str) else None

    def seen(
        self, key: AttachKey, *, task_id: str | None, history: tuple[Message, ...]
    ) -> int:
        del history
        return self._ledger.seen_image(key.dedupe_key, task_id)

    def task_usage(
        self, *, task_id: str | None, history: tuple[Message, ...]
    ) -> Usage:
        del history
        usage = self._ledger.image_usage(task_id)
        return Usage(int(usage.count), int(usage.bytes))

    def session_usage(self) -> Usage | None:
        usage = self._ledger.session_image_usage()
        return Usage(int(usage.count), int(usage.bytes))

    def record(
        self,
        *,
        dedupe_key: str,
        image: ImagePart,
        size_bytes: int,
        width: int,
        height: int,
        task_id: str | None,
    ) -> None:
        self._ledger.record_image_ref(
            render_key=dedupe_key,
            image=image,
            size_bytes=size_bytes,
            width=width,
            height=height,
            task_id=task_id,
        )


class HistoryAccounting:
    """扫描 task 消息里已序列化的 view_image 结果。"""

    durable = False

    def render_key_for(self, image_id: str) -> str | None:
        del image_id
        return None

    def seen(
        self, key: AttachKey, *, task_id: str | None, history: tuple[Message, ...]
    ) -> int:
        del task_id
        count = 0
        shown_by_id = False
        for output in _embedded_outputs(history):
            if output.get("dedupe_key") == key.dedupe_key:
                count += 1
            elif key.cropped:
                # 裁剪视图的身份含区域，旧历史里不可能有同一视图，宽松匹配只会误判。
                continue
            elif "dedupe_key" not in output and output.get("sha256") == key.source_key:
                count += 1
            elif (
                key.image_id is not None
                and "region" not in output
                and output.get("asset") == key.image_id
                and output.get("detail") == key.detail
                and str(output.get("media_type") or "").endswith(key.image_format)
            ):
                # 用 id 重新打开同档位的图：历史里没有账本反查出的 render_key，
                # 按 asset + 档位 + 格式认定为同一渲染。
                shown_by_id = True
        return count + (1 if shown_by_id and count == 0 else 0)

    def task_usage(
        self, *, task_id: str | None, history: tuple[Message, ...]
    ) -> Usage:
        del task_id
        count = 0
        total = 0
        for output in _embedded_outputs(history):
            media_type = output.get("media_type")
            if not isinstance(media_type, str) or not media_type.startswith("image/"):
                continue
            count += 1
            try:
                total += int(output.get("bytes") or 0)
            except (TypeError, ValueError):
                pass
        return Usage(count, total)

    def session_usage(self) -> Usage | None:
        return None

    def record(self, **kwargs: Any) -> None:
        del kwargs


def _embedded_outputs(history: tuple[Message, ...]):
    """逐个产出 tool 消息里 ``embedded: true`` 的 view_image 输出。"""

    for message in history:
        if message.role != "tool":
            continue
        for part in message.content:
            text = getattr(part, "text", None)
            if not isinstance(text, str) or '"embedded": true' not in text:
                continue
            output = _tool_output(text)
            if output is not None and output.get("embedded") is True:
                yield output


def _tool_output(text: str) -> dict[str, Any] | None:
    try:
        value = json.loads(text)
    except (ValueError, TypeError):
        return None
    output = value.get("output") if isinstance(value, dict) else None
    return output if isinstance(output, dict) else None
