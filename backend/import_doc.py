"""导入 PDF / DOCX / TXT / Markdown。

默认走 agent 管线：整份文档交给 document_reader，再由 memory_manager
决定如何更新记忆图；`--legacy` 保留旧的 4000 字逐块整合。

用法：
    python -m backend.import_doc notes.pdf
    python -m backend.import_doc notes.pdf --defer      # 只落库，等 nightly
    python -m backend.import_doc notes.pdf --legacy     # 旧逐块整合
    python -m backend.import_doc notes.pdf --force      # 重跑已导入文档
    python -m backend.import_doc notes.pdf --dry-run    # 只提取/切段
"""
from __future__ import annotations

import argparse
import re
import sys
import zipfile
from dataclasses import dataclass, field
from datetime import date as Date
from pathlib import Path
try:  # 优先使用 defusedxml：禁用 DTD/实体扩展，防 XXE 与实体膨胀
    from defusedxml import ElementTree as ET
except ImportError:  # 未安装时回退（下面还会显式拒绝 DOCTYPE/ENTITY）
    # 回退不是等价方案：标准库 ElementTree 仍会处理实体引用，
    # 只剩下面那道 `<!DOCTYPE` / `<!ENTITY` 字节检查兜底。requirements.txt 已把
    # defusedxml 列为硬依赖，这里必须让"没装上"这件事被看见，而不是静默降级。
    print(
        "[WARN] 未安装 defusedxml，已回退到标准库 ElementTree（XXE 防护降级）；"
        "请执行 pip install defusedxml",
        file=sys.stderr,
    )
    from xml.etree import ElementTree as ET

from . import agentic_memory, document_store, scrub
from .config import configure_stdio, get_db_path, get_llm_config
from .db import connect
from .llm import DeepSeekClient
from .pipeline import ingest_text, load_entity_map, save_entity_map
from .text_utils import split_text

SUPPORTED_SUFFIXES = {".txt", ".md", ".markdown", ".pdf", ".docx"}
DEFAULT_MAX_CHARS = 4000
SECTION_TARGET_CHARS = 20000
IMPORT_LLM_TIMEOUT = 90.0


@dataclass(frozen=True)
class TextSection:
    label: str
    text: str


@dataclass
class ImportReport:
    file: str
    chars: int
    chunks: int
    segments: int = 0
    created: int = 0
    merged: int = 0
    linked: int = 0
    ignored: int = 0
    superseded: int = 0
    deferred: bool = False
    mode: str = "agentic"
    document_id: int | None = None
    duplicate: bool = False
    overview: str = ""
    overview_node_id: int | None = None
    parts: int = 0
    detail_rounds: int = 0
    status: str = ""
    node_ids: list[int] = field(default_factory=list)
    reports: list[dict] = field(default_factory=list)
    errors: list[str] = field(default_factory=list)
    warnings: list[str] = field(default_factory=list)

    def to_dict(self) -> dict:
        return {
            "file": self.file,
            "chars": self.chars,
            "chunks": self.chunks,
            "segments": self.segments,
            "created": self.created,
            "merged": self.merged,
            "linked": self.linked,
            "ignored": self.ignored,
            "superseded": self.superseded,
            "deferred": self.deferred,
            "mode": self.mode,
            "document_id": self.document_id,
            "duplicate": self.duplicate,
            "overview": self.overview,
            "overview_node_id": self.overview_node_id,
            "parts": self.parts,
            "detail_rounds": self.detail_rounds,
            "status": self.status,
            "node_ids": self.node_ids,
            "errors": self.errors,
            "warnings": self.warnings,
        }


def make_import_llm() -> DeepSeekClient:
    """导入用的云端客户端：至少给 90 秒，避免长公式页超时中断整份文档。"""
    config = get_llm_config()
    return DeepSeekClient(
        config, timeout=max(config.timeout, IMPORT_LLM_TIMEOUT)
    )


def _read_text_file(path: Path) -> str:
    for encoding in ("utf-8-sig", "utf-8", "gb18030"):
        try:
            return path.read_text(encoding=encoding)
        except UnicodeDecodeError:
            continue
    return path.read_text(encoding="utf-8", errors="replace")


