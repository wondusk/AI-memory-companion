"""Agent 记忆管线编排：每日摘要 / 文档阅读 -> 记忆管理 -> 写图。

用法：
    python -m backend.agentic_memory --backfill-summaries
    python -m backend.agentic_memory --show-index
"""
from __future__ import annotations

import argparse
import json
import sqlite3
from datetime import date as Date

from . import document_store
from .agent_common import AGENT_MAX_TOKENS, DISABLE_THINKING
from .config import (
    configure_stdio,
    get_db_path,
    get_llm_config,
)
from .db import connect
from .digest_agent import digest_day
from .document_reader import read_document
from .llm import DeepSeekClient
from .memory_apply import (
    ConsolidationReport,
    DocumentApply,
    MemoryPart,
    MemoryUpdate,
    apply_updates,
)
from .memory_manager import ManagerResult, build_node_index, plan_updates
from .text_utils import truncate

AGENT_MIN_TIMEOUT = 90.0
SUMMARY_BATCH_SIZE = 6
SUMMARY_CONTENT_CHARS = 2500

SUMMARY_SYSTEM = """你是记忆索引助手。为每个节点写一句不超过 160 字的
简略摘要，只保留未来检索和复习需要的主题、关键事实和区别。只输出 JSON：
{"summaries":[{"node_id":1,"summary":"..."}]}。
保留 [人物1]、[手机1] 等脱敏占位符；不要编造节点里没有的内容。
"""


def make_agent_llm() -> DeepSeekClient:
    """Agent 调用至少给 90 秒，避免大段摘要被 30 秒默认值截断。"""
    config = get_llm_config()
    return DeepSeekClient(
        config, timeout=max(config.timeout, AGENT_MIN_TIMEOUT)
    )


def _day_segments(
    conn: sqlite3.Connection, date_str: str
) -> list[sqlite3.Row]:
    return conn.execute(
        "SELECT * FROM segment WHERE processed = 0 "
        "AND document_id IS NULL AND substr(ts_start, 1, 10) = ? "
        "ORDER BY ts_start",
        (date_str,),
    ).fetchall()


def _empty_manager_result() -> ManagerResult:
    return ManagerResult(
        updates=(), detail_rounds=0, requested_node_ids=()
    )


def _apply_manager_meta(
    report: ConsolidationReport,
    manager: ManagerResult,
    digest_warnings,
) -> None:
    report.detail_rounds = manager.detail_rounds
    report.detail_requests = len(manager.requested_node_ids)
    report.warnings.extend(digest_warnings)
    report.warnings.extend(manager.warnings)


def consolidate_day(
    conn: sqlite3.Connection,
    llm,
    date_str: str,
    *,
    max_detail_rounds: int = 1,
) -> ConsolidationReport:
    """每日摘要 subagent -> 记忆管理 agent -> 单事务写图。"""
    segments = _day_segments(conn, date_str)
    if not segments:
        return ConsolidationReport(date=date_str, mode="agentic")

    segment_ids = [int(row["id"]) for row in segments]
    digest = digest_day(llm, segments, date_str=date_str)
    parts = list(digest.parts)
    if parts:
        manager = plan_updates(
            conn,
            llm,
            parts,
            context={
                "date": date_str,
                "summary": digest.summary,
                "topics": list(digest.topics),
                "source": "daily",
            },
            max_detail_rounds=max_detail_rounds,
        )
    else:
        manager = _empty_manager_result()

    report = apply_updates(
        conn,
        date_str=date_str,
        parts=parts,
        updates=list(manager.updates),
        all_segment_ids=segment_ids,
        summary=digest.summary,
        topics=digest.topics,
        today=Date.fromisoformat(date_str),
        mode="agentic",
    )
    _apply_manager_meta(report, manager, digest.warnings)
    return report


def pending_document_ids(
    conn: sqlite3.Connection, *, max_attempts: int = 3
) -> list[int]:
    return document_store.pending_document_ids(
        conn, max_attempts=max_attempts
    )


def _parts_json(parts: list[MemoryPart]) -> str:
    return json.dumps(
        [
            {
                "index": part.index,
                "type": part.type,
                "title": part.title,
                "summary": part.summary,
                "content": part.content,
                "importance": part.importance,
                "source_segment_ids": list(part.segment_ids),
            }
            for part in parts
        ],
        ensure_ascii=False,
    )


