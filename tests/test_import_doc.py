import json
import zipfile
from pathlib import Path

from backend.document_reader import DOC_SINGLE_SYSTEM
from backend.import_doc import (
    extract_sections,
    extract_text,
    import_file,
    split_text,
)
from backend.memory_manager import MANAGER_FIRST_SYSTEM


class FakeLLM:
    def __init__(self):
        self.calls = 0

    def complete(self, *args, **kwargs):
        raise AssertionError("不应调用 complete")

    def complete_json(self, *args, **kwargs):
        self.calls += 1
        if self.calls % 2 == 1:
            return {
                "summary": "导入摘要",
                "topics": [],
                "candidates": [
                    {
                        "type": "fact",
                        "title": "导入的知识",
                        "content": "来自导入文件的内容",
                        "importance": 0.7,
                    }
                ],
            }
        return {
            "decisions": [
                {"candidate_index": 0, "action": "create"}
            ]
        }


def _write_pdf(path: Path, text: str) -> None:
    content = (
        f"BT /F1 24 Tf 72 700 Td ({text}) Tj ET"
    ).encode("ascii")
    objects = [
        b"<< /Type /Catalog /Pages 2 0 R >>",
        b"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
        (
            b"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] "
            b"/Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>"
        ),
        (
            b"<< /Length "
            + str(len(content)).encode("ascii")
            + b" >>\nstream\n"
            + content
            + b"\nendstream"
        ),
        b"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
    ]
    data = bytearray(b"%PDF-1.4\n")
    offsets = [0]
    for index, obj in enumerate(objects, 1):
        offsets.append(len(data))
        data += f"{index} 0 obj\n".encode("ascii")
        data += obj + b"\nendobj\n"
    xref = len(data)
    data += f"xref\n0 {len(objects) + 1}\n".encode("ascii")
    data += b"0000000000 65535 f \n"
    for offset in offsets[1:]:
        data += f"{offset:010d} 00000 n \n".encode("ascii")
    data += (
        f"trailer\n<< /Size {len(objects) + 1} /Root 1 0 R >>\n"
        f"startxref\n{xref}\n%%EOF\n"
    ).encode("ascii")
    path.write_bytes(data)


def _write_docx(path: Path, text: str) -> None:
    xml = (
        '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
        '<w:document xmlns:w="http://schemas.openxmlformats.org/'
        'wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>'
        f"{text}"
        "</w:t></w:r></w:p></w:body></w:document>"
    )
    with zipfile.ZipFile(path, "w") as archive:
        archive.writestr("word/document.xml", xml)


def test_split_text_respects_limit_and_preserves_content():
    text = "第一段。" * 30 + "\n\n" + "第二段。" * 20
    chunks = split_text(text, max_chars=60)

    assert len(chunks) > 1
    assert all(0 < len(chunk) <= 60 for chunk in chunks)
    assert "第一段" in chunks[0]


def test_extract_text_supports_txt_docx_pdf(tmp_path):
    txt = tmp_path / "notes.txt"
    txt.write_text("纯文本记忆内容", encoding="utf-8")
    docx = tmp_path / "notes.docx"
    _write_docx(docx, "Word 记忆内容")
    pdf = tmp_path / "notes.pdf"
    _write_pdf(pdf, "PDF memory content")

    assert "纯文本" in extract_text(txt)
    assert "Word" in extract_text(docx)
    assert "PDF memory" in extract_text(pdf)


def test_import_file_defer_only_writes_segments(conn, tmp_path):
    path = tmp_path / "notes.txt"
    path.write_text("今天学了洛必达法则，用于求极限。" * 5, encoding="utf-8")

    report = import_file(conn, None, path, defer=True, mode="legacy")

    assert report.segments > 0
    assert report.deferred is True
    rows = conn.execute(
        "SELECT source, processed FROM segment"
    ).fetchall()
    assert rows
    assert all(row["source"] == "import" for row in rows)
    assert all(row["processed"] == 0 for row in rows)


def test_import_file_consolidates_with_llm(conn, tmp_path):
    path = tmp_path / "notes.txt"
    path.write_text(
        "今天学了洛必达法则，用于求极限。\n\n"
        "项目会议讨论了记忆图的分工。",
        encoding="utf-8",
    )
    llm = FakeLLM()

    report = import_file(
        conn, llm, path, date_str="2026-11-13", mode="legacy"
    )

    assert report.chunks >= 1
    assert report.created >= 1
    assert conn.execute("SELECT COUNT(*) AS c FROM node").fetchone()["c"] >= 1
    assert all(
        row["processed"] == 1
        for row in conn.execute("SELECT processed FROM segment")
    )


class FailsOnceLLM(FakeLLM):
    """在第 fail_at 次云端调用时模拟一次超时。"""

    def __init__(self, fail_at: int = 4):
        super().__init__()
        self.fail_at = fail_at

    def complete_json(self, *args, **kwargs):
        self.calls += 1
        if self.calls == self.fail_at:
            raise RuntimeError("模拟云端超时")
        if self.calls % 2 == 1:
            return {
                "summary": "导入摘要",
                "topics": [],
                "candidates": [
                    {
                        "type": "fact",
                        "title": "导入的知识",
                        "content": "来自导入文件的内容",
                        "importance": 0.7,
                    }
                ],
            }
        return {
            "decisions": [
                {"candidate_index": 0, "action": "create"}
            ]
        }


