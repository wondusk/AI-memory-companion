#!/usr/bin/env python3
"""离线全功能验证：除云端 LLM 调用外，逐项验证 CLI 与 GUI 的主要路径。

用法：
  python packaging/verify-offline.py --exe .tools/amc-verify.exe \
      --gui-exe build/bin/amc.exe --models models

--exe 应为 console 子系统构建（go build -tags vosk -o ... ./cmd/amc），
以便捕获输出；--gui-exe 用于验证交付版的启动与子系统。
"""
from __future__ import annotations

import argparse
import json
import os
import shutil
import sqlite3
import struct
import subprocess
import sys
import tempfile
import time
import zipfile
from datetime import date, timedelta

RESULTS: list[tuple[str, str, str]] = []
CREATE_NO_WINDOW = 0x08000000


def record(name: str, ok: bool, detail: str = "", skipped: bool = False) -> None:
    status = "SKIP" if skipped else ("PASS" if ok else "FAIL")
    RESULTS.append((status, name, detail))
    print(f"[{status}] {name}" + (f" — {detail}" if detail else ""))


def run(exe: str, args: list[str], env: dict, cwd: str, timeout: int = 600) -> subprocess.CompletedProcess:
    return subprocess.run(
        [exe] + args, cwd=cwd, env=env, timeout=timeout,
        capture_output=True, text=True, encoding="utf-8", errors="replace",
        creationflags=CREATE_NO_WINDOW,
    )


def json_of(text: str):
    start = text.find("{")
    end = text.rfind("}")
    if start < 0 or end <= start:
        return None
    try:
        return json.loads(text[start:end + 1])
    except json.JSONDecodeError:
        return None


def make_wav(path: str, seconds: float = 1.0, rate: int = 16000) -> None:
    frames = int(rate * seconds)
    with open(path, "wb") as f:
        f.write(b"RIFF")
        f.write(struct.pack("<I", 36 + frames * 2))
        f.write(b"WAVEfmt ")
        f.write(struct.pack("<IHHIIHH", 16, 1, 1, rate, rate * 2, 2, 16))
        f.write(b"data")
        f.write(struct.pack("<I", frames * 2))
        f.write(b"\x00" * (frames * 2))


def make_docx(path: str, text: str) -> None:
    with zipfile.ZipFile(path, "w", zipfile.ZIP_DEFLATED) as z:
        z.writestr("[Content_Types].xml", """<?xml version="1.0" encoding="UTF-8"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
<Default Extension="xml" ContentType="application/xml"/>
<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>
</Types>""")
        z.writestr("_rels/.rels", """<?xml version="1.0" encoding="UTF-8"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>
</Relationships>""")
        z.writestr("word/document.xml", f"""<?xml version="1.0" encoding="UTF-8"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
<w:body><w:p><w:r><w:t>{text}</w:t></w:r></w:p></w:body></w:document>""")


