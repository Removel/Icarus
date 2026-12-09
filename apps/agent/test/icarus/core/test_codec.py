import json

import pytest

from icarus.core.models.codec import (
    SCHEMA_VERSION,
    UnsupportedSchemaVersion,
    from_wire,
    messages_from_wire,
    messages_to_wire,
    to_wire,
)
from icarus.core.models.messages import ImagePart, Message, TextPart, UnknownBlock


def test_to_wire带版本封套():
    payload = to_wire(Message("user", [TextPart("hi")]))

    assert payload["schema_version"] == SCHEMA_VERSION
    assert payload["content"] == [{"type": "text", "text": "hi"}]


def test_缺失schema_version按v1读取():
    legacy = {
        "role": "user",
        "content": [{"type": "text", "text": "旧快照"}],
        "tool_calls": [],
        "tool_call_id": None,
    }

    message = from_wire(legacy)

    assert message.content[0] == TextPart("旧快照")


def test_未知块原样保留并写回():
    future = {
        "role": "user",
        "content": [
            {"type": "text", "text": "看视频"},
            {
                "type": "video",
                "source": "assets/v1.mp4",
                "duration_ms": 4200,
            },
        ],
    }

    message = from_wire(future)
    block = message.content[1]
    assert isinstance(block, UnknownBlock)
    assert block.raw == future["content"][1]

    rewritten = to_wire(message)
    assert rewritten["schema_version"] == SCHEMA_VERSION
    assert rewritten["content"][1] == future["content"][1]


def test_图片块往返不丢字段():
    message = Message(
        "user",
        [ImagePart("assets/a.jpg", "asset", "image/jpeg")],
    )

    payload = to_wire(message)
    restored = from_wire(json.loads(json.dumps(payload)))

    assert restored.content == [
        ImagePart("assets/a.jpg", "asset", "image/jpeg")
    ]


def test_不认识的版本直接报错():
    with pytest.raises(UnsupportedSchemaVersion):
        from_wire({"schema_version": 99, "role": "user", "content": []})


def test_批量往返保持顺序():
    messages = [
        Message("user", [TextPart("一")]),
        Message("assistant", [TextPart("二")]),
    ]

    restored = messages_from_wire(json.loads(json.dumps(messages_to_wire(messages))))

    assert [m.content[0] for m in restored] == [TextPart("一"), TextPart("二")]
