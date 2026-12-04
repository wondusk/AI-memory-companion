# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Overview

An AI memory companion (Windows desktop, PyQt6). It captures screen text and audio during the day, consolidates it into a long-term memory graph at night, then quizzes the user the next day with feedback-driven spaced repetition.

> **两个实现，后续只做 Go**：`amc/` 是 Go + Wails v2 + Vue 3 版，**是唯一在维护的产品与 schema owner**（SQLite 迁移到 v10，schema 版本号只由它演进）。`backend/` 是 Python + PyQt6 原版，**已冻结（FROZEN）**，仅作参考实现与独立库实验保留，不再演进 schema（其 `SCHEMA_VERSION=3` 属历史；它与 Go 共用 `schema_meta.version` 但 v3 语义不同，切勿让二者写同一份库）。改动 `amc/` 时以 `amc/README.md`、`amc/go.mod` 为准；`amc/` 的测试是 `go test ./...`，前端是 `amc/frontend`（Vite + Vue 3）。


`AI 记忆增强伙伴：系统设计方案.docx` at the repo root is the authoritative product/architecture spec. Milestone 1 — manual text → local scrubbing → cloud LLM consolidation → SQLite memory graph — the review closed loop (queue → generated card → feedback → reschedule), pre-generated daily cards, private PaddleOCR-json/RapidOCR-json screen capture, local Vosk audio capture, and a simple PyQt6 desktop pet are implemented in `backend/`.

The default consolidation path is now agentic: a daily digest subagent, a whole-document reader, and a memory manager that sees only brief node summaries and can request full details on demand. The old two-call `memory.consolidate` path remains available via `--legacy`.

`backend/memory_chat.py` adds a read-only foreground MemoryCopilot: a multi-turn chat agent over the same memory tools (search/get/list_due/list_recent), with citations and a thinking-enabled/fast-fallback loop. It is exposed as the control center “记忆助手” tab and a `python -m backend.memory_chat` CLI.

## Commands

```bash
python -m pip install -r requirements.txt   # see mirror note below
python -m pytest -q                          # 151 tests, fake LLM/Umi, no API calls
python -m backend.pipeline --text "今天学了洛必达法则……"       # agentic digest + manager
python -m backend.pipeline --text "..." --legacy              # old two-call path
python -m backend.pipeline --file notes.txt --date 2026-11-11 --name 张三
python -m backend.pipeline --list-nodes
python -m backend.node_edit --list           # inspect nodes
python -m backend.node_edit --id 3 --show    # full node detail + edges + summary
python -m backend.node_edit --id 3 --title "..." --content "..."
python -m backend.node_edit --id 3 --summary "..." --content "..."
python -m backend.node_edit --id 3 --instruction "..."  # LLM rewrite
python -m backend.import_doc --pick          # file picker, any location
python -m backend.import_doc notes.pdf       # whole-document agentic import
python -m backend.import_doc notes.pdf --defer   # pending document for nightly
python -m backend.import_doc notes.pdf --force   # reprocess a duplicate
python -m backend.import_doc notes.pdf --legacy  # old 4000-char chunk path
python -m backend.agentic_memory --show-index        # what the manager initially sees
python -m backend.agentic_memory --backfill-summaries  # LLM-backfill node briefs
python -m backend.memory_chat                # read-only MemoryCopilot chat
python -m backend.memory_chat --question "我最近学了什么？"
python -m backend.control_center             # centralized PyQt6 dashboard
python -m backend.review_cli                 # interactive review, LLM-generated cards
python -m backend.review_cli --list          # show questions and answers only
python -m backend.review_cli --offline       # local template cards, no API call
python -m backend.nightly                    # pending documents + daily segments + tomorrow's cards
python -m backend.nightly --date 2026-11-13  # treat 11-13 as "tonight"; cards are for 11-14
python -m backend.nightly --legacy           # old two-call consolidation
python -m backend.nightly --offline          # skip consolidation, local-template cards only
setup.bat                                    # one-click deps + .env + OCR + Vosk
python -m backend.setup_all --check          # check deps/env/OCR/Vosk
start.bat                                    # Windows one-click menu (pet/demo/capture/tests)
start_demo.bat                               # rebuild demo DB and launch the pet
python -m backend.desktop_pet                # frameless always-on-top PyQt6 pet
python -m backend.desktop_pet --offline
python -m backend.desktop_pet --smoke-test --screenshot shot.png
python -m backend.setup_local_ocr --check           # private Paddle/Rapid engines present?
python -m backend.local_ocr --check                 # engine, mkldnn, thread count
python -m backend.screen_capture --self-test        # capture + local OCR self-test
python -m backend.screen_capture --once --dry-run   # one capture, no DB write
python -m backend.screen_capture --interval 2       # foreground-window loop (default 2s)
python -m backend.screen_capture --ocr-engine rapid # private Rapid engine
python -m backend.screen_capture --ocr-backend umi  # optional user Umi HTTP
python -m backend.screen_capture --full-screen      # whole screen (higher privacy risk)
python -m backend.audio_capture --list-devices
python -m backend.audio_capture --wav data/asr_test.wav --dry-run --show-text
python -m backend.audio_capture --once --seconds 10
python -m backend.audio_capture --source both       # mic + system loopback
```

