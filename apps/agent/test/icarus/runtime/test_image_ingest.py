from PIL import Image

from agent_app.plugins.persistence import (
    ImageAssetError,
    PersistenceRuntime,
    PersistenceSession,
    SessionIdentity,
)
from icarus.core.models.messages import ImagePart, Message, TextPart
from icarus.core.tools.types import ToolExecutionResult
from icarus.core.tools.result_budget import serialize_tool_result


def _session(tmp_path):
    workspace = tmp_path / "workspace"
    workspace.mkdir()
    runtime = PersistenceRuntime(tmp_path / "data", workspace)
    return PersistenceSession(runtime, SessionIdentity.create(workspace, "session-1"))


def _png_with_metadata(path, size=(1600, 1200)):
    image = Image.new("RGBA", size, (200, 40, 40, 128))
    exif = Image.Exif()
    exif[0x010F] = "TestCam"
    image.save(path, "PNG", exif=exif)
    return path


def test_用户上传走统一重编码(tmp_path):
    session = _session(tmp_path)
    source = _png_with_metadata(tmp_path / "upload.png")

    part = session.import_normalized_image(source)

    data = session.resolve_image(part).read_bytes()
    assert part.media_type in {"image/jpeg", "image/webp", "image/png"}
    assert data.startswith(b"\xff\xd8") or data[8:12] == b"WEBP"
    assert b"Exif" not in data
    assert b"TestCam" not in data
    with Image.open(session.resolve_image(part)) as opened:
        assert max(opened.size) <= 768


def test_用户上传受会话配额限制(tmp_path):
    session = _session(tmp_path)
    first = session.import_normalized_image(
        _png_with_metadata(tmp_path / "a.png", size=(300, 200))
    )
    session.record_committed_images(
        [Message("user", [first])], task_id=None
    )

    try:
        session.import_normalized_image(
            _png_with_metadata(tmp_path / "b.png", size=(320, 240)),
            max_session_images=1,
        )
    except ImageAssetError as error:
        assert "quota" in str(error)
    else:  # pragma: no cover - 断言失败路径
        raise AssertionError("quota was not enforced")


def test_提交时统一记账且不重复计数(tmp_path):
    session = _session(tmp_path)
    part = session.import_normalized_image(
        _png_with_metadata(tmp_path / "a.png", size=(320, 200))
    )
    message = Message("user", [TextPart("看图"), part])

    session.record_committed_images([message])
    session.record_committed_images([message])

    usage = session.session_image_usage()
    assert usage.count == 1
    assert usage.bytes > 0


def test_工具结果图片提交时不会与服务端记录重复(tmp_path):
    session = _session(tmp_path)
    part = session.import_normalized_image(
        _png_with_metadata(tmp_path / "a.png", size=(320, 200))
    )
    # 模拟 view_image 已按 render_key 记过账
    session.record_image_ref(
        render_key="sha:low:jpeg",
        image=part,
        size_bytes=1024,
        task_id="task-a",
    )
    tool_message = Message(
        "tool",
        [
            TextPart(
                serialize_tool_result(
                    ToolExecutionResult(
                        success=True,
                        output={
                            "embedded": True,
                            "asset": part.source,
                            "dedupe_key": "sha:low:jpeg",
                            "media_type": "image/jpeg",
                            "bytes": 1024,
                        },
                        images=(part,),
                    )
                )
            ),
            part,
        ],
        tool_call_id="call-1",
    )

    session.record_committed_images([tool_message], task_id="task-a")

    # 同一 asset 不因提交再记一条
    assert session.seen_image("sha:low:jpeg", "task-a") == 1
    assert session.session_image_usage().count == 1


def test_提交记账失败会抛出而不是静默丢弃(tmp_path, monkeypatch):
    from icarus.runtime.assets import ImageLedgerError
    from icarus.runtime.image_ledger import ImageLedger

    session = _session(tmp_path)
    part = session.import_normalized_image(
        _png_with_metadata(tmp_path / "a.png", size=(320, 200))
    )

    def locked(self, **kwargs):
        raise RuntimeError("database is locked")

    monkeypatch.setattr(ImageLedger, "record", locked)
    try:
        session.record_committed_images([Message("user", [part])])
    except ImageLedgerError as error:
        assert error.failures[0][0] == part.source
    else:  # pragma: no cover - 断言失败路径
        raise AssertionError("ledger failure was swallowed")