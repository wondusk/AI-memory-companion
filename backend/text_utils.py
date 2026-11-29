"""共享文本工具：空白规范化、截断、相似度与长文切块。

原先 `memory.py` 的 bigram 相似度和 `import_doc.py` 的 `split_text`
各有一份，这里统一，供旧整合管线、agent 管线和文档导入复用。
"""
from __future__ import annotations

import re


def normalize_space(text: str) -> str:
    """把任意空白折叠成单个空格，并去掉首尾空白。"""
    return re.sub(r"\s+", " ", text or "").strip()


def truncate(text: str, limit: int, suffix: str = "…") -> str:
    """按字符数截断；超长时保留 suffix。"""
    text = normalize_space(text)
    if limit <= 0:
        return ""
    if len(text) <= limit:
        return text
    if len(suffix) >= limit:
        return text[:limit]
    return text[: limit - len(suffix)] + suffix


def summarize_text(text: str, limit: int = 160) -> str:
    """生成节点索引用的本地摘要（不调用 LLM）。"""
    return truncate(text, limit)


def tokens(text: str) -> set[str]:
    """字符 bigram + 英文/数字词，用于本地相似度。"""
    compact = re.sub(r"\s+", "", (text or "").lower())
    grams = {compact[i : i + 2] for i in range(len(compact) - 1)}
    grams.update(re.findall(r"[a-z0-9]+", compact))
    return grams


def similarity(a: str, b: str) -> float:
    ta, tb = tokens(a), tokens(b)
    if not ta or not tb:
        return 0.0
    return len(ta & tb) / len(ta | tb)


def split_text(text: str, max_chars: int = 4000) -> list[str]:
    """按段落把长文切成不超过 max_chars 的块，尽量在句末断开。"""
    if max_chars <= 0:
        raise ValueError("max_chars 必须大于 0")
    text = text.replace("\r\n", "\n").replace("\r", "\n").strip()
    if not text:
        return []
    paragraphs = [
        part.strip()
        for part in re.split(r"\n\s*\n", text)
        if part.strip()
    ]
    chunks: list[str] = []
    current = ""

    def flush() -> None:
        nonlocal current
        if current:
            chunks.append(current)
            current = ""

    for paragraph in paragraphs:
        while len(paragraph) > max_chars:
            cut = max(
                paragraph.rfind(mark, 0, max_chars)
                for mark in "。！？.!?"
            )
            if cut < max_chars // 3:
                piece = paragraph[:max_chars].strip()
                paragraph = paragraph[max_chars:].strip()
            else:
                piece = paragraph[: cut + 1].strip()
                paragraph = paragraph[cut + 1 :].strip()
            flush()
            if piece:
                chunks.append(piece)
        if not paragraph:
            continue
        if not current:
            current = paragraph
        elif len(current) + 2 + len(paragraph) <= max_chars:
            current += "\n\n" + paragraph
        else:
            flush()
            current = paragraph
    flush()
    return chunks
