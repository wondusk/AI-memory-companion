"""document 表与文档片段存储。

PDF/DOCX/TXT 导入时先把脱敏后的分段写成 `segment(document_id=...)`，
文档本身处于 pending；agent 处理成功后再由 `memory_apply` 标记 processed。
pending/failed 文档的 segment 不参与每日整合（查询加 document_id IS NULL）。
"""
from __future__ import annotations

import hashlib
import json
import sqlite3
from datetime import datetime

from .document_reader import DocumentSection
from .text_utils import normalize_space


def normalized_sha256(text: str) -> str:
    normalized = normalize_space(text)
    return hashlib.sha256(normalized.encode("utf-8")).hexdigest()


def find_document(conn: sqlite3.Connection, sha256: str):
    return conn.execute(
        "SELECT * FROM document WHERE sha256 = ?", (sha256,)
    ).fetchone()


def get_document(conn: sqlite3.Connection, document_id: int):
    return conn.execute(
        "SELECT * FROM document WHERE id = ?", (document_id,)
    ).fetchone()


def create_document(
    conn: sqlite3.Connection,
    *,
    sha256: str,
    path: str,
    title: str,
    date_str: str,
    created_at: str | None = None,
) -> int:
    created_at = created_at or datetime.now().isoformat(timespec="seconds")
    cur = conn.execute(
        """
        INSERT INTO document(
            sha256, path, title, date, created_at
        ) VALUES (?, ?, ?, ?, ?)
        """,
        (sha256, path, title, date_str, created_at),
    )
    return int(cur.lastrowid)


def insert_document_segments(
    conn: sqlite3.Connection,
    document_id: int,
    sections,
    *,
    date_str: str,
    now: str | None = None,
) -> list[dict]:
    """把 [(label, text)] 或 [{label,text}] 写成 segment，返回 sections_json。"""
    now = now or datetime.now().isoformat(timespec="seconds")
    timestamp = f"{date_str}T{now[11:19]}"
    payload: list[dict] = []
    total_chars = 0
    for index, section in enumerate(sections, 1):
        if isinstance(section, dict):
            label = str(section.get("label") or f"第{index}段")
            text = str(section.get("text") or "")
        else:
            label = str(getattr(section, "label", "") or f"第{index}段")
            text = str(getattr(section, "text", "") or "")
        text = text.strip()
        if not text:
            continue
        cur = conn.execute(
            "INSERT INTO segment(ts_start, ts_end, text_masked, source, "
            "processed, document_id) VALUES (?, ?, ?, 'import', 0, ?)",
            (timestamp, timestamp, text, document_id),
        )
        payload.append(
            {"label": label, "segment_ids": [int(cur.lastrowid)]}
        )
        total_chars += len(text)
    conn.execute(
        "UPDATE document SET sections_json = ?, chars = ? WHERE id = ?",
        (json.dumps(payload, ensure_ascii=False), total_chars, document_id),
    )
    return payload


def store_document(
    conn: sqlite3.Connection,
    *,
    sha256: str,
    path: str,
    title: str,
    date_str: str,
    sections,
    created_at: str | None = None,
) -> tuple[int, list[dict]]:
    """在一个事务里创建 document + 文档 segment。"""
    with conn:
        document_id = create_document(
            conn,
            sha256=sha256,
            path=path,
            title=title,
            date_str=date_str,
            created_at=created_at,
        )
        payload = insert_document_segments(
            conn,
            document_id,
            sections,
            date_str=date_str,
            now=created_at,
        )
    return document_id, payload


def _section_ids(item: dict) -> list[int]:
    ids = item.get("segment_ids")
    if isinstance(ids, list):
        return [int(value) for value in ids]
    return []


def load_document_sections(
    conn: sqlite3.Connection, document
) -> list[DocumentSection]:
    """从 document.sections_json + segment 文本恢复阅读 agent 输入。"""
    try:
        raw_sections = json.loads(document["sections_json"] or "[]")
    except (TypeError, ValueError):
        raw_sections = []
    sections: list[DocumentSection] = []
    if isinstance(raw_sections, list):
        for item in raw_sections:
            if not isinstance(item, dict):
                continue
            ids = _section_ids(item)
            texts: list[str] = []
            for segment_id in ids:
                row = conn.execute(
                    "SELECT text_masked FROM segment WHERE id = ? "
                    "AND document_id = ?",
                    (segment_id, document["id"]),
                ).fetchone()
                if row is not None:
                    texts.append(row["text_masked"])
            if not texts:
                continue
            sections.append(
                DocumentSection(
                    index=len(sections),
                    label=str(item.get("label") or f"第{len(sections)+1}段"),
                    text="\n\n".join(texts),
                    segment_ids=tuple(ids),
                )
            )
    if not sections:
        rows = conn.execute(
            "SELECT id, text_masked FROM segment WHERE document_id = ? "
            "ORDER BY id",
            (document["id"],),
        ).fetchall()
        if rows:
            sections.append(
                DocumentSection(
                    index=0,
                    label="全文",
                    text="\n\n".join(row["text_masked"] for row in rows),
                    segment_ids=tuple(int(row["id"]) for row in rows),
                )
            )
    return sections


def document_segment_ids(
    conn: sqlite3.Connection, document_id: int
) -> list[int]:
    rows = conn.execute(
        "SELECT id FROM segment WHERE document_id = ? ORDER BY id",
        (document_id,),
    ).fetchall()
    return [int(row["id"]) for row in rows]


def pending_document_ids(
    conn: sqlite3.Connection, *, max_attempts: int = 3
) -> list[int]:
    rows = conn.execute(
        "SELECT id FROM document WHERE status = 'pending' "
        "AND attempts < ? ORDER BY id",
        (max_attempts,),
    ).fetchall()
    return [int(row["id"]) for row in rows]


def begin_document_attempt(conn: sqlite3.Connection, document_id: int) -> None:
    with conn:
        conn.execute(
            "UPDATE document SET attempts = attempts + 1, last_error = '' "
            "WHERE id = ?",
            (document_id,),
        )


def record_document_error(
    conn: sqlite3.Connection, document_id: int, error: str
) -> None:
    with conn:
        conn.execute(
            "UPDATE document SET status = 'pending', last_error = ? "
            "WHERE id = ?",
            (str(error)[:2000], document_id),
        )


def reset_document_for_force(
    conn: sqlite3.Connection, document_id: int
) -> None:
    """--force 重跑：保留 document/segment，重置状态和片段标记。"""
    with conn:
        conn.execute(
            """
            UPDATE document SET status = 'pending', attempts = 0,
                last_error = '', processed_at = NULL, report_json = '',
                overview = '', part_count = 0, parts_json = '[]'
            WHERE id = ?
            """,
            (document_id,),
        )
        conn.execute(
            "UPDATE segment SET processed = 0 WHERE document_id = ?",
            (document_id,),
        )


def update_document_sections(
    conn: sqlite3.Connection, document_id: int, sections_json: list[dict],
    chars: int,
) -> None:
    conn.execute(
        "UPDATE document SET sections_json = ?, chars = ? WHERE id = ?",
        (json.dumps(sections_json, ensure_ascii=False), chars, document_id),
    )
