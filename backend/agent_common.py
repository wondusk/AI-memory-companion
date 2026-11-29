"""Agent 管线共享的 JSON 解析、上限和批次工具。"""
from __future__ import annotations

from typing import Iterable

from .memory_apply import NODE_TYPES, MemoryPart, clamp01
from .text_utils import truncate

AGENT_MAX_TOKENS = 32768
# DeepSeek 的 flash 模型会先输出大量 thinking，16384 也可能被思考或大量 parts 耗尽；结构化 agent 调用显式关闭
# thinking，并给足 32k 输出预算。
DISABLE_THINKING = {"type": "disabled"}
MAX_PART_TITLE = 60
MAX_PART_SUMMARY = 160
MAX_PART_CONTENT = 600
MAX_TOPICS = 20


def clean_text(value) -> str:
    return str(value or "").strip()


def parse_topics(data: dict, warnings: list[str]) -> tuple[str, ...]:
    raw = data.get("topics")
    if not isinstance(raw, list):
        return ()
    topics = []
    for item in raw:
        text = clean_text(item)
        if text and text not in topics:
            topics.append(truncate(text, 80))
        if len(topics) >= MAX_TOPICS:
            break
    return tuple(topics)


def parse_parts(
    data: dict,
    *,
    allowed_segment_ids: Iterable[int],
    max_parts: int,
    warnings: list[str],
) -> list[MemoryPart]:
    """把 LLM 返回的 parts 规范化；无效项丢弃，超长截断。

    缺少 `parts` 或所有项都无效时抛错，避免把格式错误误判成
    “今天没有值得记的内容”而把片段标成已处理。
    """
    allowed = {int(i) for i in allowed_segment_ids}
    raw_parts = data.get("parts")
    if not isinstance(raw_parts, list):
        raise ValueError("摘要结果缺少 parts 数组")

    parts: list[MemoryPart] = []
    for item in raw_parts:
        if not isinstance(item, dict):
            continue
        node_type = clean_text(item.get("type")).lower()
        if node_type not in NODE_TYPES:
            continue
        title = truncate(clean_text(item.get("title")), MAX_PART_TITLE)
        content = truncate(
            clean_text(item.get("content")), MAX_PART_CONTENT
        )
        if not title or not content:
            continue
        summary = truncate(
            clean_text(item.get("summary")) or content, MAX_PART_SUMMARY
        )
        raw_ids = item.get("source_segment_ids")
        segment_ids: tuple[int, ...] = ()
        if isinstance(raw_ids, list):
            cleaned = []
            for value in raw_ids:
                try:
                    segment_id = int(value)
                except (TypeError, ValueError):
                    continue
                if segment_id in allowed and segment_id not in cleaned:
                    cleaned.append(segment_id)
            segment_ids = tuple(sorted(cleaned))
        parts.append(
            MemoryPart(
                index=len(parts),
                type=node_type,
                title=title,
                summary=summary,
                content=content,
                importance=clamp01(item.get("importance", 0.5)),
                segment_ids=segment_ids,
            )
        )
        if len(parts) >= max_parts:
            if len(raw_parts) > max_parts:
                warnings.append(
                    f"parts 超过上限 {max_parts}，已截断"
                )
            break
    if raw_parts and not parts:
        raise ValueError("摘要结果没有有效的 parts")
    return parts


def group_by_chars(
    items: list, max_chars: int, *, text_of
) -> list[list]:
    """按字符预算把条目分组，保持原顺序；单条超预算时独占一组。"""
    if max_chars <= 0:
        raise ValueError("max_chars 必须大于 0")
    groups: list[list] = []
    current: list = []
    size = 0
    for item in items:
        text = text_of(item) or ""
        length = len(text)
        if current and size + length > max_chars:
            groups.append(current)
            current = []
            size = 0
        current.append(item)
        size += length
        if length > max_chars:
            groups.append(current)
            current = []
            size = 0
    if current:
        groups.append(current)
    return groups
