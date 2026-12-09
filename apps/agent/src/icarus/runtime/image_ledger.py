"""图片引用账本：身份用内容哈希，作用域用 refs 行。

身份（``images.id``）是 asset 字节的 sha256 文件名，天然全局；"以什么方式看过"
（``render_key`` = 源字节哈希 + 档位 + 格式 + 裁剪区域）和作用域（session / task）
都是 ``refs`` 行的属性：

- 同一份 asset 可以由多个 render_key 产生（例如不同 ``max_bytes`` 恰好编码出
  相同字节），同一 render_key 也可能在不同时间编码出不同 asset。两者是多对多，
  所以 render_key 不能是 ``images`` 上的唯一列——v1 那样做会在第二种情况下
  直接 ``IntegrityError``。
- ``images.last_seen`` 记录该 blob 最近一次被导入或引用的时间，GC 据此判断
  宽限期，而不是只看文件 mtime。

写入发生在工具结果产生时，读取是一次索引查询，不再扫消息体的 JSON。
同一个 workspace 的所有会话共享一个数据库文件，使用 WAL 与 busy_timeout
支持多连接并发写。
"""

from __future__ import annotations

import sqlite3
import threading
import time
from dataclasses import dataclass
from pathlib import Path
from typing import Any, Callable, Iterable

SCHEMA_VERSION = 2
BUSY_TIMEOUT_MS = 5000

_SCHEMA_V2 = """
CREATE TABLE IF NOT EXISTS images (
    id          TEXT PRIMARY KEY,
    bytes       INTEGER NOT NULL,
    w           INTEGER,
    h           INTEGER,
    mime        TEXT,
    first_seen  INTEGER NOT NULL,
    last_seen   INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS refs (
    message_id  TEXT NOT NULL,
    block_idx   INTEGER NOT NULL,
    image_id    TEXT NOT NULL,
    render_key  TEXT NOT NULL DEFAULT '',
    embedded    INTEGER NOT NULL,
    session_id  TEXT NOT NULL DEFAULT '',
    task_id     TEXT NOT NULL DEFAULT '',
    workspace   TEXT,
    created_at  INTEGER NOT NULL,
    PRIMARY KEY (message_id, block_idx, image_id, render_key, session_id, task_id)
);
CREATE INDEX IF NOT EXISTS refs_image ON refs (image_id);
CREATE INDEX IF NOT EXISTS refs_render ON refs (render_key, session_id, task_id);
CREATE INDEX IF NOT EXISTS refs_message ON refs (message_id);
CREATE INDEX IF NOT EXISTS refs_session ON refs (session_id);
CREATE INDEX IF NOT EXISTS refs_task ON refs (task_id);
CREATE TABLE IF NOT EXISTS meta (
    key   TEXT PRIMARY KEY,
    value TEXT
);
"""


@dataclass(frozen=True)
class LedgerUsage:
    count: int
    bytes: int


@dataclass(frozen=True)
class BlobRecord:
    """GC 判断一个 blob 是否可回收所需的账本信息。"""

    image_id: str
    last_seen: int
    """最近一次导入或引用该 blob 的时间（unix 秒）。"""
    referenced: bool


