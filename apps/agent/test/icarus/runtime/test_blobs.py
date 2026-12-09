import os
from datetime import UTC, datetime, timedelta

from PIL import Image

from agent_app.plugins.persistence import (
    PersistenceRuntime,
    PersistenceSession,
    SessionIdentity,
)
from icarus.core.models.messages import ImagePart
from icarus.runtime.blobs import (
    gc_unreferenced_blobs,
    migrate_session_assets,
    migrate_session_assets_report,
)
from icarus.runtime.image_ledger import ImageLedger


def _session(tmp_path):
    workspace = tmp_path / "workspace"
    workspace.mkdir()
    runtime = PersistenceRuntime(tmp_path / "data", workspace)
    identity = SessionIdentity.create(workspace, "session-1")
    return runtime, identity, PersistenceSession(runtime, identity)


def _png(path):
    Image.new("RGB", (16, 16), (10, 20, 30)).save(path, "PNG")
    return path


def test_新导入写入workspace_blobs(tmp_path):
    runtime, identity, session = _session(tmp_path)
    source = _png(tmp_path / "a.png")

    part = session.import_image(source)

    blob = session.resolve_image(part)
    assert blob.is_file()
    assert blob.is_relative_to(runtime.resolver.blobs_dir(identity))
    assert not (runtime.resolver.assets_dir(identity) / blob.name).exists()


def test_旧会话assets仍可只读解析(tmp_path):
    runtime, identity, session = _session(tmp_path)
    legacy_dir = runtime.resolver.assets_dir(identity)
    legacy_dir.mkdir(parents=True)
    png = _png(tmp_path / "legacy.png")
    legacy_dir.joinpath("legacy.png").write_bytes(png.read_bytes())

    resolved = session.resolve_image(ImagePart("assets/legacy.png", "asset"))

    assert resolved == legacy_dir / "legacy.png"


def test_迁移把旧assets搬进blobs并登记引用(tmp_path):
    runtime, identity, session = _session(tmp_path)
    legacy_dir = runtime.resolver.assets_dir(identity)
    legacy_dir.mkdir(parents=True)
    png = _png(tmp_path / "legacy.png")
    legacy_dir.joinpath("legacy.png").write_bytes(png.read_bytes())

    migrated = migrate_session_assets(runtime.resolver)

    assert migrated == 1
    blob = runtime.resolver.blobs_dir(identity) / "legacy.png"
    assert blob.is_file()
    assert not (legacy_dir / "legacy.png").exists()

    ledger = ImageLedger(runtime.resolver.images_db(identity))
    try:
        assert "assets/legacy.png" in ledger.referenced_ids()
        assert ledger.ledger_epoch() is not None
    finally:
        ledger.close()

    assert migrate_session_assets(runtime.resolver) == 0


def test_gc删除无引用blob但保留被引用与未就绪工作区(tmp_path):
    runtime, identity, session = _session(tmp_path)
    blobs = runtime.resolver.blobs_dir(identity)
    blobs.mkdir(parents=True)
    referenced = blobs / "referenced.png"
    orphan = blobs / "orphan.png"
    referenced.write_bytes(b"r")
    orphan.write_bytes(b"o")
    old = datetime.now(UTC) - timedelta(days=30)
    for path in (referenced, orphan):
        os.utime(path, (old.timestamp(), old.timestamp()))

    ledger = ImageLedger(
        runtime.resolver.images_db(identity), clock=lambda: old.timestamp()
    )
    try:
        ledger.mark_ready()
        ledger.record(
            image_id="assets/referenced.png",
            render_key="legacy:referenced.png",
            size_bytes=1,
            session_id="session-1",
        )
        # orphan：账本认识、但没有任何引用的旧 blob。
        ledger.touch(image_id="assets/orphan.png", size_bytes=1)
    finally:
        ledger.close()

    # 另一个没有账本的工作区：有旧 blob 也不能动
    other = runtime.resolver.workspaces_dir / "other"
    (other / "blobs").mkdir(parents=True)
    untouched = other / "blobs" / "stray.png"
    untouched.write_bytes(b"s")
    os.utime(untouched, (old.timestamp(), old.timestamp()))

    removed = gc_unreferenced_blobs(runtime.resolver, grace_days=7)

    assert removed == 1
    assert referenced.is_file()
    assert not orphan.exists()
    assert untouched.is_file()


def _legacy(runtime, identity, name="legacy.png"):
    legacy_dir = runtime.resolver.assets_dir(identity)
    legacy_dir.mkdir(parents=True, exist_ok=True)
    source = legacy_dir / name
    Image.new("RGB", (16, 16), (10, 20, 30)).save(source, "PNG")
    return source


def test_迁移在写引用前崩溃时保留原件并可重跑(tmp_path, monkeypatch):
    runtime, identity, _ = _session(tmp_path)
    source = _legacy(runtime, identity)

    def crash(self, **kwargs):
        raise RuntimeError("power loss")

    monkeypatch.setattr(ImageLedger, "record", crash)
    report = migrate_session_assets_report(runtime.resolver)

    assert report.moved == 0 and report.failures
    assert source.is_file(), "原件必须保留，直到引用写入成功"
    with ImageLedger(runtime.resolver.images_db(identity)) as ledger:
        assert ledger.ledger_epoch() is None, "迁移未完成时不得开启 GC"

    monkeypatch.undo()
    assert migrate_session_assets(runtime.resolver) == 1
    assert not source.exists()
    with ImageLedger(runtime.resolver.images_db(identity)) as ledger:
        assert "assets/legacy.png" in ledger.referenced_ids()
        assert ledger.ledger_epoch() is not None


def test_迁移遇到同名不同内容时不删除原件(tmp_path):
    runtime, identity, _ = _session(tmp_path)
    source = _legacy(runtime, identity)
    blobs = runtime.resolver.blobs_dir(identity)
    blobs.mkdir(parents=True)
    (blobs / source.name).write_bytes(b"different content")

    report = migrate_session_assets_report(runtime.resolver)

    assert report.conflicts == [source]
    assert source.is_file()
    with ImageLedger(runtime.resolver.images_db(identity)) as ledger:
        assert ledger.ledger_epoch() is None