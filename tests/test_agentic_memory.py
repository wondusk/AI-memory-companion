from datetime import datetime

from backend import document_store
from backend.agentic_memory import (
    SUMMARY_SYSTEM,
    backfill_summaries,
    consolidate_day,
    process_document,
)
from backend.digest_agent import DIGEST_SYSTEM
from backend.document_reader import DOC_SINGLE_SYSTEM
from backend.memory_manager import MANAGER_FIRST_SYSTEM


def add_segment(conn, text, ts="2026-11-19T20:00:00", document_id=None):
    cur = conn.execute(
        "INSERT INTO segment(ts_start, ts_end, text_masked, source, "
        "processed, document_id) VALUES (?, ?, ?, 'manual', 0, ?)",
        (ts, ts, text, document_id),
    )
    conn.commit()
    return int(cur.lastrowid)


class AgentLLM:
    def __init__(self):
        self.calls = []

    def complete(self, *args, **kwargs):
        raise AssertionError("不应调用 complete")

    def complete_json(self, system, user, **kwargs):
        self.calls.append((system, user))
        if system == DIGEST_SYSTEM:
            return {
                "summary": "今天学了极限",
                "topics": ["高数"],
                "parts": [
                    {
                        "type": "concept",
                        "title": "洛必达法则",
                        "summary": "求极限的方法",
                        "content": "适用于 0/0 型",
                        "importance": 0.8,
                        "source_segment_ids": [1],
                    }
                ],
            }
        if system == DOC_SINGLE_SYSTEM:
            return {
                "title": "线性代数讲义",
                "overview": "特征值与对角化",
                "topics": ["线性代数"],
                "parts": [
                    {
                        "type": "concept",
                        "title": "可对角化",
                        "summary": "判定条件",
                        "content": "几何重数等于代数重数",
                        "importance": 0.8,
                        "source_segment_ids": [1, 2],
                    }
                ],
            }
        if system == MANAGER_FIRST_SYSTEM:
            payload = __import__("json").loads(user)
            return {
                "decisions": [
                    {
                        "part_index": part["part_index"],
                        "action": "create",
                        "importance": part["importance"],
                    }
                    for part in payload["parts"]
                ],
                "detail_requests": [],
            }
        if system == SUMMARY_SYSTEM:
            payload = __import__("json").loads(user)
            return {
                "summaries": [
                    {
                        "node_id": node["node_id"],
                        "summary": f"摘要{node['node_id']}",
                    }
                    for node in payload["nodes"]
                ]
            }
        raise AssertionError(f"未预期的 system: {system[:30]}")


class FailingLLM:
    def complete(self, *args, **kwargs):
        raise AssertionError("不应调用 complete")

    def complete_json(self, *args, **kwargs):
        raise RuntimeError("模拟云端失败")


def test_consolidate_day_end_to_end(conn):
    add_segment(conn, "今天学了洛必达法则")
    llm = AgentLLM()

    report = consolidate_day(conn, llm, "2026-11-19")

    assert report.mode == "agentic"
    assert report.created == 1
    assert report.parts == 1
    node = conn.execute(
        "SELECT * FROM node WHERE type = 'concept'"
    ).fetchone()
    assert node["title"] == "洛必达法则"
    assert node["summary"] == "求极限的方法"
    assert conn.execute(
        "SELECT processed FROM segment"
    ).fetchone()["processed"] == 1


def test_consolidate_day_without_segments_is_noop(conn):
    report = consolidate_day(conn, AgentLLM(), "2026-11-19")

    assert report.segments_processed == 0
    assert conn.execute("SELECT COUNT(*) AS c FROM node").fetchone()["c"] == 0


def test_process_document_creates_overview_and_parts(conn):
    document_id, _ = document_store.store_document(
        conn,
        sha256="doc1",
        path="notes.txt",
        title="讲义",
        date_str="2026-11-19",
        sections=[{"label": "全文", "text": "特征值与可对角化"}],
    )

    report = process_document(conn, AgentLLM(), document_id)

    document = document_store.get_document(conn, document_id)
    assert document["status"] == "processed"
    assert document["overview"] == "特征值与对角化"
    assert document["part_count"] == 1
    assert report.document_id == document_id
    assert report.overview_node_id is not None

    overview = conn.execute(
        "SELECT * FROM node WHERE document_id = ? AND part_index = 0",
        (document_id,),
    ).fetchone()
    part = conn.execute(
        "SELECT * FROM node WHERE document_id = ? AND part_index = 1",
        (document_id,),
    ).fetchone()
    assert overview["title"] == "线性代数讲义"
    assert part["title"] == "可对角化"
    assert part["summary"] == "判定条件"
    assert conn.execute(
        "SELECT processed FROM segment WHERE document_id = ?",
        (document_id,),
    ).fetchone()["processed"] == 1
    assert conn.execute(
        "SELECT COUNT(*) AS c FROM edge WHERE src = ? AND dst = ?",
        (part["id"], overview["id"]),
    ).fetchone()["c"] == 1


def test_process_document_failure_can_retry(conn):
    document_id, _ = document_store.store_document(
        conn,
        sha256="doc2",
        path="notes.txt",
        title="讲义",
        date_str="2026-11-19",
        sections=[{"label": "全文", "text": "特征值"}],
    )

    try:
        process_document(conn, FailingLLM(), document_id)
    except RuntimeError:
        pass
    document = document_store.get_document(conn, document_id)
    assert document["status"] == "pending"
    assert "模拟云端失败" in document["last_error"]
    assert document["attempts"] == 1
    assert conn.execute("SELECT COUNT(*) AS c FROM node").fetchone()["c"] == 0

    report = process_document(conn, AgentLLM(), document_id)
    assert report.created == 1
    assert document_store.get_document(conn, document_id)["status"] == "processed"


def test_backfill_summaries_updates_only_summary(conn):
    now = datetime.now().isoformat(timespec="seconds")
    node_id = conn.execute(
        """
        INSERT INTO node(
            type, title, content, summary, importance, status,
            source_segment_ids, created_at, updated_at,
            step, interval_days, due_at, reps, lapses
        ) VALUES ('fact', '旧事实', '旧内容', '', 0.7, 'active', '[]', ?, ?,
                  0, 1, '2026-11-20', 0, 0)
        """,
        (now, now),
    ).lastrowid
    conn.execute(
        """
        INSERT INTO node(
            type, title, content, summary, importance, status,
            source_segment_ids, created_at, updated_at,
            step, interval_days, due_at, reps, lapses
        ) VALUES ('day', '2026-11-19', '当天', '当天摘要', 1.0, 'active', '[]',
                  ?, ?, 0, 120, NULL, 0, 0)
        """,
        (now, now),
    )
    conn.commit()

    report = backfill_summaries(conn, AgentLLM())

    assert report["selected"] == 1
    assert report["updated"] == 1
    row = conn.execute(
        "SELECT summary, updated_at FROM node WHERE id = ?", (node_id,)
    ).fetchone()
    assert row["summary"] == f"摘要{node_id}"
    assert row["updated_at"] == now
