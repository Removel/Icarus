import pytest

from agent_app.plugins.builtin_tools.view_image_tool import ViewImageTool
from icarus.core.models.messages import ImagePart


_WORKSPACE = None


@pytest.fixture(autouse=True)
def _workspace(tmp_path):
    """本地路径必须落在 workspace 内；测试默认把 tmp_path 当作 workspace。"""

    global _WORKSPACE
    _WORKSPACE = tmp_path
    yield
    _WORKSPACE = None


def make_tool(**kwargs):
    kwargs.setdefault("workspace", _WORKSPACE)
    return ViewImageTool(**kwargs)


class RecordingImporter:
    """记录每次导入的字节，替代真实 Session Asset 存储。"""

    def __init__(self) -> None:
        self.calls: list[tuple[bytes, str | None]] = []
        self.assets: dict[str, bytes] = {}

    def import_image_bytes(
        self, data: bytes, media_type: str | None = None
    ) -> ImagePart:
        self.calls.append((data, media_type))
        part = ImagePart(
            f"assets/{len(self.calls)}.jpg", "asset", media_type or "image/jpeg"
        )
        self.assets[part.source] = data
        return part

    def read_asset_bytes(self, asset: str) -> bytes:
        return self.assets[asset]


def write_image(path, size=(4000, 3000), color=(20, 120, 200)):
    from PIL import Image

    Image.new("RGB", size, color).save(path, "PNG")
    return path


def invoke(tool: ViewImageTool, **arguments):
    return tool.invoke(arguments)


def test_view_image_downscales_and_imports(tmp_path):
    source = write_image(tmp_path / "big.png")
    importer = RecordingImporter()
    tool = make_tool(importer=importer, max_dimension=1568)

    result = invoke(tool, path=str(source))

    assert result.success is True
    assert result.error is None
    assert len(result.images) == 1
    image = result.images[0]
    assert image.source_type == "asset"
    assert image.media_type == "image/jpeg"
    assert result.output["width"] <= 1568
    assert result.output["height"] <= 1568
    assert result.output["embedded"] is True
    assert result.output["resized"] is True
    data, media_type = importer.calls[0]
    assert media_type == "image/jpeg"
    assert data.startswith(b"\xff\xd8\xff")
    assert len(data) <= tool.max_bytes


def test_view_image_respects_byte_budget(tmp_path):
    from PIL import Image

    noise = Image.effect_noise((2000, 2000), 90).convert("RGB")
    source = tmp_path / "noise.png"
    noise.save(source, "PNG")
    importer = RecordingImporter()
    tool = make_tool(importer=importer, max_bytes=32 * 1024)

    result = invoke(tool, path=str(source), max_bytes=32 * 1024)

    assert result.success is True
    data, _ = importer.calls[0]
    assert len(data) <= 32 * 1024
    assert result.output["bytes"] == len(data)


def test_view_image_stops_reembedding_the_same_file(tmp_path):
    source = write_image(tmp_path / "same.png", size=(320, 240))
    importer = RecordingImporter()
    tool = make_tool(importer=importer, max_calls_per_image=2)

    first = invoke(tool, path=str(source))
    second = invoke(tool, path=str(source))
    third = invoke(tool, path=str(source))

    assert first.output["embedded"] is True
    assert second.output["embedded"] is True
    assert third.success is True
    assert third.output["embedded"] is False
    assert "already attached" in third.output["reason"]
    assert third.images == ()
    assert len(importer.calls) == 2


def test_view_image_restores_attach_count_from_task_messages(tmp_path):
    from icarus.core.models.messages import Message, TextPart
    from icarus.core.tools.result_budget import serialize_tool_result

    source = write_image(tmp_path / "same.png", size=(320, 240))
    first = make_tool(importer=RecordingImporter(), max_calls_per_image=1)
    embedded = first.invoke({"path": str(source)})
    history = (
        Message(
            role="tool",
            content=[TextPart(serialize_tool_result(embedded)), *embedded.images],
            tool_call_id="call-1",
        ),
    )

    # 新实例模拟进程重启：内存计数为空，但任务历史里已嵌入过一次。
    importer = RecordingImporter()
    rebuilt = make_tool(importer=importer, max_calls_per_image=1)
    again = rebuilt.invoke({"path": str(source)}, task_messages=history)

    assert again.output["embedded"] is False
    assert importer.calls == []


def test_view_image_crops_region(tmp_path):
    source = write_image(tmp_path / "crop.png", size=(800, 600))
    tool = make_tool(importer=RecordingImporter(), max_dimension=4096)

    result = invoke(
        tool,
        path=str(source),
        region={"left": 10, "top": 20, "right": 410, "bottom": 320},
    )

    assert result.success is True
    assert result.output["width"] == 400
    assert result.output["height"] == 300