def process_document(
    conn: sqlite3.Connection,
    llm,
    document_id: int,
    *,
    force: bool = False,
    max_detail_rounds: int = 1,
) -> ConsolidationReport:
    """读取一个 pending/force 文档并写入记忆图。"""
    document = document_store.get_document(conn, document_id)
    if document is None:
        raise ValueError(f"文档 {document_id} 不存在")
    if document["status"] == "processed" and not force:
        report = ConsolidationReport(
            date=document["date"],
            mode="document",
            document_id=document_id,
        )
        report.warnings.append("文档已经处理过；如需重跑请使用 --force")
        return report

    if force:
        document_store.reset_document_for_force(conn, document_id)
        document = document_store.get_document(conn, document_id)

    document_store.begin_document_attempt(conn, document_id)
    try:
        sections = document_store.load_document_sections(conn, document)
        if not sections:
            raise ValueError("文档没有可用的脱敏片段")
        digest = read_document(
            llm, sections, title=document["title"] or "文档"
        )
        parts = list(digest.parts)
        if parts:
            manager = plan_updates(
                conn,
                llm,
                parts,
                context={
                    "date": document["date"],
                    "title": digest.title,
                    "overview": digest.overview,
                    "topics": list(digest.topics),
                    "source": "document",
                    "document_id": document_id,
                },
                max_detail_rounds=max_detail_rounds,
            )
        else:
            manager = _empty_manager_result()

        segment_ids = document_store.document_segment_ids(
            conn, document_id
        )
        report = apply_updates(
            conn,
            date_str=document["date"],
            parts=parts,
            updates=list(manager.updates),
            all_segment_ids=segment_ids,
            summary=digest.overview,
            topics=digest.topics,
            today=Date.today(),
            mode="document",
            document=DocumentApply(
                document_id=document_id,
                title=digest.title,
                overview=digest.overview,
                part_count=len(parts),
                parts_json=_parts_json(parts),
            ),
        )
        _apply_manager_meta(report, manager, digest.warnings)
        return report
    except Exception as exc:
        document_store.record_document_error(conn, document_id, str(exc))
        raise


def backfill_summaries(
    conn: sqlite3.Connection,
    llm,
    *,
    limit: int | None = None,
    force: bool = False,
    batch_size: int = SUMMARY_BATCH_SIZE,
) -> dict:
    """为旧节点生成 LLM 摘要；默认只处理 summary 为空的非 day 节点。"""
    query = (
        "SELECT id, type, title, content FROM node "
        "WHERE type != 'day' "
        + ("" if force else "AND (summary IS NULL OR summary = '') ")
        + "ORDER BY id"
    )
    params: tuple = ()
    if limit is not None:
        query += " LIMIT ?"
        params = (int(limit),)
    rows = conn.execute(query, params).fetchall()

    updated = 0
    errors: list[str] = []
    for start in range(0, len(rows), max(1, batch_size)):
        batch = rows[start : start + max(1, batch_size)]
        payload = {
            "nodes": [
                {
                    "node_id": int(row["id"]),
                    "type": row["type"],
                    "title": row["title"],
                    "content": truncate(
                        row["content"], SUMMARY_CONTENT_CHARS
                    ),
                }
                for row in batch
            ]
        }
        try:
            data = llm.complete_json(
                SUMMARY_SYSTEM,
                json.dumps(payload, ensure_ascii=False, indent=2),
                max_tokens=AGENT_MAX_TOKENS,
                thinking=DISABLE_THINKING,
            )
        except Exception as exc:
            errors.append(f"节点 {batch[0]['id']} 开始的批次失败：{exc}")
            continue
        allowed = {int(row["id"]) for row in batch}
        summaries = data.get("summaries") if isinstance(data, dict) else None
        if not isinstance(summaries, list):
            errors.append(f"节点 {batch[0]['id']} 开始的批次缺少 summaries")
            continue
        for item in summaries:
            if not isinstance(item, dict):
                continue
            try:
                node_id = int(item.get("node_id"))
            except (TypeError, ValueError):
                continue
            summary = str(item.get("summary") or "").strip()
            if node_id not in allowed or not summary:
                continue
            conn.execute(
                "UPDATE node SET summary = ? WHERE id = ?",
                (truncate(summary, 160), node_id),
            )
            updated += 1
        conn.commit()
    return {
        "selected": len(rows),
        "updated": updated,
        "errors": errors,
    }


def _show_index(conn: sqlite3.Connection, limit: int) -> dict:
    briefs = build_node_index(conn, [], limit=limit)
    return {
        "count": len(briefs),
        "nodes": [
            {
                "id": brief.id,
                "type": brief.type,
                "title": brief.title,
                "summary": brief.summary,
                "importance": brief.importance,
                "updated_at": brief.updated_at,
            }
            for brief in briefs
        ],
    }


def main(argv: list[str] | None = None) -> int:
    configure_stdio()
    parser = argparse.ArgumentParser(
        description="Agent 记忆管线：摘要回填 / 查看管理索引"
    )
    parser.add_argument("--db", help="数据库路径，默认 data/memory.db")
    parser.add_argument(
        "--backfill-summaries",
        action="store_true",
        help="用 LLM 为旧节点生成简略摘要",
    )
    parser.add_argument(
        "--show-index",
        action="store_true",
        help="打印记忆管理 agent 初始看到的简略索引",
    )
    parser.add_argument("--limit", type=int, default=None)
    parser.add_argument(
        "--force",
        action="store_true",
        help="回填时重新生成已有摘要",
    )
    args = parser.parse_args(argv)

    if not args.backfill_summaries and not args.show_index:
        parser.error("需要 --backfill-summaries 或 --show-index")

    conn = connect(args.db or get_db_path())
    try:
        if args.show_index:
            print(
                json.dumps(
                    _show_index(conn, args.limit or 200),
                    ensure_ascii=False,
                    indent=2,
                )
            )
        if args.backfill_summaries:
            report = backfill_summaries(
                conn,
                make_agent_llm(),
                limit=args.limit,
                force=args.force,
            )
            print(json.dumps(report, ensure_ascii=False, indent=2))
    finally:
        conn.close()
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