def _extract_docx(path: Path) -> str:
    with zipfile.ZipFile(path) as archive:
        info = archive.getinfo("word/document.xml")
        if info.file_size > 50 << 20:
            raise ValueError("DOCX 文档过大，已拒绝（防解压炸弹/实体膨胀）")
        xml = archive.read("word/document.xml")
    if b"<!DOCTYPE" in xml or b"<!ENTITY" in xml:
        raise ValueError("DOCX 含 DTD/实体声明，已拒绝（防 XXE）")
    root = ET.fromstring(xml)
    namespace = {
        "w": "http://schemas.openxmlformats.org/"
        "wordprocessingml/2006/main"
    }
    paragraphs: list[str] = []
    for paragraph in root.findall(".//w:p", namespace):
        text = "".join(
            node.text or ""
            for node in paragraph.findall(".//w:t", namespace)
        ).strip()
        if text:
            paragraphs.append(text)
    return "\n\n".join(paragraphs)


def _extract_pdf_pages(path: Path) -> list[str]:
    from pypdf import PdfReader

    reader = PdfReader(str(path))
    if reader.is_encrypted:
        try:
            reader.decrypt("")
        except Exception as exc:
            raise ValueError("PDF 已加密，无法导入") from exc
    return [
        (page.extract_text() or "").strip()
        for page in reader.pages
    ]


def _extract_pdf(path: Path) -> str:
    pages = [page for page in _extract_pdf_pages(path) if page]
    if not pages:
        raise ValueError(
            "PDF 没有可提取的文本，可能是扫描版；请先 OCR 或使用图片 OCR"
        )
    return "\n\n".join(pages)


def extract_text(path: str | Path) -> str:
    path = Path(path)
    suffix = path.suffix.lower()
    if suffix not in SUPPORTED_SUFFIXES:
        raise ValueError(
            f"不支持的文件类型：{suffix}；支持 "
            f"{', '.join(sorted(SUPPORTED_SUFFIXES))}"
        )
    if suffix in {".txt", ".md", ".markdown"}:
        return _read_text_file(path)
    if suffix == ".docx":
        return _extract_docx(path)
    if suffix == ".pdf":
        return _extract_pdf(path)
    raise ValueError(f"不支持的文件类型：{suffix}")


def _group_pages(pages: list[str], max_chars: int) -> list[TextSection]:
    sections: list[TextSection] = []
    current: list[str] = []
    start_page = 0
    end_page = 0
    size = 0

    def flush() -> None:
        nonlocal current, start_page, end_page, size
        if not current:
            return
        label = (
            f"p.{start_page}"
            if start_page == end_page
            else f"p.{start_page}-{end_page}"
        )
        sections.append(TextSection(label, "\n\n".join(current)))
        current = []
        start_page = end_page = 0
        size = 0

    for page_number, text in enumerate(pages, 1):
        if not text:
            continue
        if len(text) > max_chars:
            flush()
            for index, piece in enumerate(
                split_text(text, max_chars), 1
            ):
                sections.append(
                    TextSection(f"p.{page_number}.{index}", piece)
                )
            continue
        if current and size + len(text) > max_chars:
            flush()
        if not current:
            start_page = page_number
            size = 0
        current.append(text)
        end_page = page_number
        size += len(text)
    flush()
    return sections


def extract_sections(path: str | Path) -> list[TextSection]:
    """按页/段分组，供整文档阅读 agent 使用。"""
    path = Path(path)
    suffix = path.suffix.lower()
    if suffix == ".pdf":
        pages = _extract_pdf_pages(path)
        if not any(page.strip() for page in pages):
            raise ValueError(
                "PDF 没有可提取的文本，可能是扫描版；请先 OCR 或使用图片 OCR"
            )
        return _group_pages(pages, SECTION_TARGET_CHARS)
    text = extract_text(path)
    chunks = split_text(text, SECTION_TARGET_CHARS)
    return [
        TextSection(f"第{index}部分", chunk)
        for index, chunk in enumerate(chunks, 1)
    ]


