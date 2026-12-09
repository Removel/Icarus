"""Session identity scopes and synchronous content-addressed asset storage."""

from contextlib import contextmanager
from datetime import UTC, datetime, timedelta
from hashlib import sha256
import logging
import os
from pathlib import Path
import tempfile
import threading
from typing import Iterator

from icarus.core.hooks.hook_context import hook_context
from icarus.core.identity import SessionIdentity
from icarus.runtime.image_codec import (
    STORABLE_FORMATS,
    decode_image,
    encode_image,
    normalize_image,
    sniff_image,
)
from icarus.runtime.image_ledger import ImageLedger, LedgerUsage
from icarus.runtime.paths import DataPathResolver
from icarus.core.models.messages import ImageAssetUnavailableError, ImagePart


class ImageAssetError(ImageAssetUnavailableError):
    """本地图片无法安全导入或解析。"""


class ImageLedgerError(RuntimeError):
    """一批图片引用没能写进账本；``failures`` 列出 (asset id, 原因)。"""

    def __init__(self, failures: list[tuple[str, BaseException]]) -> None:
        self.failures = failures
        sample = ", ".join(f"{asset}: {error}" for asset, error in failures[:3])
        more = f" (+{len(failures) - 3} more)" if len(failures) > 3 else ""
        super().__init__(f"{len(failures)} image reference(s) not recorded: {sample}{more}")


MAX_IMAGE_BYTES = 20 * 1024 * 1024


class PersistenceRuntime:
    def __init__(
        self,
        data_dir: str | Path,
        workspace_path: str | Path,
        *,
        flush_every: int = 1,
        warning_file_size_bytes: int | None = None,
    ) -> None:
        self.resolver = DataPathResolver(data_dir)
        self.workspace_identity = SessionIdentity.create(
            workspace_path=workspace_path,
            session_id="workspace",
        )
        self._started = False

    @classmethod
    def from_env(
        cls,
        workspace_path: str | Path,
        **kwargs,
    ) -> "PersistenceRuntime":
        data_dir = os.getenv("ICARUS_DATA_DIR")
        if not data_dir:
            raise RuntimeError("ICARUS_DATA_DIR is required")
        return cls(
            data_dir=data_dir,
            workspace_path=workspace_path,
            **kwargs,
        )

    @property
    def is_running(self) -> bool:
        return self._started

    def start(self) -> None:
        if self._started:
            return
        self.resolver.ensure_workspace(self.workspace_identity)
        self._started = True

    def stop(
        self,
        drain: bool = True,
        logger: logging.Logger | None = None,
    ) -> None:
        if not self._started:
            return
        self._started = False

    @contextmanager
    def open_session(
        self,
        *,
        session_id: str | None = None,
    ) -> Iterator["PersistenceSession"]:
        identity = SessionIdentity.create(
            workspace_path=self.workspace_identity.workspace_path,
            session_id=session_id,
        )
        session = PersistenceSession(self, identity)
        yield session

    @contextmanager
    def session_scope(
        self,
        *,
        session_id: str | None = None,
        task_id: str | None = None,
    ) -> Iterator[SessionIdentity]:
        identity = SessionIdentity.create(
            workspace_path=self.workspace_identity.workspace_path,
            session_id=session_id,
        )
        with hook_context(
            {
                "workspace_path": str(identity.workspace_path),
                "workspace_key": identity.workspace_key,
                "session_id": identity.session_id,
                "task_id": task_id,
            },
            run_id=None,
        ):
            yield identity

    def prune_all_images(
        self,
        older_than_days: float,
        *,
        now: datetime | None = None,
    ) -> int:
        """删除所有会话里超过保留期的图片资产，返回删除数量。"""

        return prune_image_assets(self.resolver, older_than_days, now=now)


