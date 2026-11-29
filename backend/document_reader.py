"""文档阅读 agent：一份 PDF/DOCX/TXT 由一个逻辑 agent 读完。

小文档一次调用；大文档先分段阅读，再综合成整份文档的 digest。分段
步骤不写图，也不做记忆库决策，仍属于同一个文档阅读任务。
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
from .text_utils import truncate

DOC_SINGLE_PASS_CHARS = 24000
DOC_SECTION_CHARS = 20000
MAX_DOC_PARTS = 64
MAX_OVERVIEW_CHARS = 400
MAX_TITLE_CHARS = 100

DOC_SINGLE_SYSTEM = """你是文档阅读 agent。输入是一份文档的已脱敏文本，
可能带有 [[p.1-5]] 之类的页码/段落标签。请把整份文档读成一个整体，
提炼出值得长期记忆的 parts。只输出 JSON，不要解释或 Markdown。

JSON 格式：
{
  "title": "文档标题，不超过 100 字",
  "overview": "2-5 句总览，不超过 400 字",
  "topics": ["主题1", "主题2"],
  "parts": [
    {
      "type": "fact | event | person | concept | todo",
      "title": "不超过 20 字",
      "summary": "不超过 160 字，供记忆索引快速浏览",
      "content": "完整、独立可读，不超过 600 字",
      "importance": 0.0,
      "source_segment_ids": [201]
    }
  ]
}

规则：
- 按知识主题组织，不要按页或按章节复制摘要。
- 合并重复、重叠的内容；忽略页眉页脚、页码、参考文献和封面套话。
- content 必须自足：读者不看原文档也能理解；保留公式、数字、条件、步骤和例子。
- 不要编造文档中没有的内容；不确定时宁可不写。
- source_segment_ids 只能来自输入；type 只能是五种之一；保留脱敏占位符。
- parts 最多 64 个。
"""

DOC_SECTION_SYSTEM = """你是文档阅读 agent 的分段阅读步骤。只阅读输入的这一段，
提炼这段里值得长期记忆的 parts；不要写整份文档的总览。只输出 JSON。

JSON 格式：
{
  "section_title": "这一段的小标题",
  "section_summary": "这一段的一句话摘要",
  "topics": ["主题"],
  "parts": [
    {
      "type": "fact | event | person | concept | todo",
      "title": "不超过 20 字",
      "summary": "不超过 160 字",
      "content": "完整、独立可读，不超过 600 字",
      "importance": 0.0,
      "source_segment_ids": [201]
    }
  ]
}