Direct PyPI access fails with an SSL EOF error on this machine; use the Tsinghua mirror:

```bash
python -m pip install -r requirements.txt -i https://pypi.tuna.tsinghua.edu.cn/simple
```

## Architecture

Default agentic pipeline (`backend/pipeline.py::ingest_text`, `backend/agentic_memory.py`):

1. `backend/scrub.py` masks phone/email/ID-card/known names with stable placeholders; bank-card numbers are dropped per the design doc. Only masked text leaves the machine.
2. **Daily digest subagent** (`backend/digest_agent.py`) compresses the day's pending segments into `MemoryPart`s. It does not see or write the memory graph. Large days are batched by character budget and merged.
3. **Memory manager** (`backend/memory_manager.py`) first sees only a compact index: node id/type/title/summary/importance/updated_at. It may return `detail_requests`; the orchestrator then loads full `content` + edges for those ids and makes a second, final decision call. The API is stateless; this explicit loop is the “fetch detailed memory” tool.
4. `backend/memory_apply.py` applies create/merge/link/ignore/supersede in one transaction, writes node/edge/daily_summary, and marks segments `processed = 1` only on success. Merge triggers natural review. The old `backend/memory.py::consolidate` path is still available via `mode="legacy"` / `--legacy`.
5. `backend/document_reader.py` reads a whole PDF/DOCX/TXT/MD as one logical document agent. Small documents use one call; larger ones use section digests plus one synthesis call. Documents are stored in the `document` table with sha256 dedup and `pending`/`processed` status; `--defer` and failed imports leave a pending document for nightly.

Legacy pipeline: `backend/memory.py::consolidate` runs two LLM calls — extract candidates, then decide create/merge/link/ignore/supersede — with local top-5 bigram-Jaccard retrieval in between. Tests cover this path; it is the `--legacy` fallback.

Supporting modules:

