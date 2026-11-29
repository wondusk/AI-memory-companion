"""共享记忆图写入层。

旧 `memory.consolidate` 和新的 agent 管线都通过这里写 node/edge/
daily_summary，保证事务、合并、自然复习和 processed 标记只有一份实现。
"""
from __future__ import annotations

import json
import sqlite3
from dataclasses import asdict, dataclass, field
from datetime import date as Date, datetime

from .review import natural_review_update, next_due
from .text_utils import summarize_text, truncate

NODE_TYPES = frozenset({"fact", "event", "person", "concept", "todo"})
RELATIONS = frozenset({"related", "part_of", "causes", "same_as"})
ACTIONS = frozenset({"create", "merge", "link", "ignore", "supersede"})
MAX_SUMMARY_CHARS = 160
MAX_TITLE_CHARS = 200
MAX_CONTENT_CHARS = 4000
REVIEW_MIN_IMPORTANCE = 0.3


@dataclass(frozen=True)
class MemoryPart:
    """摘要 subagent / 文档阅读 agent 产出的一个记忆部分。"""

    index: int
    type: str
    title: str
    summary: str
    content: str
    importance: float
    segment_ids: tuple[int, ...] = ()


@dataclass(frozen=True)
class MemoryUpdate:
    """记忆库管理 agent 对某个 part 的最终决定。"""

    part_index: int
    action: str
    target_node_id: int | None = None
    relation: str = "related"
    title: str | None = None
    summary: str | None = None
    content: str | None = None
    importance: float | None = None
    note: str = ""


@dataclass(frozen=True)
class DocumentApply:
    """文档成功写入时附带的 document 元数据。"""

    document_id: int
    title: str
    overview: str
    part_count: int
    parts_json: str = ""


@dataclass
class ConsolidationReport:
    date: str
    mode: str = "legacy"
    segments_processed: int = 0
    created: int = 0
    merged: int = 0
    linked: int = 0
    ignored: int = 0
    superseded: int = 0
    node_ids: list[int] = field(default_factory=list)
    parts: int = 0
    detail_rounds: int = 0
    detail_requests: int = 0
    document_id: int | None = None
    overview_node_id: int | None = None
    warnings: list[str] = field(default_factory=list)

    def to_dict(self) -> dict:
        return asdict(self)


def clamp01(value) -> float:
    try:
        return max(0.0, min(1.0, float(value)))
    except (TypeError, ValueError):
        return 0.5


def initial_due(node_type: str, importance: float, today: Date) -> str | None:
    # todo 不走复习；person 仅在用户标为重要后进入复习
    if node_type in {"todo", "person"} or importance < REVIEW_MIN_IMPORTANCE:
        return None
    return next_due(0, today)


def insert_node(
    conn: sqlite3.Connection,
    *,
    node_type: str,
    title: str,
    content: str,
    importance: float,
    segment_ids: list[int] | tuple[int, ...],
    due_at: str | None,
    now: str,
    summary: str | None = None,
    document_id: int | None = None,
    part_index: int | None = None,
) -> int:
    title = truncate(title, MAX_TITLE_CHARS)
    content = content.strip()
    summary_value = summarize_text(
        summary if summary is not None else content, MAX_SUMMARY_CHARS
    )
    cur = conn.execute(
        """
        INSERT INTO node(
            type, title, content, summary, importance, status,
            source_segment_ids, document_id, part_index,
            created_at, updated_at, step, interval_days, due_at,
            last_reviewed_at, reps, lapses
        ) VALUES (?, ?, ?, ?, ?, 'active', ?, ?, ?, ?, ?, 0, 1, ?, NULL, 0, 0)
        """,
        (
            node_type,
            title,
            content,
            summary_value,
            clamp01(importance),
            json.dumps(sorted({int(i) for i in segment_ids})),
            document_id,
            part_index,
            now,
            now,
            due_at,
        ),
    )
    return int(cur.lastrowid)


def add_edge(
    conn: sqlite3.Connection,
    src: int,
    dst: int,
    relation: str,
    now: str,
) -> None:
    if src == dst:
        return
    conn.execute(
        "INSERT OR IGNORE INTO edge(src, dst, relation, weight, created_at) "
        "VALUES (?, ?, ?, 1.0, ?)",
        (src, dst, relation, now),
    )


def get_node(conn: sqlite3.Connection, node_id: int | None):
    if node_id is None:
        return None
    return conn.execute("SELECT * FROM node WHERE id = ?", (node_id,)).fetchone()


