"""SQLite 存储层：设计文档第 3 节的主表，外加占位符映射、整合报告与次日卡片缓存。

已冻结（FROZEN）：项目后续只维护 Go 版（`amc/`），Go 是唯一的 schema owner（迁移到 v9）。
本 Python 实现仅作参考与独立库实验保留，请勿再演进此处的 SCHEMA_VERSION 或新增迁移——
否则会与 Go 在共享 `schema_meta.version` 上撞号（Python 的 v3 与 Go 的 v3 语义不同）。
"""
from __future__ import annotations

import sqlite3
from pathlib import Path

SCHEMA_VERSION = 3

SCHEMA = """
CREATE TABLE IF NOT EXISTS segment (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    ts_start    TEXT NOT NULL,
    ts_end      TEXT NOT NULL,
    text_masked TEXT NOT NULL,
    source      TEXT NOT NULL DEFAULT 'manual',
    processed   INTEGER NOT NULL DEFAULT 0 CHECK (processed IN (0, 1)),
    document_id INTEGER,
    chat_meta   TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_segment_processed ON segment(processed);

CREATE TABLE IF NOT EXISTS daily_summary (
    date     TEXT PRIMARY KEY,
    summary  TEXT NOT NULL DEFAULT '',
    topics   TEXT NOT NULL DEFAULT '[]',
    node_ids TEXT NOT NULL DEFAULT '[]'
);

CREATE TABLE IF NOT EXISTS node (
    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
    type               TEXT NOT NULL CHECK (type IN ('fact','event','person','concept','todo','day')),
    title              TEXT NOT NULL,
    content            TEXT NOT NULL,
    summary            TEXT NOT NULL DEFAULT '',
    importance         REAL NOT NULL DEFAULT 0.5 CHECK (importance >= 0 AND importance <= 1),
    status             TEXT NOT NULL DEFAULT 'active'
                       CHECK (status IN ('active','archived','superseded')),
    source_segment_ids TEXT NOT NULL DEFAULT '[]',
    document_id        INTEGER,
    part_index         INTEGER,
    embedding          BLOB,
    created_at         TEXT NOT NULL,
    updated_at         TEXT NOT NULL,
    step               INTEGER NOT NULL DEFAULT 0 CHECK (step >= 0),
    interval_days      INTEGER NOT NULL DEFAULT 1 CHECK (interval_days >= 1),
    due_at             TEXT,
    last_reviewed_at   TEXT,
    reps               INTEGER NOT NULL DEFAULT 0,
    lapses             INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_node_due ON node(status, due_at);
CREATE INDEX IF NOT EXISTS idx_node_type ON node(type);

CREATE TABLE IF NOT EXISTS edge (
    src        INTEGER NOT NULL REFERENCES node(id) ON DELETE CASCADE,
    dst        INTEGER NOT NULL REFERENCES node(id) ON DELETE CASCADE,
    relation   TEXT NOT NULL CHECK (relation IN ('related','part_of','causes','same_as')),
    weight     REAL NOT NULL DEFAULT 1.0,
    created_at TEXT NOT NULL,
    PRIMARY KEY (src, dst, relation)
);
CREATE INDEX IF NOT EXISTS idx_edge_dst ON edge(dst);

CREATE TABLE IF NOT EXISTS review_log (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    node_id     INTEGER NOT NULL REFERENCES node(id) ON DELETE CASCADE,
    ts          TEXT NOT NULL,
    card_type   TEXT NOT NULL,
    feedback    TEXT NOT NULL CHECK (feedback IN ('remembered','fuzzy','forgot')),
    step_before INTEGER NOT NULL,
    step_after  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_review_log_node ON review_log(node_id);

CREATE TABLE IF NOT EXISTS daily_card (
    review_date  TEXT NOT NULL,
    node_id      INTEGER NOT NULL REFERENCES node(id) ON DELETE CASCADE,
    card_type    TEXT NOT NULL,
    question     TEXT NOT NULL,
    answer       TEXT NOT NULL,
    step         INTEGER NOT NULL,
    content_hash TEXT NOT NULL,
    source       TEXT NOT NULL DEFAULT 'llm'
                 CHECK (source IN ('llm', 'local')),
    created_at   TEXT NOT NULL,
    PRIMARY KEY (review_date, node_id)
);
CREATE INDEX IF NOT EXISTS idx_daily_card_date ON daily_card(review_date);

CREATE TABLE IF NOT EXISTS placeholder_map (
    placeholder TEXT PRIMARY KEY,
    real_value  TEXT NOT NULL UNIQUE,
    kind        TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS consolidation_report (
    date        TEXT PRIMARY KEY,
    report_json TEXT NOT NULL,
    created_at  TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS document (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    sha256        TEXT NOT NULL UNIQUE,
    path          TEXT NOT NULL DEFAULT '',
    title         TEXT NOT NULL DEFAULT '',
    date          TEXT NOT NULL DEFAULT '',
    chars         INTEGER NOT NULL DEFAULT 0,
    overview      TEXT NOT NULL DEFAULT '',
    part_count    INTEGER NOT NULL DEFAULT 0,
    sections_json TEXT NOT NULL DEFAULT '[]',
    parts_json    TEXT NOT NULL DEFAULT '[]',
    status        TEXT NOT NULL DEFAULT 'pending'
                  CHECK (status IN ('pending','processed')),
    attempts      INTEGER NOT NULL DEFAULT 0,
    last_error    TEXT NOT NULL DEFAULT '',
    report_json   TEXT NOT NULL DEFAULT '',
    created_at    TEXT NOT NULL,
    processed_at  TEXT
);
CREATE INDEX IF NOT EXISTS idx_document_status ON document(status);

CREATE TABLE IF NOT EXISTS schema_meta (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

-- 群聊监听配置：用户授权监听的来源/群/关注人
CREATE TABLE IF NOT EXISTS chat_source (
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    app              TEXT NOT NULL DEFAULT 'wechat'
                     CHECK (app IN ('wechat', 'qq')),
    group_keyword    TEXT NOT NULL DEFAULT '',
    contact_keyword  TEXT NOT NULL DEFAULT '',
    priority_words   TEXT NOT NULL DEFAULT '[]',
    min_importance   REAL NOT NULL DEFAULT 0.3
                     CHECK (min_importance >= 0 AND min_importance <= 1),
    enabled          INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    created_at       TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_chat_source_enabled ON chat_source(enabled);

-- 已提取的聊天消息指纹：避免同一消息被 OCR 重复抓取多次
CREATE TABLE IF NOT EXISTS chat_message (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    fingerprint TEXT NOT NULL UNIQUE,
    app         TEXT NOT NULL DEFAULT 'wechat',
    group_name  TEXT NOT NULL DEFAULT '',
    sender      TEXT NOT NULL DEFAULT '',
    text_masked TEXT NOT NULL,
    importance  REAL NOT NULL DEFAULT 0.5,
    first_seen  TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_chat_message_fp ON chat_message(fingerprint);
"""


