import json

from backend.llm import LLMError
from backend.memory_chat import CHAT_SYSTEM, MemoryChatAgent


class ChatFakeLLM:
    def __init__(self, responses):
        self.responses = list(responses)
        self.calls = []

    def complete(self, *args, **kwargs):
        raise AssertionError("不应调用 complete")

    def complete_json(self, system, user, **kwargs):
        self.calls.append((system, user, kwargs))
        response = self.responses.pop(0)
        if isinstance(response, Exception):
            raise response
        return response


def add_node(conn, *, title="洛必达法则", summary="求极限的方法",
             content="当极限是 0/0 型时，对分子分母分别求导。"):
    cur = conn.execute(
        """
        INSERT INTO node(
            type, title, content, summary, importance, status,
            source_segment_ids, created_at, updated_at,
            step, interval_days, due_at, reps, lapses
        ) VALUES ('concept', ?, ?, ?, 0.8, 'active', '[]',
                  '2026-11-01T00:00:00', '2026-11-01T00:00:00',
                  0, 1, '2026-11-20', 0, 0)
        """,
        (title, content, summary),
    )
    conn.commit()
    return int(cur.lastrowid)


def test_chat_answers_directly_with_citation(conn):
    node_id = add_node(conn)
    llm = ChatFakeLLM(
        [{"tool": "answer", "answer": "你记过洛必达法则。",
          "citations": [node_id]}]
    )

    result = MemoryChatAgent(conn, llm).ask("我学过什么求极限的方法？")

    assert result.answer == "你记过洛必达法则。"
    assert result.citations == [{"id": node_id, "title": "洛必达法则"}]
    assert result.rounds == 1
    assert result.mode == "thinking"
    assert len(result.history) == 2
    first_user = llm.calls[0][1]
    assert "求极限的方法" in first_user
    assert "当极限是 0/0 型时" not in first_user


def test_chat_searches_then_reads_detail_then_answers(conn):
    node_id = add_node(conn)
    llm = ChatFakeLLM(
        [
            {"tool": "search_nodes", "args": {"query": "洛必达", "limit": 5}},
            {"tool": "get_node", "args": {"node_id": node_id}},
            {"tool": "answer", "answer": "适用条件是 0/0 型。",
             "citations": [node_id]},
        ]
    )

    result = MemoryChatAgent(conn, llm).ask("洛必达法则适用条件？")

    assert [call[0] for call in llm.calls] == [CHAT_SYSTEM] * 3
    assert result.tool_calls == ["search_nodes", "get_node"]
    assert "当极限是 0/0 型时" in llm.calls[2][1]
    assert result.citations[0]["id"] == node_id


def test_chat_falls_back_to_fast_mode_when_thinking_fails(conn):
    node_id = add_node(conn)
    calls = {"n": 0}

    class FallbackLLM(ChatFakeLLM):
        def complete_json(self, system, user, **kwargs):
            self.calls.append((system, user, kwargs))
            if kwargs.get("thinking") == {"type": "enabled"}:
                raise LLMError("云端 LLM 返回了空内容")
            return {
                "tool": "answer",
                "answer": "快速模式回答",
                "citations": [node_id],
            }

    result = MemoryChatAgent(conn, FallbackLLM([])).ask("测试")

    assert result.mode == "fast"
    assert "空内容" in result.fallback_error
    assert result.answer == "快速模式回答"


def test_chat_filters_invalid_citations(conn):
    node_id = add_node(conn)
    llm = ChatFakeLLM(
        [{"tool": "answer", "answer": "回答", "citations": [node_id, 99999]}]
    )

    result = MemoryChatAgent(conn, llm).ask("测试")

    assert result.citations == [{"id": node_id, "title": "洛必达法则"}]
