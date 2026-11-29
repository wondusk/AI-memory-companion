"""记忆库管理 agent：先看简略索引，按需请求完整节点详情，再决定图更新。

第一次调用只发送 NodeBrief（id/type/title/summary/importance/updated_at）。
如果管理 agent 认为简略信息不足，返回 detail_requests；编排器读取完整
content 和边后再发一次最终决策请求。API 本身无状态，所谓“调用详细记忆”
由这个显式的两阶段循环实现。
"""
from __future__ import annotations

import json
import sqlite3
from dataclasses import asdict, dataclass

from .agent_common import (
    AGENT_MAX_TOKENS,
    DISABLE_THINKING,
    MAX_PART_CONTENT,
    MAX_PART_SUMMARY,
)
from .memory_apply import (
    ACTIONS,
    MAX_TITLE_CHARS,
    RELATIONS,
    MemoryPart,
    MemoryUpdate,
    clamp01,
)
from .text_utils import similarity, summarize_text, truncate

NODE_INDEX_LIMIT = 200
MAX_DETAIL_REQUESTS = 8
MAX_DETAIL_CONTENT = 4000
MAX_EDGES = 10
MAX_DETAIL_ROUNDS = 2

MANAGER_FIRST_SYSTEM = """你是记忆库管理 agent。你负责维护长期记忆图，不负责
压缩原始文本。输入包含本次 digest 的 parts，以及已有记忆节点的简略索引
node_index。node_index 只有 id/type/title/summary/importance/updated_at，
没有完整 content；不要假装看过完整内容。

请为每个 part 决定如何更新记忆图。只输出 JSON，不要解释或 Markdown。

JSON 格式：
{
  "decisions": [
    {
      "part_index": 0,
      "action": "create | merge | link | ignore | supersede",
      "target_node_id": null,
      "relation": "related | part_of | causes | same_as",
      "title": null,
      "summary": null,
      "content": null,
      "importance": 0.5,
      "note": ""
    }
  ],
  "detail_requests": [
    {"node_id": 12, "for_part_index": 0, "reason": "需要确认具体条件"}
  ]
}

动作含义：
- create：新建节点；如果与某个旧节点相关，填 target_node_id 和 relation。
- merge：与 target_node_id 是同一事实，合并细节；content 给合并后的完整内容，
  summary 给新的简略摘要。
- link：相关但不是同一件事，只建立“当天/文档”到 target_node_id 的边。
- supersede：与 target_node_id 矛盾（时间、数字、条件变了），新建节点并把旧节点标为已更新。
- ignore：闲聊、重复或无信息量。

规则：
- 只在简略信息不足时请求详情；最多 8 个，且 node_id 必须来自 node_index。
- 有 detail_requests 的 part 可以先给临时 decision，最终轮会再确认。
- 每个 part 最终都要有一条 decision；不要输出 day 摘要。
- 保留 [人物1]、[手机1] 等脱敏占位符；不要编造节点里没有的事实。
"""

MANAGER_FINAL_SYSTEM = """你是记忆库管理 agent 的最终决策轮。输入包含 parts、
node_index、node_details（完整 content 和边）以及上一轮的临时 decisions。
node_details 是权威信息。只输出 JSON decisions，不要再返回 detail_requests。

JSON 格式与第一轮相同：{"decisions":[...]}。每个 part 必须有一条 decision。
动作语义：create 新建；merge 合并到 target 并给出 content/summary；
link 只建边；supersede 标旧建新；ignore 丢弃。保留脱敏占位符，不要编造。
"""


@dataclass(frozen=True)
class NodeBrief:
    id: int
    type: str
    title: str
    summary: str
    importance: float
    updated_at: str


@dataclass(frozen=True)
class NodeDetail:
    id: int
    type: str
    title: str
    summary: str
    content: str
    importance: float
    updated_at: str
    edges: tuple[dict, ...] = ()


@dataclass(frozen=True)
class ManagerResult:
    updates: tuple[MemoryUpdate, ...]
    detail_rounds: int
    requested_node_ids: tuple[int, ...]
    warnings: tuple[str, ...] = ()


def _brief_from_row(row) -> NodeBrief:
    summary = (row["summary"] or "").strip()
    if not summary:
        summary = summarize_text(row["content"], 160)
    return NodeBrief(
        id=int(row["id"]),
        type=row["type"],
        title=row["title"],
        summary=summary,
        importance=float(row["importance"]),
        updated_at=row["updated_at"],
    )


