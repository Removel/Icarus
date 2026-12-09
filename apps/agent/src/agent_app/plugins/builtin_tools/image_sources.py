"""view_image 的图片来源读取：本地路径、file://、data:、http(s) 与已有 asset。

本地路径只允许落在 workspace 内；没有配置 workspace 时本地读取整体关闭，
不会退回到"不受限"。远程抓取的 SSRF 防护见 :mod:`url_safety`。
"""

from __future__ import annotations

import base64
from collections.abc import Callable
from dataclasses import dataclass
from datetime import UTC, datetime
from pathlib import Path
from urllib.parse import unquote_to_bytes, urlsplit
from urllib.request import url2pathname

from agent_app.plugins.builtin_tools.url_safety import Resolver, fetch_image_bytes

MAX_SOURCE_BYTES = 20 * 1024 * 1024
FETCH_TIMEOUT_SECONDS = 20.0

AssetReader = Callable[[str], bytes]


@dataclass(frozen=True)
class ImageSource:
    data: bytes
    label: str
    """回给模型的来源描述：解析后的绝对路径、URL、``data:image`` 或 asset id。"""
    mtime: str | None = None
    """本地文件的修改时间（UTC ISO 8601）；非本地来源为 ``None``。"""


class ImageSourceLoader:
    def __init__(
        self,
        *,
        workspace: Path | None,
        asset_reader: AssetReader | None,
        allow_private_urls: bool = False,
        resolver: Resolver | None = None,
    ) -> None:
        self.workspace = Path(workspace).resolve() if workspace is not None else None
        self._asset_reader = asset_reader
        self._allow_private_urls = allow_private_urls
        self._resolver = resolver

    def load(
        self, *, path: str | None, url: str | None, image_id: str | None
    ) -> ImageSource:
        """读取恰好一个来源；失败抛 ``ValueError``、``OSError`` 或 ``UnsafeUrlError``。"""

        if image_id is not None:
            return self._load_asset(image_id)
        if url is not None and url[:5].lower() == "data:":
            return _load_data_url(url)
        if url is not None and url[:7].lower() == "file://":
            return self._load_local(_file_url_to_path(url))
        if path is not None:
            return self._load_local(path)
        # http(s)：手动逐跳跟随，每跳重新校验，只 GET，不带 cookie。
        data = fetch_image_bytes(
            str(url),
            allow_private=self._allow_private_urls,
            resolver=self._resolver,
            max_bytes=MAX_SOURCE_BYTES,
            timeout=FETCH_TIMEOUT_SECONDS,
        )
        return ImageSource(data=data, label=str(url))

    def _load_asset(self, image_id: str) -> ImageSource:
        if not image_id.startswith("assets/"):
            raise ValueError("image_id must be an assets/<sha256>.<ext> reference")
        if self._asset_reader is None:
            raise ValueError("image id lookup is unavailable in this runtime")
        try:
            data = self._asset_reader(image_id)
        except Exception as error:
            raise ValueError(f"image asset is unavailable: {error}") from error
        _check_size(data)
        return ImageSource(data=data, label=image_id)

    def _load_local(self, path: str) -> ImageSource:
        if self.workspace is None:
            raise ValueError(
                "local image paths are disabled: no workspace is configured "
                "for this session; use url or image_id instead"
            )
        target = Path(path).expanduser()
        if not target.is_absolute():
            target = self.workspace / target
        resolved = target.resolve()
        try:
            resolved.relative_to(self.workspace)
        except ValueError:
            raise ValueError("image path escapes the workspace") from None
        if not resolved.is_file():
            raise ValueError(f"image file does not exist: {target}")
        # 读取与 mtime 用同一个解析后的路径，避免两者指向不同文件。
        stat = resolved.stat()
        data = resolved.read_bytes()
        _check_size(data)
        return ImageSource(
            data=data,
            label=str(resolved),
            mtime=datetime.fromtimestamp(stat.st_mtime, UTC).isoformat(),
        )


def _check_size(data: bytes) -> None:
    if len(data) > MAX_SOURCE_BYTES:
        raise ValueError("image exceeds the 20 MiB source limit")


def _file_url_to_path(url: str) -> str:
    parsed = urlsplit(url)
    if parsed.netloc not in {"", "localhost"}:
        raise ValueError("file url must not name a remote host")
    return url2pathname(parsed.path)


def _load_data_url(url: str) -> ImageSource:
    """data: 只接受 image/*，并把大小限制在源文件预算内。"""

    header, _, payload = url[5:].partition(",")
    if not header.lower().startswith("image/"):
        raise ValueError("data url must be an image/* resource")
    if not payload:
        raise ValueError("data url has no payload")
    is_base64 = any(
        part.strip().lower() == "base64" for part in header.split(";")[1:]
    )
    if is_base64:
        try:
            data = base64.b64decode(payload, validate=True)
        except Exception as error:
            raise ValueError("data url is not valid base64") from error
    else:
        data = unquote_to_bytes(payload)
    _check_size(data)
    return ImageSource(data=data, label="data:image")
