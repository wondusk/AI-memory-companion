"""每日摘要 subagent：把当天脱敏片段压缩成若干 MemoryPart。

它不接触记忆库，也不写图；输出交给 memory_manager 决策。
"""
from __future__ import annotations

import json
from dataclasses import dataclass

from .agent_common import (
    AGENT_MAX_TOKENS,
    DISABLE_THINKING,
    group_by_chars,
    parse_parts,
    parse_topics,
)
from .memory_apply import MemoryPart

DIGEST_BATCH_CHARS = 20000
MAX_DAY_PARTS = 16

DIGEST_SYSTEM = """你是每日记忆压缩 subagent。输入是用户当天脱敏后的片段，
按时间排列。请把它们压缩成少量、独立、可长期复习的记忆部分（parts）。
你不管理记忆库，只负责压缩和提炼。只输出 JSON，不要解释或 Markdown。

JSON 格式：
{
  "summary": "当天一句话摘要",
  "topics": ["主题1", "主题2"],
  "parts": [
    {
      "type": "fact | event | person | concept | todo",
      "title": "不超过 20 字",
      "summary": "不超过 160 字，供记忆索引快速浏览",
      "content": "完整、独立可读，不超过 600 字",
      "importance": 0.0,
      "source_segment_ids": [101, 102]
    }
  ]
}

规则：
- 合并同一主题、同一件事的多个片段，不要一个片段产出一个 part。
- 丢掉闲聊、重复、无信息量的内容；没有值得记住的内容时 parts 为空数组。
- content 要包含具体细节：谁、何时、何地、数字、步骤、条件、原因或结果。
- importance 取 0 到 1；日常琐事低于 0.3。
- type 只能是 fact/event/person/concept/todo 之一。
- source_segment_ids 只能来自输入的 segment_id。
- parts 最多 16 个；宁可合并，也不要一段一个。
- [人物1]、[手机1] 等脱敏占位符必须原样保留。
"""

DIGEST_MERGE_SYSTEM = """你是每日记忆压缩 subagent 的合并步骤。输入是同一
天多批片段的摘要和 parts。请合并成最终 digest：去重、合并同一主题，
保留具体细节和来源 segment_id。只输出 JSON，格式与输入摘要一致：
{"summary":"...","topics":[...],"parts":[...]}。
parts 最多 16 个；不要编造输入中没有的事实；保留占位符。
"""


@dataclass(frozen=True)
class DayDigest:
    date: str
    summary: str
    topics: tuple[str, ...]
    parts: tuple[MemoryPart, ...]
    batch_count: int = 1
    warnings: tuple[str, ...] = ()


def _segment_payload(row) -> dict:
    if isinstance(row, dict):
        return {
            "segment_id": int(row.get("segment_id") or row.get("id")),
            "ts": str(row.get("ts") or row.get("ts_start") or ""),
            "text": str(row.get("text") or row.get("text_masked") or ""),
        }
    return {
        "segment_id": int(row["id"]),
        "ts": row["ts_start"],
        "text": row["text_masked"],
    }


def _parse_digest(
    data,
    *,
    allowed_ids: set[int],
    warnings: list[str],
    max_parts: int = MAX_DAY_PARTS,
) -> tuple[str, tuple[str, ...], list[MemoryPart]]:
    if not isinstance(data, dict):
        raise ValueError("每日摘要结果不是 JSON 对象")
    summary = str(data.get("summary") or "").strip()
    topics = parse_topics(data, warnings)
    parts = parse_parts(
        data,
        allowed_segment_ids=allowed_ids,
        max_parts=max_parts,
        warnings=warnings,
    )
    return summary, topics, parts


def digest_day(llm, segments, *, date_str: str) -> DayDigest:
    """把当天片段分批压缩；多批时再合并一次。"""
    payloads = [_segment_payload(row) for row in segments]
    if not payloads:
        return DayDigest(
            date=date_str, summary="", topics=(), parts=(), batch_count=0
        )

    allowed_ids = {item["segment_id"] for item in payloads}
    batches = group_by_chars(
        payloads, DIGEST_BATCH_CHARS, text_of=lambda item: item["text"]
    )
    warnings: list[str] = []
    batch_results: list[dict] = []
    for batch in batches:
        body = json.dumps(
            {"date": date_str, "segments": batch},
            ensure_ascii=False,
            indent=2,
        )
        data = llm.complete_json(
            DIGEST_SYSTEM,
            body,
            max_tokens=AGENT_MAX_TOKENS,
            thinking=DISABLE_THINKING,
        )
        summary, topics, parts = _parse_digest(
            data,
            allowed_ids={item["segment_id"] for item in batch},
            warnings=warnings,
        )
        batch_results.append(
            {
                "summary": summary,
                "topics": list(topics),
                "parts": [
                    {
                        "type": part.type,
                        "title": part.title,
                        "summary": part.summary,
                        "content": part.content,
                        "importance": part.importance,
                        "source_segment_ids": list(part.segment_ids),
                    }
                    for part in parts
                ],
            }
        )

    if len(batch_results) == 1:
        result = batch_results[0]
        parts = parse_parts(
            result,
            allowed_segment_ids=allowed_ids,
            max_parts=MAX_DAY_PARTS,
            warnings=warnings,
        )
        return DayDigest(
            date=date_str,
            summary=result["summary"],
            topics=tuple(result["topics"]),
            parts=tuple(parts),
            batch_count=1,
            warnings=tuple(warnings),
        )

    merged = llm.complete_json(
        DIGEST_MERGE_SYSTEM,
        json.dumps(
            {"date": date_str, "batches": batch_results},
            ensure_ascii=False,
            indent=2,
        ),
        max_tokens=AGENT_MAX_TOKENS,
        thinking=DISABLE_THINKING,
    )
    summary, topics, parts = _parse_digest(
        merged, allowed_ids=allowed_ids, warnings=warnings
    )
    if not summary:
        summary = "；".join(
            item["summary"] for item in batch_results if item["summary"]
        )
    return DayDigest(
        date=date_str,
        summary=summary,
        topics=topics,
        parts=tuple(parts),
        batch_count=len(batch_results),
        warnings=tuple(warnings),
    )