class ImageLedger:
    """workspace 级图片引用账本；线程安全，可多连接并发使用。"""

    def __init__(
        self, path: Path | str, *, clock: Callable[[], float] = time.time
    ) -> None:
        self.path = Path(path)
        self._clock = clock
        self.path.parent.mkdir(parents=True, exist_ok=True)
        self._lock = threading.RLock()
        self._connection = sqlite3.connect(
            self.path,
            check_same_thread=False,
            isolation_level=None,
            timeout=BUSY_TIMEOUT_MS / 1000,
        )
        with self._lock:
            self._connection.execute(f"PRAGMA busy_timeout = {BUSY_TIMEOUT_MS}")
            self._connection.execute("PRAGMA journal_mode = WAL")
            self._connection.execute("PRAGMA foreign_keys = ON")
            self._migrate()

    def close(self) -> None:
        with self._lock:
            self._connection.close()

    def __enter__(self) -> "ImageLedger":
        return self

    def __exit__(self, *exc_info: object) -> None:
        self.close()

    # ---- 结构 ----

    def _migrate(self) -> None:
        version = int(self._connection.execute("PRAGMA user_version").fetchone()[0])
        if version >= SCHEMA_VERSION:
            return
        with self._transaction():
            columns = {
                row[1]
                for row in self._connection.execute("PRAGMA table_info(images)")
            }
            if "render_key" in columns:
                self._migrate_v1_to_v2()
            for statement in _statements(_SCHEMA_V2):
                self._connection.execute(statement)
            self._connection.execute(f"PRAGMA user_version = {SCHEMA_VERSION}")

    def _migrate_v1_to_v2(self) -> None:
        """v1：render_key 在 images 上且 UNIQUE；v2：挪到 refs，并加 last_seen。"""

        self._connection.execute("ALTER TABLE images RENAME TO images_v1")
        self._connection.execute("ALTER TABLE refs RENAME TO refs_v1")
        for index in ("refs_image", "refs_message", "refs_session", "refs_task"):
            self._connection.execute(f"DROP INDEX IF EXISTS {index}")
        for statement in _statements(_SCHEMA_V2):
            self._connection.execute(statement)
        self._connection.execute(
            """
            INSERT INTO images (id, bytes, w, h, mime, first_seen, last_seen)
            SELECT id, bytes, w, h, mime, first_seen, first_seen FROM images_v1
            """
        )
        # v1 的 refs 没有 render_key，从当时 images 上唯一的那一个补回来。
        self._connection.execute(
            """
            INSERT OR IGNORE INTO refs
                (message_id, block_idx, image_id, render_key, embedded,
                 session_id, task_id, workspace, created_at)
            SELECT r.message_id, r.block_idx, r.image_id,
                   COALESCE(i.render_key, ''), r.embedded,
                   r.session_id, r.task_id, r.workspace, r.created_at
            FROM refs_v1 r LEFT JOIN images_v1 i ON i.id = r.image_id
            """
        )
        self._connection.execute(
            """
            UPDATE images SET last_seen = MAX(last_seen, COALESCE(
                (SELECT MAX(created_at) FROM refs WHERE refs.image_id = images.id),
                last_seen))
            """
        )
        self._connection.execute("DROP TABLE refs_v1")
        self._connection.execute("DROP TABLE images_v1")

    # ---- 写 ----

    def touch(
        self,
        *,
        image_id: str,
        size_bytes: int,
        width: int | None = None,
        height: int | None = None,
        mime: str | None = None,
    ) -> None:
        """登记 blob 本身（导入时调用）；已存在时刷新 ``last_seen``。"""

        with self._lock, self._transaction():
            self._upsert_image(image_id, size_bytes, width, height, mime, int(self._clock()))

    def record(
        self,
        *,
        image_id: str,
        render_key: str | None,
        size_bytes: int,
        width: int | None = None,
        height: int | None = None,
        mime: str | None = None,
        message_id: str = "",
        block_idx: int = -1,
        session_id: str = "",
        task_id: str | None = None,
        workspace: str | None = None,
        embedded: bool = True,
    ) -> None:
        """在一个事务里登记 blob 与一条引用；失败抛 ``sqlite3.Error``。"""

        now = int(self._clock())
        with self._lock, self._transaction():
            self._upsert_image(image_id, size_bytes, width, height, mime, now)
            self._connection.execute(
                """
                INSERT INTO refs
                    (message_id, block_idx, image_id, render_key, embedded,
                     session_id, task_id, workspace, created_at)
                VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
                ON CONFLICT(message_id, block_idx, image_id, render_key,
                            session_id, task_id)
                DO UPDATE SET
                    embedded = excluded.embedded,
                    workspace = excluded.workspace
                """,
                (
                    message_id,
                    block_idx,
                    image_id,
                    render_key or "",
                    1 if embedded else 0,
                    session_id,
                    task_id or "",
                    workspace,
                    now,
                ),
            )

    def _upsert_image(
        self,
        image_id: str,
        size_bytes: int,
        width: int | None,
        height: int | None,
        mime: str | None,
        now: int,
    ) -> None:
        self._connection.execute(
            """
            INSERT INTO images (id, bytes, w, h, mime, first_seen, last_seen)
            VALUES (?, ?, ?, ?, ?, ?, ?)
            ON CONFLICT(id) DO UPDATE SET
                bytes = CASE WHEN excluded.bytes > 0 THEN excluded.bytes
                             ELSE images.bytes END,
                w = COALESCE(excluded.w, images.w),
                h = COALESCE(excluded.h, images.h),
                mime = COALESCE(excluded.mime, images.mime),
                last_seen = MAX(images.last_seen, excluded.last_seen)
            """,
            (image_id, size_bytes, width, height, mime, now, now),
        )

    # ---- 读 ----

    def seen(
        self, render_key: str, *, task_id: str | None, session_id: str = ""
    ) -> int:
        """该渲染在指定会话/任务中已附着的次数。"""

        with self._lock:
            row = self._connection.execute(
                """
                SELECT COUNT(*) FROM refs
                WHERE render_key = ? AND task_id = ? AND session_id = ?
                  AND embedded = 1
                """,
                (render_key, task_id or "", session_id),
            ).fetchone()
        return int(row[0]) if row else 0

    def usage(
        self, *, task_id: str | None, session_id: str = ""
    ) -> LedgerUsage:
        with self._lock:
            row = self._connection.execute(
                """
                SELECT COUNT(*), COALESCE(SUM(i.bytes), 0) FROM refs r
                JOIN images i ON i.id = r.image_id
                WHERE r.task_id = ? AND r.session_id = ? AND r.embedded = 1
                """,
                (task_id or "", session_id),
            ).fetchone()
        if not row:
            return LedgerUsage(0, 0)
        return LedgerUsage(int(row[0]), int(row[1]))

    def session_usage(self, *, session_id: str = "") -> LedgerUsage:
        """整个会话（跨 task）的图片数与字节数，用于会话级配额。"""

        with self._lock:
            row = self._connection.execute(
                """
                SELECT COUNT(*), COALESCE(SUM(i.bytes), 0) FROM refs r
                JOIN images i ON i.id = r.image_id
                WHERE r.session_id = ? AND r.embedded = 1
                """,
                (session_id,),
            ).fetchone()
        if not row:
            return LedgerUsage(0, 0)
        return LedgerUsage(int(row[0]), int(row[1]))

    def has_image(self, image_id: str, *, session_id: str = "") -> bool:
        """该 asset 在本会话里是否已有引用行（提交时避免重复记账）。"""

        with self._lock:
            row = self._connection.execute(
                "SELECT 1 FROM refs WHERE image_id = ? AND session_id = ? LIMIT 1",
                (image_id, session_id),
            ).fetchone()
        return row is not None

    def image(self, image_id: str) -> dict[str, Any] | None:
        with self._lock:
            row = self._connection.execute(
                "SELECT id, bytes, w, h, mime, last_seen FROM images WHERE id = ?",
                (image_id,),
            ).fetchone()
        if row is None:
            return None
        return {
            "id": row[0],
            "bytes": row[1],
            "width": row[2],
            "height": row[3],
            "mime": row[4],
            "last_seen": row[5],
        }

    def render_key_for(
        self, image_id: str, *, session_id: str | None = None
    ) -> str | None:
        """产生该 asset 的最近一个 render_key；没有记录返回 ``None``。"""

        query = (
            "SELECT render_key FROM refs WHERE image_id = ? AND render_key != ''"
        )
        params: tuple[Any, ...] = (image_id,)
        if session_id is not None:
            query += " AND session_id = ?"
            params += (session_id,)
        query += " ORDER BY created_at DESC, rowid DESC LIMIT 1"
        with self._lock:
            row = self._connection.execute(query, params).fetchone()
        return None if row is None else str(row[0])

    # ---- GC 支持 ----

    def ledger_epoch(self) -> int | None:
        """账本"可信起点"；为空表示尚未迁移/重建，GC 不得运行。"""

        value = self._get_meta("ledger_epoch")
        return int(value) if value is not None else None

    def mark_ready(self) -> None:
        """记录账本可信起点；已存在时保持最早的那个，重复调用不推后 epoch。"""

        with self._lock, self._transaction():
            if self._get_meta("ledger_epoch") is None:
                self._set_meta("ledger_epoch", str(int(self._clock())))

    def referenced_ids(self) -> set[str]:
        """所有被任何引用行指向的 asset id（含 embedded=0 的占位符）。"""

        with self._lock:
            rows = self._connection.execute(
                "SELECT DISTINCT image_id FROM refs"
            ).fetchall()
        return {str(row[0]) for row in rows}

    def blob_record(self, image_id: str) -> BlobRecord | None:
        """GC 用：该 blob 的最近活动时间与是否仍被引用；账本不认识返回 ``None``。"""

        with self._lock:
            row = self._connection.execute(
                """
                SELECT i.last_seen,
                       COALESCE((SELECT MAX(created_at) FROM refs
                                 WHERE image_id = i.id), 0),
                       EXISTS(SELECT 1 FROM refs WHERE image_id = i.id)
                FROM images i WHERE i.id = ?
                """,
                (image_id,),
            ).fetchone()
        if row is None:
            return None
        return BlobRecord(
            image_id=image_id,
            last_seen=max(int(row[0]), int(row[1])),
            referenced=bool(row[2]),
        )

    def adopt(self, *, image_id: str, size_bytes: int) -> bool:
        """把账本不认识的 blob 纳入管理；宽限期从现在开始算。

        用于 v1 时代写入、从未被引用的 blob：它们没有 images 行，
        不收养就永远不会被回收。已存在的行不动，返回是否新建。
        """

        now = int(self._clock())
        with self._lock, self._transaction():
            cursor = self._connection.execute(
                """
                INSERT OR IGNORE INTO images (id, bytes, first_seen, last_seen)
                VALUES (?, ?, ?, ?)
                """,
                (image_id, size_bytes, now, now),
            )
            return cursor.rowcount > 0

    def forget_image(self, image_id: str) -> bool:
        """blob 删除后清掉 images 行；仍有引用时拒绝并返回 ``False``。"""

        with self._lock, self._transaction():
            referenced = self._connection.execute(
                "SELECT 1 FROM refs WHERE image_id = ? LIMIT 1", (image_id,)
            ).fetchone()
            if referenced is not None:
                return False
            self._connection.execute("DELETE FROM images WHERE id = ?", (image_id,))
            return True

    # ---- 冷启动重建 ----

    def scanned_offset(self, *, session_id: str = "") -> int:
        value = self._get_meta(_offset_key(session_id))
        return int(value) if value is not None else 0

    def rebuild(
        self,
        messages: Iterable[Any],
        *,
        task_id: str | None,
        workspace: str,
        session_id: str = "",
    ) -> int:
        """从消息补账；只处理该会话上次偏移之后的新消息，可断点续跑。

        偏移按 session 分别记录：账本是 workspace 级共享的，
        一个会话的进度不能让另一个会话跳过消息。
        """

        offset = self.scanned_offset(session_id=session_id)
        scanned = 0
        now = int(self._clock())
        with self._lock, self._transaction():
            for index, message in enumerate(messages):
                if index < offset:
                    continue
                scanned += 1
                for block_idx, part in enumerate(getattr(message, "content", ())):
                    source = getattr(part, "source", None)
                    if getattr(part, "source_type", None) != "asset" or not isinstance(
                        source, str
                    ):
                        continue
                    owner = getattr(message, "task_id", None) or task_id
                    self._upsert_image(
                        source, 0, None, None, getattr(part, "media_type", None), now
                    )
                    self._connection.execute(
                        """
                        INSERT OR IGNORE INTO refs
                            (message_id, block_idx, image_id, render_key, embedded,
                             session_id, task_id, workspace, created_at)
                        VALUES (?, ?, ?, '', 1, ?, ?, ?, ?)
                        """,
                        (
                            f"m{index}",
                            block_idx,
                            source,
                            session_id,
                            owner or "",
                            workspace,
                            now,
                        ),
                    )
            self._set_meta(_offset_key(session_id), str(offset + scanned))
            if self._get_meta("ledger_epoch") is None:
                self._set_meta("ledger_epoch", str(now))
        return scanned

    # ---- 内部 ----

    def _transaction(self):
        return _Transaction(self._connection)

    def _get_meta(self, key: str) -> str | None:
        with self._lock:
            row = self._connection.execute(
                "SELECT value FROM meta WHERE key = ?", (key,)
            ).fetchone()
        return row[0] if row else None

    def _set_meta(self, key: str, value: str) -> None:
        self._connection.execute(
            "INSERT INTO meta (key, value) VALUES (?, ?) "
            "ON CONFLICT(key) DO UPDATE SET value = excluded.value",
            (key, value),
        )


class _Transaction:
    """可重入的 ``BEGIN IMMEDIATE`` 事务：外层负责提交，内层直接复用。

    IMMEDIATE 在开始时就拿写锁，避免两个连接都读后再升级写锁时的死锁；
    拿不到锁时由 busy_timeout 等待。
    """

    def __init__(self, connection: sqlite3.Connection) -> None:
        self._connection = connection
        self._owner = False

    def __enter__(self) -> None:
        if not self._connection.in_transaction:
            self._connection.execute("BEGIN IMMEDIATE")
            self._owner = True

    def __exit__(self, exc_type: object, exc: object, tb: object) -> None:
        if not self._owner:
            return
        if exc_type is None:
            self._connection.execute("COMMIT")
        else:
            self._connection.execute("ROLLBACK")


def _offset_key(session_id: str) -> str:
    return f"last_scanned_offset:{session_id}" if session_id else "last_scanned_offset"


def _statements(script: str) -> list[str]:
    return [part.strip() for part in script.split(";") if part.strip()]
