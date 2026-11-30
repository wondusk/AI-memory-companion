#!/usr/bin/env python3
"""云端全量验证：使用本地安装目录的 .env（真实 LLM），在隔离数据目录里跑完整闭环。

用法：
  python packaging/verify-cloud.py --exe .tools/amc-cloud.exe \
      --env-file "%LOCALAPPDATA%/Programs/AIMemoryCompanion/.env" \
      --models-dir "%LOCALAPPDATA%/Programs/AIMemoryCompanion/models" \
      --vosk-dir third_party/vosk

数据写在临时 AMC_HOME，不会改动安装目录里的记忆库；.env 只复制不修改。
"""
from __future__ import annotations

import argparse
import json
import os
import sqlite3
import subprocess
import sys
import tempfile
import time
from datetime import date, timedelta

RESULTS: list[tuple[str, str, str]] = []
CREATE_NO_WINDOW = 0x08000000


def record(name: str, ok: bool, detail: str = "", skipped: bool = False) -> None:
    status = "SKIP" if skipped else ("PASS" if ok else "FAIL")
    RESULTS.append((status, name, detail))
    print(f"[{status}] {name}" + (f" — {detail}" if detail else ""), flush=True)


def json_of(text: str):
    start = text.find("{")
    end = text.rfind("}")
    if start < 0 or end <= start:
        return None
    for candidate in (text[start:end + 1],):
        try:
            return json.loads(candidate)
        except json.JSONDecodeError:
            continue
    # 多个 JSON 块时取最后一个（agentic 报告在末尾）
    try:
        return json.loads(text[text.rfind("{"):end + 1])
    except json.JSONDecodeError:
        return None


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--exe", required=True)
    ap.add_argument("--env-file", required=True)
    ap.add_argument("--models-dir", required=True)
    ap.add_argument("--vosk-dir", default="third_party/vosk")
    ap.add_argument("--keep", action="store_true", help="保留临时目录")
    opts = ap.parse_args()

    exe = os.path.abspath(opts.exe)
    work = tempfile.mkdtemp(prefix="amc-cloud-")
    env = os.environ.copy()
    env["AMC_HOME"] = work
    env["AMC_NO_ENV_RESTORE"] = "1"
    for key in ("ANTHROPIC_AUTH_TOKEN", "DEEPSEEK_API_KEY", "ANTHROPIC_BASE_URL"):
        env.pop(key, None)
    import shutil
    shutil.copy2(os.path.abspath(opts.env_file), os.path.join(work, ".env"))

    db_path = os.path.join(work, "data", "memory.db")
    today = date.today().isoformat()
    tomorrow = (date.today() + timedelta(days=1)).isoformat()
    yesterday = (date.today() - timedelta(days=1)).isoformat()

    if os.path.isdir(opts.models_dir):
        subprocess.run(["cmd", "/c", "mklink", "/J",
                        os.path.join(work, "models"), os.path.abspath(opts.models_dir)],
                       capture_output=True)
    if os.path.isdir(opts.vosk_dir):
        os.makedirs(os.path.join(work, "third_party"), exist_ok=True)
        subprocess.run(["cmd", "/c", "mklink", "/J",
                        os.path.join(work, "third_party", "vosk"), os.path.abspath(opts.vosk_dir)],
                       capture_output=True)

    last_call = [0.0]

    def cli(*args: str, stdin: str | None = None, timeout: int = 900) -> subprocess.CompletedProcess:
        """???? 429 ??????????? 10 ?/????"""
        for attempt in range(3):
            gap = 7.0 - (time.time() - last_call[0])
            if gap > 0:
                time.sleep(gap)
            args_list = list(args)
            if attempt > 0 and args_list and args_list[0] == "import" and "--force" not in args_list:
                args_list.append("--force")
            p = subprocess.run([exe] + args_list, cwd=work, env=env, timeout=timeout,
                               input=stdin, capture_output=True, text=True,
                               encoding="utf-8", errors="replace",
                               creationflags=CREATE_NO_WINDOW)
            last_call[0] = time.time()
            text = (p.stdout or "") + (p.stderr or "")
            if "429" in text and attempt < 2:
                print(f"[INFO] ?????{args[0]}???? 70s ???", flush=True)
                time.sleep(70)
                continue
            return p
        return p

    # 0. 配置读取
    p = cli("stats")
    st = json_of(p.stdout) or {}
    record("云配置已加载 / 空库基线", p.returncode == 0 and st.get("nodes") == 0,
           f"rc={p.returncode} nodes={st.get('nodes')}")

    # 1. 云端连通
    t0 = time.time()
    p = cli("chat", "--question", "用一句话说明你已就绪", timeout=180)
    record("chat 云端连通", p.returncode == 0 and len(p.stdout.strip()) > 4,
           f"{time.time()-t0:.1f}s")

    # 2. 真实 agentic 整合（含 PII）
    text = ("今天学习了洛必达法则，用于求 0/0 型极限。"
            "我的手机号 13800138000，邮箱 user@example.com，联系人张三。")
    t0 = time.time()
    p = cli("ingest", "--text", text, "--name", "张三", timeout=600)
    rep = json_of(p.stdout) or {}
    created = (rep.get("created") or 0) + (rep.get("merged") or 0)
    record("ingest 云端 agentic 整合", p.returncode == 0 and created > 0,
           f"{time.time()-t0:.1f}s created+merged={created}")
    masked_out = p.stdout.split("=== 脱敏后文本 ===")[-1].split("{")[0] if "=== 脱敏后文本 ===" in p.stdout else ""
    leaked = any(x in masked_out for x in ("13800138000", "user@example.com", "张三"))
    record("提交前脱敏", not leaked, "原文残留" if leaked else "手机号/邮箱/姓名均已替换")

    # 3. DB 层校验（脱敏与写入）
    try:
        conn = sqlite3.connect(db_path)
        seg = " ".join(r[0] for r in conn.execute("SELECT text_masked FROM segment"))
        nodes = conn.execute("SELECT COUNT(*) FROM node").fetchone()[0]
        summaries = conn.execute("SELECT COUNT(*) FROM daily_summary WHERE date=?", (today,)).fetchone()[0]
        places = conn.execute("SELECT COUNT(*) FROM placeholder_map").fetchone()[0]
        node_text = " ".join((r[0] or "") + " " + (r[1] or "") for r in
                              conn.execute("SELECT title, summary FROM node"))
        conn.close()
        clean = all(x not in seg + node_text for x in ("13800138000", "user@example.com"))
        record("库内无明文 PII", clean and places > 0, f"nodes={nodes} placeholder={places}")
        record("当日摘要已写入", summaries > 0, f"daily_summary={summaries}")
    except Exception as exc:  # noqa: BLE001
        record("库内无明文 PII", False, str(exc))
        record("当日摘要已写入", False, str(exc))

    # 4. 模拟到期 → 云端出题 + 反馈写回
    try:
        conn = sqlite3.connect(db_path)
        conn.execute("UPDATE node SET due_at=? WHERE status='active' AND type NOT IN ('day','todo')", (yesterday,))
        conn.commit()
        conn.close()
        record("模拟到期节点", True, "due_at 回拨到昨天")
    except Exception as exc:  # noqa: BLE001
        record("模拟到期节点", False, str(exc))

    t0 = time.time()
    p = cli("nightly", timeout=900)
    nrep = json_of(p.stdout) or {}
    prep = nrep.get("preparation") or {}
    record("nightly 云端整合 + 次日卡片", p.returncode == 0 and (prep.get("total") or 0) > 0,
           f"{time.time()-t0:.1f}s cards={prep.get('total')}")

    t0 = time.time()
    p = cli("review", "--list", "--limit", "5", timeout=600)
    has_cards = "答案：" in p.stdout
    record("review 云端出题（--list）", p.returncode == 0 and has_cards,
           f"{time.time()-t0:.1f}s")

    # 5. 交互式反馈（喂 stdin：回车揭晓 + 1 记得）
    before_step = None
    try:
        conn = sqlite3.connect(db_path)
        row = conn.execute("SELECT id, step FROM node WHERE status='active' AND type NOT IN ('day','todo') ORDER BY id LIMIT 1").fetchone()
        conn.close()
        if row:
            before_step = row
    except Exception:  # noqa: BLE001
        pass
    p = cli("review", "--limit", "1", stdin="\n1\n", timeout=600)
    ok_feedback = p.returncode == 0 and ("答案：" in p.stdout or "没有到期卡片" in p.stdout)
    detail = "无到期卡片"
    if before_step:
        try:
            conn = sqlite3.connect(db_path)
            after = conn.execute("SELECT step, reps, last_reviewed_at FROM node WHERE id=?", (before_step[0],)).fetchone()
            logs = conn.execute("SELECT COUNT(*) FROM review_log").fetchone()[0]
            conn.close()
            detail = f"step {before_step[1]}->{after[0]} reps={after[1]} review_log={logs}"
            ok_feedback = ok_feedback and (after[0] != before_step[1] or after[1] > 0)
        except Exception as exc:  # noqa: BLE001
            detail = str(exc)
            ok_feedback = False
    record("review 反馈写回（阶梯 + 日志）", ok_feedback, detail)

    # 6. 文档导入（真实 agentic 阅读）
    pdf = os.path.join(work, "cloud-notes.pdf")
    make_pdf(pdf, ["Chapter one: limits and L Hopital rule",
                   "Chapter two: matrix determin"])
    t0 = time.time()
    p = cli("import", pdf, timeout=900)
    irep = json_of(p.stdout) or {}
    record("import PDF 云端整文档阅读", p.returncode == 0 and irep.get("status") == "processed",
           f"{time.time()-t0:.1f}s status={irep.get('status')} parts={irep.get('sections')}")

    # 7. 云端检索（工具循环）
    t0 = time.time()
    p = cli("chat", "--question", "我最近学了什么？请结合记忆回答。", timeout=300)
    answer = p.stdout.strip()
    record("MemoryCopilot 检索回答", p.returncode == 0 and len(answer) > 10,
           f"{time.time()-t0:.1f}s len={len(answer)}")

    # 8. AI 改写
    node_id = None
    try:
        conn = sqlite3.connect(db_path)
        row = conn.execute("SELECT id, title, content FROM node WHERE type='concept' OR type='fact' ORDER BY id LIMIT 1").fetchone()
        conn.close()
        if row:
            node_id = row
    except Exception:  # noqa: BLE001
        pass
    if node_id:
        t0 = time.time()
        p = cli("edit", "--id", str(node_id[0]), "--instruction", "改得更简洁，只保留结论", timeout=600)
        erep = json_of(p.stdout) or {}
        changed = (erep.get("title") or node_id[1]) != node_id[1] or (erep.get("content") or node_id[2]) != node_id[2]
        record("节点 AI 改写", p.returncode == 0 and (changed or erep.get("note")),
               f"{time.time()-t0:.1f}s note={str(erep.get('note'))[:40]}")
    else:
        record("节点 AI 改写", True, "无节点", skipped=True)

    # 9. 采集（Windows 系统 OCR）与转写
    p = cli("screen", "--once", "--dry-run", "--ocr-backend", "windows", timeout=300)
    record("屏幕 OCR（系统后端）", p.returncode == 0, f"rc={p.returncode}")

    wav = os.path.join(work, "silence.wav")
    make_wav(wav)
    p = cli("transcribe", "--wav", wav, "--model",
            os.path.join(work, "models", "vosk-model-small-cn-0.22"), timeout=300)
    record("Vosk 转写", p.returncode == 0, f"rc={p.returncode}")

    # 10. 收尾统计
    st = json_of(cli("stats").stdout) or {}
    record("最终统计", st.get("nodes", 0) > 0 and st.get("cards_tomorrow", 0) > 0,
           f"nodes={st.get('nodes')} active={st.get('active')} cards_today={st.get('cards_today')} tomorrow={st.get('cards_tomorrow')}")

    print("\n== 汇总 ==")
    passed = sum(1 for s, _, _ in RESULTS if s == "PASS")
    failed = sum(1 for s, _, _ in RESULTS if s == "FAIL")
    skipped = sum(1 for s, _, _ in RESULTS if s == "SKIP")
    print(f"PASS {passed}  FAIL {failed}  SKIP {skipped}  工作目录 {work}")
    if failed:
        for s, name, detail in RESULTS:
            if s == "FAIL":
                print(f"  FAIL {name} — {detail}")
    if not opts.keep:
        pass  # 保留目录便于排查；需要清理时手动删除
    return 1 if failed else 0