规则：只写这一段的内容；合并重复；保留公式、数字、条件、步骤；不编造；
source_segment_ids 只能来自这一段；每段最多 10 个 parts；保留占位符。
"""

DOC_SYNTHESIS_SYSTEM = """你是文档阅读 agent 的综合步骤。输入是同一份文档
各分段的阅读结果。请合并成整份文档的最终 digest：去重、合并同一主题，
保留页码/来源信息，不要编造。只输出 JSON：
{"title":"...","overview":"...","topics":[...],"parts":[...]}。
parts 的格式与分段结果一致，最多 64 个；overview 不超过 400 字。
"""


@dataclass(frozen=True)
class DocumentSection:
    index: int
    label: str
    text: str
    segment_ids: tuple[int, ...]


@dataclass(frozen=True)
class DocumentDigest:
    title: str
    overview: str
    topics: tuple[str, ...]
    parts: tuple[MemoryPart, ...]
    hierarchical: bool
    section_count: int
    warnings: tuple[str, ...] = ()


def _section_payload(section: DocumentSection) -> dict:
    return {
        "label": section.label,
        "text": section.text,
        "segment_ids": list(section.segment_ids),
    }


def _parse_document_digest(
    data,
    *,
    fallback_title: str,
    allowed_ids: set[int],
    warnings: list[str],
) -> tuple[str, str, tuple[str, ...], list[MemoryPart]]:
    if not isinstance(data, dict):
        raise ValueError("文档阅读结果不是 JSON 对象")
    title = truncate(
        str(data.get("title") or "").strip() or fallback_title,
        MAX_TITLE_CHARS,
    )
    overview = truncate(
        str(data.get("overview") or "").strip(),
        MAX_OVERVIEW_CHARS,
    )
    topics = parse_topics(data, warnings)
    parts = parse_parts(
        data,
        allowed_segment_ids=allowed_ids,
        max_parts=MAX_DOC_PARTS,
        warnings=warnings,
    )
    if not overview and parts:
        overview = parts[0].summary
    return title, overview, topics, parts


def _section_result(data, *, fallback_title: str, allowed_ids: set[int],
                    warnings: list[str]) -> dict:
    if not isinstance(data, dict):
        raise ValueError("文档分段阅读结果不是 JSON 对象")
    section_title = truncate(
        str(data.get("section_title") or "").strip() or fallback_title,
        MAX_TITLE_CHARS,
    )
    section_summary = str(data.get("section_summary") or "").strip()
    topics = parse_topics(data, warnings)
    parts = parse_parts(
        data,
        allowed_segment_ids=allowed_ids,
        max_parts=10,
        warnings=warnings,
    )
    return {
        "section_title": section_title,
        "section_summary": section_summary,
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


def read_document(
    llm, sections, *, title: str
) -> DocumentDigest:
    """读取整份文档；超过预算时分段阅读再综合。"""
    sections = list(sections)
    if not sections:
        raise ValueError("文档没有可读文本")
    total_chars = sum(len(section.text) for section in sections)
    allowed_ids = {
        int(segment_id)
        for section in sections
        for segment_id in section.segment_ids
    }
    warnings: list[str] = []

    if total_chars <= DOC_SINGLE_PASS_CHARS:
        data = llm.complete_json(
            DOC_SINGLE_SYSTEM,
            json.dumps(
                {
                    "title": title,
                    "sections": [
                        _section_payload(section) for section in sections
                    ],
                },
                ensure_ascii=False,
                indent=2,
            ),
            max_tokens=AGENT_MAX_TOKENS,
            thinking=DISABLE_THINKING,
        )
        parsed_title, overview, topics, parts = _parse_document_digest(
            data,
            fallback_title=title,
            allowed_ids=allowed_ids,
            warnings=warnings,
        )
        return DocumentDigest(
            title=parsed_title,
            overview=overview,
            topics=topics,
            parts=tuple(parts),
            hierarchical=False,
            section_count=len(sections),
            warnings=tuple(warnings),
        )

    groups = group_by_chars(
        sections, DOC_SECTION_CHARS, text_of=lambda section: section.text
    )
    section_results: list[dict] = []
    for group in groups:
        group_ids = {
            int(segment_id)
            for section in group
            for segment_id in section.segment_ids
        }
        fallback_title = group[0].label or title
        data = llm.complete_json(
            DOC_SECTION_SYSTEM,
            json.dumps(
                {
                    "title": title,
                    "sections": [
                        _section_payload(section) for section in group
                    ],
                },
                ensure_ascii=False,
                indent=2,
            ),
            max_tokens=AGENT_MAX_TOKENS,
            thinking=DISABLE_THINKING,
        )
        section_results.append(
            _section_result(
                data,
                fallback_title=fallback_title,
                allowed_ids=group_ids,
                warnings=warnings,
            )
        )

    merged = llm.complete_json(
        DOC_SYNTHESIS_SYSTEM,
        json.dumps(
            {"title": title, "sections": section_results},
            ensure_ascii=False,
            indent=2,
        ),
        max_tokens=AGENT_MAX_TOKENS,
        thinking=DISABLE_THINKING,
    )
    parsed_title, overview, topics, parts = _parse_document_digest(
        merged,
        fallback_title=title,
        allowed_ids=allowed_ids,
        warnings=warnings,
    )
    if not overview:
        overview = "；".join(
            item["section_summary"]
            for item in section_results
            if item["section_summary"]
        )
    return DocumentDigest(
        title=parsed_title,
        overview=overview,
        topics=topics,
        parts=tuple(parts),
        hierarchical=True,
        section_count=len(sections),
        warnings=tuple(warnings),
    )
