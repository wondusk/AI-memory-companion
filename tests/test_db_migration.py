import sqlite3

from backend.db import connect, init_db


OLD_SCHEMA = """
CREATE TABLE node (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    type TEXT NOT NULL,
    title TEXT NOT NULL,
    content TEXT NOT NULL,
    importance REAL NOT NULL DEFAULT 0.5,
    status TEXT NOT NULL DEFAULT 'active',
    source_segment_ids TEXT NOT NULL DEFAULT '[]',
    embedding BLOB,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    step INTEGER NOT NULL DEFAULT 0,
    interval_days INTEGER NOT NULL DEFAULT 1,
    due_at TEXT,
    last_reviewed_at TEXT,
    reps INTEGER NOT NULL DEFAULT 0,
    lapses INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE segment (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    ts_start TEXT NOT NULL,
    ts_end TEXT NOT NULL,
    text_masked TEXT NOT NULL,
    source TEXT NOT NULL DEFAULT 'manual',
    processed INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE schema_meta (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL
);
INSERT INTO schema_meta(key, value) VALUES ('version', '1');
INSERT INTO node(type, title, content, created_at, updated_at)
VALUES ('fact', '旧节点', '旧内容', '2026-11-01T00:00:00', '2026-11-01T00:00:00');
INSERT INTO segment(ts_start, ts_end, text_masked)
VALUES ('2026-11-01T00:00:00', '2026-11-01T00:00:00', '旧片段');
"""


def _columns(conn, table):
    return {row["name"] for row in conn.execute(f"PRAGMA table_info({table})")}


def test_v1_database_is_migrated_and_data_preserved(tmp_path):
    path = tmp_path / "old.db"
    raw = sqlite3.connect(path)
    raw.executescript(OLD_SCHEMA)
    raw.commit()
    raw.close()

    conn = connect(path)
    try:
        assert _columns(conn, "node") >= {
            "summary",
            "document_id",
            "part_index",
        }
        assert "document_id" in _columns(conn, "segment")
        assert "chat_meta" in _columns(conn, "segment")
        assert conn.execute(
            "SELECT value FROM schema_meta WHERE key = 'version'"
        ).fetchone()["value"] == "3"
        assert conn.execute(
            "SELECT title, summary FROM node"
        ).fetchone()["title"] == "旧节点"
        assert conn.execute(
            "SELECT text_masked FROM segment"
        ).fetchone()["text_masked"] == "旧片段"
        assert conn.execute(
            "SELECT COUNT(*) AS c FROM document"
        ).fetchone()["c"] == 0

        # 再次初始化必须幂等。
        init_db(conn)
        init_db(conn)
        assert conn.execute(
            "SELECT value FROM schema_meta WHERE key = 'version'"
        ).fetchone()["value"] == "3"
    finally:
        conn.close()