- `backend/db.py` — SQLite schema: `segment`, `daily_summary`, `node`, `edge`, `review_log`, `placeholder_map`, `consolidation_report`, `daily_card`, `document`, `chat_source`, and `chat_message`. `node` has `summary`, `document_id`, `part_index`; `segment` has `document_id` and `chat_meta` for document/chat provenance. `SCHEMA_VERSION = 3`; `init_db` runs idempotent `ALTER TABLE` migrations for v1 (summary/document columns) and v2 (`segment.chat_meta`) databases. Migration leaves old `summary` values empty; the manager index falls back to a content snippet, and `--backfill-summaries` fills them via LLM.
- `backend/agent_common.py` — shared agent JSON parsing, caps, batching, and `DISABLE_THINKING`. Agent calls use `max_tokens=32768` and `thinking={"type":"disabled"}` because DeepSeek flash otherwise spends the output budget on hidden reasoning and truncates JSON.
- `backend/memory_apply.py` — shared graph-write layer used by both legacy and agentic paths; `MemoryPart`/`MemoryUpdate`/`ConsolidationReport`, `insert_node`, `ensure_day_node`, and `apply_updates` (single transaction).
- `backend/digest_agent.py` — daily digest subagent (`DIGEST_SYSTEM`, optional batch merge).
- `backend/document_reader.py` — whole-document reader (`DOC_SINGLE_SYSTEM`, section + synthesis prompts); hierarchical fallback for large documents.
- `backend/memory_manager.py` — brief node index, `MANAGER_FIRST_SYSTEM` / `MANAGER_FINAL_SYSTEM`, detail-request loop, decision parsing.
- `backend/document_store.py` — `document` table CRUD, masked sha256 dedup, `sections_json`, pending documents, attempts/errors, `--force` reset.
- `backend/agentic_memory.py` — orchestrator (`consolidate_day`, `process_document`, `backfill_summaries`), CLI `--backfill-summaries` / `--show-index`, `make_agent_llm` (≥90s timeout).
- `backend/memory_chat.py` — read-only MemoryCopilot. Multi-turn chat with explicit JSON tools (`search_nodes`, `get_node`, `list_due`, `list_recent`, `answer`), node citations, conversation history, 120s timeout, thinking-enabled first attempt with automatic fast-mode fallback. No writes yet.
- `backend/review.py` — interval ladder `1,3,7,14,30,60,120`, feedback transitions, natural review.
- `backend/scheduler.py` — `select_due` / `get_today_queue` / `prepare_daily_cards` / `submit_feedback` / `set_node_importance` / `delete_node`. Queue priority is `(overdue / interval) × (0.5 + importance)` weighted by lapses; at most 8 cards/day. Card types map by step: 0-2 clue, 3 cloze, 4-5 scenario, 6 relation. `CARD_SYSTEM` asks for concrete, contextual questions (specific people/times/steps/conditions), not abstract “list the key points” prompts; the payload includes `node_type`. `get_today_queue` prefers `daily_card` rows whose `step` and `content_hash` still match the node; missing cards are generated by the LLM or local templates (fallback questions include a content snippet). Passing `llm=None` uses local templates. Importance below 0.3 clears `due_at`; deletion cascades edges/review_log/daily_card and cleans `daily_summary.node_ids`.
- `backend/nightly.py` — nightly orchestrator. Default agentic mode first processes pending `document` rows (attempts < 3), then every date with `processed = 0 AND document_id IS NULL` segments, then calls `prepare_daily_cards` for the day after `--date` (default today). `--legacy` runs the old consolidation and warns about pending documents. Card generation failure falls back to local templates and is reported.
- `backend/node_edit.py` — user-facing node editing API/CLI. `update_node` edits title/content/summary/type/importance/status directly; `edit_node_with_llm` masks the instruction and node, asks the LLM for a complete replacement node, and applies it. Title/content edits invalidate `daily_card`; content/title edits clear `summary` unless a new one is supplied, so the index falls back or a backfill can regenerate it. `node_detail` returns fields plus summary and in/out edges. `delete_node` cascades edges/review_log/cards.
- `backend/import_doc.py` — imports PDF/DOCX/TXT/Markdown from any path; `--pick` opens a Qt file picker. Default agentic mode extracts page-labelled sections (`extract_sections`), masks the whole document locally, dedups by masked sha256, stores a `document` row + document segments, then runs `document_reader` → `memory_manager` → `memory_apply`. `--defer` returns a pending document for `nightly`; `--force` reprocesses a duplicate and reuses `(document_id, part_index)` nodes; duplicate processed documents are skipped. `--legacy` retains the old ~4000-char chunk path with per-chunk error handling. `make_import_llm` uses at least a 90-second timeout. Scanned PDFs without a text layer are rejected with an OCR hint.
- `backend/control_center.py` — centralized PyQt6 dashboard. Overview shows counts and quick actions; memory tab searches/browses/edits/deletes nodes and reuses `EditNodeDialog`; “记忆助手” tab runs the read-only MemoryCopilot; capture tab selects the OCR backend (`local` / `windows` / `umi`) and engine, starts/stops screen/audio subprocesses via `QProcess`, and triggers a one-shot screenshot using the selected backend; guide tab documents features. Worker threads handle text ingest, document import, nightly runs, and chat. `--smoke-test --screenshot` verifies the UI.
- `backend/review_cli.py` — interactive loop: question → reveal → `1/2/3` feedback; writes `node` review fields and `review_log` in one transaction.
- `backend/pet_controller.py` — Qt-free state machine (`load`, `current`, `reveal`, `feedback`, `skip`, `set_importance`, `delete_current`), unit-tested separately.
- `backend/desktop_pet.py` — PyQt6 frameless, always-on-top pet. Card loading/generation runs in a one-shot `CardWorker(QThread)` with its own SQLite connection. The worker emits cached/local cards immediately (`local_ready`), skips the LLM entirely when the queue is empty or every card came from `daily_card`, and only then tries cloud generation for missing cards; cloud cards replace the local ones only if the user has not started answering. On failure/timeout it keeps the local cards. UI state lives in `DesktopPet`; the 540×600 header shows the current date, and the review card follows the control-center light style without the old animated face. Each card shows a “type · topic” badge, a concrete question, answer/hint area, and 很重要/重要/一般/不重要 buttons; “不重要” offers a top-most confirmation dialog to delete the node. A “修改” button opens `EditNodeDialog` (title/content/type/importance, plus an AI rewrite field that runs in `EditWorker`); saving refreshes the local queue without cloud card generation. `HotkeyWorker` registers global `Ctrl+Alt+E`; `ScreenshotWorker` runs `python -m backend.screen_capture --once --ocr-backend local` for a manual foreground-window OCR ingest. `--smoke-test` forces offline mode, skips the hotkey, and auto-quits.
- `backend/capture_text.py` — shared capture-text cleanup for both screen and audio: CJK-space normalization, sensitive-line dropping (passwords/keys/JWTs/card numbers), character-bigram similarity, `scrub.mask`, and insertion of `segment(source=..., processed=0)`. Audio dedup spans `microphone`/`system` so the same utterance is not stored twice; screen dedup only compares screen segments.
- `backend/screen_capture.py` — automatic screen reading. Captures the foreground window's client area every 2 seconds by default (full screen with `--full-screen`), OCRs it only when a 16×16 aHash indicates the frame changed, then hands the text to `capture_text` for sensitive-line dropping, masking, and insertion. Default backend is `local` (project-private engine); `umi` uses the user's HTTP service and `windows` uses Windows.Media.Ocr/PyWinRT. Screenshots stay in memory. Default exclusions live in `DEFAULT_TITLE_KEYWORDS` / `DEFAULT_PROCESSES`; `data/screen_exclusions.json` appends rules. `--dry-run`, `--show-text`, and `--self-test` support manual verification. No tray indicator or pause hotkey yet.
- `backend/local_ocr.py` — private OCR engines. Launches `vendor/ocr_engines/paddle/PaddleOCR-json.exe` or `vendor/ocr_engines/rapid/RapidOCR-json.exe` as a hidden subprocess, speaks JSON over stdin/stdout, and passes Paddle `--enable_mkldnn=true` by default. Independent of any user-installed Umi-OCR (no shared ports/settings/processes). `--engine-dir`, `LOCAL_OCR_PADDLE_DIR`, and `LOCAL_OCR_RAPID_DIR` override locations; `--no-mkldnn` disables Paddle acceleration.
- `backend/setup_local_ocr.py` — copies Umi's `win7_x64_PaddleOCR-json` / `win7_x64_RapidOCR-json` plugin folders into gitignored `vendor/ocr_engines/`; `--check` verifies installation.
- `backend/umi_ocr.py` — optional Umi-OCR HTTP client for users who prefer their own running instance. `get_options` detects Paddle vs Rapid from option keys; `--ocr-engine` selects `UMI_OCR_PADDLE_URL` / `UMI_OCR_RAPID_URL` or verifies the active single-instance plugin. `read_mkldnn`/`set_mkldnn` inspect or write `UmiOCR-data/.settings` (`ocr.<plugin>.enable_mkldnn`); Paddle defaults to true, Rapid has no mkldnn. The HTTP API cannot switch engines per request, so both engines require either a GUI plugin switch or two ports/installs.
- `backend/audio_capture.py` — microphone + WASAPI loopback capture via `soundcard`, streamed as 16 kHz mono PCM into Vosk (`vosk-model-small-cn-0.22` by default). Vosk endpointing handles utterance boundaries and silence; one worker thread per source feeds the same model. Final transcripts go through `capture_text`. Audio never touches disk. `--wav` transcribes a 16 kHz mono WAV without a microphone; `--list-devices` and `--source` choose endpoints. Model lives under gitignored `models/`; see USAGE.md for download.
- `backend/llm.py` — `DeepSeekClient` over DeepSeek's Anthropic-compatible HTTP API using stdlib `urllib` (deliberately not the `anthropic` SDK: importing it costs ~8s on this machine). `complete_json` tolerates code fences/prose and retries once. Transient SSL EOF/connection errors and HTTP 429/5xx are retried twice with 1.5s/3s backoff.
- `backend/config.py` — loads `.env`, resolves the DB path (`MEMORY_DB`, default `data/memory.db`), configures UTF-8 stdio.

