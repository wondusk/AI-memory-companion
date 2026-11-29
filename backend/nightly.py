"""夜间任务：整合未处理片段，并预生成次日的复习卡片。

用法：
    python -m backend.nightly
    python -m backend.nightly --date 2026-11-13
    python -m backend.nightly --offline
"""
from __future__ import annotations

import argparse
import json
from dataclasses import dataclass, field
from datetime import date as Date, timedelta

from . import agentic_memory, memory
from .config import configure_stdio, get_db_path, get_llm_config
from .db import connect
from .llm import DeepSeekClient
from .scheduler import (
    DEFAULT_DAILY_LIMIT,
    PreparationReport,
    prepare_daily_cards,
)


@dataclass
class NightlyReport:
    documents: list[dict] = field(default_factory=list)
    consolidations: list[dict] = field(default_factory=list)
    preparation: dict | None = None
    errors: list[str] = field(default_factory=list)

    def to_dict(self) -> dict:
        return {
            "documents": self.documents,
            "consolidations": self.consolidations,
            "preparation": self.preparation,
            "errors": self.errors,
        }


def _unprocessed_dates(conn) -> list[str]:
    rows = conn.execute(
        "SELECT DISTINCT substr(ts_start, 1, 10) AS day FROM segment "
        "WHERE processed = 0 AND document_id IS NULL ORDER BY day"
    ).fetchall()
    return [row["day"] for row in rows]


def _run_documents(conn, llm, report: NightlyReport) -> None:
    for document_id in agentic_memory.pending_document_ids(conn):
        try:
            result = agentic_memory.process_document(
                conn, llm, document_id
            )
            report.documents.append(result.to_dict())
        except Exception as exc:  # 单文档失败不阻断其他文档/日期
            report.errors.append(f"文档 {document_id} 处理失败：{exc}")
    exhausted = conn.execute(
        "SELECT COUNT(*) AS c FROM document WHERE status = 'pending' "
        "AND attempts >= 3"
    ).fetchone()["c"]
    if exhausted:
        report.errors.append(
            f"{exhausted} 个文档失败次数达到上限，已暂停自动重试；"
            "可用 import_doc --force 重置"
        )


def run_nightly(
    conn,
    llm,
    *,
    base_date: Date | None = None,
    limit: int = DEFAULT_DAILY_LIMIT,
    mode: str = "agentic",
) -> NightlyReport:
    """整合所有未处理片段/文档，并为 base_date 的次日准备卡片。"""
    if mode not in {"agentic", "legacy"}:
        raise ValueError(f"未知整合模式：{mode}")
    base_date = base_date or Date.today()
    report = NightlyReport()

    if llm is None:
        report.errors.append("未配置 LLM，已跳过整合，仅准备本地模板卡片")
    elif mode == "agentic":
        _run_documents(conn, llm, report)
        for date_str in _unprocessed_dates(conn):
            try:
                consolidation = agentic_memory.consolidate_day(
                    conn, llm, date_str
                )
                report.consolidations.append(consolidation.to_dict())
            except Exception as exc:  # 单日失败不阻断其他日期
                report.errors.append(f"{date_str} 整合失败：{exc}")
    else:
        if agentic_memory.pending_document_ids(conn):
            report.errors.append(
                "存在待处理文档；--legacy 不会处理它们，请使用 agentic 模式"
            )
        for date_str in _unprocessed_dates(conn):
            try:
                consolidation = memory.consolidate(conn, llm, date_str)
                report.consolidations.append(consolidation.to_dict())
            except Exception as exc:  # 单日失败不阻断其他日期
                report.errors.append(f"{date_str} 整合失败：{exc}")

    target = base_date + timedelta(days=1)
    try:
        preparation: PreparationReport = prepare_daily_cards(
            conn, llm, target, limit=limit
        )
        report.preparation = preparation.to_dict()
        if preparation.warning:
            report.errors.append(preparation.warning)
    except Exception as exc:
        report.errors.append(f"{target.isoformat()} 出题失败：{exc}")

    return report


def main(argv: list[str] | None = None) -> int:
    configure_stdio()
    parser = argparse.ArgumentParser(
        description="AI 记忆增强伙伴 - 夜间整合与次日卡片"
    )
    parser.add_argument("--db", help="数据库路径，默认 data/memory.db")
    parser.add_argument(
        "--date",
        help="当晚日期，默认今天；卡片会生成到它的次日（YYYY-MM-DD）",
    )
    parser.add_argument("--limit", type=int, default=DEFAULT_DAILY_LIMIT)
    parser.add_argument(
        "--offline",
        action="store_true",
        help="跳过整合，只用本地模板准备次日卡片",
    )
    parser.add_argument(
        "--legacy",
        action="store_true",
        help="使用旧的两步整合（不处理待处理文档）",
    )
    args = parser.parse_args(argv)

    base_date = Date.fromisoformat(args.date) if args.date else Date.today()
    conn = connect(args.db or get_db_path())
    mode = "legacy" if args.legacy else "agentic"
    if args.offline:
        llm = None
    elif mode == "legacy":
        llm = DeepSeekClient(get_llm_config())
    else:
        llm = agentic_memory.make_agent_llm()
    report = run_nightly(
        conn,
        llm,
        base_date=base_date,
        limit=args.limit,
        mode=mode,
    )
    print(json.dumps(report.to_dict(), ensure_ascii=False, indent=2))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