def test_view_image_rejects_invalid_arguments(tmp_path):
    source = write_image(tmp_path / "ok.png", size=(32, 32))
    tool = make_tool(importer=RecordingImporter())

    for arguments in (
        {"path": str(source), "url": "https://example.com/a.png"},
        {},
        {"path": str(source), "unknown": True},
        {"path": str(source), "detail": "max"},
        {"path": str(source), "max_bytes": 1},
        {"path": str(source), "region": {"left": 5, "top": 0, "right": 5, "bottom": 9}},
    ):
        result = tool.invoke(arguments)
        assert result.success is False
        assert result.error_code == "invalid_arguments"


def test_view_image_reports_missing_file(tmp_path):
    tool = make_tool(importer=RecordingImporter())

    result = invoke(tool, path=str(tmp_path / "missing.png"))

    assert result.success is False
    assert "does not exist" in result.error


def test_view_image_requires_asset_store(tmp_path):
    source = write_image(tmp_path / "ok.png", size=(64, 64))
    tool = make_tool(importer=None)

    result = invoke(tool, path=str(source))

    assert result.success is False
    assert "asset store" in result.error


def test_view_image_can_be_disabled(tmp_path):
    source = write_image(tmp_path / "ok.png", size=(64, 64))
    tool = make_tool(importer=RecordingImporter(), enabled=False)

    result = invoke(tool, path=str(source))

    assert result.success is False
    assert "disabled" in result.error


def test_view_image_runs_in_parallel():
    tool = make_tool(importer=RecordingImporter())

    assert tool.can_run_parallel({"path": "a.png"}) is True
    assert tool.definition.name == "view_image"


def test_view_image_reports_token_estimate(tmp_path):
    import math

    source = write_image(tmp_path / "tokens.png", size=(1400, 700))
    tool = make_tool(importer=RecordingImporter(), max_dimension=4096)

    result = invoke(tool, path=str(source))

    expected = math.ceil(result.output["width"] * result.output["height"] / 750)
    assert result.output["estimated_tokens"] == expected


def test_view_image_dedupes_by_content_not_path(tmp_path):
    first = write_image(tmp_path / "a.png", size=(200, 120), color=(1, 2, 3))
    second = tmp_path / "b.png"
    second.write_bytes(first.read_bytes())
    tool = make_tool(importer=RecordingImporter(), max_calls_per_image=1)

    one = invoke(tool, path=str(first))
    two = invoke(tool, path=str(second))

    assert one.output["embedded"] is True
    assert two.output["embedded"] is False
    assert two.output["source"].endswith("b.png")


def test_view_image_marks_content_untrusted(tmp_path):
    source = write_image(tmp_path / "mark.png", size=(120, 80))
    tool = make_tool(importer=RecordingImporter())

    result = invoke(tool, path=str(source))

    assert result.output["untrusted"] is True
    assert "untrusted" in result.output["note"]
    assert len(result.output["sha256"]) == 64
    assert result.output["captured_at"]
    assert result.output["source_mtime"]


def test_view_image_refuses_when_model_has_no_vision(tmp_path):
    source = write_image(tmp_path / "a.png", size=(120, 80))
    importer = RecordingImporter()
    tool = make_tool(importer=importer, supports_vision=False)

    result = invoke(tool, path=str(source))

    assert result.success is False
    assert "does not accept image input" in result.error
    assert importer.calls == []
    assert "不可用" in tool.definition.description


@pytest.mark.parametrize(
    "address",
    ["127.0.0.1", "10.0.0.5", "192.168.1.1", "100.64.0.1", "::1", "fe80::1"],
)
def test_view_image_blocks_private_urls(address):
    tool = make_tool(
        importer=RecordingImporter(), resolver=lambda host, port: [address]
    )

    result = invoke(tool, url="http://images.example/a.png")

    assert result.success is False
    assert "private address" in result.error


@pytest.mark.parametrize(
    "address", ["169.254.169.254", "::ffff:169.254.169.254", "fd00:ec2::254"]
)
def test_view_image_always_blocks_metadata(address):
    tool = make_tool(
        importer=RecordingImporter(),
        allow_private_urls=True,
        resolver=lambda host, port: [address],
    )

    result = invoke(tool, url="http://images.example/a.png")

    assert result.success is False
    assert "metadata" in result.error


def test_view_image_blocks_metadata_hostname():
    tool = make_tool(
        importer=RecordingImporter(),
        allow_private_urls=True,
        resolver=lambda host, port: ["8.8.8.8"],
    )

    result = invoke(tool, url="http://metadata.google.internal/computeMetadata/v1/")

    assert result.success is False
    assert "not allowed" in result.error


def test_view_image_validates_redirect_target(tmp_path, monkeypatch):
    from agent_app.plugins.builtin_tools import url_safety

    resolved = {"public.example": "93.184.216.34", "internal.example": "10.0.0.7"}
    monkeypatch.setattr(
        url_safety,
        "_get_once",
        lambda url, **kwargs: (302, {"Location": "http://internal.example/x.png"}, b""),
    )
    monkeypatch.setattr(
        url_safety, "_resolve", lambda host, port: [resolved[host]]
    )

    with pytest.raises(url_safety.UnsafeUrlError, match="private address"):
        url_safety.fetch_image_bytes("http://public.example/a.png")


