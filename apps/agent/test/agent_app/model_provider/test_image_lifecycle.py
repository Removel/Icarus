import pytest

from agent_app.model_provider.image_lifecycle import (
    ImageTier,
    apply_plan,
    demote_all_for_compaction,
    placeholder_text,
    plan_tiers,
)
from icarus.core.models.messages import ImagePart, Message, TextPart


def image(name="a.png"):
    return ImagePart(f"assets/{name}", "asset", "image/png")


def user(text="q"):
    return Message("user", [TextPart(text)])


def tool_image(name="t.png"):
    return Message("tool", [image(name)])


def test_plan_tiers_marks_current_turn_hot():
    messages = [
        user("q1"),
        tool_image("a.png"),
        user("q2"),
        tool_image("b.png"),
        user("q3"),
        tool_image("c.png"),
    ]

    tiers = plan_tiers(messages, warm_turns=1)

    assert tiers[1] is ImageTier.COLD
    assert tiers[3] is ImageTier.WARM
    assert tiers[5] is ImageTier.HOT


def test_plan_tiers_warm_window_is_configurable():
    messages = [
        user("q1"),
        tool_image("a.png"),
        user("q2"),
        tool_image("b.png"),
        user("q3"),
    ]

    assert plan_tiers(messages, warm_turns=2)[1] is ImageTier.WARM
    assert plan_tiers(messages, warm_turns=0)[1] is ImageTier.COLD


def test_plan_tiers_fail_open_without_user_message():
    messages = [Message("assistant", [image("a.png")]), tool_image("b.png")]

    assert plan_tiers(messages, warm_turns=1) is None


def test_placeholder_is_deterministic_and_carries_id():
    part = image("abc.jpg")

    first = placeholder_text(part, ImageTier.COLD)
    second = placeholder_text(part, ImageTier.COLD)

    assert first == second
    assert "assets/abc.jpg" in first
    assert "cold" in first
    assert 'image_id="assets/abc.jpg"' in first


def test_apply_plan_demotes_warm_with_demoter():
    messages = [user("q1"), tool_image("a.png"), user("q2")]
    demoted = image("small.jpg")

    result = apply_plan(
        messages,
        [ImageTier.WARM, ImageTier.WARM, ImageTier.HOT],
        demoter=lambda part: demoted,
    )

    assert result[1].content == [demoted]
    # 入参不被修改
    assert messages[1].content[0].source == "assets/a.png"


def test_apply_plan_falls_back_to_placeholder_when_demoter_fails():
    def boom(part):
        raise RuntimeError("decode failed")

    result = apply_plan(
        [Message("assistant", [image("a.png")])],
        [ImageTier.WARM],
        demoter=boom,
    )

    assert isinstance(result[0].content[0], TextPart)
    assert "assets/a.png" in result[0].content[0].text


def test_apply_plan_rejects_length_mismatch():
    with pytest.raises(ValueError):
        apply_plan([user()], [])


def test_compaction_demotes_every_image():
    messages = [
        user("q1"),
        Message("assistant", [image("a.png")]),
        tool_image("b.png"),
        user("q2"),
    ]

    result = demote_all_for_compaction(messages)

    assert all(
        not isinstance(part, ImagePart)
        for message in result
        for part in message.content
    )
    assert "assets/a.png" in result[1].content[0].text
    assert "assets/b.png" in result[2].content[0].text