Graph invariants:

- One `day` node per date; every memory node gets a `part_of` edge to it.
- A document creates one `concept` overview node (`document_id`, `part_index=0`) and part nodes (`part_index=1..N`); parts also get a `part_of` edge to the overview.
- `status` is `active` / `archived` / `superseded`; only active nodes are retrieved.
- `due_at` is `NULL` for `todo`, `person`, `day`, and nodes with importance < 0.3.
- New reviewable nodes start at `step = 0` and are due the next day.

## LLM configuration

`.env` (gitignored) supplies `ANTHROPIC_AUTH_TOKEN`, `ANTHROPIC_BASE_URL` (DeepSeek's Anthropic-compatible endpoint), and `DEEPSEEK_MODEL`. Optional: `DEEPSEEK_MAX_TOKENS` (default 4096) and `DEEPSEEK_TIMEOUT` (default 30 seconds; on timeout the pet falls back to local templates). Agentic calls override both per request: `max_tokens=32768`, `thinking={"type":"disabled"}` (the flash model otherwise spends the output budget on hidden reasoning and truncates JSON), and agent entry points use at least a 90-second timeout.

**The model must be one the API key can access.** This key rejects `deepseek-chat` with a 403; `deepseek-flash` works. To inspect what is available:

```bash
python -X utf8 -c "
import json, os, urllib.request
from dotenv import load_dotenv
load_dotenv('.env')
req = urllib.request.Request(
    os.environ['ANTHROPIC_BASE_URL'].rstrip('/') + '/v1/models',
    headers={'x-api-key': os.environ['ANTHROPIC_AUTH_TOKEN'],
             'anthropic-version': '2023-06-01'},
)
print([m['id'] for m in json.load(urllib.request.urlopen(req))['data']])
"
```

Privacy boundary: only masked text is sent to the cloud. Raw names live only in `placeholder_map` (local SQLite); screen screenshots, raw OCR text, raw audio, and raw transcripts are never persisted. The default private OCR engine runs as a local child process and receives screenshots over stdin (the optional Umi HTTP backend uses `127.0.0.1`); neither is a cloud service. `.env`, `data/`, `models/`, `vendor/`, and `*.db` are gitignored. Never commit real keys or unmasked content.

Screen capture defaults to the foreground window's client area, so background password managers/banking pages are not read; `--full-screen` deliberately lifts that restriction. Exclusions match window title and process name. Lines containing passwords, API keys, JWTs, private keys, long tokens, or card numbers are dropped entirely before `scrub.mask` runs. Audio is streamed in memory and discarded after Vosk produces text; microphone/system duplicates are removed by text similarity.

## Testing

Tests live in `tests/` (151 total) and inject `FakeLLM` objects / a fake Umi HTTP server, so they never hit the network. `pytest.ini` puts the repo root on `PYTHONPATH`. The LLM-facing code path is only exercised by running a CLI against the real endpoint. UI verification: run the control center with `--smoke-test --screenshot <path>` or the pet with the same flags (the pet forces offline card generation and skips the global hotkey).

## Nightly card cache

`python -m backend.nightly` is the normal end-of-day step: it processes pending documents, agentically consolidates unprocessed daily segments, then writes the next day's cards to `daily_card`. The next day the pet and `review_cli` read those rows directly; the pet only contacts the cloud when a due node has no valid cached card. Cache rows are invalidated by a `step` change or a change to `title`/`content` (sha256 fingerprint; `summary` is not part of the card hash). Running nightly twice replaces, rather than duplicates, the target date's rows.

## Not implemented yet

Higher-accuracy Whisper ASR, spaCy entity scrubbing, local embeddings, `memory.query`, native tool/function calling (the manager and MemoryCopilot use explicit JSON tool loops), MemoryCopilot write permissions, document deletion/archival, system-tray/auto-start integration, automatic nightly scheduling, and capture pause/indicator controls. `todo` nodes do not yet get deadline reminders.
