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
import http.server
import json
import os
import shutil
import sqlite3
import struct
import subprocess
import sys
import tempfile
import threading
import time
import zipfile
from datetime import date, timedelta

RESULTS: list[tuple[str, str, str]] = []
CREATE_NO_WINDOW = 0x08000000

_FEED_XML = """<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>离线测试源</title>
<item><title>WAL 模式下的读写并发</title><link>https://example.com/offline/1</link>
<description>这段正文足够长，可以通过粗筛：在 WAL 模式下读取和写入可以并发进行，但写入之间仍然需要串行执行，因此多连接时要控制并发写入。</description>
<guid>offline-1</guid><pubDate>Mon, 01 Dec 2026 10:00:00 +0800</pubDate></item>
<item><title>短</title><link>https://example.com/offline/2</link>
<description>短</description><guid>offline-2</guid></item>
</channel></rss>""".encode("utf-8")


class _FeedHandler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):  # noqa: N802
        self.send_response(200)
        self.send_header("Content-Type", "application/rss+xml; charset=utf-8")
        self.end_headers()
        self.wfile.write(_FEED_XML)

    def log_message(self, *args):
        pass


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


def json_list_of(text: str):
    start = text.find("[")
    end = text.rfind("]")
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

    # 19b. 本地引擎缺失时 auto 必须回退系统 OCR（便携版主路径）
    engines = (json_of(cli("ocr", "--list-engines").stdout or "") or {}).get("engines") or []
    if not engines:
        p = cli("screen", "--once", "--dry-run", timeout=180)
        output = (p.stderr or "") + (p.stdout or "")
        record("screen auto 回退系统 OCR（无本地引擎）", p.returncode == 0 and "回退 Windows 系统 OCR" in output,
               f"rc={p.returncode} {output.strip()[:80]}")
    else:
        record("screen auto 回退系统 OCR（无本地引擎）", True, "已安装本地引擎，跳过", skipped=True)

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

    # 22b. 信息源：空库列表与本地 RSS 抓取
    p = cli("feed")
    record("feed 空库列表", p.returncode == 0 and "还没有订阅源" in p.stdout, f"rc={p.returncode}")

    feed_srv = http.server.ThreadingHTTPServer(("127.0.0.1", 0), _FeedHandler)
    feed_port = feed_srv.server_address[1]
    threading.Thread(target=feed_srv.serve_forever, daemon=True).start()
    try:
        p = cli("feed", "--add", f"http://127.0.0.1:{feed_port}/feed.xml", "--name", "离线测试")
        record("feed 新增订阅源", p.returncode == 0 and "已新增订阅源" in p.stdout, f"rc={p.returncode}")
        p = cli("feed", "--run")
        report = json_of(p.stdout)
        record(
            "feed 本地抓取与粗筛",
            p.returncode == 0 and report is not None and report.get("inserted") == 1 and report.get("skipped") == 1,
            f"inserted={report.get('inserted') if report else '?'} skipped={report.get('skipped') if report else '?'}",
        )
        p = cli("feed", "--items")
        items = json_list_of(p.stdout)
        record(
            "feed 精选条目可读",
            p.returncode == 0 and items is not None and len(items) == 1,
            f"count={len(items) if items is not None else '?'}",
        )
        p = cli("feed", "--status")
        health = json_list_of(p.stdout)
        record(
            "feed 源健康状态",
            p.returncode == 0 and bool(health) and health[0].get("status") == "ok",
            f"rc={p.returncode}",
        )
    finally:
        feed_srv.shutdown()
        feed_srv.server_close()

    # 22b2. 本地打分：不配 API Key 也应按相关性排序（重抓一次拿到新条目）
    db_path = os.path.join(work, "data", "memory.db")
    if os.path.exists(db_path):
        conn = sqlite3.connect(db_path)
        conn.execute("UPDATE source_item SET status='raw'")
        conn.commit()
        conn.close()
    p = cli("feed", "--run")
    report = json_of(p.stdout)
    record(
        "feed 无 Key 本地打分",
        p.returncode == 0 and report is not None and report.get("scored", 0) >= 1,
        f"scored={report.get('scored') if report else '?'}",
    )
    p = cli("feed", "--items")
    items = json_list_of(p.stdout) or []
    if len(items) < 2:
        record("feed 本地打分有区分度", True, f"样本仅 {len(items)} 条", skipped=True)
    else:
        in_range = all(0 <= float(x.get("score", 0)) <= 1 for x in items)
        varied = len({round(float(x.get("score", 0)), 4) for x in items}) > 1
        record("feed 本地打分有区分度", in_range and varied, f"count={len(items)} varied={varied}")

    # 22b3. B站 UP 主解析（订阅已移除，只保留解析工具的单元覆盖在 Go 测试里）

    # 22c. 热榜：平台清单、开关与离线解析
    p = cli("hot")
    record("hot 平台清单", p.returncode == 0 and all(k in p.stdout for k in ("bing", "baidu", "zhihu", "bilibili", "toutiao", "douyin", "douban")),
           f"rc={p.returncode}")
    p = cli("hot", "--off", "douyin")
    record("hot 停用平台", p.returncode == 0 and "已停用" in p.stdout, f"rc={p.returncode}")
    p = cli("hot")
    record("hot 停用已生效", "douyin" in p.stdout and "停用" in p.stdout, f"rc={p.returncode}")
    p = cli("hot", "--on", "douyin")
    record("hot 重新启用", p.returncode == 0 and "已启用" in p.stdout, f"rc={p.returncode}")
    p = cli("hot", "--platform", "bing")
    items = json_list_of(p.stdout)
    record("hot 空库单平台查询", p.returncode == 0 and items == [], f"rc={p.returncode}")

    # 22d. 跨平台聚合（离线：用固定样本验证合并逻辑）
    p = cli("hot", "--integrated", "--min-platforms", "2")
    record("hot 整合适配空库", p.returncode == 0 and "原始" in p.stdout, f"rc={p.returncode}")

    # 22e. 推荐偏好：热榜本地打分（无 Key）按关心/不关心词调整排序
    cli("hot", "--refresh", timeout=180)  # 尽力抓取；离线网络不可用时下面按空表判过
    p = cli("hot", "--score", "--interest", "大模型", "--blocked", "明星")
    ranked = json_list_of(p.stdout)
    ok_score = p.returncode == 0 and isinstance(ranked, list)
    detail = f"rc={p.returncode} rows={len(ranked) if isinstance(ranked, list) else 'n/a'}"
    record("hot --score 本地偏好打分", ok_score, detail)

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
        model_dir = os.path.join(gdir, "models", "vosk-model-small-cn-0.22")
        runtime_dir = os.path.join(os.environ.get("LOCALAPPDATA", work), "AI-Memory-Companion", "vosk-runtime")
        log_path = os.path.join(gdir, "data", "app.log")
        # 首启真正会发生的是「内嵌模型自解压到 exe 同目录的 models/」并写出 app.log；
        # Vosk 运行时 DLL 是懒加载（首次使用 ASR 才释放到 vosk-runtime），首启不触发，
        # 这里只把它作为「若已出现」的旁证报告，不作为硬性断言。
        model_ready = False
        while time.time() < deadline:
            if os.path.isdir(model_dir) and sum(len(f) for _, _, f in os.walk(model_dir)) >= 10:
                model_ready = True
                break
            time.sleep(2)
        log_text = ""
        for _ in range(10):
            if os.path.exists(log_path):
                log_text = open(log_path, encoding="utf-8", errors="replace").read()
                break
            time.sleep(2)
        files = 0
        if os.path.isdir(model_dir):
            files = sum(len(f) for _, _, f in os.walk(model_dir))
        runtime_present = os.path.isdir(runtime_dir)
        ok = model_ready and bool(log_text.strip())
        record("GUI 首启自解压（模型）/ 启动", ok,
               f"model_files={files} log={bool(log_text.strip())} runtime={runtime_present}")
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