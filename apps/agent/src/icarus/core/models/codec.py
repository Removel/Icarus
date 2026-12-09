"""消息的 wire 编解码。

序列化集中在边界上，逻辑层只认类型化对象。封套带 ``schema_version``：
- 缺失视为 v1（历史快照）；
- 写入一律 v2；
- 不认识的 content 块落成 :class:`UnknownBlock` 并原样写回，绝不静默丢弃。
"""

from __future__ import annotations

from typing import Any, Mapping, cast

from icarus.core.models.messages import (
    ImagePart,
    Message,
    MessageRole,
    TextPart,
    ToolCall,
    UnknownBlock,
)

SCHEMA_VERSION = 2
_KNOWN_VERSIONS = frozenset({1, 2})


class UnsupportedSchemaVersion(ValueError):
    """消息封套的 schema_version 无法识别。"""


def _content_to_wire(part: Any) -> dict[str, Any]:
    if isinstance(part, TextPart):
        return {"type": "text", "text": part.text}
    if isinstance(part, ImagePart):
        return {
            "type": "image",
            "source": part.source,
            "source_type": part.source_type,
            "media_type": part.media_type,
        }
    if isinstance(part, UnknownBlock):
        return dict(part.raw)
    raise TypeError(f"Unsupported Message content: {type(part).__name__}")


def to_wire(message: Message) -> dict[str, Any]:
    return {
        "schema_version": SCHEMA_VERSION,
        "role": message.role,
        "content": [_content_to_wire(part) for part in message.content],
        "tool_calls": [
            {
                "id": call.id,
                "name": call.name,
                "arguments": dict(call.arguments),
            }
            for call in message.tool_calls
        ],
        "tool_call_id": message.tool_call_id,
    }


def messages_to_wire(messages: list[Message]) -> list[dict[str, Any]]:
    return [to_wire(message) for message in messages]


def _content_from_wire(value: Any) -> TextPart | ImagePart | UnknownBlock:
    if not isinstance(value, Mapping):
        raise ValueError("message content block must be an object")
    block_type = value.get("type")
    if block_type == "text":
        return TextPart(str(value.get("text", "")))
    if block_type == "image":
        source = value.get("source", value.get("url", ""))
        source_type = value.get("source_type", "url")
        if source_type not in {"url", "asset"}:
            raise ValueError("image source type is invalid")
        media_type = value.get("media_type")
        return ImagePart(
            source=str(source),
            source_type=source_type,
            media_type=str(media_type) if media_type is not None else None,
        )
    # 未知块原样保留；写回时字段不变。
    return UnknownBlock(dict(value))


def from_wire(value: Any) -> Message:
    if not isinstance(value, Mapping):
        raise ValueError("message state must be an object")

    version = value.get("schema_version", 1)
    if not isinstance(version, int) or isinstance(version, bool):
        raise UnsupportedSchemaVersion(f"invalid schema_version: {version!r}")
    if version not in _KNOWN_VERSIONS:
        raise UnsupportedSchemaVersion(
            f"unsupported message schema_version: {version}"
        )

    content_value = value.get("content")
    calls_value = value.get("tool_calls", [])
    if not isinstance(content_value, list) or not isinstance(calls_value, list):
        raise ValueError("message state has invalid collections")

    content = [_content_from_wire(block) for block in content_value]
    tool_calls = []
    for call in calls_value:
        if not isinstance(call, Mapping) or not isinstance(
            call.get("arguments"), Mapping
        ):
            raise ValueError("ToolCall state is invalid")
        tool_calls.append(
            ToolCall(
                str(call.get("id", "")),
                str(call.get("name", "")),
                dict(call["arguments"]),
            )
        )
    return Message(
        role=cast(MessageRole, value.get("role")),
        content=content,
        tool_calls=tool_calls,
        tool_call_id=(
            str(value["tool_call_id"])
            if value.get("tool_call_id") is not None
            else None
        ),
    )


def messages_from_wire(values: Any) -> list[Message]:
    if not isinstance(values, list):
        raise ValueError("messages state must be a list")
    return [from_wire(value) for value in values]
