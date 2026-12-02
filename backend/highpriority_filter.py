"""聊天信息重要性筛选：对一条消息打 0~1 分，供监听器决定是否写入记忆。

纯本地启发式打分（无 LLM、无网络），保证隐私边界：原始文本不离开本机。
打分规则可被 `chat_source` 配置调整（群名、关注人、高优先级词）。

设计：
- 基础分来自长度、内容密度（数字/链接/专用词）。
- 加分来自群名命中「重点群」、发送者命中「关注人」、文本命中「高优先级词」。
- 减分来自明显的闲聊（短招呼、表情、打卡）。
- 结果归一化到 0~1；实际是否入库由调用方按 `min_importance` 阈值决定。

用法：
    from .highpriority_filter import score_chat_message
    import json
    rules = load_chat_rules(conn)
    score = score_chat_message("新协议发布了", group="AI研究群", sender="张三", rules=rules)
"""
from __future__ import annotations

import json
import re
from dataclasses import dataclass, field
from typing import Iterable

from .text_utils import normalize_space

# 明显闲聊 / 打卡 / 表情，命中则显著降权
_LOW_VALUE_PATTERNS = (
    re.compile(r"^(收到|好的|ok|好嘞|嗯嗯?|谢谢?|感谢|赞|cool|nice|加一|\+1|顶)$", re.I),
    re.compile(r"^\d*\s*(收|打卡|签到|已读|已看)$"),
    re.compile(r"^(早上好|晚上好|中午好|晚安|早安|午安)$"),
    re.compile(r"(今日打卡|每日打卡)"),
)

# 高价值特征：出现就大幅加分
_HIGH_VALUE_PATTERNS = (
    re.compile(r"https?://\\S+", re.I),           # 链接
    re.compile(r"\\b\\d{1,3}(?:,\\d{3})+\\b"),    # 大数字
    re.compile(r"\\b\\d+(?:\\.\\d+)?\\s*(%|万|亿|元|人|天|版本|GB|TB|M|K)\\b", re.I),
    re.compile(r"(更新|升级|发布|上线|开售|降价|涨价|融资|收购|合并|裁员|召回|漏洞|修复)"),
    re.compile(r"(今天|明天|本周|下周|截止|截点|deadline|ddl)", re.I),
)

# 默认高优先级主题词，用户可覆盖
DEFAULT_PRIORITY_WORDS = (
    "AI", "人工智能", "大模型", "模型", "算法", "初创", "融资", "招聘",
    "会议", "报告", "论文", "教程", "源码", "开源", "github",
    "重要", "紧急", "注意", "提醒", "别忘了", "务必",
)

# 常见空泛词，用于算密度时扣除
_STOPWORDS = frozenset(
    "的 了 吗 吧 呢 啊 哦 嗯 是 在 有 也 就 都 和 与 而 或 及 被 把 让 对 从 到 "
    "这个 那个 这些 那些 一个 一些 什么 怎么 我们 你们 他们 大家".split()
)


def _density_factor(text: str) -> float:
    """内容密度：私有信息含量越高分越高。"""
    kept = [c for c in re.findall(r"[^\s]", text) if c not in _STOPWORDS]
    return min(1.0, len(kept) / 40)


@dataclass(frozen=True)
class ChatRules:
    """一次监听期生效的打分配置。"""
    groups: tuple[str, ...] = ()        # 群名关键词命中加分
    contacts: tuple[str, ...] = ()      # 发送者命中加分
    priority_words: tuple[str, ...] = DEFAULT_PRIORITY_WORDS
    low_value: bool = True              # 是否丢弃明显闲聊

    def to_dict(self) -> dict:
        return {
            "groups": list(self.groups),
            "contacts": list(self.contacts),
            "priority_words": list(self.priority_words),
            "low_value": self.low_value,
        }


def load_chat_rules(conn, *, enabled_only: bool = True) -> ChatRules:
    """从 chat_source 表聚合所有启用来源的配置。"""
    query = "SELECT * FROM chat_source"
    if enabled_only:
        query += " WHERE enabled = 1"
    rows = conn.execute(query).fetchall()
    groups: set[str] = set()
    contacts: set[str] = set()
    priority: set[str] = set(DEFAULT_PRIORITY_WORDS)
    for row in rows:
        if row["group_keyword"]:
            groups.add(row["group_keyword"])
        if row["contact_keyword"]:
            contacts.add(row["contact_keyword"])
        try:
            custom = json.loads(row["priority_words"] or "[]")
        except (TypeError, ValueError):
            custom = []
        for word in custom:
            if word:
                priority.add(word)
    return ChatRules(
        groups=tuple(groups),
        contacts=tuple(contacts),
        priority_words=tuple(priority),
    )


def _match_any(pattern: re.Pattern, text: str) -> bool:
    return pattern.search(text) is not None


def score_chat_message(
    text: str,
    *,
    group: str = "",
    sender: str = "",
    rules: ChatRules | None = None,
) -> float:
    """返回一条消息的 0~1 重要度分。"""
    rules = rules or ChatRules()
    text = normalize_space(text)
    low = text.lower()

    # 明显闲聊直接判低值
    if rules.low_value and any(p.search(text) for p in _LOW_VALUE_PATTERNS):
        return 0.0

    score = 0.0
    score += 0.35 * _density_factor(text)

    high_hits = sum(1 for p in _HIGH_VALUE_PATTERNS if _match_any(p, text))
    score += 0.3 * min(1.0, high_hits / 2)

    # 群名 / 发送者 / 高优先级词命中
    if group and any(g.lower() in group.lower() for g in rules.groups):
        score += 0.2
    if sender and any(c.lower() in sender.lower() for c in rules.contacts):
        score += 0.2
    if any(w.lower() in low for w in rules.priority_words):
        score += 0.15 * min(
            1.0, sum(1 for w in rules.priority_words if w.lower() in low)
        )

    # 加一点长度加成（太短的信息通常信息量少）
    if len(text) <= 2:
        score *= 0.3
    elif len(text) < 10:
        score *= 0.7

    return max(0.0, min(1.0, score))


def filter_high_value(
    messages: Iterable[dict],
    *,
    min_importance: float = 0.3,
    rules: ChatRules | None = None,
) -> list[dict]:
    """过滤出重要度 >= 阈值 的消息，并附上打分。"""
    result = []
    for item in messages:
        text = normalize_space(item.get("text", ""))
        score = score_chat_message(
            text,
            group=item.get("group", ""),
            sender=item.get("sender", ""),
            rules=rules,
        )
        if score >= min_importance:
            item["importance"] = score
            result.append(item)
    result.sort(key=lambda item: item.get("importance", 0.0), reverse=True)
    return result


def make_fingerprint(text: str, *, group: str = "", sender: str = "") -> str:
    """稳定指纹：同一消息无论 OCR 何时读到都对应同一指纹。"""
    import hashlib

    compact = re.sub(r"\\s+", "", normalize_space(text)).lower()
    raw = f"{group}|{sender}|{compact}"
    return hashlib.sha256(raw.encode("utf-8")).hexdigest()
