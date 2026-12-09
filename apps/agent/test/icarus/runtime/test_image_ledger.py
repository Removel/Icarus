from icarus.core.models.messages import ImagePart, Message, TextPart
from icarus.runtime.image_ledger import ImageLedger


def _ledger(tmp_path):
    return ImageLedger(tmp_path / "images.db")


def test_seen按task隔离而身份按内容共享(tmp_path):
    ledger = _ledger(tmp_path)
    ledger.record(
        image_id="assets/a.jpg",
        render_key="sha:low:jpeg",
        size_bytes=1000,
        width=800,
        height=600,
        mime="image/jpeg",
        task_id="task-a",
    )

    assert ledger.seen("sha:low:jpeg", task_id="task-a") == 1
    assert ledger.seen("sha:low:jpeg", task_id="task-b") == 0
    # 身份是内容：同一 id 全局只有一行，不随 task 复制
    assert ledger.image("assets/a.jpg")["bytes"] == 1000


def test_同一图片在不同task各记一条引用(tmp_path):
    ledger = _ledger(tmp_path)
    for task in ("task-a", "task-b"):
        ledger.record(
            image_id="assets/a.jpg",
            render_key="sha:low:jpeg",
            size_bytes=1000,
            mime="image/jpeg",
            task_id=task,
        )

    assert ledger.seen("sha:low:jpeg", task_id="task-a") == 1
    assert ledger.seen("sha:low:jpeg", task_id="task-b") == 1


def test_usage按task汇总字节(tmp_path):
    ledger = _ledger(tmp_path)
    ledger.record(
        image_id="assets/a.jpg",
        render_key="a",
        size_bytes=1000,
        task_id="task-a",
    )
    ledger.record(
        image_id="assets/b.jpg",
        render_key="b",
        size_bytes=2000,
        task_id="task-a",
    )
    ledger.record(
        image_id="assets/c.jpg",
        render_key="c",
        size_bytes=4000,
        task_id="task-b",
    )

    usage = ledger.usage(task_id="task-a")

    assert usage.count == 2
    assert usage.bytes == 3000


def test_embedded_false不计入seen(tmp_path):
    ledger = _ledger(tmp_path)
    ledger.record(
        image_id="assets/a.jpg",
        render_key="a",
        size_bytes=1000,
        task_id="task-a",
        embedded=False,
    )

    assert ledger.seen("a", task_id="task-a") == 0


def test_rebuild增量扫描且可断点(tmp_path):
    ledger = _ledger(tmp_path)
    messages = [
        Message("user", [TextPart("q")]),
        Message("assistant", [ImagePart("assets/a.jpg", "asset", "image/jpeg")]),
        Message("assistant", [ImagePart("assets/b.jpg", "asset", "image/jpeg")]),
    ]

    assert ledger.rebuild(messages[:2], task_id="task-a", workspace="ws") == 2
    assert ledger.scanned_offset() == 2
    assert ledger.image("assets/a.jpg") is not None

    assert ledger.rebuild(messages, task_id="task-a", workspace="ws") == 1
    assert ledger.scanned_offset() == 3
    assert ledger.image("assets/b.jpg") is not None
    # 再跑一次没有新消息
    assert ledger.rebuild(messages, task_id="task-a", workspace="ws") == 0


def test_同一渲染在不同session互不影响(tmp_path):
    ledger = _ledger(tmp_path)
    ledger.record(
        image_id="assets/a.jpg",
        render_key="sha:low:jpeg",
        size_bytes=1000,
        task_id="task-a",
        session_id="session-1",
    )

    assert ledger.seen("sha:low:jpeg", task_id="task-a", session_id="session-1") == 1
    assert ledger.seen("sha:low:jpeg", task_id="task-a", session_id="session-2") == 0
    # 身份是内容：跨 session 仍然只有一行 images
    assert ledger.image("assets/a.jpg")["bytes"] == 1000

def test_v1数据库迁移到v2并保留引用(tmp_path):
    import sqlite3

    path = tmp_path / "images.db"
    connection = sqlite3.connect(path)
    connection.executescript(
        """
        CREATE TABLE images (id TEXT PRIMARY KEY, render_key TEXT UNIQUE,
            bytes INTEGER NOT NULL, w INTEGER, h INTEGER, mime TEXT,
            first_seen INTEGER NOT NULL);
        CREATE TABLE refs (message_id TEXT NOT NULL, block_idx INTEGER NOT NULL,
            image_id TEXT NOT NULL, embedded INTEGER NOT NULL,
            session_id TEXT NOT NULL DEFAULT '', task_id TEXT NOT NULL DEFAULT '',
            workspace TEXT, created_at INTEGER NOT NULL,
            PRIMARY KEY (message_id, block_idx, image_id, session_id, task_id));
        CREATE INDEX refs_image ON refs (image_id);
        CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT);
        INSERT INTO images VALUES ('assets/a.jpg', 'sha:low:jpeg', 1000, 8, 6, 'image/jpeg', 100);
        INSERT INTO refs VALUES ('', -1, 'assets/a.jpg', 1, 's1', 'task-a', 'ws', 200);
        INSERT INTO meta VALUES ('ledger_epoch', '50');
        """
    )
    connection.close()

    ledger = ImageLedger(path)

    assert ledger.seen("sha:low:jpeg", task_id="task-a", session_id="s1") == 1
    assert ledger.render_key_for("assets/a.jpg") == "sha:low:jpeg"
    assert ledger.image("assets/a.jpg")["last_seen"] == 200
    assert ledger.ledger_epoch() == 50
    # v2 允许同一 render_key 指向另一个 asset
    ledger.record(image_id="assets/b.jpg", render_key="sha:low:jpeg", size_bytes=1, task_id="task-b")
    ledger.close()
    # 再次打开不重复迁移
    ImageLedger(path).close()


def test_rebuild偏移按session隔离(tmp_path):
    ledger = _ledger(tmp_path)
    messages = [Message("assistant", [ImagePart("assets/a.jpg", "asset", "image/jpeg")])]

    assert ledger.rebuild(messages, task_id="t", workspace="ws", session_id="s1") == 1
    # 另一个会话共用同一个 workspace 账本，但不能被 s1 的进度跳过
    assert ledger.rebuild(messages, task_id="t", workspace="ws", session_id="s2") == 1


def test_mark_ready不推后epoch(tmp_path):
    clock = iter([100.0, 900.0])
    ledger = ImageLedger(tmp_path / "images.db", clock=lambda: next(clock))

    ledger.mark_ready()
    ledger.mark_ready()

    assert ledger.ledger_epoch() == 100


def test_两个连接并发写同一个账本(tmp_path):
    import threading

    first = ImageLedger(tmp_path / "images.db")
    second = ImageLedger(tmp_path / "images.db")
    errors = []

    def write(ledger, prefix):
        try:
            for index in range(50):
                ledger.record(image_id=f"assets/{prefix}{index}.jpg", render_key=f"{prefix}{index}", size_bytes=1, task_id="t")
        except Exception as error:  # pragma: no cover - 断言失败路径
            errors.append(error)

    threads = [threading.Thread(target=write, args=(ledger, prefix)) for ledger, prefix in ((first, "a"), (second, "b"))]
    for thread in threads:
        thread.start()
    for thread in threads:
        thread.join()

    assert errors == []
    assert first.usage(task_id="t").count == 100