def _serve_png(tmp_path):
    import http.server
    import threading

    from PIL import Image

    Image.new("RGB", (8, 8), "blue").save(tmp_path / "a.png")
    data = (tmp_path / "a.png").read_bytes()

    class Handler(http.server.BaseHTTPRequestHandler):
        def do_GET(self):
            self.send_response(200)
            self.send_header("Content-Type", "image/png")
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)

        def log_message(self, *args):
            pass

    server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    return server


def test_fetch_image_bytes_connects_to_checked_address(tmp_path):
    from agent_app.plugins.builtin_tools import url_safety

    server = _serve_png(tmp_path)
    try:
        data = url_safety.fetch_image_bytes(
            f"http://img.test:{server.server_port}/a.png",
            allow_private=True,
            resolver=lambda host, port: ["127.0.0.1"],
            timeout=5,
        )
        assert data.startswith(b"\x89PNG")
    finally:
        server.shutdown()


def test_fetch_image_bytes_blocks_dns_rebinding(tmp_path):
    from agent_app.plugins.builtin_tools import url_safety

    server = _serve_png(tmp_path)
    answers = iter([["93.184.216.34"], ["127.0.0.1"]])
    resolver = lambda host, port: next(answers)
    url = f"http://rebind.test:{server.server_port}/a.png"
    try:
        with pytest.raises(url_safety.UnsafeUrlError, match="private address"):
            url_safety.fetch_image_bytes(url, resolver=resolver, timeout=5)
    finally:
        server.shutdown()


def test_fetch_image_bytes_ignores_environment_proxy(monkeypatch):
    from urllib.request import ProxyHandler

    from agent_app.plugins.builtin_tools import url_safety

    monkeypatch.setenv("HTTP_PROXY", "http://10.0.0.1:3128")
    monkeypatch.setenv("HTTPS_PROXY", "http://10.0.0.1:3128")
    opener = url_safety._strict_opener(allow_private=False, resolver=None)

    proxies = [h for h in opener.handlers if isinstance(h, ProxyHandler)]
    assert all(h.proxies == {} for h in proxies)
    assert not any(hasattr(h, "proxy_open") for h in opener.handlers)


def test_view_image_rejects_pixel_bombs(tmp_path, monkeypatch):
    from icarus.runtime import image_codec

    monkeypatch.setattr(image_codec, "MAX_SOURCE_PIXELS", 100 * 100)
    source = write_image(tmp_path / "bomb.png", size=(101, 100))
    importer = RecordingImporter()
    tool = make_tool(importer=importer)

    result = invoke(tool, path=str(source))

    assert result.success is False
    assert "pixels" in result.error
    assert importer.calls == []


def test_view_image_rejects_too_many_frames(tmp_path, monkeypatch):
    from PIL import Image

    from icarus.runtime import image_codec

    monkeypatch.setattr(image_codec, "MAX_SOURCE_FRAMES", 2)
    source = tmp_path / "anim.gif"
    frames = [Image.new("RGB", (32, 32), (i * 40, 0, 0)) for i in range(3)]
    frames[0].save(source, save_all=True, append_images=frames[1:])
    tool = make_tool(importer=RecordingImporter())

    result = invoke(tool, path=str(source))

    assert result.success is False
    assert "frames" in result.error


def test_view_image_explains_missing_heic_codec(tmp_path, monkeypatch):
    from icarus.runtime import image_codec

    monkeypatch.setattr(image_codec, "_codecs_registered", True)
    source = tmp_path / "photo.heic"
    source.write_bytes(b"\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1heic" + b"\x00" * 64)
    tool = make_tool(importer=RecordingImporter())

    result = invoke(tool, path=str(source))

    assert result.success is False
    assert "pillow-heif" in result.error


def test_view_image_small_source_is_not_marked_resized(tmp_path):
    source = write_image(tmp_path / "small.png", size=(300, 200))
    tool = make_tool(importer=RecordingImporter())

    result = invoke(tool, path=str(source))

    assert result.output["resized"] is False


def test_view_image_parallel_calls_respect_attach_limit(tmp_path):
    import threading

    source = write_image(tmp_path / "same.png", size=(200, 120))
    importer = RecordingImporter()
    tool = make_tool(importer=importer, max_calls_per_image=1)
    barrier = threading.Barrier(8)
    results = []

    def run():
        barrier.wait()
        results.append(invoke(tool, path=str(source)))

    threads = [threading.Thread(target=run) for _ in range(8)]
    for thread in threads:
        thread.start()
    for thread in threads:
        thread.join()

    embedded = [result for result in results if result.output["embedded"]]
    assert len(embedded) == 1
    assert len(importer.calls) == 1


def test_view_image_releases_reservation_on_failure(tmp_path):
    source = write_image(tmp_path / "a.png", size=(200, 120))

    class FailingImporter(RecordingImporter):
        def import_image_bytes(self, data, media_type=None):
            raise OSError("disk full")

    tool = make_tool(importer=FailingImporter(), max_calls_per_image=1)
    assert invoke(tool, path=str(source)).success is False

    tool.importer = RecordingImporter()
    result = invoke(tool, path=str(source))

    assert result.output["embedded"] is True


