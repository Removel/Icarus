import pytest

from agent_app.model_provider.provider_files import (
    ProviderFileRegistry,
    ensure_file_id,
)
from icarus.core.models.messages import ImagePart


def _asset(tmp_path, name="a.jpg"):
    path = tmp_path / name
    path.write_bytes(b"image-bytes")
    return path


def test_registry按provider分区存取(tmp_path):
    asset = _asset(tmp_path)
    registry = ProviderFileRegistry()

    assert registry.get(asset, "anthropic:default") is None
    registry.put(asset, "anthropic:default", "file-1")
    registry.put(asset, "anthropic:proxy", "file-2")

    assert registry.get(asset, "anthropic:default") == "file-1"
    assert registry.get(asset, "anthropic:proxy") == "file-2"

    registry.invalidate(asset, "anthropic:default")
    assert registry.get(asset, "anthropic:default") is None
    assert registry.get(asset, "anthropic:proxy") == "file-2"


def test_ensure_file_id只上传一次(tmp_path):
    asset = _asset(tmp_path)
    registry = ProviderFileRegistry()
    uploads = []

    def uploader(data, media_type):
        uploads.append((data, media_type))
        return f"file-{len(uploads)}"

    image = ImagePart("assets/a.jpg", "asset", "image/jpeg")

    first = ensure_file_id(
        image,
        registry=registry,
        resolver=lambda item: asset,
        provider="anthropic:default",
        uploader=uploader,
    )
    second = ensure_file_id(
        image,
        registry=registry,
        resolver=lambda item: asset,
        provider="anthropic:default",
        uploader=uploader,
    )

    assert first == second == "file-1"
    assert uploads == [(b"image-bytes", "image/jpeg")]


def test_ensure_file_id把上传失败抛给调用方(tmp_path):
    asset = _asset(tmp_path)
    registry = ProviderFileRegistry()

    def uploader(data, media_type):
        raise OSError("upload failed")

    with pytest.raises(OSError):
        ensure_file_id(
            ImagePart("assets/a.jpg", "asset", "image/jpeg"),
            registry=registry,
            resolver=lambda item: asset,
            provider="anthropic:default",
            uploader=uploader,
        )
