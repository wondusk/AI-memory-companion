from backend.text_utils import (
    normalize_space,
    similarity,
    split_text,
    summarize_text,
    truncate,
)


def test_normalize_space_and_truncate():
    assert normalize_space("  a\n\tb  ") == "a b"
    assert truncate("abcdef", 4) == "abc…"
    assert truncate("abc", 4) == "abc"
    assert summarize_text("第一段。\n\n第二段。", 4) == "第一段…"


def test_similarity_is_bigram_jaccard():
    assert similarity("洛必达法则", "洛必达法则") == 1.0
    assert similarity("洛必达法则", "洛必达") > 0
    assert similarity("", "任意") == 0.0


def test_split_text_respects_limit_and_preserves_content():
    text = "第一段。" * 30 + "\n\n" + "第二段。" * 20
    chunks = split_text(text, max_chars=60)

    assert len(chunks) > 1
    assert all(0 < len(chunk) <= 60 for chunk in chunks)
    assert "第一段" in chunks[0]