class PersistenceSession:
    def __init__(
        self,
        runtime: PersistenceRuntime,
        identity: SessionIdentity,
    ) -> None:
        self.runtime = runtime
        self.identity = identity
        # warm 档图片的派生缓存；同一 asset 只降级一次。
        self._demoted: dict[tuple[str, str | None], ImagePart] = {}
        self._demoted_lock = threading.Lock()
        self._ledger: ImageLedger | None = None
        self._ledger_lock = threading.Lock()

    @property
    def ledger(self) -> ImageLedger:
        """懒加载的图片账本；身份是内容，作用域是 refs 行。"""

        if self._ledger is None:
            with self._ledger_lock:
                if self._ledger is None:
                    self._ledger = ImageLedger(
                        self.runtime.resolver.images_db(self.identity)
                    )
        return self._ledger

    def seen_image(self, render_key: str, task_id: str | None) -> int:
        return self.ledger.seen(
            render_key, task_id=task_id, session_id=self.identity.session_id
        )

    def render_key_for(self, image_id: str) -> str | None:
        return self.ledger.render_key_for(
            image_id, session_id=self.identity.session_id
        )

    def image_usage(self, task_id: str | None) -> LedgerUsage:
        return self.ledger.usage(
            task_id=task_id, session_id=self.identity.session_id
        )

    def session_image_usage(self) -> LedgerUsage:
        return self.ledger.session_usage(session_id=self.identity.session_id)

    def record_image_ref(
        self,
        *,
        render_key: str,
        image: ImagePart,
        size_bytes: int,
        width: int | None = None,
        height: int | None = None,
        task_id: str | None = None,
        message_id: str = "",
        block_idx: int = -1,
        embedded: bool = True,
    ) -> None:
        self.ledger.record(
            image_id=image.source,
            render_key=render_key,
            size_bytes=size_bytes,
            width=width,
            height=height,
            mime=image.media_type,
            message_id=message_id,
            block_idx=block_idx,
            session_id=self.identity.session_id,
            task_id=task_id,
            workspace=self.identity.workspace_key,
            embedded=embedded,
        )

    @contextmanager
    def context_scope(self) -> Iterator[SessionIdentity]:
        with hook_context(
            {
                "workspace_path": str(self.identity.workspace_path),
                "workspace_key": self.identity.workspace_key,
                "session_id": self.identity.session_id,
            },
            run_id=None,
        ):
            yield self.identity

    @contextmanager
    def task_scope(self, task_id: str) -> Iterator[SessionIdentity]:
        with hook_context(
            {
                "workspace_path": str(self.identity.workspace_path),
                "workspace_key": self.identity.workspace_key,
                "session_id": self.identity.session_id,
                "task_id": task_id,
            },
            run_id=None,
        ):
            yield self.identity

    def import_image(self, path: str | Path) -> ImagePart:
        source = Path(path).expanduser()
        try:
            with source.open("rb") as file:
                data = file.read(MAX_IMAGE_BYTES + 1)
        except OSError as error:
            raise ImageAssetError("image file is unavailable") from error
        return self.import_image_bytes(data)

    def import_normalized_image(
        self,
        path: str | Path,
        *,
        max_dimension: int = 768,
        max_bytes: int = 98_304,
        image_format: str = "jpeg",
        lossless_policy: str = "auto",
        max_session_images: int | None = None,
        max_session_bytes: int | None = None,
    ) -> ImagePart:
        """用户上传的统一入口：重编码 + 会话配额 + 内容寻址落盘。"""

        if max_session_images is not None or max_session_bytes is not None:
            usage = self.session_image_usage()
            if (
                max_session_images is not None
                and usage.count >= max_session_images
            ) or (
                max_session_bytes is not None and usage.bytes >= max_session_bytes
            ):
                raise ImageAssetError("session image quota reached")

        source = Path(path).expanduser()
        try:
            with source.open("rb") as file:
                data = file.read(MAX_IMAGE_BYTES + 1)
        except OSError as error:
            raise ImageAssetError("image file is unavailable") from error
        if len(data) > MAX_IMAGE_BYTES:
            raise ImageAssetError("image exceeds the maximum supported size")
        try:
            encoded = normalize_image(
                data,
                max_dimension=max_dimension,
                max_bytes=max_bytes,
                image_format=image_format,
                lossless_policy=lossless_policy,
            )
        except ValueError as error:
            raise ImageAssetError(str(error)) from error
        return self.import_image_bytes(encoded.data, encoded.media_type)

    def record_committed_images(
        self,
        messages: object,
        task_id: str | None = None,
    ) -> None:
        """消息提交时统一记账；已有引用的 asset 不重复计数。

        这里的引用行是 GC 判断"仍被使用"的依据，所以失败必须让调用方知道：
        逐条尝试完后，如有失败抛 :class:`ImageLedgerError`（附失败条目），
        由提交方决定记日志还是重试，而不是静默丢失引用。
        """

        session_id = self.identity.session_id
        failures: list[tuple[str, BaseException]] = []
        for message in messages:  # type: ignore[union-attr]
            for block_idx, part in enumerate(getattr(message, "content", ())):
                if not isinstance(part, ImagePart) or part.source_type != "asset":
                    continue
                try:
                    if self.ledger.has_image(part.source, session_id=session_id):
                        continue
                    try:
                        size_bytes = self.resolve_image(part).stat().st_size
                    except (OSError, ImageAssetError):
                        size_bytes = 0
                    self.ledger.record(
                        image_id=part.source,
                        render_key=f"asset:{part.source}",
                        size_bytes=size_bytes,
                        mime=part.media_type,
                        message_id="",
                        block_idx=block_idx,
                        session_id=session_id,
                        task_id=task_id,
                        workspace=self.identity.workspace_key,
                    )
                except Exception as error:
                    failures.append((part.source, error))
        if failures:
            raise ImageLedgerError(failures)

    def import_image_bytes(
        self, data: bytes, media_type: str | None = None
    ) -> ImagePart:
        """内容寻址落盘，并在账本里登记 blob（刷新 ``last_seen``）。

        GC 的安全前提：一个 blob 只要刚被导入过，在宽限期内就不会被回收——
        即使引用行要等消息提交时才写。为此已存在的 blob 也会刷新 mtime 与
        账本 ``last_seen``，而不是直接复用。
        """

        if len(data) > MAX_IMAGE_BYTES:
            raise ImageAssetError("image exceeds the maximum supported size")
        detected_media_type, extension = _detect_image_type(data)
        if media_type is not None and media_type != detected_media_type:
            raise ImageAssetError("image media type does not match file content")
        blobs_dir = self.runtime.resolver.blobs_dir(self.identity)
        blobs_dir.mkdir(parents=True, exist_ok=True, mode=0o700)
        filename = f"{sha256(data).hexdigest()}.{extension}"
        target = blobs_dir / filename
        part = ImagePart(
            source=f"assets/{filename}",
            source_type="asset",
            media_type=detected_media_type,
        )
        # 先登记再落盘：GC 看到文件时账本里一定已经有这行和新的 last_seen。
        try:
            self.ledger.touch(
                image_id=part.source, size_bytes=len(data), mime=detected_media_type
            )
        except Exception as error:
            raise ImageAssetError("image asset could not be registered") from error
        if not _refresh_existing(target):
            _write_atomically(blobs_dir, target, data)
        return part

    def resolve_image(self, image: ImagePart) -> Path:
        return resolve_image_asset(self.runtime.resolver, self.identity, image)

    def read_image_bytes(self, image: ImagePart) -> bytes:
        """按 asset 引用读取图片正文；UI 路由和导出都走这一个入口。"""

        try:
            return self.resolve_image(image).read_bytes()
        except OSError as error:
            raise ImageAssetError("image asset is unavailable") from error

    def read_asset_bytes(self, asset: str) -> bytes:
        """按 asset id（``assets/<sha>.<ext>``）读取正文，供 view_image 复用。"""

        return self.read_image_bytes(ImagePart(source=asset, source_type="asset"))

    def demote_image(
        self,
        image: ImagePart,
        *,
        max_dimension: int = 768,
        max_bytes: int = 98_304,
    ) -> ImagePart | None:
        """把图片降级成更小的派生 asset；失败返回 ``None`` 由调用方降级为占位符。"""

        key = (image.source, image.media_type)
        with self._demoted_lock:
            cached = self._demoted.get(key)
        if cached is not None:
            return cached
        try:
            # 与入站同一套解码/编码；warm 档只要"看得出是什么"，固定有损 JPEG。
            encoded = encode_image(
                decode_image(self.read_image_bytes(image)).image,
                max_dimension=max_dimension,
                max_bytes=max_bytes,
                image_format="jpeg",
                lossless_policy="never",
                min_dimension=_MIN_DEMOTED_DIMENSION,
                jpeg_quality=_DEMOTED_JPEG_QUALITY,
            )
            demoted = self.import_image_bytes(encoded.data, encoded.media_type)
        except Exception:
            return None
        with self._demoted_lock:
            self._demoted[key] = demoted
            while len(self._demoted) > _DEMOTED_CACHE_ENTRIES:
                self._demoted.pop(next(iter(self._demoted)))
        return demoted

    def prune_images(
        self,
        older_than_days: float,
        *,
        now: datetime | None = None,
    ) -> int:
        """删除当前会话里超过保留期的图片资产。"""

        if older_than_days <= 0:
            raise ValueError("older_than_days must be positive")
        cutoff = (now or datetime.now(UTC)) - timedelta(days=older_than_days)
        assets_dir = self.runtime.resolver.assets_dir(self.identity)
        if not assets_dir.is_dir():
            return 0
        removed = 0
        for entry in assets_dir.iterdir():
            try:
                if entry.name.endswith(".files.json") or entry.is_symlink() or not entry.is_file():
                    continue
                modified = datetime.fromtimestamp(entry.stat().st_mtime, UTC)
                if modified < cutoff:
                    # provider file_id 的 sidecar 跟着资产一起删，避免残留脏映射。
                    entry.with_name(entry.name + ".files.json").unlink(missing_ok=True)
                    entry.unlink()
                    removed += 1
            except OSError:
                continue
        return removed


