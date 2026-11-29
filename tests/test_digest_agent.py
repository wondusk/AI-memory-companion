from backend import digest_agent as digest_module
from backend.digest_agent import (
    DIGEST_MERGE_SYSTEM,
    DIGEST_SYSTEM,
    digest_day,
)


class DigestLLM:
    def __init__(self, single=None, merged=None):
        self.single = single
        self.merged = merged
        self.calls = []

    def complete(self, *args, **kwargs):
        raise AssertionError("不应调用 complete")

    def complete_json(self, system, user, **kwargs):
        self.calls.append((system, user, kwargs))
        if system == DIGEST_SYSTEM:
            return self.single
        if system == DIGEST_MERGE_SYSTEM:
            return self.merged
        raise AssertionError(f"未预期的 system: {system[:30]}")


def segment(segment_id, text, ts="2026-11-18T20:00:00"):
    return {
        "id": segment_id,
        "ts_start": ts,
        "text_masked": text,
    }


def test_digest_day_single_batch_filters_invalid_parts():
    llm = DigestLLM(
        single={
            "summary": "今天学了极限",
            "topics": ["高数"],
            "parts": [
                {
                    "type": "concept",
                    "title": "洛必达法则",
                    "summary": "求极限的方法",
                    "content": "适用于 0/0 型",
                    "importance": 0.8,
                    "source_segment_ids": [1, 999],
                },
                {
                    "type": "unknown",
                    "title": "坏类型",
                    "content": "应被丢弃",
                },
                {
                    "type": "fact",
                    "title": "",
                    "content": "空标题应被丢弃",
                },
            ],
        }
    )

    result = digest_day(
        llm, [segment(1, "今天学了洛必达法则")], date_str="2026-11-18"
    )

    assert result.summary == "今天学了极限"
    assert result.topics == ("高数",)
    assert len(result.parts) == 1
    part = result.parts[0]
    assert part.title == "洛必达法则"
    assert part.segment_ids == (1,)
    assert llm.calls[0][2]["max_tokens"] == 32768
    assert llm.calls[0][2]["thinking"] == {"type": "disabled"}


def test_digest_day_batches_then_merges(monkeypatch):
    monkeypatch.setattr(digest_module, "DIGEST_BATCH_CHARS", 8)
    llm = DigestLLM(
        single={
            "summary": "批次摘要",
            "topics": ["主题"],
            "parts": [
                {
                    "type": "fact",
                    "title": "批次事实",
                    "summary": "简短摘要",
                    "content": "批次内容",
                    "importance": 0.6,
                    "source_segment_ids": [1],
                }
            ],
        },
        merged={
            "summary": "合并摘要",
            "topics": ["主题"],
            "parts": [
                {
                    "type": "fact",
                    "title": "合并事实",
                    "summary": "合并摘要",
                    "content": "合并内容",
                    "importance": 0.7,
                    "source_segment_ids": [1, 2],
                }
            ],
        },
    )

    result = digest_day(
        llm,
        [segment(1, "第一段内容"), segment(2, "第二段内容")],
        date_str="2026-11-18",
    )

    assert result.batch_count == 2
    assert result.summary == "合并摘要"
    assert len(result.parts) == 1
    assert result.parts[0].segment_ids == (1, 2)
    assert [call[0] for call in llm.calls] == [
        DIGEST_SYSTEM,
        DIGEST_SYSTEM,
        DIGEST_MERGE_SYSTEM,
    ]


def test_digest_day_empty_segments():
    result = digest_day(None, [], date_str="2026-11-18")

    assert result.batch_count == 0
    assert result.parts == ()


def test_digest_day_rejects_missing_parts():
    llm = DigestLLM(single={"summary": "没有 parts"})

    try:
        digest_day(
            llm,
            [segment(1, "今天学了洛必达法则")],
            date_str="2026-11-18",
        )
    except ValueError as exc:
        assert "parts" in str(exc)
    else:
        raise AssertionError("缺少 parts 时应抛错")


def test_parse_parts_rejects_all_invalid_parts():
    from backend.agent_common import parse_parts

    try:
        parse_parts(
            {
                "parts": [
                    {"type": "unknown", "title": "x", "content": "y"},
                ]
            },
            allowed_segment_ids={1},
            max_parts=16,
            warnings=[],
        )
    except ValueError as exc:
        assert "有效" in str(exc)
    else:
        raise AssertionError("全部无效时应抛错")