def _mask_sections(conn, sections, known_names):
    """本地脱敏整份文档；返回 masked sections 和合并后的文本。"""
    existing = load_entity_map(conn)
    masked: list[TextSection] = []
    texts: list[str] = []
    for section in sections:
        text, new_map = scrub.mask(
            section.text,
            known_names=known_names,
            existing=existing,
        )
        existing.update(new_map)
        save_entity_map(conn, new_map)
        masked.append(TextSection(section.label, text))
        texts.append(text)
    return masked, "\n\n".join(texts)


def _mask_title(conn, path: Path, known_names) -> str:
    existing = load_entity_map(conn)
    title, new_map = scrub.mask(
        path.stem or "文档",
        known_names=known_names,
        existing=existing,
    )
    save_entity_map(conn, new_map)
    return title.strip() or "文档"


def _report_from_result(
    report: ImportReport,
    result,
    *,
    status: str = "",
) -> None:
    report.created = result.created
    report.merged = result.merged
    report.linked = result.linked
    report.ignored = result.ignored
    report.superseded = result.superseded
    report.node_ids = list(result.node_ids)
    report.parts = result.parts
    report.overview_node_id = result.overview_node_id
    report.detail_rounds = result.detail_rounds
    report.segments = result.segments_processed
    report.status = status
    report.reports.append(result.to_dict())


def _import_agentic(
    conn,
    llm,
    path: Path,
    *,
    date_str: str,
    known_names,
    defer: bool,
    force: bool,
    max_detail_rounds: int,
) -> ImportReport:
    sections = extract_sections(path)
    masked_sections, masked_text = _mask_sections(
        conn, sections, known_names
    )
    if not masked_text.strip():
        raise ValueError(f"{path.name} 没有可导入的文本")
    sha = document_store.normalized_sha256(masked_text)
    title = _mask_title(conn, path, known_names)
    existing = document_store.find_document(conn, sha)

    if existing is not None:
        if existing["status"] == "processed" and not force:
            report = ImportReport(
                file=str(path),
                chars=int(existing["chars"]),
                chunks=len(
                    document_store.load_document_sections(conn, existing)
                ),
                segments=len(
                    document_store.document_segment_ids(
                        conn, int(existing["id"])
                    )
                ),
                deferred=False,
                mode="agentic",
                document_id=int(existing["id"]),
                duplicate=True,
                overview=existing["overview"],
                parts=int(existing["part_count"]),
                status="processed",
            )
            report.reports.append({"duplicate": True})
            return report
        document_id = int(existing["id"])
        if force:
            document_store.reset_document_for_force(conn, document_id)
    else:
        document_id, _ = document_store.store_document(
            conn,
            sha256=sha,
            path=str(path),
            title=title,
            date_str=date_str,
            sections=[
                {"label": section.label, "text": section.text}
                for section in masked_sections
            ],
        )

    report = ImportReport(
        file=str(path),
        chars=len(masked_text),
        chunks=len(masked_sections),
        segments=len(
            document_store.document_segment_ids(conn, document_id)
        ),
        deferred=defer,
        mode="agentic",
        document_id=document_id,
        status="pending",
    )
    if defer:
        return report

    try:
        result = agentic_memory.process_document(
            conn,
            llm,
            document_id,
            force=False,
            max_detail_rounds=max_detail_rounds,
        )
    except Exception as exc:
        report.errors.append(str(exc))
        document = document_store.get_document(conn, document_id)
        if document is not None:
            report.status = document["status"]
            report.overview = document["overview"]
        return report

    document = document_store.get_document(conn, document_id)
    report.status = document["status"] if document is not None else ""
    report.overview = document["overview"] if document is not None else ""
    _report_from_result(report, result, status=report.status)
    report.warnings = getattr(result, "warnings", [])
    return report


