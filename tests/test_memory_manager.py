import json
from datetime import datetime

from backend.memory_apply import MemoryPart
from backend.memory_manager import (
    MANAGER_FINAL_SYSTEM,
    MANAGER_FIRST_SYSTEM,
    build_node_index,
    load_node_details,
    plan_updates,
)


class ManagerLLM:
    def __init__(self, first, final=None):
        self.first = first
        self.final = final
        self.calls = []

    def complete(self, *args, **kwargs):
        raise AssertionError("不应调用 complete")

    def complete_json(self, system, user, **kwargs):
        self.calls.append((system, user, kwargs))
        if system == MANAGER_FIRST_SYSTEM:
            return self.first
        if system == MANAGER_FINAL_SYSTEM:
            return self.final
        raise AssertionError(f"未预期的 system: {system[:30]}")


def add_node(conn, *, title="旧节点", summary="简短摘要", content="完整内容"):
    now = datetime.now().isoformat(timespec="seconds")
    cur = conn.execute(
        """
        INSERT INTO node(
            type, title, content, summary, importance, status,
            source_segment_ids, created_at, updated_at,
            step, interval_days, due_at, reps, lapses
        ) VALUES ('concept', ?, ?, ?, 0.7, 'active', '[]', ?, ?, 0, 1,
                  '2026-11-20', 0, 0)
        """,
        (title, content, summary, now, now),
    )
    conn.commit()
    return int(cur.lastrowid)


def part(title="新知识", summary="新摘要", content="新内容"):
    return MemoryPart(
        index=0,
        type="concept",
        title=title,
        summary=summary,
        content=content,
        importance=0.8,
    )


def test_first_pass_only_sees_brief_index(conn):
    full_content = "秘密完整内容" * 50
    add_node(conn, summary="求极限方法", content=full_content)
    llm = ManagerLLM(
        first={
            "decisions": [
                {"part_index": 0, "action": "create", "importance": 0.8}
            ],
            "detail_requests": [],
        }
    )

    result = plan_updates(
        conn, llm, [part()], context={"date": "2026-11-19"}
    )

    first_user = llm.calls[0][1]
    assert "求极限方法" in first_user
    assert full_content not in first_user
    assert "node_details" not in first_user
    assert result.updates[0].action == "create"
    assert result.detail_rounds == 0


def test_detail_request_then_final_uses_full_content(conn):
    full_content = "需要确认的完整节点内容"
    node_id = add_node(conn, summary="简略", content=full_content)
    llm = ManagerLLM(
        first={
            "decisions": [],
            "detail_requests": [
                {"node_id": node_id, "for_part_index": 0}
            ],
        },
        final={
            "decisions": [
                {
                    "part_index": 0,
                    "action": "merge",
                    "target_node_id": node_id,
                    "content": "合并后的内容",
                    "summary": "合并后的摘要",
                }
            ]
        },
    )

    result = plan_updates(
        conn,
        llm,
        [part()],
        context={"date": "2026-11-19"},
        max_detail_rounds=1,
    )

    assert len(llm.calls) == 2
    assert llm.calls[1][0] == MANAGER_FINAL_SYSTEM
    assert full_content in llm.calls[1][1]
    assert result.detail_rounds == 1
    assert result.requested_node_ids == (node_id,)
    assert result.updates[0].action == "merge"
    assert result.updates[0].target_node_id == node_id
    assert result.updates[0].content == "合并后的内容"


def test_missing_final_decisions_fall_back_to_first(conn):
    llm = ManagerLLM(
        first={
            "decisions": [
                {"part_index": 0, "action": "create", "title": "第一轮标题"}
            ],
            "detail_requests": [],
        },
        final={"decisions": []},
    )

    result = plan_updates(
        conn, llm, [part()], context={"date": "2026-11-19"}
    )

    assert result.updates[0].action == "create"
    assert result.updates[0].title == "第一轮标题"


def test_invalid_target_is_dropped_with_warning(conn):
    llm = ManagerLLM(
        first={
            "decisions": [
                {
                    "part_index": 0,
                    "action": "merge",
                    "target_node_id": 999,
                }
            ],
            "detail_requests": [],
        }
    )

    result = plan_updates(
        conn, llm, [part()], context={"date": "2026-11-19"}
    )

    assert result.updates[0].target_node_id is None
    assert any("不在索引中" in warning for warning in result.warnings)


def test_build_node_index_limit_and_details(conn):
    first = add_node(conn, title="线性代数", summary="特征值")
    add_node(conn, title="做饭", summary="番茄炒蛋")
    add_node(conn, title="项目", summary="记忆伙伴")

    briefs = build_node_index(conn, [part("特征值")], limit=2)

    assert len(briefs) == 2
    assert any(brief.id == first for brief in briefs)
    details = load_node_details(conn, [first, 999], allowed_ids={first})
    assert set(details) == {first}
    assert details[first].content == "完整内容"


def test_manager_without_decisions_raises(conn):
    llm = ManagerLLM(first={"decisions": [], "detail_requests": []})

    try:
        plan_updates(
            conn, llm, [part()], context={"date": "2026-11-19"}
        )
    except ValueError as exc:
        assert "decisions" in str(exc)
    else:
        raise AssertionError("没有 decisions 时应抛错")