def _history(*results):
    from icarus.core.models.messages import Message, TextPart
    from icarus.core.tools.result_budget import serialize_tool_result

    return tuple(
        Message(
            role="tool",
            content=[TextPart(serialize_tool_result(result)), *result.images],
            tool_call_id=f"call-{index}",
        )
        for index, result in enumerate(results)
    )


def test_view_image_low_is_cheaper_than_high(tmp_path):
    source = write_image(tmp_path / "scene.png", size=(3000, 2000))
    importer = RecordingImporter()
    tool = make_tool(importer=importer)

    low = invoke(tool, path=str(source), detail="low")
    high = invoke(tool, path=str(source), detail="high")

    assert low.output["detail"] == "low"
    assert high.output["detail"] == "high"
    assert low.output["width"] <= 768
    assert high.output["width"] > low.output["width"]
    assert high.output["estimated_tokens"] > low.output["estimated_tokens"]
    assert len(importer.calls) == 2


def test_view_image_dedupes_same_rendering_within_task(tmp_path):
    source = write_image(tmp_path / "a.png", size=(400, 300))
    importer = RecordingImporter()
    tool = make_tool(importer=importer)

    first = invoke(tool, path=str(source))
    second = tool.invoke({"path": str(source)}, task_messages=_history(first))

    assert first.output["embedded"] is True
    assert second.output["embedded"] is False
    assert "already attached" in second.output["reason"]
    assert second.images == ()
    assert len(importer.calls) == 1


def test_view_image_allows_high_after_low_in_same_task(tmp_path):
    source = write_image(tmp_path / "a.png", size=(900, 700))
    importer = RecordingImporter()
    tool = make_tool(importer=importer)

    low = invoke(tool, path=str(source), detail="low")
    high = tool.invoke(
        {"path": str(source), "detail": "high"}, task_messages=_history(low)
    )

    assert low.output["embedded"] is True
    assert high.output["embedded"] is True
    assert low.output["dedupe_key"] != high.output["dedupe_key"]
    assert len(importer.calls) == 2


def test_view_image_enforces_task_image_budget(tmp_path):
    tool = make_tool(importer=RecordingImporter(), max_task_images=2)
    first = invoke(tool, path=str(write_image(tmp_path / "a.png", size=(80, 80))))
    second = invoke(tool, path=str(write_image(tmp_path / "b.png", size=(90, 90))))

    blocked = tool.invoke(
        {"path": str(write_image(tmp_path / "c.png", size=(70, 70)))},
        task_messages=_history(first, second),
    )

    assert blocked.success is False
    assert "task image budget" in blocked.error


def test_view_image_enforces_task_byte_budget(tmp_path):
    from PIL import Image

    noise = Image.effect_noise((800, 800), 90).convert("RGB")
    source = tmp_path / "noise.png"
    noise.save(source, "PNG")
    tool = make_tool(
        importer=RecordingImporter(), max_task_bytes=20 * 1024
    )

    result = invoke(tool, path=str(source))

    assert result.success is False
    assert "per-task byte budget" in result.error


def test_view_image_clamps_request_to_tier(tmp_path):
    source = write_image(tmp_path / "a.png", size=(1200, 900))
    tool = make_tool(importer=RecordingImporter(), low_bytes=32 * 1024)

    result = invoke(tool, path=str(source), max_bytes=500_000)

    assert result.success is True
    assert result.output["budget_bytes"] == 32 * 1024


def test_view_image_supports_webp(tmp_path):
    source = write_image(tmp_path / "a.png", size=(320, 240))
    importer = RecordingImporter()
    tool = make_tool(importer=importer, image_format="webp")

    result = invoke(tool, path=str(source))

    assert result.output["media_type"] == "image/webp"
    data, media_type = importer.calls[0]
    assert media_type == "image/webp"
    assert data[:4] == b"RIFF"
    assert data[8:12] == b"WEBP"


def test_view_image_strips_exif_and_alpha(tmp_path):
    from PIL import Image

    source = tmp_path / "meta.png"
    image = Image.new("RGBA", (64, 64), (255, 0, 0, 128))
    exif = Image.Exif()
    exif[0x010F] = "TestCam"
    exif[0x0110] = "TestModel"
    image.save(source, "PNG", exif=exif)
    importer = RecordingImporter()
    tool = make_tool(importer=importer)

    result = invoke(tool, path=str(source))

    assert result.success is True
    data, _ = importer.calls[0]
    assert data.startswith(b"\xff\xd8")
    assert b"Exif" not in data
    assert b"TestCam" not in data
    assert b"TestModel" not in data


