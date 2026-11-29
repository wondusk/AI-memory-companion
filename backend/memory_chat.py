"""MemoryCopilot：只读的记忆库对话 agent。

它先看节点的简略索引，通过 search/get/list 工具按需读取记忆，再用自然
语言回答并给出来源节点。当前是只读模式，不修改/删除记忆。

用法：
    python -m backend.memory_chat
    python -m backend.memory_chat --question "我最近学了哪些线性代数内容？"
"""
from __future__ import annotations

import argparse
import json
import re
import sqlite3
from dataclasses import asdict, dataclass
from datetime import date as Date

from .agent_common import AGENT_MAX_TOKENS, DISABLE_THINKING
from .config import configure_stdio, get_db_path, get_llm_config
from .db import connect
from .llm import DeepSeekClient, LLMError
from .memory_manager import build_node_index, load_node_details
from .text_utils import similarity, summarize_text, truncate

CHAT_MAX_TOKENS = 32768
CHAT_FALLBACK_MAX_TOKENS = 32768
CHAT_TIMEOUT = 120.0
MAX_CHAT_ROUNDS = 6
CHAT_INDEX_LIMIT = 160
MAX_HISTORY_MESSAGES = 10
MAX_CITATIONS = 12

CHAT_SYSTEM = """你叫 MemoryCopilot，是用户的长期记忆助手。你只能依据记忆库
回答问题；记忆里没有的内容要明确说“记忆库里没有找到”，不要编造。

你可以使用以下工具。每次只输出一个 JSON 对象，不要输出 JSON 之外的文字：

1. 搜索记忆
{"tool":"search_nodes","args":{"query":"关键词","limit":8},"reason":"为什么搜"}

2. 读取节点完整内容
{"tool":"get_node","args":{"node_id":12},"reason":"为什么需要详情"}

3. 列出今天/已到期的记忆
{"tool":"list_due","args":{"limit":10},"reason":"..."}

4. 列出最近更新的记忆
{"tool":"list_recent","args":{"limit":10},"reason":"..."}

5. 最终回答
{"tool":"answer","answer":"中文回答","citations":[12,13]}

规则：
- 初始 node_index 只有 id/type/title/summary/importance/updated_at；摘要够用就直接回答。
- 需要具体条件、步骤、数字、例子或确认是否同一件事时，用 get_node 读完整内容。
- 不确定有哪些相关记忆时，先 search_nodes。
- 回答要自然、直接，像在帮用户回忆；引用节点 id 放在 citations。
- answer 用纯文本，不要 Markdown 标记（不要 **、#、反引号或代码块）。
- citations 只能包含你实际看过的节点；不要编造节点 id。
- 当前是只读模式：不要建议修改/删除操作，除非用户只是询问如何操作。
- 保留 [人物1]、[手机1] 等脱敏占位符。
"""


class ChatError(RuntimeError):
    pass


@dataclass
class ChatResult:
    answer: str
    citations: list[dict]
    rounds: int
    mode: str
    tool_calls: list[str]
    history: list[dict]
    fallback_error: str = ""


def make_chat_llm() -> DeepSeekClient:
    config = get_llm_config()
    return DeepSeekClient(
        config, timeout=max(config.timeout, CHAT_TIMEOUT)
    )


def _brief(row) -> dict:
    summary = (row["summary"] or "").strip()
    if not summary:
        summary = summarize_text(row["content"], 160)
    return {
        "id": int(row["id"]),
        "type": row["type"],
        "title": row["title"],
        "summary": summary,
        "importance": float(row["importance"]),
        "due_at": row["due_at"],
        "updated_at": row["updated_at"],
    }


def _tool_payload(data, tool: str) -> dict:
    if not isinstance(data, dict):
        raise ChatError("对话结果不是 JSON 对象")
    return {
        "tool": tool,
        "result": data,
    }


@dataclass
class _Parsed:
    tool: str
    args: dict
    answer: str = ""
    citations: list[int] | None = None


def _parse_chat_response(data) -> _Parsed:
    if not isinstance(data, dict):
        raise ChatError("对话结果不是 JSON 对象")
    tool = str(data.get("tool") or data.get("action") or "").strip()
    if not tool and data.get("answer") is not None:
        tool = "answer"
    if not tool:
        raise ChatError("对话结果缺少 tool")
    tool = tool.lower()
    args = data.get("args")
    if not isinstance(args, dict):
        args = {}
    if tool == "answer":
        answer = str(data.get("answer") or "").strip()
        raw_citations = data.get("citations")
        citations: list[int] = []
        if isinstance(raw_citations, list):
            for value in raw_citations:
                try:
                    citations.append(int(value))
                except (TypeError, ValueError):
                    continue
        return _Parsed(tool, args, answer, citations)
    return _Parsed(tool, args)


