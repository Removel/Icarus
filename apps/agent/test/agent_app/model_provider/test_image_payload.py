import dataclasses

from agent_app.model_provider.image_payload import (
    NO_VISION_IMAGE_TEXT,
    RETIRED_IMAGE_TEXT,
    ImageEncoder,
    prepare_outbound_images,
    retire_count,
)
from icarus.core.models.messages import ImagePart, Message, TextPart


def write_png(path, size=(64, 48)):
    from PIL import Image

    Image.new("RGB", size, (10, 20, 30)).save(path, "PNG")
    return path


def asset(name):
    return ImagePart(f"assets/{name}", "asset", "image/png")


def test_encoder_reuses_cached_encoding_until_file_changes(tmp_path):
    path = write_png(tmp_path / "a.png")
    reads = []

    def resolver(image):
        reads.append(image.source)
        return path

    encoder = ImageEncoder()
    first = encoder.encode(asset("a.png"), resolver)
    second = encoder.encode(asset("a.png"), resolver)

    assert first is second
    assert first.max_dimension == 64

    write_png(path, size=(80, 40))
    third = encoder.encode(asset("a.png"), resolver)

    assert third is not first
    assert third.max_dimension == 80


def test_encoder_evicts_least_recently_used(tmp_path):
    paths = {name: write_png(tmp_path / name) for name in ("a.png", "b.png", "c.png")}
    encoder = ImageEncoder(max_entries=2)

    def resolver(image):
        return paths[image.source.removeprefix("assets/")]

    a = encoder.encode(asset("a.png"), resolver)
    encoder.encode(asset("b.png"), resolver)
    encoder.encode(asset("c.png"), resolver)

    assert encoder.encode(asset("a.png"), resolver) is not a


def test_retire_count_retires_whole_batches_and_keeps_floor():
    assert retire_count([1] * 20, limit=20) == 0
    assert retire_count([1] * 21, limit=20) == 8
    assert retire_count([1] * 28, limit=20) == 8
    assert retire_count([1] * 29, limit=20) == 16
    assert retire_count([10] * 5, limit=20, budget_bytes=25) == 2
    assert retire_count([100] * 4, limit=20, budget_bytes=1) == 1


def test_retirement_is_stable_inside_a_batch():
    sizes = [1] * 21
    boundary = retire_count(sizes, limit=20)

    for extra in range(1, 8):
        assert retire_count(sizes + [1] * extra, limit=20) == boundary


def test_prepare_replaces_images_when_model_has_no_vision():
    messages = [
        Message(role="user", content=[TextPart("看图"), ImagePart("https://x/a.png")])
    ]

    result = prepare_outbound_images(
        messages, supports_vision=False, encoder=ImageEncoder(), resolver=None
    )

    assert result[0].content == [TextPart("看图"), TextPart(NO_VISION_IMAGE_TEXT)]
    assert isinstance(messages[0].content[1], ImagePart)


def test_prepare_retires_oldest_images_beyond_limit(tmp_path):
    path = write_png(tmp_path / "a.png")
    messages = [
        Message(role="tool", content=[TextPart(f"r{i}"), asset(f"{i}.png")], tool_call_id=str(i))
        for i in range(101)
    ]

    result = prepare_outbound_images(
        messages,
        supports_vision=True,
        encoder=ImageEncoder(),
        resolver=lambda image: path,
    )

    retired = [
        message
        for message in result
        if message.content[1] == TextPart(RETIRED_IMAGE_TEXT)
    ]
    assert len(retired) == 8
    assert result[:8] == retired
    assert isinstance(result[8].content[1], ImagePart)
    assert result[0] == dataclasses.replace(
        messages[0], content=[TextPart("r0"), TextPart(RETIRED_IMAGE_TEXT)]
    )


def test_prepare_uses_tight_limit_for_url_images():
    messages = [
        Message(role="user", content=[ImagePart(f"https://x/{i}.png")]) for i in range(21)
    ]

    result = prepare_outbound_images(
        messages,
        supports_vision=True,
        encoder=ImageEncoder(),
        resolver=None,
        large_image_limit=20,
    )

    assert sum(isinstance(m.content[0], ImagePart) for m in result) == 13


def test_prepare_ignores_large_image_rule_when_provider_has_none():
    messages = [
        Message(role="user", content=[ImagePart(f"https://x/{i}.png")]) for i in range(21)
    ]

    result = prepare_outbound_images(
        messages, supports_vision=True, encoder=ImageEncoder(), resolver=None
    )

    assert result is messages


def test_prepare_respects_provider_image_limit(tmp_path):
    path = write_png(tmp_path / "a.png")
    messages = [
        Message(role="user", content=[asset(f"{i}.png")]) for i in range(11)
    ]

    result = prepare_outbound_images(
        messages,
        supports_vision=True,
        encoder=ImageEncoder(),
        resolver=lambda image: path,
        image_limit=10,
    )

    # 量子 = min(8, 10 - 3) = 7，退役 7 张，保留 4 张。
    assert sum(isinstance(m.content[0], ImagePart) for m in result) == 4


def test_prepare_treats_unreadable_asset_as_large(tmp_path):
    from icarus.core.models.messages import ImageAssetUnavailableError

    path = write_png(tmp_path / "a.png")

    def resolver(image):
        if image.source == "assets/missing.png":
            raise ImageAssetUnavailableError("missing")
        return path

    messages = [Message(role="user", content=[asset("missing.png")])] + [
        Message(role="user", content=[asset(f"{i}.png")]) for i in range(20)
    ]

    result = prepare_outbound_images(
        messages,
        supports_vision=True,
        encoder=ImageEncoder(),
        resolver=resolver,
        large_image_limit=20,
    )

    assert result[0].content == [TextPart(RETIRED_IMAGE_TEXT)]


def test_adapters_share_one_encoder():
    from agent_app.model_provider.image_payload import shared_image_encoder

    assert shared_image_encoder() is shared_image_encoder()


def test_prepare_returns_input_when_within_limits(tmp_path):
    path = write_png(tmp_path / "a.png")
    messages = [Message(role="user", content=[asset("a.png")])]

    result = prepare_outbound_images(
        messages,
        supports_vision=True,
        encoder=ImageEncoder(),
        resolver=lambda image: path,
    )

    assert result is messages


def test_prepare_demotes_older_turns_by_position(tmp_path):
    path = write_png(tmp_path / "a.png")
    messages = [
        Message("user", [TextPart("q1")]),
        Message("assistant", [asset("old.png")]),
        Message("user", [TextPart("q2")]),
        Message("assistant", [asset("new.png")]),
    ]

    result = prepare_outbound_images(
        messages,
        supports_vision=True,
        encoder=ImageEncoder(),
        resolver=lambda image: path,
        warm_turns=0,
    )

    assert isinstance(result[1].content[0], TextPart)
    assert "assets/old.png" in result[1].content[0].text
    assert isinstance(result[3].content[0], ImagePart)


def test_prepare_fails_open_when_turn_boundary_unknown(tmp_path):
    path = write_png(tmp_path / "a.png")
    messages = [Message("assistant", [asset("a.png")])]

    result = prepare_outbound_images(
        messages,
        supports_vision=True,
        encoder=ImageEncoder(),
        resolver=lambda image: path,
        warm_turns=0,
    )

    assert isinstance(result[0].content[0], ImagePart)
