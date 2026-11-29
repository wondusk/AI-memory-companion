"""记忆更新流水线（legacy）：脱敏片段 -> 候选记忆项 -> 决策 -> 写图。

新的 agent 管线在 `agentic_memory.py`；这里保留旧的两步 LLM 方案，
供 `--legacy` 回退和现有测试使用。图写入统一走 `memory_apply.py`。
"""
from __future__ import annotations

import json
import sqlite3
from dataclasses import asdict, dataclass
from datetime import date as Date

from .llm import LLMClient
from .memory_apply import (
    ACTIONS,
    NODE_TYPES,
    RELATIONS,
    ConsolidationReport,
    MemoryPart,
    MemoryUpdate,
    apply_updates,
    clamp01 as _clamp01,
)
from .text_utils import similarity, summarize_text

SIMILAR_LIMIT = 5

EXTRACT_SYSTEM = """你是一个记忆整理助手。输入是用户当天脱敏后的语音转写文本。
请提炼出值得长期记住的记忆项。只输出 JSON，不要输出解释或 Markdown 代码块。

JSON 格式：
{
  "summary": "当天内容的一句话摘要",
  "topics": ["主题1", "主题2"],
  "candidates": [
    {
      "type": "fact | event | person | concept | todo",
      "title": "简短标题，不超过 20 字",
      "content": "完整、独立可读的描述",
      "importance": 0.0
    }
  ]
}

规则：
- 去掉闲聊、重复和无信息量的内容；没有值得记住的内容时 candidates 为空数组。
- importance 取 0 到 1；日常琐事低于 0.3。
- 文本中的 [人物1]、[手机1] 等是脱敏占位符，必须原样保留。
"""

DECISION_SYSTEM = """你是记忆图维护助手。给定今天提取出的候选项，以及图中已有的相似节点，
请为每个候选项决定如何更新记忆图。只输出 JSON，不要输出解释或 Markdown 代码块。

JSON 格式：
{
  "decisions": [
    {
      "candidate_index": 0,
      "action": "create | merge | link | ignore | supersede",
      "target_node_id": null,
      "relation": "related | part_of | causes | same_as",
      "merged_content": null,
      "importance": 0.5
    }
  ]
}

动作含义：
- create：全新信息，新建节点。若与某个旧节点相关，填 target_node_id 和 relation。
- merge：与 target_node_id 是同一事实，合并细节；merged_content 给合并后的完整内容。
- link：相关但不是同一件事，只在“当天日期节点”和 target_node_id 之间建立边。
- supersede：与 target_node_id 矛盾（时间、数字等变了），新建节点并把旧节点标为已被更新。
- ignore：闲聊或无信息量。

每个候选项都必须有一条 decision，candidate_index 对应输入的序号。
importance 取 0 到 1；关系不确定时用 related。
"""


@dataclass(frozen=True)
class Candidate:
    index: int
    type: str
    title: str
    content: str
    importance: float


@dataclass(frozen=True)
class SimilarNode:
    id: int
    type: str
    title: str
    content: str
    importance: float


@dataclass(frozen=True)
class Decision:
    action: str
    target_node_id: int | None = None
    relation: str = "related"
    merged_content: str | None = None
    importance: float | None = None


def _load_segments(
    conn: sqlite3.Connection, date_str: str, segment_ids: list[int] | None
) -> list[sqlite3.Row]:
    if segment_ids:
        marks = ",".join("?" * len(segment_ids))
        return conn.execute(
            f"SELECT * FROM segment WHERE processed = 0 "
            f"AND document_id IS NULL AND id IN ({marks}) "
            "ORDER BY ts_start",
            tuple(segment_ids),
        ).fetchall()
    return conn.execute(
        "SELECT * FROM segment WHERE processed = 0 "
        "AND document_id IS NULL AND substr(ts_start, 1, 10) = ? "
        "ORDER BY ts_start",
        (date_str,),
    ).fetchall()


def _extract(
    llm: LLMClient, segments: list[sqlite3.Row]
) -> tuple[str, list[str], list[Candidate]]:
    body = "\n".join(f"- {row['text_masked']}" for row in segments)
    data = llm.complete_json(EXTRACT_SYSTEM, f"当天脱敏文本：\n{body}")
    if not isinstance(data, dict):
        raise ValueError("提取结果不是 JSON 对象")

    summary = str(data.get("summary") or "").strip()
    raw_topics = data.get("topics")
    topics = (
        [str(t).strip() for t in raw_topics if str(t).strip()]
        if isinstance(raw_topics, list)
        else []
    )

    candidates: list[Candidate] = []
    raw_candidates = data.get("candidates")
    if isinstance(raw_candidates, list):
        for item in raw_candidates:
            if not isinstance(item, dict):
                continue
            node_type = str(item.get("type") or "").lower().strip()
            title = str(item.get("title") or "").strip()
            content = str(item.get("content") or "").strip()
            if node_type not in NODE_TYPES or not title or not content:
                continue
            candidates.append(
                Candidate(
                    index=len(candidates),
                    type=node_type,
                    title=title,
                    content=content,
                    importance=_clamp01(item.get("importance", 0.5)),
                )
            )
    return summary, topics[:20], candidates