def resolve_image_asset(
    resolver: DataPathResolver,
    identity: SessionIdentity,
    image: ImagePart,
) -> Path:
    """把 ``assets/<文件名>`` 解析为真实文件：先 workspace blobs，再回退旧布局。"""

    if image.source_type != "asset":
        raise ImageAssetError("image is not a session asset")
    relative = Path(image.source)
    if relative.is_absolute() or len(relative.parts) < 2 or relative.parts[0] != "assets":
        raise ImageAssetError("image asset reference is invalid")

    blobs_root = resolver.blobs_dir(identity).resolve()
    blob = (blobs_root.joinpath(*relative.parts[1:])).resolve()
    try:
        blob.relative_to(blobs_root)
    except ValueError as error:
        raise ImageAssetError("image asset reference escapes workspace") from error
    if blob.is_file():
        return blob

    # 只读兼容：迁移前写入会话 assets 的旧引用仍然可读。
    assets_dir = resolver.assets_dir(identity).resolve()
    target = (resolver.session_dir(identity) / relative).resolve()
    try:
        target.relative_to(assets_dir)
    except ValueError as error:
        raise ImageAssetError("image asset reference escapes session") from error
    if not target.is_file():
        raise ImageAssetError("image asset is unavailable")
    return target


def prune_image_assets(
    resolver: DataPathResolver,
    older_than_days: float,
    *,
    now: datetime | None = None,
    skip_sessions: frozenset[tuple[str, str]] = frozenset(),
) -> int:
    """删除所有会话里超过保留期的图片资产，返回删除数量。

    只处理普通文件，不跟随符号链接；单个文件失败不影响其余文件。
    ``skip_sessions`` 中的 (workspace_key, session_id) 会被跳过，避免删除仍在
    内存中运行的会话所引用的图片。
    """

    if older_than_days <= 0:
        raise ValueError("older_than_days must be positive")
    cutoff = (now or datetime.now(UTC)) - timedelta(days=older_than_days)
    removed = 0
    sessions_root = resolver.workspaces_dir
    if not sessions_root.is_dir():
        return 0
    for assets_dir in sessions_root.glob("*/sessions/*/assets"):
        if not assets_dir.is_dir() or assets_dir.is_symlink():
            continue
        if skip_sessions and (
            assets_dir.parents[2].name,
            assets_dir.parent.name,
        ) in skip_sessions:
            continue
        for entry in assets_dir.iterdir():
            try:
                if entry.name.endswith(".files.json") or entry.is_symlink() or not entry.is_file():
                    continue
                modified = datetime.fromtimestamp(entry.stat().st_mtime, UTC)
                if modified < cutoff:
                    entry.with_name(entry.name + ".files.json").unlink(missing_ok=True)
                    entry.unlink()
                    removed += 1
            except OSError:
                continue
    return removed