def merge_source_ids(raw: str, new_ids: list[int] | tuple[int, ...]) -> str:
    try:
        existing = set(json.loads(raw or "[]"))
    except (TypeError, ValueError):
        existing = set()
    existing.update(int(i) for i in new_ids)
    return json.dumps(sorted(existing))


def ensure_day_node(
    conn: sqlite3.Connection, date_str: str, summary: str, now: str
) -> int:
    row = conn.execute(
        "SELECT id FROM node WHERE type = 'day' AND title = ? "
        "ORDER BY id LIMIT 1",
        (date_str,),
    ).fetchone()
    if row:
        if summary:
            conn.execute(
                "UPDATE node SET content = ?, summary = ?, updated_at = ? "
                "WHERE id = ?",
                (
                    summary,
                    summarize_text(summary, MAX_SUMMARY_CHARS),
                    now,
                    row["id"],
                ),
            )
        return int(row["id"])

    cur = conn.execute(
        """
        INSERT INTO node(
            type, title, content, summary, importance, status,
            source_segment_ids, created_at, updated_at,
            step, interval_days, due_at
        ) VALUES ('day', ?, ?, ?, 1.0, 'active', '[]', ?, ?, 0, 120, NULL)
        """,
        (
            date_str,
            summary or date_str,
            summarize_text(summary or date_str, MAX_SUMMARY_CHARS),
            now,
            now,
        ),
    )
    return int(cur.lastrowid)


def _part_segment_ids(part: MemoryPart, all_segment_ids: list[int]) -> list[int]:
    if part.segment_ids:
        return [int(i) for i in part.segment_ids]
    return list(all_segment_ids)


def _clean_title(value: str | None, fallback: str) -> str:
    return truncate((value or fallback).strip(), MAX_TITLE_CHARS)


def _clean_content(value: str | None, fallback: str) -> str:
    content = (value if value is not None else fallback).strip()
    return content[:MAX_CONTENT_CHARS]


def _choose_summary(
    update: MemoryUpdate,
    part: MemoryPart,
    fallback: str = "",
) -> str:
    for value in (update.summary, part.summary, fallback):
        if value and str(value).strip():
            return summarize_text(str(value), MAX_SUMMARY_CHARS)
    return summarize_text(part.content, MAX_SUMMARY_CHARS)


def _update_existing_part(
    conn: sqlite3.Connection,
    node_id: int,
    *,
    title: str,
    content: str,
    summary: str,
    importance: float,
    segment_ids: list[int],
    now: str,
) -> None:
    conn.execute(
        """
        UPDATE node SET title = ?, content = ?, summary = ?, importance = ?,
            source_segment_ids = ?, updated_at = ?
        WHERE id = ?
        """,
        (
            title,
            content,
            summary,
            clamp01(importance),
            merge_source_ids(
                conn.execute(
                    "SELECT source_segment_ids FROM node WHERE id = ?",
                    (node_id,),
                ).fetchone()["source_segment_ids"],
                segment_ids,
            ),
            now,
            node_id,
        ),
    )


def _find_document_part_node(
    conn: sqlite3.Connection, document_id: int, part_index: int
) -> int | None:
    row = conn.execute(
        "SELECT id FROM node WHERE document_id = ? AND part_index = ? "
        "AND status = 'active' ORDER BY id LIMIT 1",
        (document_id, part_index),
    ).fetchone()
    return int(row["id"]) if row else None


def _ensure_overview_node(
    conn: sqlite3.Connection,
    day_id: int,
    document: DocumentApply,
    segment_ids: list[int],
    today: Date,
    now: str,
) -> int:
    title = _clean_title(document.title, "文档")
    content = _clean_content(document.overview, title)
    summary = summarize_text(document.overview or title, MAX_SUMMARY_CHARS)
    row = conn.execute(
        "SELECT * FROM node WHERE document_id = ? AND part_index = 0 "
        "AND status = 'active' ORDER BY id LIMIT 1",
        (document.document_id,),
    ).fetchone()
    if row:
        node_id = int(row["id"])
        conn.execute(
            """
            UPDATE node SET title = ?, content = ?, summary = ?,
                source_segment_ids = ?, updated_at = ?
            WHERE id = ?
            """,
            (
                title,
                content,
                summary,
                merge_source_ids(row["source_segment_ids"], segment_ids),
                now,
                node_id,
            ),
        )
    else:
        node_id = insert_node(
            conn,
            node_type="concept",
            title=title,
            content=content,
            importance=0.5,
            segment_ids=segment_ids,
            due_at=initial_due("concept", 0.5, today),
            now=now,
            summary=summary,
            document_id=document.document_id,
            part_index=0,
        )
    add_edge(conn, node_id, day_id, "part_of", now)
    return node_id