def _import_legacy(
    conn,
    llm,
    path: Path,
    *,
    date_str: str,
    known_names,
    defer: bool,
    max_chars: int,
    progress,
) -> ImportReport:
    text = extract_text(path)
    chunks = split_text(text, max_chars)
    if not chunks:
        raise ValueError(f"{path.name} 没有可导入的文本")
    report = ImportReport(
        file=str(path),
        chars=len(text),
        chunks=len(chunks),
        deferred=defer,
        mode="legacy",
    )
    for index, chunk in enumerate(chunks, 1):
        try:
            ingest_text(
                conn,
                llm,
                chunk,
                date_str=date_str,
                source="import",
                known_names=tuple(known_names),
                consolidate=False,
            )
        except Exception as exc:
            message = f"第 {index}/{len(chunks)} 块写入失败：{exc}"
            report.errors.append(message)
            if progress is not None:
                progress(index, len(chunks), None, message)
            continue

        report.segments += 1
        chunk_report = None
        if not defer:
            try:
                from . import memory

                chunk_report = memory.consolidate(conn, llm, date_str)
            except Exception as exc:
                message = f"第 {index}/{len(chunks)} 块整合失败：{exc}"
                report.errors.append(message)
                if progress is not None:
                    progress(index, len(chunks), None, message)
                continue

        if chunk_report is not None:
            report.errors = [
                message
                for message in report.errors
                if "整合失败" not in message
            ]
            report.created += chunk_report.created
            report.merged += chunk_report.merged
            report.linked += chunk_report.linked
            report.ignored += chunk_report.ignored
            report.superseded += chunk_report.superseded
            report.node_ids.extend(chunk_report.node_ids)
            report.reports.append(chunk_report.to_dict())
        if progress is not None:
            progress(index, len(chunks), chunk_report)
    return report


def import_file(
    conn,
    llm,
    path: str | Path,
    *,
    date_str: str | None = None,
    known_names=(),
    defer: bool = False,
    max_chars: int = DEFAULT_MAX_CHARS,
    progress=None,
    mode: str = "agentic",
    force: bool = False,
    max_detail_rounds: int = 1,
) -> ImportReport:
    """导入一个文件；默认 agent 管线，mode='legacy' 走逐块整合。"""
    if mode not in {"agentic", "legacy"}:
        raise ValueError(f"未知导入模式：{mode}")
    if mode == "legacy" and force:
        raise ValueError("--force 只支持 agentic 模式")
    path = Path(path)
    date_str = date_str or Date.today().isoformat()
    if mode == "legacy":
        return _import_legacy(
            conn,
            llm,
            path,
            date_str=date_str,
            known_names=tuple(known_names),
            defer=defer,
            max_chars=max_chars,
            progress=progress,
        )
    return _import_agentic(
        conn,
        llm,
        path,
        date_str=date_str,
        known_names=tuple(known_names),
        defer=defer,
        force=force,
        max_detail_rounds=max_detail_rounds,
    )


def pick_files() -> list[Path]:
    """打开系统文件选择器，可从任意目录选择文件。"""
    from PyQt6.QtWidgets import QApplication, QFileDialog

    app = QApplication.instance() or QApplication(sys.argv[:1])
    paths, _ = QFileDialog.getOpenFileNames(
        None,
        "选择要导入记忆的文件",
        "",
        "文档 (*.pdf *.docx *.txt *.md *.markdown);;所有文件 (*.*)",
    )
    return [Path(path) for path in paths]


def _print_dry_run(path: Path, mode: str, show_text: bool, max_chars: int):
    if mode == "agentic":
        sections = extract_sections(path)
        chars = sum(len(section.text) for section in sections)
        print(
            f"{path.name}: {chars} 字符，切成 {len(sections)} 个 section"
        )
        for index, section in enumerate(sections, 1):
            print(f"  [{index}/{len(sections)}] {section.label}: {len(section.text)} 字符")
            if show_text:
                print(section.text)
        return len(sections)
    text = extract_text(path)
    chunks = split_text(text, max_chars)
    print(f"{path.name}: {len(text)} 字符，切成 {len(chunks)} 块")
    if show_text:
        for index, chunk in enumerate(chunks, 1):
            print(f"\n--- 第 {index}/{len(chunks)} 块 ---")
            print(chunk)
    return len(chunks)