def test_view_image_reuses_asset_id_without_resending(tmp_path):
    source = write_image(tmp_path / "a.png", size=(400, 300))
    importer = RecordingImporter()
    tool = make_tool(importer=importer)

    first = invoke(tool, path=str(source))
    image_id = first.images[0].source
    again = tool.invoke({"image_id": image_id}, task_messages=_history(first))

    assert again.success is True
    assert again.output["embedded"] is False
    assert "already attached" in again.output["reason"]
    assert again.images == ()
    assert len(importer.calls) == 1


def test_view_image_reopens_asset_with_high_detail(tmp_path):
    source = write_image(tmp_path / "a.png", size=(1600, 1200))
    importer = RecordingImporter()
    tool = make_tool(importer=importer)

    first = invoke(tool, path=str(source), detail="low")
    image_id = first.images[0].source
    high = tool.invoke(
        {"image_id": image_id, "detail": "high"}, task_messages=_history(first)
    )

    assert high.output["embedded"] is True
    assert high.output["detail"] == "high"
    assert high.images[0].source != image_id
    assert len(importer.calls) == 2


def test_view_image_reports_unknown_asset_id(tmp_path):
    tool = make_tool(importer=RecordingImporter())

    result = invoke(tool, image_id="assets/missing.jpg")

    assert result.success is False
    assert "unavailable" in result.error


def test_view_image_rejects_multiple_sources(tmp_path):
    source = write_image(tmp_path / "a.png", size=(32, 32))
    tool = make_tool(importer=RecordingImporter())

    result = invoke(tool, path=str(source), image_id="assets/a.jpg")

    assert result.error_code == "invalid_arguments"


def test_view_image_accepts_image_data_url():
    import base64
    import io

    from PIL import Image

    buffer = io.BytesIO()
    Image.new("RGB", (64, 48), (1, 2, 3)).save(buffer, "PNG")
    url = "data:image/png;base64," + base64.b64encode(buffer.getvalue()).decode()
    tool = make_tool(importer=RecordingImporter())

    result = invoke(tool, url=url)

    assert result.success is True
    assert result.output["embedded"] is True
    assert result.output["source"] == "data:image"


def test_view_image_rejects_non_image_data_url():
    tool = make_tool(importer=RecordingImporter())

    result = invoke(tool, url="data:text/html;base64,PGh0bWw+")

    assert result.success is False
    assert "image/*" in result.error


def test_view_image_rejects_path_outside_workspace(tmp_path):
    workspace = tmp_path / "ws"
    workspace.mkdir()
    outside = write_image(tmp_path / "outside.png", size=(32, 32))
    tool = make_tool(importer=RecordingImporter(), workspace=workspace)

    result = invoke(tool, path=str(outside))

    assert result.success is False
    assert "escapes the workspace" in result.error


def test_view_image_accepts_relative_path_inside_workspace(tmp_path):
    workspace = tmp_path / "ws"
    workspace.mkdir()
    write_image(workspace / "a.png", size=(32, 32))
    tool = make_tool(importer=RecordingImporter(), workspace=workspace)

    result = invoke(tool, path="a.png")

    assert result.success is True


def test_view_image_accepts_file_url_inside_workspace(tmp_path):
    workspace = tmp_path / "ws"
    workspace.mkdir()
    source = write_image(workspace / "a.png", size=(32, 32))
    tool = make_tool(importer=RecordingImporter(), workspace=workspace)

    result = invoke(tool, url=source.resolve().as_uri())

    assert result.success is True


def test_view_image_rejects_file_url_outside_workspace(tmp_path):
    workspace = tmp_path / "ws"
    workspace.mkdir()
    outside = write_image(tmp_path / "outside.png", size=(32, 32))
    tool = make_tool(importer=RecordingImporter(), workspace=workspace)

    result = invoke(tool, url=outside.resolve().as_uri())

    assert result.success is False
    assert "escapes the workspace" in result.error


def test_view_image_rejects_non_image_bytes_before_decode(tmp_path):
    path = tmp_path / "fake.png"
    path.write_bytes(b"\x00" * 64)
    tool = make_tool(importer=RecordingImporter())

    result = invoke(tool, path=str(path))

    assert result.success is False
    assert "not a supported image" in result.error


def test_fetch_image_bytes_stops_after_max_redirects(monkeypatch):
    from agent_app.plugins.builtin_tools import url_safety

    calls = []

    def fake_get(url, **kwargs):
        calls.append(url)
        return 302, {"Location": "/next"}, b""

    monkeypatch.setattr(url_safety, "_get_once", fake_get)
    monkeypatch.setattr(
        url_safety,
        "_resolve",
        lambda host, port: ["93.184.216.34"],
    )

    with pytest.raises(url_safety.UnsafeUrlError, match="exceeded"):
        url_safety.fetch_image_bytes("http://img.test/a.png", max_redirects=2)

    assert len(calls) == 3


