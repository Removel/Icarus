"""Workspace 级 blob 存储的迁移与回收。

旧布局是 ``sessions/<sid>/assets``，每张图按会话各存一份；新布局是
``workspaces/<key>/blobs``，内容寻址、跨会话共享。

**迁移**的顺序保证任意一步崩溃后重跑都不会丢数据：

1. 把旧文件原子地放到 blobs（硬链接，失败再"临时文件 + rename"复制），
   并校验目标内容与源一致；
2. 在账本里写 ``legacy:`` 引用；
3. 最后才删除旧文件。

崩溃在 1 之后：旧文件还在，重跑会发现目标已存在、补写引用再删除。
崩溃在 2 之后：同上，引用写入是幂等的。只有整个 workspace 的旧文件都处理完
才写 ``ledger_epoch``，所以迁移没跑完时 GC 不会运行。

**回收**只删同时满足下列条件的 blob：

- 账本已就绪（``ledger_epoch`` 存在）；
- 账本认识这个 blob（``images`` 有行）——不认识的文件可能来自 v1 时代或
  还没记账的并发写入，本轮只收养进账本（宽限期从此刻算），不删；
- 没有任何引用行；
- 最近活动时间（文件 mtime、账本 ``last_seen``、最近一次引用写入三者取最大）
  早于宽限期。导入已存在的 blob 会刷新 mtime 与 ``last_seen``。

删除前先把文件改名到隔离名并再次检查账本：改名之后的任何导入都会因为
目标不存在而重新写入，不会拿到即将被删的文件；复查发现新引用或新活动则改名还原。
"""

from __future__ import annotations

import logging
import os
from dataclasses import dataclass, field
from datetime import UTC, datetime, timedelta
from hashlib import sha256
from pathlib import Path

from icarus.runtime.image_ledger import ImageLedger
from icarus.runtime.paths import DataPathResolver

SIDECAR_SUFFIX = ".files.json"
LEGACY_RENDER_PREFIX = "legacy:"
QUARANTINE_PREFIX = ".gc-"
_logger = logging.getLogger("icarus.blobs")


@dataclass
class MigrationReport:
    moved: int = 0
    """本次搬进 blobs 并删除旧文件的数量。"""
    conflicts: list[Path] = field(default_factory=list)
    """blobs 里已有同名但内容不同的文件；旧文件原样保留，需要人工处理。"""
    failures: list[tuple[Path, str]] = field(default_factory=list)

    @property
    def complete(self) -> bool:
        return not self.conflicts and not self.failures


@dataclass
class GcReport:
    removed: int = 0
    kept_unknown: int = 0
    """账本不认识的文件数（不删）。"""
    restored: int = 0
    """隔离后复查发现仍在使用、已还原的数量。"""


def _workspaces(resolver: DataPathResolver) -> list[Path]:
    root = resolver.workspaces_dir
    if not root.is_dir():
        return []
    return sorted(path for path in root.iterdir() if path.is_dir())


def _is_blob(entry: Path) -> bool:
    return (
        not entry.is_symlink()
        and entry.is_file()
        and not entry.name.endswith(SIDECAR_SUFFIX)
        and not entry.name.startswith(".")
    )


def _digest(path: Path) -> str:
    hasher = sha256()
    with path.open("rb") as file:
        for chunk in iter(lambda: file.read(1 << 20), b""):
            hasher.update(chunk)
    return hasher.hexdigest()


def _place(source: Path, target: Path) -> None:
    """把 source 原子地放到 target；target 已存在时不覆盖。"""

    try:
        os.link(source, target)
        return
    except FileExistsError:
        return
    except OSError:
        pass
    from icarus.runtime.assets import write_blob_atomically

    write_blob_atomically(target.parent, target, source.read_bytes())


def migrate_session_assets(
    resolver: DataPathResolver,
    *,
    now: datetime | None = None,
) -> int:
    """把旧的会话级 assets 搬进 workspace blobs；幂等、可中断后重跑。

    返回本次迁移的文件数。冲突或失败的文件保留在原处，并在日志里报告；
    存在冲突/失败的 workspace 不会写 ``ledger_epoch``，GC 因此保持关闭。
    """

    return migrate_session_assets_report(resolver, now=now).moved


def migrate_session_assets_report(
    resolver: DataPathResolver,
    *,
    now: datetime | None = None,
) -> MigrationReport:
    del now
    report = MigrationReport()
    for workspace in _workspaces(resolver):
        sessions = workspace / "sessions"
        blobs = workspace / "blobs"
        workspace_ok = True
        with ImageLedger(workspace / "images.db") as ledger:
            if sessions.is_dir():
                for session_dir in sorted(sessions.iterdir()):
                    assets = session_dir / "assets"
                    if not session_dir.is_dir() or not assets.is_dir():
                        continue
                    blobs.mkdir(parents=True, exist_ok=True, mode=0o700)
                    for entry in sorted(assets.iterdir()):
                        if not _is_blob(entry):
                            continue
                        try:
                            if _migrate_one(entry, blobs, ledger, session_dir.name, workspace.name, report):
                                report.moved += 1
                            else:
                                workspace_ok = False
                        except Exception as error:  # 单个文件失败不影响其余文件
                            workspace_ok = False
                            report.failures.append((entry, str(error)))
                            _logger.exception("blob migration failed: %s", entry)
            if workspace_ok:
                # 迁移完整完成后账本才可信，GC 只在这之后运行。
                ledger.mark_ready()
            else:
                _logger.warning(
                    "blob migration incomplete for workspace %s; GC stays disabled",
                    workspace.name,
                )
    return report


