import io
import os
from datetime import UTC, datetime, timedelta

from PIL import Image

from icarus.runtime.assets import PersistenceRuntime
from icarus.runtime.blobs import gc_unreferenced_blobs, gc_unreferenced_blobs_report
from icarus.runtime.image_ledger import ImageLedger


def png_bytes(color):
    buffer = io.BytesIO()
    Image.new("RGB", (40, 30), color).save(buffer, "PNG")
    return buffer.getvalue()


def days_ago(days):
    return (datetime.now(UTC) - timedelta(days=days)).timestamp()


def age_file(path, days):
    stale = days_ago(days)
    os.utime(path, (stale, stale))


def import_at(runtime, session_id, data, *, days_old):
    """以"days_old 天前"的时钟导入：文件 mtime 与账本 last_seen 都是那时。"""

    with runtime.open_session(session_id=session_id) as session:
        session._ledger = ImageLedger(
            runtime.resolver.images_db(session.identity),
            clock=lambda: days_ago(days_old),
        )
        image = session.import_image_bytes(data)
        path = session.resolve_image(image)
        age_file(path, days_old)
        session.ledger.mark_ready()
        session.ledger.close()
    return path


def test_gc_removes_only_expired_unreferenced_blobs(tmp_path):
    runtime = PersistenceRuntime(tmp_path / "data", tmp_path)
    old_path = import_at(runtime, "s1", png_bytes((1, 2, 3)), days_old=30)
    fresh_path = import_at(runtime, "s1", png_bytes((4, 5, 6)), days_old=0)

    assert gc_unreferenced_blobs(runtime.resolver, grace_days=7) == 1
    assert old_path.exists() is False
    assert fresh_path.exists() is True


def test_gc_ignores_young_blobs(tmp_path):
    runtime = PersistenceRuntime(tmp_path / "data", tmp_path)
    import_at(runtime, "s1", png_bytes((9, 9, 9)), days_old=0)

    assert gc_unreferenced_blobs(runtime.resolver, grace_days=7) == 0


def test_gc_spans_sessions_inside_one_workspace(tmp_path):
    runtime = PersistenceRuntime(tmp_path / "data", tmp_path)
    for session_id in ("a", "b"):
        import_at(runtime, session_id, png_bytes((session_id == "a", 7, 7)), days_old=30)

    assert gc_unreferenced_blobs(runtime.resolver, grace_days=7) == 2
    assert gc_unreferenced_blobs(runtime.resolver, grace_days=7) == 0


def test_reimport_protects_an_old_blob_from_gc(tmp_path):
    """旧 blob 被重新导入（引用还没提交）时，GC 不能删掉它。"""

    runtime = PersistenceRuntime(tmp_path / "data", tmp_path)
    data = png_bytes((3, 3, 3))
    path = import_at(runtime, "s1", data, days_old=30)

    with runtime.open_session(session_id="s1") as session:
        again = session.import_image_bytes(data)
        assert session.resolve_image(again) == path

    assert gc_unreferenced_blobs(runtime.resolver, grace_days=7) == 0
    assert path.exists()


def test_gc_uses_ledger_activity_not_just_mtime(tmp_path):
    """文件 mtime 很旧，但账本里刚被引用过：不删。"""

    runtime = PersistenceRuntime(tmp_path / "data", tmp_path)
    path = import_at(runtime, "s1", png_bytes((5, 1, 1)), days_old=30)
    with runtime.open_session(session_id="s1") as session:
        session.ledger.touch(image_id=f"assets/{path.name}", size_bytes=1)

    assert gc_unreferenced_blobs(runtime.resolver, grace_days=7) == 0


def test_gc_adopts_unknown_blobs_instead_of_deleting(tmp_path):
    """账本不认识的旧文件（例如 v1 时代写入）：先收养，宽限期过后才回收。"""

    runtime = PersistenceRuntime(tmp_path / "data", tmp_path)
    known = import_at(runtime, "s1", png_bytes((8, 8, 8)), days_old=0)
    stray = known.with_name("f" * 64 + ".png")
    stray.write_bytes(png_bytes((7, 7, 7)))
    age_file(stray, 30)

    report = gc_unreferenced_blobs_report(runtime.resolver, grace_days=7)
    assert report.removed == 0
    assert report.kept_unknown == 1
    assert stray.exists()

    later = datetime.now(UTC) + timedelta(days=8)
    assert gc_unreferenced_blobs(runtime.resolver, grace_days=7, now=later) >= 1
    assert not stray.exists()


def test_gc_recovers_quarantined_blob_after_crash(tmp_path):
    runtime = PersistenceRuntime(tmp_path / "data", tmp_path)
    path = import_at(runtime, "s1", png_bytes((6, 6, 6)), days_old=0)
    quarantined = path.with_name(".gc-" + path.name)
    path.rename(quarantined)

    gc_unreferenced_blobs(runtime.resolver, grace_days=7)

    assert path.exists()
    assert not quarantined.exists()