def apply_updates(
    conn: sqlite3.Connection,
    *,
    date_str: str,
    parts: list[MemoryPart] | tuple[MemoryPart, ...],
    updates: list[MemoryUpdate] | tuple[MemoryUpdate, ...],
    all_segment_ids: list[int] | tuple[int, ...],
    summary: str = "",
    topics: list[str] | tuple[str, ...] = (),
    today: Date | None = None,
    now: str | None = None,
    mode: str = "legacy",
    document: DocumentApply | None = None,
) -> ConsolidationReport:
    """在一个事务里应用 parts + updates，写图并标记片段已处理。"""
    today = today or Date.fromisoformat(date_str)
    now = now or datetime.now().isoformat(timespec="seconds")
    parts = list(parts)
    updates = list(updates)
    segment_ids = sorted({int(i) for i in all_segment_ids})
    report = ConsolidationReport(
        date=date_str,
        mode=mode,
        segments_processed=len(segment_ids),
        parts=len(parts),
        document_id=document.document_id if document else None,
    )
    by_part = {update.part_index: update for update in updates}

    with conn:
        day_id = ensure_day_node(conn, date_str, summary, now)
        overview_id = None
        touched: list[int] = []
        if document is not None:
            overview_id = _ensure_overview_node(
                conn, day_id, document, segment_ids, today, now
            )
            report.overview_node_id = overview_id
            touched.append(overview_id)
        for part in parts:
            update = by_part.get(
                part.index, MemoryUpdate(part_index=part.index, action="ignore")
            )
            action = update.action if update.action in ACTIONS else "ignore"
            part_ids = _part_segment_ids(part, segment_ids)

            if action == "ignore":
                report.ignored += 1
                continue

            if action == "merge":
                target = get_node(conn, update.target_node_id)
                if (
                    target is None
                    or target["type"] == "day"
                    or target["status"] != "active"
                ):
                    action = "create"
                else:
                    content = _clean_content(
                        update.content,
                        f"{target['content']}\n{part.content}",
                    )
                    summary_value = _choose_summary(
                        update, part, target["summary"]
                    )
                    importance = max(
                        float(target["importance"]),
                        part.importance,
                        clamp01(update.importance)
                        if update.importance is not None
                        else 0.0,
                    )
                    if target["due_at"] is not None:
                        review_update = natural_review_update(
                            int(target["step"]),
                            int(target["reps"]),
                            int(target["lapses"]),
                            today,
                        )
                        step = review_update.step
                        interval = review_update.interval_days
                        due_at = review_update.due_at
                        reps = review_update.reps
                        lapses = review_update.lapses
                    else:
                        step = int(target["step"])
                        interval = int(target["interval_days"])
                        due_at = None
                        reps = int(target["reps"])
                        lapses = int(target["lapses"])

                    conn.execute(
                        """
                        UPDATE node SET content = ?, summary = ?, importance = ?,
                            source_segment_ids = ?, updated_at = ?, step = ?,
                            interval_days = ?, due_at = ?, reps = ?, lapses = ?
                        WHERE id = ?
                        """,
                        (
                            content,
                            summary_value,
                            clamp01(importance),
                            merge_source_ids(
                                target["source_segment_ids"], part_ids
                            ),
                            now,
                            step,
                            interval,
                            due_at,
                            reps,
                            lapses,
                            target["id"],
                        ),
                    )
                    add_edge(conn, int(target["id"]), day_id, "part_of", now)
                    if overview_id is not None:
                        add_edge(
                            conn,
                            int(target["id"]),
                            overview_id,
                            "part_of",
                            now,
                        )
                    touched.append(int(target["id"]))
                    report.merged += 1
                    continue

            if action == "link":
                target = get_node(conn, update.target_node_id)
                if target is not None and target["type"] != "day":
                    add_edge(
                        conn, day_id, int(target["id"]), update.relation, now
                    )
                    if overview_id is not None:
                        add_edge(
                            conn,
                            overview_id,
                            int(target["id"]),
                            update.relation,
                            now,
                        )
                    touched.append(int(target["id"]))
                    report.linked += 1
                else:
                    report.ignored += 1
                continue

            if action in {"create", "supersede"}:
                # 文档 --force 重跑时按 (document_id, part_index) 复用节点。
                reused = None
                if document is not None and action == "create":
                    reused = _find_document_part_node(
                        conn, document.document_id, part.index + 1
                    )
                if reused is not None:
                    content = _clean_content(update.content, part.content)
                    title = _clean_title(update.title, part.title)
                    summary_value = _choose_summary(update, part)
                    importance = (
                        update.importance
                        if update.importance is not None
                        else part.importance
                    )
                    _update_existing_part(
                        conn,
                        reused,
                        title=title,
                        content=content,
                        summary=summary_value,
                        importance=importance,
                        segment_ids=part_ids,
                        now=now,
                    )
                    add_edge(conn, reused, day_id, "part_of", now)
                    if overview_id is not None:
                        add_edge(conn, reused, overview_id, "part_of", now)
                    touched.append(reused)
                    report.merged += 1
                    continue

                if action == "supersede":
                    old = get_node(conn, update.target_node_id)
                    if old is None or old["type"] == "day":
                        action = "create"
                    else:
                        conn.execute(
                            "UPDATE node SET status = 'superseded', "
                            "updated_at = ?, due_at = NULL WHERE id = ?",
                            (now, old["id"]),
                        )
                        report.superseded += 1

                content = _clean_content(update.content, part.content)
                title = _clean_title(update.title, part.title)
                summary_value = _choose_summary(update, part)
                importance = (
                    update.importance
                    if update.importance is not None
                    else part.importance
                )
                node_id = insert_node(
                    conn,
                    node_type=part.type,
                    title=title,
                    content=content,
                    importance=importance,
                    segment_ids=part_ids,
                    due_at=initial_due(part.type, importance, today),
                    now=now,
                    summary=summary_value,
                    document_id=document.document_id if document else None,
                    part_index=part.index + 1 if document else None,
                )
                add_edge(conn, node_id, day_id, "part_of", now)
                if overview_id is not None:
                    add_edge(conn, node_id, overview_id, "part_of", now)
                target = get_node(conn, update.target_node_id)
                if (
                    target is not None
                    and int(target["id"]) != node_id
                    and target["type"] != "day"
                ):
                    add_edge(
                        conn, node_id, int(target["id"]), update.relation, now
                    )
                touched.append(node_id)
                report.created += 1
                continue

            report.ignored += 1

        report.node_ids = sorted(set(touched))

        previous = conn.execute(
            "SELECT summary, topics, node_ids FROM daily_summary WHERE date = ?",
            (date_str,),
        ).fetchone()
        previous_ids: set[int] = set()
        if previous is not None:
            try:
                previous_ids = {int(i) for i in json.loads(previous["node_ids"])}
            except (TypeError, ValueError):
                previous_ids = set()
        final_summary = summary or (
            previous["summary"] if previous is not None else ""
        )
        if topics:
            final_topics = list(topics)
        else:
            try:
                final_topics = (
                    json.loads(previous["topics"])
                    if previous is not None
                    else []
                )
            except (TypeError, ValueError):
                final_topics = []
        merged_ids = sorted(previous_ids | set(report.node_ids))
        conn.execute(
            """
            INSERT INTO daily_summary(date, summary, topics, node_ids)
            VALUES (?, ?, ?, ?)
            ON CONFLICT(date) DO UPDATE SET
                summary = excluded.summary,
                topics = excluded.topics,
                node_ids = excluded.node_ids
            """,
            (
                date_str,
                final_summary,
                json.dumps(final_topics, ensure_ascii=False),
                json.dumps(merged_ids),
            ),
        )

        if segment_ids:
            marks = ",".join("?" * len(segment_ids))
            conn.execute(
                f"UPDATE segment SET processed = 1 WHERE id IN ({marks})",
                tuple(segment_ids),
            )

        report_json = json.dumps(report.to_dict(), ensure_ascii=False)
        conn.execute(
            """
            INSERT INTO consolidation_report(date, report_json, created_at)
            VALUES (?, ?, ?)
            ON CONFLICT(date) DO UPDATE SET
                report_json = excluded.report_json,
                created_at = excluded.created_at
            """,
            (date_str, report_json, now),
        )

        if document is not None:
            conn.execute(
                """
                UPDATE document SET overview = ?, part_count = ?,
                    parts_json = ?, status = 'processed', last_error = '',
                    report_json = ?, processed_at = ?
                WHERE id = ?
                """,
                (
                    document.overview,
                    document.part_count,
                    document.parts_json,
                    report_json,
                    now,
                    document.document_id,
                ),
            )

    return report