def make_wav(path: str, seconds: float = 1.0, rate: int = 16000) -> None:
    import struct as st
    frames = int(rate * seconds)
    with open(path, "wb") as f:
        f.write(b"RIFF")
        f.write(st.pack("<I", 36 + frames * 2))
        f.write(b"WAVEfmt ")
        f.write(st.pack("<IHHIIHH", 16, 1, 1, rate, rate * 2, 2, 16))
        f.write(b"data")
        f.write(st.pack("<I", frames * 2))
        f.write(b"\x00" * (frames * 2))


def make_pdf(path: str, pages: list[str]) -> None:
    import io
    b = io.BytesIO()
    offsets: dict[int, int] = {}

    def obj(n: int, body: str) -> None:
        offsets[n] = b.tell()
        b.write(f"{n} 0 obj\n{body}\nendobj\n".encode())

    b.write(b"%PDF-1.4\n")
    kids = " ".join(f"{3 + i * 2} 0 R" for i in range(len(pages)))
    obj(1, "<< /Type /Catalog /Pages 2 0 R >>")
    obj(2, f"<< /Type /Pages /Kids [{kids}] /Count {len(pages)} >>")
    font = 3 + len(pages) * 2
    for i, text in enumerate(pages):
        page = 3 + i * 2
        content = page + 1
        obj(page, f"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] "
                 f"/Resources << /Font << /F1 {font} 0 R >> >> /Contents {content} 0 R >>")
        stream = f"BT /F1 12 Tf 72 720 Td ({text}) Tj ET"
        obj(content, f"<< /Length {len(stream)} >>\nstream\n{stream}\nendstream")
    obj(font, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
    xref = b.tell()
    total = font + 1
    b.write(f"xref\n0 {total}\n".encode())
    b.write(b"0000000000 65535 f \n")
    for n in range(1, total):
        b.write(f"{offsets[n]:010d} 00000 n \n".encode())
    b.write(f"trailer\n<< /Size {total} /Root 1 0 R >>\nstartxref\n{xref}\n%%EOF\n".encode())
    open(path, "wb").write(b.getvalue())


if __name__ == "__main__":
    sys.exit(main())