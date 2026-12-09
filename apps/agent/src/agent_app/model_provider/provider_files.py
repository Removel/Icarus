"""Provider 侧文件引用：上传一次，之后请求里只发 file_id。

消息平面只保存内容寻址的 asset id（provider 无关）；provider 专属的
``file_id`` 存在 asset 旁边的 sidecar 里，按 provider/endpoint 分区。
这样切换 provider 不会污染历史，也不需要把厂商字段写进 Message。
"""

from __future__ import annotations

import json
import os
import tempfile
import threading
from pathlib import Path
from typing import Callable

from icarus.core.models.messages import ImagePart


class ProviderFileRegistry:
    """``<asset>.<ext>.files.json`` 形式的 sidecar 注册表；线程安全。"""

    def __init__(self) -> None:
        self._lock = threading.Lock()

    @staticmethod
    def sidecar(asset_path: Path) -> Path:
        return asset_path.with_name(asset_path.name + ".files.json")

    def _read(self, asset_path: Path) -> dict[str, str]:
        path = self.sidecar(asset_path)
        try:
            data = json.loads(path.read_text(encoding="utf-8"))
        except (OSError, ValueError):
            return {}
        return {
            str(key): str(value)
            for key, value in data.items()
            if isinstance(value, str)
        }

    def get(self, asset_path: Path, provider: str) -> str | None:
        with self._lock:
            return self._read(asset_path).get(provider)

    def put(self, asset_path: Path, provider: str, file_id: str) -> None:
        with self._lock:
            entries = self._read(asset_path)
            if entries.get(provider) == file_id:
                return
            entries[provider] = file_id
            self._write(asset_path, entries)

    def invalidate(self, asset_path: Path, provider: str) -> None:
        with self._lock:
            entries = self._read(asset_path)
            if provider not in entries:
                return
            entries.pop(provider)
            self._write(asset_path, entries)

    def _write(self, asset_path: Path, entries: dict[str, str]) -> None:
        path = self.sidecar(asset_path)
        path.parent.mkdir(parents=True, exist_ok=True)
        temporary: Path | None = None
        try:
            with tempfile.NamedTemporaryFile(
                mode="w",
                encoding="utf-8",
                dir=path.parent,
                prefix=".files-",
                delete=False,
            ) as handle:
                json.dump(entries, handle, ensure_ascii=False, sort_keys=True)
                handle.flush()
                os.fsync(handle.fileno())
                temporary = Path(handle.name)
            temporary.replace(path)
            path.chmod(0o600)
        except OSError:
            if temporary is not None:
                temporary.unlink(missing_ok=True)
            raise


_SHARED = ProviderFileRegistry()


def shared_file_registry() -> ProviderFileRegistry:
    return _SHARED


def ensure_file_id(
    image: ImagePart,
    *,
    registry: ProviderFileRegistry,
    resolver: Callable[[ImagePart], Path],
    provider: str,
    uploader: Callable[[bytes, str], str],
) -> str:
    """返回该图片在 provider 侧的 file_id；没有就上传一次并记录。

    上传失败直接抛异常，由调用方决定回退到 base64（fail-open）。
    """

    path = resolver(image)
    cached = registry.get(path, provider)
    if cached:
        return cached
    media_type = image.media_type or "image/jpeg"
    data = path.read_bytes()
    file_id = uploader(data, media_type)
    registry.put(path, provider, file_id)
    return file_id