def test_fetch_image_bytes_rejects_redirect_to_private(monkeypatch):
    from agent_app.plugins.builtin_tools import url_safety

    def fake_get(url, **kwargs):
        return 302, {"Location": "http://internal.test/secret.png"}, b""

    monkeypatch.setattr(url_safety, "_get_once", fake_get)
    monkeypatch.setattr(
        url_safety,
        "_resolve",
        lambda host, port: (
            ["10.0.0.7"] if host == "internal.test" else ["93.184.216.34"]
        ),
    )

    with pytest.raises(url_safety.UnsafeUrlError, match="private address"):
        url_safety.fetch_image_bytes("http://public.test/a.png")


def test_view_image_records_query_intent(tmp_path):
    source = write_image(tmp_path / "a.png", size=(320, 240))
    tool = make_tool(importer=RecordingImporter())

    result = invoke(tool, path=str(source), query="  报错堆栈第一行是什么  ")

    assert result.success is True
    assert result.output["query"] == "报错堆栈第一行是什么"
    assert "query" in tool.definition.input_schema["properties"]


def test_view_image_rejects_overlong_query(tmp_path):
    source = write_image(tmp_path / "a.png", size=(32, 32))
    tool = make_tool(importer=RecordingImporter())

    result = invoke(tool, path=str(source), query="x" * 201)

    assert result.error_code == "invalid_arguments"
    assert "200" in result.error


def test_view_image_query_does_not_defeat_dedupe(tmp_path):
    source = write_image(tmp_path / "a.png", size=(320, 240))
    importer = RecordingImporter()
    tool = make_tool(importer=importer)

    first = invoke(tool, path=str(source), query="图里有什么")
    again = tool.invoke(
        {"image_id": first.images[0].source, "query": "标题是什么"},
        task_messages=_history(first),
    )

    assert again.output["embedded"] is False
    assert again.output["query"] == "标题是什么"
    assert len(importer.calls) == 1


class LedgerImporter(RecordingImporter):
    """用真实账本替代消息扫描，验证作用域语义。"""

    def __init__(self, ledger) -> None:
        super().__init__()
        self.ledger = ledger

    def seen_image(self, render_key, task_id):
        return self.ledger.seen(render_key, task_id=task_id)

    def image_usage(self, task_id):
        return self.ledger.usage(task_id=task_id)

    def session_image_usage(self):
        return self.ledger.session_usage()

    def render_key_for(self, image_id):
        return self.ledger.render_key_for(image_id)

    def record_image_ref(
        self, *, render_key, image, size_bytes, width=None, height=None,
        task_id=None, **kwargs,
    ):
        self.ledger.record(
            image_id=image.source,
            render_key=render_key,
            size_bytes=size_bytes,
            width=width,
            height=height,
            mime=image.media_type,
            task_id=task_id,
        )


def test_view_image_ledger_scopes_seen_to_task(tmp_path):
    from icarus.runtime.image_ledger import ImageLedger

    ledger = ImageLedger(tmp_path / "images.db")
    source = write_image(tmp_path / "a.png", size=(320, 240))
    tool = make_tool(importer=LedgerImporter(ledger))

    first = tool.invoke({"path": str(source)}, task_id="task-a")
    again = tool.invoke({"path": str(source)}, task_id="task-a")
    other = tool.invoke({"path": str(source)}, task_id="task-b")

    assert first.output["embedded"] is True
    # 同一 task：账本命中，不再扫描消息体
    assert again.output["embedded"] is False
    # 身份是内容，但"看过"属于会话作用域：另一个 task 仍然可以附着
    assert other.output["embedded"] is True
    assert ledger.seen(first.output["dedupe_key"], task_id="task-a") == 1


def test_view_image_ledger_reuses_render_key_for_image_id(tmp_path):
    from icarus.runtime.image_ledger import ImageLedger

    ledger = ImageLedger(tmp_path / "images.db")
    source = write_image(tmp_path / "a.png", size=(640, 480))
    tool = make_tool(importer=LedgerImporter(ledger))

    first = tool.invoke({"path": str(source)}, task_id="task-a")
    image_id = first.images[0].source
    again = tool.invoke({"image_id": image_id}, task_id="task-a")

    assert again.output["embedded"] is False
    assert again.output["dedupe_key"] == first.output["dedupe_key"]


def _write_text_screenshot(path, size=(1200, 800)):
    from PIL import Image, ImageDraw

    image = Image.new("RGB", size, "white")
    draw = ImageDraw.Draw(image)
    for y in range(20, size[1] - 20, 40):
        for x in range(20, size[0] - 20, 60):
            draw.rectangle([x, y, x + 40, y + 18], fill="black")
    image.save(path, "PNG")
    return path


def test_view_image_text_screenshot_prefers_lossless(tmp_path):
    source = _write_text_screenshot(tmp_path / "screen.png")
    importer = RecordingImporter()
    tool = make_tool(importer=importer)

    result = invoke(tool, path=str(source))

    assert result.success is True
    assert result.output["lossless"] is True
    assert result.output["media_type"] in {"image/png", "image/webp"}
    data, _ = importer.calls[0]
    assert data.startswith(b"\x89PNG") or data[8:12] == b"WEBP"