def _detect_image_type(data: bytes) -> tuple[str, str]:
    """落盘格式校验：签名表来自 image_codec，只接受 Provider 能直接消费的格式。"""

    image_format = sniff_image(data)
    if image_format is None or image_format not in STORABLE_FORMATS:
        raise ImageAssetError("unsupported image format")
    return image_format.media_type, image_format.extension


_DEMOTED_CACHE_ENTRIES = 256
_MIN_DEMOTED_DIMENSION = 256
_DEMOTED_JPEG_QUALITY = 80


def _refresh_existing(target: Path) -> bool:
    """blob 已存在时刷新 mtime 并返回 ``True``；不存在返回 ``False``。

    刷新 mtime 让"刚被复用"的 blob 也落在 GC 宽限期内；文件被并发删除时
    按不存在处理，交给调用方重写。
    """

    try:
        if target.is_symlink() or not target.is_file():
            return False
        os.utime(target, None)
        return True
    except FileNotFoundError:
        return False
    except OSError as error:
        raise ImageAssetError("image asset could not be refreshed") from error


def write_blob_atomically(directory: Path, target: Path, data: bytes) -> None:
    """临时文件 + fsync + rename 落盘；中途失败不会留下半个文件。"""

    _write_atomically(directory, target, data)


def _write_atomically(directory: Path, target: Path, data: bytes) -> None:
    temporary_path: Path | None = None
    try:
        with tempfile.NamedTemporaryFile(
            dir=directory, prefix=".image-", delete=False
        ) as temporary:
            temporary_path = Path(temporary.name)
            temporary.write(data)
            temporary.flush()
            os.fsync(temporary.fileno())
        temporary_path.replace(target)
        temporary_path = None
        try:
            target.chmod(0o600)
        except OSError:
            pass
    except OSError as error:
        raise ImageAssetError("image asset could not be stored") from error
    finally:
        if temporary_path is not None:
            temporary_path.unlink(missing_ok=True)