def _similar_nodes(
    conn: sqlite3.Connection, text: str, limit: int = SIMILAR_LIMIT
) -> list[SimilarNode]:
    rows = conn.execute(
        "SELECT id, type, title, content, importance FROM node "
        "WHERE status = 'active' AND type != 'day'"
    ).fetchall()
    scored = sorted(
        (
            (similarity(text, f"{row['title']} {row['content']}"), row)
            for row in rows
        ),
        key=lambda pair: pair[0],
        reverse=True,
    )
    return [
        SimilarNode(
            id=row["id"],
            type=row["type"],
            title=row["title"],
            content=row["content"],
            importance=row["importance"],
        )
        for _, row in scored[:limit]
    ]


def _decide(
    llm: LLMClient,
    date_str: str,
    candidates: list[Candidate],
    similar: dict[int, list[SimilarNode]],
) -> dict[int, Decision]:
    payload = {
        "date": date_str,
        "candidates": [
            {
                "candidate_index": c.index,
                "type": c.type,
                "title": c.title,
                "content": c.content,
                "importance": c.importance,
            }
            for c in candidates
        ],
        "similar_nodes": {
            str(index): [asdict(node) for node in nodes]
            for index, nodes in similar.items()
        },
    }
    data = llm.complete_json(
        DECISION_SYSTEM, json.dumps(payload, ensure_ascii=False, indent=2)
    )
    if not isinstance(data, dict) or not isinstance(data.get("decisions"), list):
        raise ValueError("决策结果缺少 decisions 数组")

    decisions: dict[int, Decision] = {}
    for item in data["decisions"]:
        if not isinstance(item, dict):
            continue
        try:
            index = int(item.get("candidate_index"))
        except (TypeError, ValueError):
            continue

        action = str(item.get("action") or "ignore").lower().strip()
        if action not in ACTIONS:
            action = "ignore"

        target = item.get("target_node_id")
        try:
            target_id = int(target) if target is not None else None
        except (TypeError, ValueError):
            target_id = None

        relation = str(item.get("relation") or "related").lower().strip()
        if relation not in RELATIONS:
            relation = "related"

        merged = item.get("merged_content")
        importance = item.get("importance")
        decisions[index] = Decision(
            action=action,
            target_node_id=target_id,
            relation=relation,
            merged_content=str(merged).strip() if merged else None,
            importance=_clamp01(importance) if importance is not None else None,
        )
    return decisions


def consolidate(
    conn: sqlite3.Connection,
    llm: LLMClient,
    date_str: str,
    *,
    segment_ids: list[int] | None = None,
    today: Date | None = None,
) -> ConsolidationReport:
    """处理某天未整合的片段；重复运行不会产生重复节点。"""
    today = today or Date.fromisoformat(date_str)
    segments = _load_segments(conn, date_str, segment_ids)
    if not segments:
        return ConsolidationReport(date=date_str)

    ids = [int(row["id"]) for row in segments]
    summary, topics, candidates = _extract(llm, segments)
    if candidates:
        similar = {
            c.index: _similar_nodes(conn, f"{c.title} {c.content}")
            for c in candidates
        }
        decisions = _decide(llm, date_str, candidates, similar)
    else:
        decisions = {}

    parts = [
        MemoryPart(
            index=c.index,
            type=c.type,
            title=c.title,
            summary=summarize_text(c.content),
            content=c.content,
            importance=c.importance,
            segment_ids=tuple(ids),
        )
        for c in candidates
    ]
    updates = [
        MemoryUpdate(
            part_index=index,
            action=decision.action,
            target_node_id=decision.target_node_id,
            relation=decision.relation,
            content=decision.merged_content,
            importance=decision.importance,
        )
        for index, decision in decisions.items()
    ]
    return apply_updates(
        conn,
        date_str=date_str,
        parts=parts,
        updates=updates,
        all_segment_ids=ids,
        summary=summary,
        topics=topics,
        today=today,
        mode="legacy",
    )
