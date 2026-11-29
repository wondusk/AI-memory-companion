import json

from backend import document_store


def test_store_document_creates_segments_and_sections(conn):
    document_id, sections = document_store.store_document(
        conn,
        sha256="abc123",
        path="D:/资料/讲义.pdf",
        title="讲义",
        date_str="2026-11-19",
        sections=[
            {"label": "p.1-2", "text": "第一段"},
            {"label": "p.3", "text": "第二段"},
        ],
    )

    row = conn.execute(
        "SELECT * FROM document WHERE id = ?", (document_id,)
    ).fetchone()
    assert row["status"] == "pending"
    assert row["chars"] == 6
    assert len(sections) == 2
    assert json.loads(row["sections_json"])[0]["label"] == "p.1-2"

    segments = conn.execute(
        "SELECT * FROM segment WHERE document_id = ? ORDER BY id",
        (document_id,),
    ).fetchall()
    assert [item["text_masked"] for item in segments] == ["第一段", "第二段"]
    assert all(item["source"] == "import" for item in segments)
    assert all(item["processed"] == 0 for item in segments)

    loaded = document_store.load_document_sections(conn, row)
    assert [section.label for section in loaded] == ["p.1-2", "p.3"]
    assert loaded[0].text == "第一段"
    assert loaded[0].segment_ids == (segments[0]["id"],)


def test_pending_attempt_error_and_force_reset(conn):
    document_id, _ = document_store.store_document(
        conn,
        sha256="abc",
        path="notes.txt",
        title="notes",
        date_str="2026-11-19",
        sections=[{"label": "全文", "text": "内容"}],
    )

    assert document_store.pending_document_ids(conn) == [document_id]
    document_store.begin_document_attempt(conn, document_id)
    document_store.record_document_error(conn, document_id, "模拟失败")
    row = document_store.get_document(conn, document_id)
    assert row["attempts"] == 1
    assert row["last_error"] == "模拟失败"
    assert row["status"] == "pending"

    conn.execute(
        "UPDATE segment SET processed = 1 WHERE document_id = ?",
        (document_id,),
    )
    conn.commit()
    document_store.reset_document_for_force(conn, document_id)
    row = document_store.get_document(conn, document_id)
    assert row["attempts"] == 0
    assert row["last_error"] == ""
    assert row["status"] == "pending"
    assert conn.execute(
        "SELECT processed FROM segment WHERE document_id = ?",
        (document_id,),
    ).fetchone()["processed"] == 0


def test_normalized_sha256_ignores_whitespace():
    first = document_store.normalized_sha256("a  b\n\nc")
    second = document_store.normalized_sha256("a b c")
    assert first == second
