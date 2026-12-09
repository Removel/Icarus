"""图片生命周期的三条不变量。

1. bytes 永不进入 message plane：消息里只有引用；
2. 占位文本在相同输入下字节级稳定；
3. 当前轮图片永不降级。
"""

import base64
import dataclasses
import json

from PIL import Image

from agent_app.model_provider.image_lifecycle import (
    ImageTier,
    apply_plan,
    placeholder_text,
    plan_tiers,
)
from agent_app.model_provider.image_payload import (
    ImageEncoder,
    prepare_outbound_images,
)
from agent_app.plugins.blackboard.plugin import _serialize_message
from agent_app.plugins.persistence import (
    PersistenceRuntime,
    PersistenceSession,
    SessionIdentity,
)
from icarus.core.models.messages import ImagePart, Message, TextPart
from icarus.core.tools.result_budget import serialize_tool_result
from icarus.core.tools.types import ToolExecutionResult


def _session(tmp_path):
    workspace = tmp_path / "workspace"
    workspace.mkdir()
    runtime = PersistenceRuntime(tmp_path / "data", workspace)
    return PersistenceSession(runtime, SessionIdentity.create(workspace, "session-1"))


def _image(name="a.png", media_type="image/png"):
    return ImagePart(f"assets/{name}", "asset", media_type)


def _user(text="q"):
    return Message("user", [TextPart(text)])


def test_bytes_永不进入message_plane(tmp_path):
    session = _session(tmp_path)
    source = tmp_path / "picture.png"
    Image.new("RGB", (8, 8), (1, 2, 3)).save(source, "PNG")
    raw = source.read_bytes()
    part = session.import_image(source)

    # 结构上就不存在承载字节的字段
    assert {field.name for field in dataclasses.fields(ImagePart)} == {
        "source",
        "source_type",
        "media_type",
    }
    assert part.source.startswith("assets/")

    message = Message("assistant", [TextPart("看这张"), part])
    payload = json.dumps(_serialize_message(message), ensure_ascii=False)

    assert part.source in payload
    assert base64.b64encode(raw).decode() not in payload
    assert raw.hex() not in payload

    # 工具结果的序列化同样只带引用
    result = ToolExecutionResult(
        success=True, output={"asset": part.source}, images=(part,)
    )
    text = serialize_tool_result(result)
    assert part.source in text
    assert base64.b64encode(raw).decode() not in text


def test_占位文本字节级稳定():
    part = ImagePart("assets/abc123.jpg", "asset", "image/jpeg")
    expected = (
        "[image assets/abc123.jpg omitted: cold tier; "
        're-open with view_image image_id="assets/abc123.jpg" detail=low]'
    )

    assert placeholder_text(part, ImageTier.COLD) == expected
    # 相同输入、不同实例、重复调用都产出完全相同的字节
    variants = {
        placeholder_text(
            ImagePart("assets/abc123.jpg", "asset", "image/jpeg"), ImageTier.COLD
        ).encode()
        for _ in range(50)
    }
    assert variants == {expected.encode()}
    warm = placeholder_text(part, ImageTier.WARM)
    assert warm != expected
    assert "warm" in warm


def test_当前轮图片永不降级():
    messages = [
        _user("q1"),
        Message("tool", [_image("old.png")]),
        _user("q2"),
        Message("tool", [_image("new.png")]),
    ]
    tiers = plan_tiers(messages, warm_turns=1)
    assert tiers[1] is ImageTier.WARM
    assert tiers[3] is ImageTier.HOT

    demoted: list[str] = []

    def demoter(part):
        demoted.append(part.source)
        return ImagePart("assets/demoted.jpg", "asset", "image/jpeg")

    result = apply_plan(messages, tiers, demoter=demoter)

    assert demoted == ["assets/old.png"]
    # 当前轮沿用原对象，连替换都没有发生
    assert result[3].content[0] is messages[3].content[0]


def test_出站准备保留当前轮图片(tmp_path):
    source = tmp_path / "a.png"
    Image.new("RGB", (16, 16), (4, 5, 6)).save(source, "PNG")
    messages = [
        _user("q1"),
        Message("tool", [_image("old.png")]),
        _user("q2"),
        Message("assistant", [_image("new.png")]),
    ]

    result = prepare_outbound_images(
        messages,
        supports_vision=True,
        encoder=ImageEncoder(),
        resolver=lambda image: source,
        warm_turns=0,
        demoter=lambda part: ImagePart("assets/demoted.jpg", "asset", "image/jpeg"),
    )

    assert isinstance(result[3].content[0], ImagePart)
    assert result[3].content[0].source == "assets/new.png"