def connect(path: str | Path) -> sqlite3.Connection:
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    conn = sqlite3.connect(path)
    conn.row_factory = sqlite3.Row
    conn.execute("PRAGMA foreign_keys = ON")
    conn.execute("PRAGMA journal_mode = WAL")
    init_db(conn)
    return conn


def _table_exists(conn: sqlite3.Connection, table: str) -> bool:
    row = conn.execute(
        "SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = ?",
        (table,),
    ).fetchone()
    return row is not None


def _read_version(conn: sqlite3.Connection) -> int | None:
    row = conn.execute(
        "SELECT value FROM schema_meta WHERE key = 'version'"
    ).fetchone()
    if row is None:
        return None
    try:
        return int(row["value"])
    except (TypeError, ValueError):
        return None


def _write_version(conn: sqlite3.Connection, version: int) -> None:
    conn.execute(
        "INSERT INTO schema_meta(key, value) VALUES ('version', ?) "
        "ON CONFLICT(key) DO UPDATE SET value = excluded.value",
        (str(version),),
    )


def _add_column_if_missing(
    conn: sqlite3.Connection, table: str, column: str, ddl: str
) -> None:
    columns = {
        row["name"] for row in conn.execute(f"PRAGMA table_info({table})")
    }
    if column not in columns:
        conn.execute(f"ALTER TABLE {table} ADD COLUMN {column} {ddl}")


def _migrate_v1_to_v2(conn: sqlite3.Connection) -> None:
    """v1 -> v2：节点摘要/文档归属、片段文档归属、文档表索引。

    `SCHEMA` 里的 CREATE TABLE 不会给旧表补列，所以这里必须显式 ALTER。
    新列索引不能提前放在 `SCHEMA`，否则旧库执行时会因列不存在而失败。
    """
    _add_column_if_missing(
        conn, "node", "summary", "TEXT NOT NULL DEFAULT ''"
    )
    _add_column_if_missing(conn, "node", "document_id", "INTEGER")
    _add_column_if_missing(conn, "node", "part_index", "INTEGER")
    _add_column_if_missing(conn, "segment", "document_id", "INTEGER")
    conn.execute(
        "CREATE INDEX IF NOT EXISTS idx_node_document ON node(document_id)"
    )
    conn.execute(
        "CREATE INDEX IF NOT EXISTS idx_segment_document "
        "ON segment(document_id)"
    )


def _migrate_v2_to_v3(conn: sqlite3.Connection) -> None:
    """v2 -> v3：段片段新增 chat_meta 列，供聊天监听记录群名/发送者。"""
    _add_column_if_missing(
        conn, "segment", "chat_meta", "TEXT NOT NULL DEFAULT ''"
    )


def init_db(conn: sqlite3.Connection) -> None:
    had_node = _table_exists(conn, "node")
    conn.executescript(SCHEMA)
    version = _read_version(conn)
    if version is None:
        # 全新库从 0 开始；已有 v1 表但没有版本记录的旧库按 1 处理。
        version = 1 if had_node else 0
        _write_version(conn, version)
    if version < 2:
        _migrate_v1_to_v2(conn)
        _write_version(conn, 2)
    if version < 3:
        _migrate_v2_to_v3(conn)
        _write_version(conn, 3)
    conn.commit()
