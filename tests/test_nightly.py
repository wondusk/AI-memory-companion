import json
from datetime import date

from backend import document_store, memory
from backend.digest_agent import DIGEST_SYSTEM
from backend.document_reader import DOC_SINGLE_SYSTEM
from backend.memory_manager import MANAGER_FIRST_SYSTEM
from backend.nightly import run_nightly
from backend.scheduler import CARD_SYSTEM

BASE = date(2026, 11, 13)


class NightlyLLM:
    def __init__(self):
        self.calls = []

    def complete(self, *args, **kwargs):
        raise AssertionError("不应调用 complete")

    def complete_json(self, system, user, **kwargs):
        self.calls.append(system)
        if system == memory.EXTRACT_SYSTEM:
            return {
                "summary": "当天摘要",
                "topics": [],
                "candidates": [
                    {
                        "type": "fact",
                        "title": "洛必达法则",
                        "content": "求极限的方法",
                        "importance": 0.8,
                    }
                ],
            }
        if system == memory.DECISION_SYSTEM:
            return {
                "decisions": [{"candidate_index": 0, "action": "create"}]
            }
        if system == CARD_SYSTEM:
            payload = json.loads(user)
            return {
                "cards": [
                    {
                        "node_id": item["node_id"],
                        "card_type": item["suggested_card_type"],
                        "question": f"问题{item['node_id']}",
                        "answer": f"答案{item['node_id']}",
                    }
                    for item in payload["cards"]
                ]
            }
        raise AssertionError(f"未预期的 system: {system[:30]}")


def add_segment(conn, text, ts="2026-11-13T20:00:00"):
    conn.execute(
        "INSERT INTO segment(ts_start, ts_end, text_masked, source) "
        "VALUES (?, ?, ?, 'manual')",
        (ts, ts, text),
    )
    conn.commit()


def add_node(conn, *, title="已有节点", content="已有内容", due_at="2026-11-14"):
    cur = conn.execute(
        """
        INSERT INTO node(
            type, title, content, importance, status, source_segment_ids,
            created_at, updated_at, step, interval_days, due_at, reps, lapses
        ) VALUES ('fact', ?, ?, 0.8, 'active', '[]', '2026-11-01T00:00:00',
                  '2026-11-01T00:00:00', 0, 1, ?, 0, 0)
        """,
        (title, content, due_at),
    )
    conn.commit()
    return int(cur.lastrowid)


def test_nightly_consolidates_then_prepares_next_day(conn):
    add_segment(conn, "今天学了洛必达法则")
    llm = NightlyLLM()

    report = run_nightly(conn, llm, base_date=BASE, mode="legacy")

    assert len(report.consolidations) == 1
    assert report.consolidations[0]["created"] == 1
    assert report.preparation["review_date"] == "2026-11-14"
    assert report.preparation["total"] == 1
    assert report.preparation["llm_cards"] == 1
    assert conn.execute(
        "SELECT processed FROM segment"
    ).fetchone()["processed"] == 1

    row = conn.execute(
        "SELECT * FROM daily_card WHERE review_date = '2026-11-14'"
    ).fetchone()
    assert row["source"] == "llm"
    assert row["question"].startswith("问题")


def test_nightly_offline_skips_consolidation_and_uses_local_cards(conn):
    node_id = add_node(conn, due_at="2026-11-14")

    report = run_nightly(conn, None, base_date=BASE, mode="legacy")

    assert report.consolidations == []
    assert any("跳过整合" in error for error in report.errors)
    assert report.preparation["local_cards"] == 1
    row = conn.execute(
        "SELECT * FROM daily_card WHERE node_id = ?", (node_id,)
    ).fetchone()
    assert row["source"] == "local"
    assert row["answer"] == "已有内容"


def test_nightly_is_idempotent(conn):
    add_node(conn, due_at="2026-11-14")

    run_nightly(conn, None, base_date=BASE, mode="legacy")
    run_nightly(conn, None, base_date=BASE, mode="legacy")

    count = conn.execute(
        "SELECT COUNT(*) AS c FROM daily_card WHERE review_date = '2026-11-14'"
    ).fetchone()["c"]
    assert count == 1


class AgentNightlyLLM:
    def __init__(self):
        self.calls = []

    def complete(self, *args, **kwargs):
        raise AssertionError("不应调用 complete")

    def complete_json(self, system, user, **kwargs):
        self.calls.append(system)
        if system == DIGEST_SYSTEM:
            return {
                "summary": "当天摘要",
                "topics": [],
                "parts": [
                    {
                        "type": "fact",
                        "title": "洛必达法则",
                        "summary": "求极限的方法",
                        "content": "求极限的方法",
                        "importance": 0.8,
                    }
                ],
            }
        if system == DOC_SINGLE_SYSTEM:
            return {
                "title": "文档标题",
                "overview": "文档总览",
                "topics": [],
                "parts": [
                    {
                        "type": "concept",
                        "title": "文档知识点",
                        "summary": "文档摘要",
                        "content": "文档内容",
                        "importance": 0.8,
                    }
                ],
            }
        if system == MANAGER_FIRST_SYSTEM:
            payload = json.loads(user)
            return {
                "decisions": [
                    {
                        "part_index": part["part_index"],
                        "action": "create",
                    }
                    for part in payload["parts"]
                ],
                "detail_requests": [],
            }
        if system == CARD_SYSTEM:
            payload = json.loads(user)
            return {
                "cards": [
                    {
                        "node_id": item["node_id"],
                        "card_type": item["suggested_card_type"],
                        "question": f"问题{item['node_id']}",
                        "answer": f"答案{item['node_id']}",
                    }
                    for item in payload["cards"]
                ]
            }
        raise AssertionError(f"未预期的 system: {system[:30]}")


def test_nightly_agentic_consolidates_and_prepares_cards(conn):
    add_segment(conn, "今天学了洛必达法则")
    llm = AgentNightlyLLM()

    report = run_nightly(conn, llm, base_date=BASE, mode="agentic")

    assert len(report.consolidations) == 1
    assert report.consolidations[0]["mode"] == "agentic"
    assert report.consolidations[0]["created"] == 1
    assert report.preparation["review_date"] == "2026-11-14"
    assert conn.execute(
        "SELECT processed FROM segment"
    ).fetchone()["processed"] == 1


def test_nightly_agentic_processes_pending_documents(conn):
    document_id, _ = document_store.store_document(
        conn,
        sha256="nightly-doc",
        path="notes.txt",
        title="笔记",
        date_str="2026-11-13",
        sections=[{"label": "全文", "text": "特征值"}],
    )
    llm = AgentNightlyLLM()

    report = run_nightly(conn, llm, base_date=BASE, mode="agentic")

    assert len(report.documents) == 1
    assert report.documents[0]["document_id"] == document_id
    assert document_store.get_document(conn, document_id)["status"] == "processed"
    assert conn.execute(
        "SELECT COUNT(*) AS c FROM node WHERE document_id = ?",
        (document_id,),
    ).fetchone()["c"] == 2
    assert conn.execute(
        "SELECT processed FROM segment WHERE document_id = ?",
        (document_id,),
    ).fetchone()["processed"] == 1


def test_nightly_legacy_warns_about_pending_documents(conn):
    document_store.store_document(
        conn,
        sha256="legacy-doc",
        path="notes.txt",
        title="笔记",
        date_str="2026-11-13",
        sections=[{"label": "全文", "text": "特征值"}],
    )

    report = run_nightly(
        conn, NightlyLLM(), base_date=BASE, mode="legacy"
    )

    assert any("待处理文档" in error for error in report.errors)