def test_import_file_continues_after_llm_failure(conn, tmp_path):
    path = tmp_path / "notes.txt"
    path.write_text(
        "第一段内容甲。\n\n第二段内容乙。",
        encoding="utf-8",
    )
    llm = FailsOnceLLM()

    report = import_file(
        conn, llm, path, date_str="2026-11-13", max_chars=10, mode="legacy"
    )

    assert report.chunks == 2
    assert report.segments == 2
    assert len(report.errors) == 1
    assert "第 2/2 块整合失败" in report.errors[0]
    assert report.to_dict()["errors"] == report.errors
    assert conn.execute("SELECT COUNT(*) AS c FROM node").fetchone()["c"] >= 1
    pending = conn.execute(
        "SELECT COUNT(*) AS c FROM segment WHERE processed = 0"
    ).fetchone()["c"]
    assert pending == 1


def test_import_file_clears_error_when_later_chunk_recovers(conn, tmp_path):
    path = tmp_path / "notes.txt"
    path.write_text(
        "第一段内容甲。\n\n第二段内容乙。",
        encoding="utf-8",
    )
    llm = FailsOnceLLM(fail_at=2)

    report = import_file(
        conn, llm, path, date_str="2026-11-13", max_chars=10, mode="legacy"
    )

    assert report.chunks == 2
    assert report.segments == 2
    assert report.errors == []
    assert (
        conn.execute(
            "SELECT COUNT(*) AS c FROM segment WHERE processed = 0"
        ).fetchone()["c"]
        == 0
    )


class AgentImportLLM:
    def __init__(self):
        self.calls = []

    def complete(self, *args, **kwargs):
        raise AssertionError("不应调用 complete")

    def complete_json(self, system, user, **kwargs):
        self.calls.append((system, user))
        if system == DOC_SINGLE_SYSTEM:
            return {
                "title": "笔记标题",
                "overview": "这份笔记的总览",
                "topics": ["测试"],
                "parts": [
                    {
                        "type": "concept",
                        "title": "测试知识点",
                        "summary": "测试摘要",
                        "content": "测试内容",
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
        raise AssertionError(f"未预期的 system: {system[:30]}")


def test_extract_sections_labels_pdf_pages(tmp_path):
    pdf = tmp_path / "notes.pdf"
    _write_pdf(pdf, "PDF memory content")

    sections = extract_sections(pdf)

    assert len(sections) == 1
    assert sections[0].label == "p.1"
    assert "PDF memory" in sections[0].text


def test_agentic_import_creates_document_and_nodes(conn, tmp_path):
    path = tmp_path / "notes.txt"
    path.write_text("这份讲义讲了特征值和可对角化。", encoding="utf-8")
    llm = AgentImportLLM()

    report = import_file(conn, llm, path, date_str="2026-11-19")

    assert report.mode == "agentic"
    assert report.document_id is not None
    assert report.status == "processed"
    assert report.created == 1
    document = conn.execute(
        "SELECT * FROM document WHERE id = ?", (report.document_id,)
    ).fetchone()
    assert document["status"] == "processed"
    assert document["overview"] == "这份笔记的总览"
    node = conn.execute(
        "SELECT * FROM node WHERE document_id = ? AND part_index = 1",
        (report.document_id,),
    ).fetchone()
    assert node["title"] == "测试知识点"
    assert node["summary"] == "测试摘要"


def test_agentic_import_defer_and_duplicate_and_force(conn, tmp_path):
    path = tmp_path / "notes.txt"
    path.write_text("这份讲义讲了特征值和可对角化。", encoding="utf-8")
    llm = AgentImportLLM()

    pending = import_file(
        conn, llm, path, date_str="2026-11-19", defer=True
    )
    assert pending.status == "pending"
    assert pending.document_id is not None
    assert conn.execute("SELECT COUNT(*) AS c FROM node").fetchone()["c"] == 0

    processed = import_file(conn, llm, path, date_str="2026-11-19")
    assert processed.status == "processed"
    assert processed.document_id == pending.document_id
    node_count = conn.execute(
        "SELECT COUNT(*) AS c FROM node WHERE type != 'day'"
    ).fetchone()["c"]
    calls_after_first = len(llm.calls)

    duplicate = import_file(conn, llm, path, date_str="2026-11-19")
    assert duplicate.duplicate is True
    assert duplicate.document_id == pending.document_id
    assert len(llm.calls) == calls_after_first
    assert conn.execute(
        "SELECT COUNT(*) AS c FROM node WHERE type != 'day'"
    ).fetchone()["c"] == node_count

    forced = import_file(
        conn, llm, path, date_str="2026-11-19", force=True
    )
    assert forced.duplicate is False
    assert forced.document_id == pending.document_id
    assert conn.execute(
        "SELECT COUNT(*) AS c FROM document"
    ).fetchone()["c"] == 1
    assert conn.execute(
        "SELECT COUNT(*) AS c FROM node WHERE type != 'day'"
    ).fetchone()["c"] == node_count