def build_node_index(
    conn: sqlite3.Connection,
    parts: list[MemoryPart] | tuple[MemoryPart, ...],
    *,
    limit: int = NODE_INDEX_LIMIT,
    query_text: str | None = None,
) -> list[NodeBrief]:
    """只返回 active、非 day 节点的简略信息；超过上限时本地排序取前 N。"""
    if limit <= 0:
        return []
    rows = conn.execute(
        "SELECT id, type, title, summary, content, importance, updated_at "
        "FROM node WHERE status = 'active' AND type != 'day'"
    ).fetchall()
    briefs = [_brief_from_row(row) for row in rows]
    if len(briefs) <= limit:
        return sorted(briefs, key=lambda item: item.id)

    query = (
        query_text
        if query_text is not None
        else " ".join(f"{part.title} {part.summary}" for part in parts)
    )
    scored = sorted(
        briefs,
        key=lambda item: (
            similarity(query, f"{item.title} {item.summary}"),
            item.updated_at,
            item.id,
        ),
        reverse=True,
    )
    return scored[:limit]


def _edges(conn: sqlite3.Connection, node_id: int) -> tuple[dict, ...]:
    rows = conn.execute(
        """
        SELECT e.src, e.dst, e.relation, e.weight,
               n.id AS other_id, n.title AS other_title, n.type AS other_type
        FROM edge e
        JOIN node n
          ON n.id = CASE WHEN e.src = ? THEN e.dst ELSE e.src END
        WHERE e.src = ? OR e.dst = ?
        LIMIT ?
        """,
        (node_id, node_id, node_id, MAX_EDGES),
    ).fetchall()
    result = []
    for row in rows:
        direction = "out" if int(row["src"]) == node_id else "in"
        result.append(
            {
                "direction": direction,
                "other_id": int(row["other_id"]),
                "other_title": row["other_title"],
                "other_type": row["other_type"],
                "relation": row["relation"],
                "weight": float(row["weight"]),
            }
        )
    return tuple(result)


def load_node_details(
    conn: sqlite3.Connection,
    node_ids: list[int] | tuple[int, ...],
    *,
    allowed_ids: set[int] | None = None,
) -> dict[int, NodeDetail]:
    """读取被请求节点的完整 content 和有限条边。"""
    details: dict[int, NodeDetail] = {}
    for node_id in list(node_ids)[:MAX_DETAIL_REQUESTS]:
        try:
            node_id = int(node_id)
        except (TypeError, ValueError):
            continue
        if allowed_ids is not None and node_id not in allowed_ids:
            continue
        row = conn.execute(
            "SELECT id, type, title, summary, content, importance, updated_at "
            "FROM node WHERE id = ?",
            (node_id,),
        ).fetchone()
        if row is None:
            continue
        details[node_id] = NodeDetail(
            id=int(row["id"]),
            type=row["type"],
            title=row["title"],
            summary=row["summary"],
            content=truncate(row["content"], MAX_DETAIL_CONTENT),
            importance=float(row["importance"]),
            updated_at=row["updated_at"],
            edges=_edges(conn, node_id),
        )
    return details


def _part_payload(part: MemoryPart) -> dict:
    return {
        "part_index": part.index,
        "type": part.type,
        "title": part.title,
        "summary": part.summary,
        "content": part.content,
        "importance": part.importance,
        "source_segment_ids": list(part.segment_ids),
    }


def _decision_payload(update: MemoryUpdate) -> dict:
    return {
        "part_index": update.part_index,
        "action": update.action,
        "target_node_id": update.target_node_id,
        "relation": update.relation,
        "title": update.title,
        "summary": update.summary,
        "content": update.content,
        "importance": update.importance,
        "note": update.note,
    }


def _parse_decisions(
    data,
    *,
    part_count: int,
    allowed_targets: set[int],
    warnings: list[str],
) -> dict[int, MemoryUpdate]:
    if not isinstance(data, dict):
        raise ValueError("记忆管理结果不是 JSON 对象")
    raw = data.get("decisions")
    if not isinstance(raw, list):
        warnings.append("记忆管理结果缺少 decisions 数组")
        return {}

    decisions: dict[int, MemoryUpdate] = {}
    for item in raw:
        if not isinstance(item, dict):
            continue
        try:
            part_index = int(
                item.get("part_index", item.get("candidate_index"))
            )
        except (TypeError, ValueError):
            continue
        if part_index < 0 or part_index >= part_count:
            continue
        action = str(item.get("action") or "ignore").lower().strip()
        if action not in ACTIONS:
            action = "ignore"
        target = item.get("target_node_id")
        try:
            target_id = int(target) if target is not None else None
        except (TypeError, ValueError):
            target_id = None
        if target_id is not None and target_id not in allowed_targets:
            warnings.append(
                f"part {part_index} 的 target_node_id {target_id} 不在索引中，已忽略"
            )
            target_id = None
        relation = str(item.get("relation") or "related").lower().strip()
        if relation not in RELATIONS:
            relation = "related"

        def clean(value, limit=None):
            if value is None:
                return None
            text = str(value).strip()
            if not text:
                return None
            return truncate(text, limit) if limit else text

        importance = item.get("importance")
        decisions[part_index] = MemoryUpdate(
            part_index=part_index,
            action=action,
            target_node_id=target_id,
            relation=relation,
            title=clean(item.get("title"), MAX_TITLE_CHARS),
            summary=clean(item.get("summary"), MAX_PART_SUMMARY),
            content=clean(item.get("content"), MAX_PART_CONTENT),
            importance=(
                clamp01(importance) if importance is not None else None
            ),
            note=clean(item.get("note")) or "",
        )
    return decisions