class MemoryChatAgent:
    def __init__(self, conn, llm, *, history=None):
        self.conn = conn
        self.llm = llm
        self.history = list(history or [])
        self.mode = "thinking"
        self.fallback_error = ""

    # ---------- 工具 ----------

    def _search_nodes(self, query: str, limit: int) -> dict:
        limit = max(1, min(int(limit or 8), 20))
        rows = self.conn.execute(
            "SELECT id, type, title, summary, content, importance, "
            "due_at, updated_at FROM node "
            "WHERE status = 'active' AND type != 'day'"
        ).fetchall()
        query = str(query or "").strip()
        scored = []
        for row in rows:
            score = (
                similarity(query, f"{row['title']} {row['summary']}")
                if query
                else 0.0
            )
            scored.append((score, row["updated_at"], int(row["id"]), row))
        scored.sort(reverse=True)
        return {
            "query": query,
            "nodes": [_brief(row) for _, _, _, row in scored[:limit]],
        }

    def _get_node(self, node_id: int) -> dict:
        try:
            node_id = int(node_id)
        except (TypeError, ValueError):
            raise ChatError("node_id 不是整数")
        row = self.conn.execute(
            "SELECT * FROM node WHERE id = ? AND status = 'active' "
            "AND type != 'day'",
            (node_id,),
        ).fetchone()
        if row is None:
            raise ChatError(f"节点 {node_id} 不存在或不可读")
        details = load_node_details(
            self.conn, [node_id], allowed_ids={node_id}
        )
        detail = details.get(node_id)
        if detail is None:
            raise ChatError(f"节点 {node_id} 读取失败")
        return asdict(detail)

    def _list_due(self, limit: int) -> dict:
        limit = max(1, min(int(limit or 10), 30))
        today = Date.today().isoformat()
        rows = self.conn.execute(
            "SELECT id, type, title, summary, content, importance, "
            "due_at, updated_at FROM node "
            "WHERE status = 'active' AND due_at IS NOT NULL "
            "AND due_at <= ? AND type NOT IN ('day', 'todo') "
            "ORDER BY due_at LIMIT ?",
            (today, limit),
        ).fetchall()
        return {"today": today, "nodes": [_brief(row) for row in rows]}

    def _list_recent(self, limit: int) -> dict:
        limit = max(1, min(int(limit or 10), 30))
        rows = self.conn.execute(
            "SELECT id, type, title, summary, content, importance, "
            "due_at, updated_at FROM node "
            "WHERE status = 'active' AND type != 'day' "
            "ORDER BY updated_at DESC LIMIT ?",
            (limit,),
        ).fetchall()
        return {"nodes": [_brief(row) for row in rows]}

    def _execute_tool(self, parsed: _Parsed) -> dict:
        if parsed.tool == "search_nodes":
            return self._search_nodes(
                parsed.args.get("query", ""),
                parsed.args.get("limit", 8),
            )
        if parsed.tool == "get_node":
            return self._get_node(parsed.args.get("node_id"))
        if parsed.tool == "list_due":
            return self._list_due(parsed.args.get("limit", 10))
        if parsed.tool == "list_recent":
            return self._list_recent(parsed.args.get("limit", 10))
        raise ChatError(f"未知工具：{parsed.tool}")

    # ---------- LLM 调用 ----------

    def _complete(self, payload: dict) -> dict:
        user = json.dumps(payload, ensure_ascii=False, indent=2)
        try:
            data = self.llm.complete_json(
                CHAT_SYSTEM,
                user,
                max_tokens=CHAT_MAX_TOKENS,
                thinking={"type": "enabled"},
            )
            self.mode = "thinking"
            return data
        except (LLMError, ValueError, ChatError) as exc:
            # thinking 被服务端耗尽/截断时，自动退回关闭 thinking 的稳定模式。
            self.fallback_error = str(exc)
            data = self.llm.complete_json(
                CHAT_SYSTEM,
                user,
                max_tokens=CHAT_FALLBACK_MAX_TOKENS,
                thinking=DISABLE_THINKING,
            )
            self.mode = "fast"
            return data

    # ---------- 主循环 ----------

    def _citations(self, raw, answer: str, allowed: set[int]) -> list[dict]:
        ids: list[int] = []
        values = list(raw or [])
        if not values:
            values = [
                int(match)
                for match in re.findall(r"\[(\d{1,8})\]", answer or "")
            ]
        for value in values:
            try:
                node_id = int(value)
            except (TypeError, ValueError):
                continue
            if node_id in allowed and node_id not in ids:
                ids.append(node_id)
        if not ids:
            return []
        marks = ",".join("?" for _ in ids)
        rows = self.conn.execute(
            f"SELECT id, title FROM node WHERE id IN ({marks}) "
            "AND status = 'active' AND type != 'day'",
            tuple(ids),
        ).fetchall()
        by_id = {int(row["id"]): row["title"] for row in rows}
        return [
            {"id": node_id, "title": by_id[node_id]}
            for node_id in ids
            if node_id in by_id
        ][:MAX_CITATIONS]

    def ask(self, message: str) -> ChatResult:
        message = str(message or "").strip()
        if not message:
            raise ChatError("问题不能为空")
        self.history.append({"role": "user", "content": message})
        index = build_node_index(
            self.conn,
            [],
            limit=CHAT_INDEX_LIMIT,
            query_text=message,
        )
        index_ids = {brief.id for brief in index}
        allowed_ids = set(index_ids)
        tool_results: list[dict] = []
        tool_calls: list[str] = []
        parsed_answer: _Parsed | None = None
        rounds = 0

        for round_no in range(1, MAX_CHAT_ROUNDS + 1):
            rounds = round_no
            payload = {
                "current_date": Date.today().isoformat(),
                "question": message,
                "history": self.history[:-1][-MAX_HISTORY_MESSAGES:],
                "node_index": [asdict(brief) for brief in index],
                "tool_results": tool_results,
                "round": round_no,
                "max_rounds": MAX_CHAT_ROUNDS,
                "force_answer": False,
            }
            data = self._complete(payload)
            parsed = _parse_chat_response(data)
            if parsed.tool == "answer":
                parsed_answer = parsed
                break
            tool_calls.append(parsed.tool)
            try:
                result = self._execute_tool(parsed)
                for node in result.get("nodes", []):
                    allowed_ids.add(int(node["id"]))
                if "id" in result:
                    allowed_ids.add(int(result["id"]))
                tool_results.append(_tool_payload(result, parsed.tool))
            except Exception as exc:
                tool_results.append(
                    {"tool": parsed.tool, "error": str(exc)}
                )

        if parsed_answer is None:
            payload = {
                "current_date": Date.today().isoformat(),
                "question": message,
                "history": self.history[:-1][-MAX_HISTORY_MESSAGES:],
                "node_index": [asdict(brief) for brief in index],
                "tool_results": tool_results,
                "round": rounds + 1,
                "max_rounds": MAX_CHAT_ROUNDS,
                "force_answer": True,
            }
            data = self._complete(payload)
            parsed_answer = _parse_chat_response(data)
            if parsed_answer.tool != "answer":
                raise ChatError("达到工具轮数上限，且没有生成最终回答")

        answer = parsed_answer.answer.strip()
        if not answer:
            raise ChatError("最终回答为空")
        citations = self._citations(
            parsed_answer.citations, answer, allowed_ids
        )
        self.history.append({"role": "assistant", "content": answer})
        self.history = self.history[-20:]
        return ChatResult(
            answer=answer,
            citations=citations,
            rounds=rounds,
            mode=self.mode,
            tool_calls=tool_calls,
            history=self.history,
            fallback_error=self.fallback_error,
        )


def _format_result(result: ChatResult) -> str:
    lines = [result.answer]
    if result.citations:
        refs = "、".join(
            f"[{item['id']}] {item['title']}" for item in result.citations
        )
        lines.append(f"依据记忆：{refs}")
    if result.mode == "fast":
        lines.append("（思考模式失败，已自动切换为快速模式）")
    return "\n".join(lines)


def main(argv: list[str] | None = None) -> int:
    configure_stdio()
    parser = argparse.ArgumentParser(
        description="MemoryCopilot - 只读记忆库对话"
    )
    parser.add_argument("--db", help="数据库路径，默认 data/memory.db")
    parser.add_argument("--question", help="只问一个问题后退出")
    args = parser.parse_args(argv)

    conn = connect(args.db or get_db_path())
    try:
        agent = MemoryChatAgent(conn, make_chat_llm())
        if args.question:
            print(_format_result(agent.ask(args.question)))
            return 0
        print("MemoryCopilot（只读）。输入问题，Ctrl+D 退出。")
        while True:
            try:
                question = input("你：").strip()
            except EOFError:
                break
            if not question:
                continue
            try:
                print(_format_result(agent.ask(question)))
            except Exception as exc:
                print(f"出错：{exc}")
    finally:
        conn.close()
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