def test_view_image_photo_stays_lossy(tmp_path):
    from PIL import Image

    noise = Image.effect_noise((800, 600), 90).convert("RGB")
    source = tmp_path / "photo.png"
    noise.save(source, "PNG")
    tool = make_tool(importer=RecordingImporter())

    result = invoke(tool, path=str(source))

    assert result.success is True
    assert result.output["lossless"] is False
    assert result.output["media_type"] == "image/jpeg"


def test_view_image_lossless_policy_never_forces_lossy(tmp_path):
    source = _write_text_screenshot(tmp_path / "screen.png", size=(600, 400))
    tool = make_tool(
        importer=RecordingImporter(), lossless_policy="never"
    )

    result = invoke(tool, path=str(source))

    assert result.output["lossless"] is False


def test_view_image_crop_without_downscale_is_not_resized(tmp_path):
    source = write_image(tmp_path / "crop.png", size=(800, 600))
    tool = make_tool(importer=RecordingImporter(), max_dimension=4096)

    result = invoke(
        tool,
        path=str(source),
        region={"left": 10, "top": 10, "right": 410, "bottom": 310},
    )

    assert result.output["width"] == 400
    assert result.output["resized"] is False


def test_view_image_downscale_is_resized(tmp_path):
    source = write_image(tmp_path / "big.png", size=(4000, 3000))
    tool = make_tool(importer=RecordingImporter())

    result = invoke(tool, path=str(source))

    assert result.output["resized"] is True


def test_view_image_reports_machine_readable_error_codes(tmp_path):
    tool = make_tool(importer=RecordingImporter())

    missing = invoke(tool, path=str(tmp_path / "missing.png"))
    assert missing.error_code == "source_unavailable"

    broken = tmp_path / "broken.png"
    broken.write_bytes(b"\x00" * 32)
    unsupported = invoke(tool, path=str(broken))
    assert unsupported.error_code == "encode_failed"

    no_vision = make_tool(
        importer=RecordingImporter(), supports_vision=False
    ).invoke({"path": str(broken)})
    assert no_vision.error_code == "vision_unsupported"


def test_view_image_enforces_session_quota(tmp_path):
    from icarus.runtime.image_ledger import ImageLedger

    ledger = ImageLedger(tmp_path / "images.db")
    importer = LedgerImporter(ledger)
    tool = make_tool(importer=importer, max_session_images=1)

    first = tool.invoke(
        {"path": str(write_image(tmp_path / "a.png", size=(80, 80)))},
        task_id="task-a",
    )
    blocked = tool.invoke(
        {"path": str(write_image(tmp_path / "b.png", size=(90, 90)))},
        task_id="task-b",
    )

    assert first.output["embedded"] is True
    assert blocked.success is False
    assert blocked.error_code == "budget_exceeded"
    assert "session image quota" in blocked.error



def test_view_image_without_workspace_refuses_local_paths(tmp_path):
    source = write_image(tmp_path / "a.png", size=(32, 32))
    tool = ViewImageTool(importer=RecordingImporter(), workspace=None)

    by_path = invoke(tool, path=str(source))
    by_file_url = invoke(tool, url=source.resolve().as_uri())

    for result in (by_path, by_file_url):
        assert result.success is False
        assert result.error_code == "source_unavailable"
        assert "no workspace" in result.error
    assert "path 与 file:// 不可用" in tool.definition.description


def test_view_image_reports_mtime_of_the_file_it_read(tmp_path, monkeypatch):
    import os

    workspace = tmp_path / "ws"
    workspace.mkdir()
    source = write_image(workspace / "a.png", size=(32, 32))
    os.utime(source, (1_600_000_000, 1_600_000_000))
    # cwd 下放一个同名文件：旧实现会按 cwd 取到它的 mtime。
    elsewhere = tmp_path / "cwd"
    elsewhere.mkdir()
    write_image(elsewhere / "a.png", size=(32, 32))
    monkeypatch.chdir(elsewhere)
    tool = ViewImageTool(importer=RecordingImporter(), workspace=workspace)

    result = invoke(tool, path="a.png")

    assert result.output["source"] == str(source.resolve())
    assert result.output["source_mtime"].startswith("2020-09-13")


def test_view_image_reports_task_usage_fields(tmp_path):
    source = write_image(tmp_path / "a.png", size=(64, 64))
    tool = make_tool(importer=RecordingImporter(), max_task_images=5)

    result = invoke(tool, path=str(source))

    assert result.output["task_images"] == 1
    assert result.output["task_image_limit"] == 5
    assert not any(key.startswith("turn_") for key in result.output)


def test_image_codec_is_the_single_signature_table():
    from icarus.runtime import image_codec
    from icarus.runtime.assets import ImageAssetError, _detect_image_type

    bmp = b"BM" + b"\x00" * 64
    assert image_codec.sniff_image(bmp) is image_codec.BMP
    # BMP 可以解码输入，但不能原样落盘成 asset。
    with pytest.raises(ImageAssetError):
        _detect_image_type(bmp)
    assert _detect_image_type(b"RIFF\x00\x00\x00\x00WEBPVP8 ") == ("image/webp", "webp")

