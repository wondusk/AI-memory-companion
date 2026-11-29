import pytest

from backend import document_reader as reader_module
from backend.document_reader import (
    DOC_SECTION_SYSTEM,
    DOC_SINGLE_SYSTEM,
    DOC_SYNTHESIS_SYSTEM,
    DocumentSection,
    read_document,
)


class ReaderLLM:
    def __init__(self, single=None, section=None, synthesis=None):
        self.single = single
        self.section = section
        self.synthesis = synthesis
        self.calls = []

    def complete(self, *args, **kwargs):
        raise AssertionError("不应调用 complete")

    def complete_json(self, system, user, **kwargs):
        self.calls.append((system, user, kwargs))
        if system == DOC_SINGLE_SYSTEM:
            return self.single
        if system == DOC_SECTION_SYSTEM:
            return self.section
        if system == DOC_SYNTHESIS_SYSTEM:
            return self.synthesis
        raise AssertionError(f"未预期的 system: {system[:30]}")


def part(title="知识点", segment_ids=None, node_type="concept"):
    return {
        "type": node_type,
        "title": title,
        "summary": "简短摘要",
        "content": "完整内容",
        "importance": 0.7,
        "source_segment_ids": segment_ids or [1],
    }


def section(index, label, text, segment_ids):
    return DocumentSection(
        index=index,
        label=label,
        text=text,
        segment_ids=tuple(segment_ids),
    )


def test_read_document_single_pass():
    llm = ReaderLLM(
        single={
            "title": "线性代数讲义",
            "overview": "讲了特征值与对角化",
            "topics": ["线性代数"],
            "parts": [part(segment_ids=[1])],
        }
    )

    result = read_document(
        llm,
        [section(0, "p.1", "特征值定义", [1])],
        title="讲义",
    )

    assert result.title == "线性代数讲义"
    assert result.overview == "讲了特征值与对角化"
    assert result.hierarchical is False
    assert result.section_count == 1
    assert len(result.parts) == 1
    assert result.parts[0].segment_ids == (1,)


def test_read_document_hierarchical(monkeypatch):
    monkeypatch.setattr(reader_module, "DOC_SINGLE_PASS_CHARS", 5)
    monkeypatch.setattr(reader_module, "DOC_SECTION_CHARS", 8)
    llm = ReaderLLM(
        section={
            "section_title": "分段标题",
            "section_summary": "分段摘要",
            "topics": ["主题"],
            "parts": [part("分段知识点", segment_ids=[2])],
        },
        synthesis={
            "title": "整份文档",
            "overview": "整份总览",
            "topics": ["主题"],
            "parts": [part("综合知识点", segment_ids=[1, 2])],
        },
    )

    result = read_document(
        llm,
        [
            section(0, "p.1", "第一段内容", [1]),
            section(1, "p.2", "第二段内容", [2]),
        ],
        title="文档",
    )

    assert result.hierarchical is True
    assert result.section_count == 2
    assert result.title == "整份文档"
    assert result.overview == "整份总览"
    assert result.parts[0].segment_ids == (1, 2)
    assert [call[0] for call in llm.calls] == [
        DOC_SECTION_SYSTEM,
        DOC_SECTION_SYSTEM,
        DOC_SYNTHESIS_SYSTEM,
    ]


def test_read_document_rejects_empty_sections():
    with pytest.raises(ValueError):
        read_document(None, [], title="空文档")