def make_pdf(path: str, pages: list[str]) -> None:
    import io

    b = io.BytesIO()
    offsets: dict[int, int] = {}

    def write_obj(n: int, body: str) -> None:
        offsets[n] = b.tell()
        b.write(f"{n} 0 obj\n{body}\nendobj\n".encode())

    b.write(b"%PDF-1.4\n")
    kids = " ".join(f"{3 + i * 2} 0 R" for i in range(len(pages)))
    write_obj(1, "<< /Type /Catalog /Pages 2 0 R >>")
    write_obj(2, f"<< /Type /Pages /Kids [{kids}] /Count {len(pages)} >>")
    font = 3 + len(pages) * 2
    for i, text in enumerate(pages):
        page_num = 3 + i * 2
        content_num = page_num + 1
        write_obj(page_num,
                  f"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] "
                  f"/Resources << /Font << /F1 {font} 0 R >> >> /Contents {content_num} 0 R >>")
        stream = f"BT /F1 12 Tf 72 720 Td ({text}) Tj ET"
        write_obj(content_num, f"<< /Length {len(stream)} >>\nstream\n{stream}\nendstream")
    write_obj(font, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
    xref = b.tell()
    total = font + 1
    b.write(f"xref\n0 {total}\n".encode())
    b.write(b"0000000000 65535 f \n")
    for n in range(1, total):
        b.write(f"{offsets[n]:010d} 00000 n \n".encode())
    b.write(f"trailer\n<< /Size {total} /Root 1 0 R >>\nstartxref\n{xref}\n%%EOF\n".encode())
    with open(path, "wb") as f:
        f.write(b.getvalue())


def pe_subsystem(path: str) -> int:
    data = open(path, "rb").read()
    pe = struct.unpack_from("<I", data, 0x3C)[0]
    opt = pe + 4 + 20
    return struct.unpack_from("<H", data, opt + 68)[0]


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--exe", required=True, help="console 子系统 CLI 构建")
    ap.add_argument("--gui-exe", default="", help="交付版 GUI exe")
    ap.add_argument("--models", default="models", help="Vosk 模型目录")
    opts = ap.parse_args()

    exe = os.path.abspath(opts.exe)
    work = tempfile.mkdtemp(prefix="amc-verify-")
    env = os.environ.copy()
    env["AMC_HOME"] = work
    # 离线验证：禁用配置备份恢复，并放一个空 .env，避免意外继承真实云端配置
    env["AMC_NO_ENV_RESTORE"] = "1"
    open(os.path.join(work, ".env"), "w").close()
    for key in ("ANTHROPIC_AUTH_TOKEN", "DEEPSEEK_API_KEY", "OPENAI_API_KEY",
                "ANTHROPIC_API_KEY", "AMC_API_KEY"):
        env.pop(key, None)
    db_path = os.path.join(work, "data", "memory.db")
    today = date.today().isoformat()
    tomorrow = (date.today() + timedelta(days=1)).isoformat()
    yesterday = (date.today() - timedelta(days=1)).isoformat()

    model_link = os.path.join(work, "models")
    have_model = False
    if os.path.isdir(opts.models):
        src = os.path.abspath(opts.models)
        r = subprocess.run(["cmd", "/c", "mklink", "/J", model_link, src],
                           capture_output=True, text=True)
        have_model = r.returncode == 0
    if not have_model:
        print("[INFO] 模型目录不可用，ASR 转写项将跳过")

    dll_src = os.path.abspath("third_party/vosk")
    if os.path.isdir(dll_src):
        link = os.path.join(work, "third_party", "vosk")
        os.makedirs(os.path.join(work, "third_party"), exist_ok=True)
        subprocess.run(["cmd", "/c", "mklink", "/J", link, dll_src], capture_output=True)

    def cli(*args: str, timeout: int = 600) -> subprocess.CompletedProcess:
        return run(exe, list(args), env, work, timeout)

    # 1. 空库统计
    p = cli("stats")
    stats = json_of(p.stdout)
    record("stats 空库", p.returncode == 0 and stats is not None and stats.get("nodes") == 0,
           f"rc={p.returncode}")

    # 2. 脱敏入库
    pii = "13800138000 邮箱 user@example.com 联系人 张三 今天学习了洛必达法则"
    p = cli("ingest", "--text", pii, "--name", "张三")
    ok = p.returncode == 0 and "=== 脱敏后文本 ===" in p.stdout
    masked = p.stdout.split("=== 脱敏后文本 ===")[-1] if ok else ""
    leaked = any(x in masked for x in ("13800138000", "user@example.com", "张三"))
    record("ingest 本地脱敏", ok and not leaked, "原文残留" if leaked else "")

    # 3. 数据库层脱敏
    try:
        conn = sqlite3.connect(db_path)
        rows = conn.execute("SELECT text_masked FROM segment WHERE source='manual'").fetchall()
        conn.close()
        text = " ".join(r[0] for r in rows)
        clean = all(x not in text for x in ("13800138000", "user@example.com"))
        record("segment 表脱敏", bool(rows) and clean, f"{len(rows)} 条片段")
    except Exception as exc:  # noqa: BLE001
        record("segment 表脱敏", False, str(exc))

    # 4. 演示数据（写入主库）
    p = cli("demo", "--db", db_path)
    p2 = cli("stats")
    st = json_of(p2.stdout) or {}
    record("demo 载入", p.returncode == 0 and st.get("nodes", 0) > 0, f"nodes={st.get('nodes')}")

    # 5. 模拟到期
    ok = False
    try:
        conn = sqlite3.connect(db_path)
        conn.execute("UPDATE node SET due_at=? WHERE status='active' AND type NOT IN ('day','todo')", (yesterday,))
        conn.commit()
        n = conn.execute("SELECT COUNT(*) FROM node WHERE status='active'").fetchone()[0]
        conn.close()
        ok = n > 0
        detail = f"{n} 个活跃节点"
    except Exception as exc:  # noqa: BLE001
        detail = str(exc)
    record("模拟到期节点", ok, detail)

    # 6. 夜间离线出题
    p = cli("nightly", "--offline")
    rep = json_of(p.stdout)
    record("nightly --offline", p.returncode == 0 and rep is not None,
           f"rc={p.returncode}")

    # 7. 明日卡片
    raw = cli("stats").stdout
    st = json_of(raw) or {}
    record("次日卡片生成", st.get("cards_tomorrow", 0) > 0,
           f"cards_tomorrow={st.get('cards_tomorrow')} raw={raw.strip()[:80]}")

    # 8. 复习列表
    p = cli("review", "--offline", "--list", "--limit", "5")
    record("review --offline --list", p.returncode == 0 and ("答案：" in p.stdout or "没有到期卡片" in p.stdout),
           f"rc={p.returncode}")

    # 9. 索引视图
    p = cli("index", "--date", today)
    idx = json_of(p.stdout)
    record("index --date", p.returncode == 0 and idx is not None, f"rc={p.returncode}")

    # 10. 索引回填（先补一条 daily_summary 记录）
    try:
        conn = sqlite3.connect(db_path)
        conn.execute(
            "INSERT OR REPLACE INTO daily_summary(date, summary, topics, node_ids) VALUES (?, ?, '[]', '[]')",
            (today, "验证用摘要"))
        conn.commit()
        conn.close()
    except Exception as exc:  # noqa: BLE001
        print("[WARN] 写 daily_summary 失败:", exc)
    p = cli("index", "--backfill")
    back = json_of(p.stdout) or {}
    record("index --backfill", p.returncode == 0 and back.get("backfilled_days", 0) > 0,
           f"days={back.get('backfilled_days')}")

    # 11-13. 文本导入 / 去重 / 强制重跑
    txt = os.path.join(work, "notes.txt")
    open(txt, "w", encoding="utf-8").write("第一段笔记。\n\n第二段笔记，讲极限。\n")
    p = cli("import", txt, "--defer")
    rep = json_of(p.stdout) or {}
    record("import txt --defer", p.returncode == 0 and rep.get("status") == "pending",
           f"status={rep.get('status')}")
    p = cli("import", txt, "--defer")
    rep = json_of(p.stdout) or {}
    record("import 去重检测", p.returncode == 0 and rep.get("duplicated") is True,
           f"duplicated={rep.get('duplicated')}")
    p = cli("import", txt, "--force", "--defer")
    rep = json_of(p.stdout) or {}
    record("import --force", p.returncode == 0 and rep.get("status") == "pending",
           f"status={rep.get('status')}")

    # 14. Markdown
    md = os.path.join(work, "notes.md")
    open(md, "w", encoding="utf-8").write("# 标题\n\n正文内容 with **markdown**。\n")
    p = cli("import", md, "--defer")
    rep = json_of(p.stdout) or {}
    record("import markdown", p.returncode == 0 and rep.get("sections", 0) > 0,
           f"sections={rep.get('sections')}")

    # 15. DOCX
    docx = os.path.join(work, "notes.docx")
    make_docx(docx, "DOCX 里的中文内容")
    p = cli("import", docx, "--defer")
    rep = json_of(p.stdout) or {}
    record("import docx", p.returncode == 0 and rep.get("sections", 0) > 0,
           f"sections={rep.get('sections')}")

    # 16. PDF（两页 → 两个页码段）
    pdf = os.path.join(work, "notes.pdf")
    make_pdf(pdf, ["First page alpha", "Second page beta"])
    p = cli("import", pdf, "--defer")
    rep = json_of(p.stdout) or {}
    record("import pdf（逐页）", p.returncode == 0 and rep.get("sections", 0) >= 2,
           f"sections={rep.get('sections')}")

    # 17. OCR 列表
    p = cli("ocr", "--list-engines")
    eng = json_of(p.stdout)
    record("ocr --list-engines", p.returncode == 0 and isinstance(eng, dict), f"rc={p.returncode}")

    # 18. OCR 安装错误路径
    p = cli("ocr", "--install", "--paddle-from", os.path.join(work, "missing-engine"))
    record("ocr --install 错误提示", p.returncode != 0 and "源目录不存在" in (p.stderr + p.stdout),
           f"rc={p.returncode}")

    # 19. Windows 系统 OCR 采集（一次性）
    p = cli("screen", "--once", "--dry-run", "--ocr-backend", "windows", timeout=180)
    record("screen --ocr-backend windows", p.returncode == 0, f"rc={p.returncode} {(p.stderr or '').strip()[:60]}")

    # 20. Vosk 转写（构建未启用 ASR 时跳过）
    asr_available = True
    if have_model:
        wav = os.path.join(work, "tone.wav")
        make_wav(wav)
        p = cli("transcribe", "--wav", wav, "--model", os.path.join(work, "models", "vosk-model-small-cn-0.22"), timeout=300)
        output = (p.stderr or "") + (p.stdout or "")
        if p.returncode != 0 and "ASR 未启用" in output:
            asr_available = False
            record("transcribe 本地转写", True, "当前构建未启用 ASR", skipped=True)
        else:
            record("transcribe 本地转写", p.returncode == 0, f"rc={p.returncode} {output.strip()[:60]}")
    else:
        asr_available = False
        record("transcribe 本地转写", True, "无模型", skipped=True)

    # 21. 音频设备
    if asr_available:
        p = cli("audio", "--list-devices")
        dev = json_of(p.stdout)
        record("audio --list-devices", p.returncode == 0 and dev is not None and "devices" in dev,
               f"count={dev.get('count') if dev else '?'}")
    else:
        record("audio --list-devices", True, "当前构建未启用 ASR", skipped=True)

    # 22. 用量与自检
    p = cli("usage", "--since", yesterday)
    record("usage 用量查询", p.returncode == 0 and ("DATE" in p.stdout or "没有用量记录" in p.stdout),
           f"rc={p.returncode}")
    p = cli("doctor")
    record("doctor 数据库自检", p.returncode == 0 and "数据库自检：ok" in p.stdout,
           f"rc={p.returncode}")

    # 23. 日志
    p = cli("logs", "--lines", "10")
    record("logs --lines", p.returncode == 0 and "[INFO]" in p.stdout, f"rc={p.returncode}")

    # 23. 交付版 GUI
    gui = os.path.abspath(opts.gui_exe) if opts.gui_exe else ""
    if not gui or not os.path.exists(gui):
        record("GUI 子系统 / 启动", True, "未提供 --gui-exe", skipped=True)
    else:
        sub = pe_subsystem(gui)
        record("GUI 子系统为 windowsgui", sub == 2, f"subsystem={sub}")

        gdir = os.path.join(work, "gui")
        os.makedirs(gdir, exist_ok=True)
        gexe = os.path.join(gdir, "amc.exe")
        shutil.copy2(gui, gexe)
        proc = subprocess.Popen([gexe], cwd=gdir, creationflags=CREATE_NO_WINDOW)
        deadline = time.time() + 90
        ready = False
        model_dir = os.path.join(gdir, "models", "vosk-model-small-cn-0.22")
        runtime_dir = os.path.join(os.environ.get("LOCALAPPDATA", work), "AI-Memory-Companion", "vosk-runtime")
        while time.time() < deadline:
            if os.path.isdir(model_dir) and os.path.isdir(runtime_dir):
                if len(os.listdir(runtime_dir)) >= 4:
                    ready = True
                    break
            time.sleep(2)
        log_path = os.path.join(gdir, "data", "app.log")
        log_text = ""
        for _ in range(10):
            if os.path.exists(log_path):
                log_text = open(log_path, encoding="utf-8", errors="replace").read()
                if "Vosk 运行时已加载" in log_text:
                    break
            time.sleep(2)
        files = 0
        if os.path.isdir(model_dir):
            files = sum(len(f) for _, _, f in os.walk(model_dir))
        ok = ready and "语音模型就绪" in log_text and "Vosk 运行时已加载" in log_text and files >= 10
        record("GUI 首启自解压 / 运行时加载", ok,
               f"model_files={files} runtime={os.path.isdir(runtime_dir)}")
        proc.terminate()
        try:
            proc.wait(timeout=10)
        except subprocess.TimeoutExpired:
            proc.kill()

        # 24. 同一 exe 的 CLI 分流（以日志副作用为准）
        before = len(log_text.splitlines())
        p = run(gexe, ["stats"], env={**env, "AMC_HOME": gdir}, cwd=gdir, timeout=60)
        time.sleep(1.5)
        after_text = open(log_path, encoding="utf-8", errors="replace").read()
        record("单 exe CLI 分流", "CLI 启动：amc stats" in after_text,
               f"lines {before} -> {len(after_text.splitlines())}")

    print("\n== 汇总 ==")
    passed = sum(1 for s, _, _ in RESULTS if s == "PASS")
    failed = sum(1 for s, _, _ in RESULTS if s == "FAIL")
    skipped = sum(1 for s, _, _ in RESULTS if s == "SKIP")
    print(f"PASS {passed}  FAIL {failed}  SKIP {skipped}  工作目录 {work}")
    if failed:
        for s, name, detail in RESULTS:
            if s == "FAIL":
                print(f"  FAIL {name} — {detail}")
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())