def _parse_detail_requests(
    data, *, allowed_ids: set[int], warnings: list[str]
) -> list[int]:
    if not isinstance(data, dict):
        return []
    raw = data.get("detail_requests")
    if not isinstance(raw, list):
        return []
    requested: list[int] = []
    for item in raw:
        if isinstance(item, dict):
            value = item.get("node_id")
        else:
            value = item
        try:
            node_id = int(value)
        except (TypeError, ValueError):
            continue
        if node_id not in allowed_ids:
            warnings.append(f"详情请求 {node_id} 不在索引中，已忽略")
            continue
        if node_id not in requested:
            requested.append(node_id)
    if len(requested) > MAX_DETAIL_REQUESTS:
        warnings.append(
            f"详情请求超过 {MAX_DETAIL_REQUESTS} 个，已截断"
        )
        requested = requested[:MAX_DETAIL_REQUESTS]
    return requested


def plan_updates(
    conn: sqlite3.Connection,
    llm,
    parts: list[MemoryPart] | tuple[MemoryPart, ...],
    *,
    context: dict,
    max_detail_rounds: int = 1,
) -> ManagerResult:
    """两阶段管理：简略索引 -> 按需详情 -> 最终 decisions。"""
    parts = list(parts)
    if not parts:
        return ManagerResult(
            updates=(), detail_rounds=0, requested_node_ids=()
        )
    index = build_node_index(conn, parts)
    index_ids = {brief.id for brief in index}
    warnings: list[str] = []
    base_payload = {
        "context": context,
        "parts": [_part_payload(part) for part in parts],
        "node_index": [asdict(brief) for brief in index],
    }

    data = llm.complete_json(
        MANAGER_FIRST_SYSTEM,
        json.dumps(
            {
                **base_payload,
                "detail_round": 0,
                "max_detail_rounds": max_detail_rounds,
            },
            ensure_ascii=False,
            indent=2,
        ),
        max_tokens=AGENT_MAX_TOKENS,
        thinking=DISABLE_THINKING,
    )
    decisions = _parse_decisions(
        data,
        part_count=len(parts),
        allowed_targets=index_ids,
        warnings=warnings,
    )
    requested = _parse_detail_requests(
        data, allowed_ids=index_ids, warnings=warnings
    )

    max_rounds = max(0, min(int(max_detail_rounds), MAX_DETAIL_ROUNDS))
    details: dict[int, NodeDetail] = {}
    rounds = 0
    while requested and rounds < max_rounds:
        new_ids = [node_id for node_id in requested if node_id not in details]
        if not new_ids:
            break
        details.update(
            load_node_details(conn, new_ids, allowed_ids=index_ids)
        )
        rounds += 1
        data = llm.complete_json(
            MANAGER_FINAL_SYSTEM,
            json.dumps(
                {
                    **base_payload,
                    "node_details": {
                        str(node_id): asdict(detail)
                        for node_id, detail in details.items()
                    },
                    "previous_decisions": [
                        _decision_payload(update)
                        for update in decisions.values()
                    ],
                    "detail_round": rounds,
                    "max_detail_rounds": max_detail_rounds,
                    "final": True,
                },
                ensure_ascii=False,
                indent=2,
            ),
            max_tokens=AGENT_MAX_TOKENS,
            thinking=DISABLE_THINKING,
        )
        final_decisions = _parse_decisions(
            data,
            part_count=len(parts),
            allowed_targets=index_ids | set(details),
            warnings=warnings,
        )
        if final_decisions:
            # 最终轮可以只给出部分 part 的决定；其余沿用上一轮。
            decisions = {**decisions, **final_decisions}
        elif decisions:
            warnings.append("最终轮没有 decisions，沿用上一轮决定")
        requested = _parse_detail_requests(
            data, allowed_ids=index_ids, warnings=warnings
        )
        if requested and rounds >= max_rounds:
            warnings.append("已达到详情轮数上限，忽略剩余 detail_requests")
            requested = []

    if not decisions:
        raise ValueError("记忆管理 agent 没有返回有效 decisions")

    final_updates: list[MemoryUpdate] = []
    for part in parts:
        update = decisions.get(part.index)
        if update is None:
            warnings.append(
                f"part {part.index} 没有 decision，已按 ignore 处理"
            )
            update = MemoryUpdate(part_index=part.index, action="ignore")
        final_updates.append(update)

    return ManagerResult(
        updates=tuple(final_updates),
        detail_rounds=rounds,
        requested_node_ids=tuple(sorted(details)),
        warnings=tuple(warnings),
    )