def main(argv: list[str] | None = None) -> int:
    configure_stdio()
    parser = argparse.ArgumentParser(
        description="AI 记忆增强伙伴 - 导入 PDF/DOCX/TXT/Markdown"
    )
    parser.add_argument(
        "files", nargs="*", type=Path,
        help="任意位置的 PDF/DOCX/TXT/MD 路径",
    )
    parser.add_argument(
        "--pick", action="store_true",
        help="打开文件选择器，从任意目录选择文件",
    )
    parser.add_argument("--db", help="数据库路径，默认 data/memory.db")
    parser.add_argument("--date", help="归入哪一天，默认今天")
    parser.add_argument(
        "--name", action="append", default=[],
        help="需要脱敏的真实姓名，可重复",
    )
    parser.add_argument(
        "--defer", action="store_true",
        help="只落库，交给 nightly 整合（agentic 模式会生成 pending document）",
    )
    parser.add_argument(
        "--legacy", action="store_true",
        help="使用旧的 4000 字逐块整合",
    )
    parser.add_argument(
        "--force", action="store_true",
        help="重新处理已导入文档（仅 agentic 模式）",
    )
    parser.add_argument(
        "--dry-run", action="store_true",
        help="只提取和切段，不写数据库、不调用 LLM",
    )
    parser.add_argument(
        "--max-chars", type=int, default=DEFAULT_MAX_CHARS,
        help="legacy 模式的切块大小",
    )
    parser.add_argument(
        "--show-text", action="store_true",
        help="dry-run 时打印文本",
    )
    args = parser.parse_args(argv)

    if args.legacy and args.force:
        parser.error("--legacy 不能与 --force 同时使用")

    files = list(args.files)
    if args.pick:
        files.extend(pick_files())
    if not files:
        print("没有选择文件。")
        return 1

    mode = "legacy" if args.legacy else "agentic"
    total_units = 0
    failed_files = 0
    failed_units = 0
    for path in files:
        try:
            if args.dry_run:
                total_units += _print_dry_run(
                    path, mode, args.show_text, args.max_chars
                )
                continue
        except Exception as exc:
            print(f"[失败] {path}: {exc}")
            failed_files += 1
            continue

        conn = connect(args.db or get_db_path())
        try:
            llm = None if args.defer else make_import_llm()
            if mode == "agentic" and not args.defer:
                print(f"  正在阅读并管理 {path.name}（agentic）…")

            def progress(index, total, chunk_report, error=""):
                if error:
                    print(f"  [{index}/{total}] {error}")
                    return
                status = (
                    "仅写入"
                    if chunk_report is None
                    else (
                        f"新建 {chunk_report.created}，"
                        f"合并 {chunk_report.merged}，"
                        f"连线 {chunk_report.linked}"
                    )
                )
                print(f"  [{index}/{total}] {status}")

            report = import_file(
                conn,
                llm,
                path,
                date_str=args.date,
                known_names=tuple(args.name),
                defer=args.defer,
                max_chars=args.max_chars,
                progress=progress,
                mode=mode,
                force=args.force,
            )
        except Exception as exc:
            print(f"[失败] {path}: {exc}")
            failed_files += 1
            continue
        finally:
            conn.close()

        print(
            f"  完成（{report.mode}）：{report.chunks} 段，"
            f"{report.segments} 个 segment，"
            f"新建 {report.created}，合并 {report.merged}，"
            f"连线 {report.linked}"
        )
        if report.document_id is not None:
            print(
                f"  文档 id：{report.document_id}，状态：{report.status}"
                + ("（已导入过，跳过）" if report.duplicate else "")
            )
        if report.overview:
            print(f"  总览：{report.overview}")
        if report.overview_node_id is not None:
            print(f"  文档总览节点 id：{report.overview_node_id}")
        if report.deferred:
            print("  等待 nightly 处理。")
        if report.warnings:
            print("  提示：")
            for warning in report.warnings:
                print(f"   - {warning}")
        if report.errors:
            failed_units += len(report.errors)
            print(
                f"  注意：有 {len(report.errors)} 个错误；"
                "失败片段/文档已保留，可运行 nightly 重试。"
            )
            for error in report.errors:
                print(f"   - {error}")
        if report.node_ids:
            ids = sorted(set(report.node_ids))
            print(f"  涉及节点 id：{ids}")
            print("  查看：python -m backend.node_edit --id <id> --show")
        total_units += report.chunks

    print(f"\n共处理 {total_units} 段/块。")
    if failed_files or failed_units:
        print(
            f"未完全成功：{failed_files} 个文件失败，"
            f"{failed_units} 个处理错误。"
        )
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