def _migrate_one(
    entry: Path,
    blobs: Path,
    ledger: ImageLedger,
    session_id: str,
    workspace: str,
    report: MigrationReport,
) -> bool:
    target = blobs / entry.name
    _place(entry, target)
    # 文件名是内容哈希，但旧布局里不保证；同名不同内容时绝不删除原件。
    if not os.path.samefile(entry, target) and _digest(entry) != _digest(target):
        report.conflicts.append(entry)
        _logger.warning("blob name conflict, keeping legacy file: %s", entry)
        return False

    sidecar = entry.with_name(entry.name + SIDECAR_SUFFIX)
    if sidecar.is_file():
        sidecar_target = blobs / sidecar.name
        if not sidecar_target.exists():
            _place(sidecar, sidecar_target)

    # 先写引用，再删原件：崩溃在这之间重跑时会再补一次（幂等）。
    ledger.record(
        image_id=f"assets/{entry.name}",
        render_key=f"{LEGACY_RENDER_PREFIX}{entry.name}",
        size_bytes=target.stat().st_size,
        message_id="legacy-migration",
        block_idx=-1,
        session_id=session_id,
        task_id="",
        workspace=workspace,
    )
    sidecar.unlink(missing_ok=True)
    entry.unlink(missing_ok=True)
    return True


def gc_unreferenced_blobs(
    resolver: DataPathResolver,
    *,
    grace_days: float = 7,
    now: datetime | None = None,
    dry_run: bool = False,
) -> int:
    """删除没有任何引用且超过宽限期的 blob；返回删除（或 dry-run 将删除）数量。"""

    return gc_unreferenced_blobs_report(
        resolver, grace_days=grace_days, now=now, dry_run=dry_run
    ).removed


def gc_unreferenced_blobs_report(
    resolver: DataPathResolver,
    *,
    grace_days: float = 7,
    now: datetime | None = None,
    dry_run: bool = False,
) -> GcReport:
    if grace_days < 0:
        raise ValueError("grace_days must be non-negative")
    cutoff = int(((now or datetime.now(UTC)) - timedelta(days=grace_days)).timestamp())
    report = GcReport()
    for workspace in _workspaces(resolver):
        blobs = workspace / "blobs"
        database = workspace / "images.db"
        if not blobs.is_dir() or not database.is_file():
            continue
        with ImageLedger(database) as ledger:
            # 账本未就绪（没有迁移/重建）时不做任何删除，宁可留垃圾。
            if ledger.ledger_epoch() is None:
                continue
            _recover_quarantine(blobs)
            for entry in sorted(blobs.iterdir()):
                if not _is_blob(entry):
                    continue
                _collect_one(entry, ledger, cutoff, dry_run, report)
    return report


def _collect_one(
    entry: Path, ledger: ImageLedger, cutoff: int, dry_run: bool, report: GcReport
) -> None:
    image_id = f"assets/{entry.name}"
    if not _collectable(entry, ledger, image_id, cutoff, report):
        return
    if dry_run:
        report.removed += 1
        return

    quarantined = entry.with_name(f"{QUARANTINE_PREFIX}{entry.name}")
    try:
        entry.rename(quarantined)
    except OSError:
        return
    # 改名之后再复查：此刻起新的导入只会重新写文件，不会复用即将删除的这份。
    try:
        still_collectable = _collectable(quarantined, ledger, image_id, cutoff, report)
    except Exception:
        still_collectable = False
    if not still_collectable:
        _restore(quarantined, entry)
        report.restored += 1
        return
    if not ledger.forget_image(image_id):
        _restore(quarantined, entry)
        report.restored += 1
        return
    entry.with_name(entry.name + SIDECAR_SUFFIX).unlink(missing_ok=True)
    quarantined.unlink(missing_ok=True)
    report.removed += 1


def _collectable(
    path: Path, ledger: ImageLedger, image_id: str, cutoff: int, report: GcReport
) -> bool:
    record = ledger.blob_record(image_id)
    if record is None:
        # 账本不认识：可能是 v1 时代从未被引用的 blob，也可能是并发写入。
        # 不删，收养进账本，宽限期从现在开始算；下次 GC 再判断。
        try:
            ledger.adopt(image_id=image_id, size_bytes=path.stat().st_size)
        except Exception:
            _logger.exception("could not adopt unknown blob: %s", path)
        report.kept_unknown += 1
        return False
    if record.referenced:
        return False
    try:
        modified = int(path.stat().st_mtime)
    except OSError:
        return False
    return max(modified, record.last_seen) < cutoff


def _restore(quarantined: Path, original: Path) -> None:
    """把隔离文件放回原名；期间若已有新导入写出同名文件，内容相同，直接丢弃隔离件。"""

    try:
        if original.exists():
            quarantined.unlink(missing_ok=True)
        else:
            quarantined.rename(original)
    except OSError:
        _logger.exception("could not restore quarantined blob: %s", quarantined)


def _recover_quarantine(blobs: Path) -> None:
    """上次 GC 在改名与删除之间崩溃时留下的隔离件：一律还原，下轮再判断。"""

    for entry in blobs.iterdir():
        if entry.name.startswith(QUARANTINE_PREFIX) and entry.is_file():
            _restore(entry, entry.with_name(entry.name[len(QUARANTINE_PREFIX):]))