def _ledger_tool(tmp_path, **kwargs):
    from icarus.runtime.image_ledger import ImageLedger

    ledger = ImageLedger(tmp_path / "images.db")
    return make_tool(importer=LedgerImporter(ledger), **kwargs), ledger


def test_view_image_crop_after_full_view_is_a_new_rendering(tmp_path):
    source = _write_text_screenshot(tmp_path / "screen.png", size=(1000, 800))
    tool, _ = _ledger_tool(tmp_path)
    region = {"left": 0, "top": 0, "right": 200, "bottom": 200}

    full = tool.invoke({"path": str(source)}, task_id="t")
    crop = tool.invoke({"path": str(source), "region": region}, task_id="t")
    crop_again = tool.invoke({"path": str(source), "region": region}, task_id="t")
    other = tool.invoke(
        {"path": str(source), "region": {**region, "right": 300}}, task_id="t"
    )

    assert full.output["embedded"] is True
    assert crop.output["embedded"] is True
    assert crop.output["region"] == region
    assert crop.output["dedupe_key"].endswith(":crop=0,0,200,200")
    assert crop_again.output["embedded"] is False
    assert other.output["embedded"] is True


def test_view_image_crop_by_image_id_is_not_deduped_against_full_view(tmp_path):
    source = _write_text_screenshot(tmp_path / "screen.png", size=(1000, 800))
    tool, _ = _ledger_tool(tmp_path)

    full = tool.invoke({"path": str(source)}, task_id="t")
    crop = tool.invoke(
        {
            "image_id": full.images[0].source,
            "region": {"left": 0, "top": 0, "right": 100, "bottom": 100},
        },
        task_id="t",
    )

    assert crop.output["embedded"] is True


def test_view_image_crop_uses_source_coordinates_on_large_jpeg(tmp_path):
    from PIL import Image

    source = tmp_path / "big.jpg"
    image = Image.new("RGB", (6000, 4000), "white")
    image.paste((255, 0, 0), (4000, 2500, 5000, 3500))
    image.save(source, "JPEG", quality=95)
    importer = RecordingImporter()
    tool = make_tool(importer=importer, max_dimension=1568)

    result = invoke(
        tool,
        path=str(source),
        detail="high",
        region={"left": 4000, "top": 2500, "right": 5000, "bottom": 3500},
    )

    assert result.success is True, result.error
    assert (result.output["source_width"], result.output["source_height"]) == (6000, 4000)
    assert (result.output["width"], result.output["height"]) == (1000, 1000)
    data, _ = importer.calls[0]
    with Image.open(__import__("io").BytesIO(data)) as attached:
        red, green, blue = attached.convert("RGB").getpixel((500, 500))
    assert red > 200 and green < 60 and blue < 60


def test_view_image_crop_coordinates_follow_exif_rotation(tmp_path):
    from PIL import Image

    source = tmp_path / "rotated.jpg"
    exif = Image.Exif()
    exif[0x0112] = 6  # 存储 800x600，显示时顺时针转 90° 成 600x800
    Image.new("RGB", (800, 600), "white").save(source, "JPEG", exif=exif)
    tool = make_tool(importer=RecordingImporter())

    full = invoke(tool, path=str(source), detail="high")
    inside = invoke(
        tool,
        path=str(source),
        region={"left": 0, "top": 700, "right": 600, "bottom": 800},
    )

    assert (full.output["source_width"], full.output["source_height"]) == (600, 800)
    assert inside.success is True, inside.error


def test_view_image_same_render_key_may_produce_new_asset(tmp_path):
    """v1 的 render_key UNIQUE 约束会在这里 IntegrityError 并静默丢引用。"""

    _, ledger = _ledger_tool(tmp_path)
    ledger.record(image_id="assets/a.jpg", render_key="k:low:jpeg", size_bytes=10, task_id="t1")
    ledger.record(image_id="assets/b.jpg", render_key="k:low:jpeg", size_bytes=20, task_id="t2")

    assert ledger.seen("k:low:jpeg", task_id="t1") == 1
    assert ledger.seen("k:low:jpeg", task_id="t2") == 1
    assert ledger.render_key_for("assets/b.jpg") == "k:low:jpeg"


def test_view_image_fails_closed_when_ledger_write_fails(tmp_path):
    source = write_image(tmp_path / "a.png", size=(120, 80))
    tool, ledger = _ledger_tool(tmp_path)

    def broken(**kwargs):
        raise RuntimeError("database is locked")

    tool.importer.record_image_ref = broken
    tool.importer = tool.importer  # 重新绑定记账实现

    result = tool.invoke({"path": str(source)}, task_id="t")
    retry = tool.invoke({"path": str(source)}, task_id="t")

    assert result.success is False
    assert result.error_code == "ledger_failed"
    assert result.images == ()
    # 预留已回滚：修复后同一张图可以再附着，不会被误判为重复。
    assert retry.error_code == "ledger_failed"
    assert ledger.usage(task_id="t").count == 0