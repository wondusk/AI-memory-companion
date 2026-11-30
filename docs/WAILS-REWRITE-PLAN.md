# AI Memory Companion · Wails 重写方案（评审稿）

> 状态：待评审 · 版本：v0.1 · 日期：2026-11-30
> 本文只做方案论证，不包含代码改动。
> 体积数据中标注「实测」的，均在本机（Windows / Go 1.27.0 / Wails 2.17.1 / WebView2 158.x）真实构建得出；其余为基于实测的估算。

---

## 0. 摘要

| 问题 | 结论 |
|---|---|
| Wails 重写能把包做多大？ | **功能等价（离线 Vosk + 中文 OCR）约 165 MB 解压 / 105–115 MB zip**；若改用系统 OCR 约 134 MB / 85–95 MB；模型全部按需下载可到 **18–20 MB / 8–10 MB** |
| 相比现状提升多少？ | 解压 **328.7 → ≈165 MB（-50%）**；zip **184 → ≈110 MB（-40%）** |
| 体积大头是什么？ | **模型**：Vosk 115.7 MB + RapidOCR 全语言 80.8 MB，合计约占现状 60%；UI/运行时只占约 30% |
| 建议是否重写？ | **纯为体积：不建议**（先裁模型，1 人日可省约 35 MB zip）。**为现代化 UI / 去 Python 运行时：建议先做 Wails + Python sidecar，再逐模块 Go 化** |
| 全 Go 重写工作量 | **75–90 人日（约 3.5–4.5 人月）**，不含外部依赖联调与设计评审 |
| 最大隐性代价 | WebView2 依赖（Fixed Version >250 MB）；Windows 下内存反而更高（公开基准 private ≈205 MB） |

---

## 1. 背景与目标

### 1.1 现状

- 技术栈：Python 3.13 + PyQt6 + SQLite（WAL），PyInstaller onedir 打包。
- 代码规模：后端约 10,000 行 Python，25 个测试文件 / 151 个离线测试。
- 发行体积（实测）：解压 **328.7 MB**（269 文件），zip **184.45 MB**。
- 架构：白天采集（手动/屏幕/录音/文档）→ 本地脱敏 → 夜间多智能体整合 → 次日间隔复习，图是唯一事实来源。

### 1.2 重写目标

1. UI 现代化：前端技术栈，摆脱 Qt 控件风格与 PyQt6 67 MB 运行时。
2. 去掉 Python 运行时依赖，单 exe 直接运行。
3. 体积可控：提供「精简 / 标准 / 完整」发行通道。
4. 保持隐私边界与图不变量不变：只上传脱敏文本，数据库 schema 不变。

### 1.3 非目标

- 本轮不实现代码。
- 不改变复习算法、数据模型、隐私规则。
- 不追求 `<20 MB` 默认包（需要接受「首启下载模型」的体验变化，作为独立选项）。

---

## 2. 体积测算

### 2.1 实测基准

| 构建 | 磁盘 | zip |
|---|---|---|
| Wails vanilla 空应用（单 exe） | **11.38 MB** | 4.77 MB |
| Wails + `modernc.org/sqlite`（纯 Go） | **15.22 MB** | ≈6.5 MB |
| 现状 PyQt6 / PyInstaller 包 | **328.7 MB** | **184.45 MB** |

> 参考公开基准：Wails 空应用 Windows ≈11 MB；Tauri ≈3 MB；Electron ≈384 MB（均为空应用）。

### 2.2 现状构成与重写后去向

| 组成 | 现状 | Wails 全 Go（功能等价） | 说明 |
|---|---|---|---|
| PyQt6 运行时 | 67.1 MB | 0 | 换成 Wails exe（15–20 MB） |
| Python 运行时 + OpenSSL | 11.7 MB | 0 | Go 内置 TLS/crypto |
| numpy + PIL | 37.0 MB | 0 | 截屏走 Win32；PDF 用纯 Go 库 |
| PyInstaller 杂项 | 15.5 MB | 0 | — |
| Vosk 模型 | 65.1 MB | 65.1 MB | 不可压缩 |
| libvosk + libstdc++ | 50.6 MB | 50.6 MB | Go 走 cgo，DLL 不变 |
| RapidOCR（中文 3 件） | 16.1 + 10.4 + 4.5 + 0.6 | 31.6 MB | 作为 sidecar 原样调用 |
| RapidOCR 其余 5 语言 | 49.2 MB | 0 | 本就不应打进包 |
| **合计** | **328.7 MB** | **≈165 MB** | **zip ≈105–115 MB** |

### 2.3 三档发行目标

| 档位 | ASR | OCR | 解压 | zip（估） | 体验 |
|---|---|---|---|---|---|
| **Lite** | 首启下载（115.7 MB） | Windows 系统 OCR（0） | **18–20 MB** | **8–10 MB** | 首次联网下载模型 |
| **Standard** | 内置 Vosk（115.7 MB） | Windows 系统 OCR（0） | **≈134 MB** | **85–95 MB** | 开箱即用，OCR 依赖系统语言包 |
| **Full** | 内置 Vosk | 内置中文 RapidOCR（31.6 MB） | **≈165 MB** | **105–115 MB** | 与现状功能完全等价 |

> 压缩率测算依据：DLL/exe 约 55%，模型/onnx 约 75%，与现状 184.45/328.7 的整体比例吻合。

---

## 3. 模块映射（Python → Go / Wails）

| # | 现状模块 | 职责 | Go 侧落点 | 迁移难度 |
|---|---|---|---|---|
| 1 | `db.py` | 9 张表、WAL、幂等迁移 | `internal/store`：`database/sql` + `modernc.org/sqlite` | 低 |
| 2 | `config.py` | .env、DB 路径、UTF-8 | `internal/config`：`os.Getenv` + `godotenv` | 低 |
| 3 | `scrub.py` | 手机/邮箱/身份证/姓名脱敏 | `internal/privacy`：`regexp` + 占位符表 | 低 |
| 4 | `capture_text.py` | 归一化、敏感行丢弃、bigram 去重 | `internal/privacy`：`unicode` + 自写 bigram | 低 |
| 5 | `text_utils.py` | 截断、摘要、相似度、切块 | `internal/textutil` | 低 |
| 6 | `llm.py` | Anthropic 兼容 HTTP、JSON 容错、重试 | `internal/llm`：`net/http` + `encoding/json` | 低 |
| 7 | `agent_common.py` | Agent JSON 解析、批量、上限 | `internal/agent` | 低 |
| 8 | `digest_agent.py` | 每日摘要 subagent | `internal/agent/digest` | 中 |
| 9 | `document_reader.py` | 整文档阅读、分段+综合 | `internal/agent/docreader` | 中 |
| 10 | `memory_manager.py` | 简略索引 + detail_requests 两轮决策 | `internal/agent/manager` | 中 |
| 11 | `memory_apply.py` | 单事务写 node/edge/daily_summary | `internal/graph` | 中（事务语义必须逐条对齐） |
| 12 | `agentic_memory.py` | 编排、CLI、摘要回填 | `internal/pipeline` + `cmd/amc` | 中 |
| 13 | `memory.py` | 旧 `--legacy` 整合 | **不迁移**（保留 Python 版或宣布弃用） | — |
| 14 | `review.py` | 间隔阶梯、反馈转移 | `internal/review` | 低（算法可逐行对照） |
| 15 | `scheduler.py` | 到期选择、优先级、出题、缓存 | `internal/scheduler` | 中 |
| 16 | `nightly.py` | 夜间编排 | `internal/nightly` | 低 |
| 17 | `pipeline.py` | 手动文本入口 | `internal/ingest` | 低 |
| 18 | `document_store.py` | 文档去重、pending/attempt/force | `internal/document` | 低 |
| 19 | `import_doc.py` | PDF/DOCX/TXT/MD 抽取与导入 | `internal/import`：`pdfcpu` + `archive/zip` + `encoding/xml` | 中 |
| 20 | `screen_capture.py` | 前台窗口、aHash、排除规则 | `internal/capture/screen`：`x/sys/windows` + GDI | 中高 |
| 21 | `local_ocr.py` | Paddle/Rapid 子进程 JSON 协议 | `internal/ocr/sidecar`（沿用现成 exe） | 低 |
| 22 | `umi_ocr.py` | Umi HTTP 客户端 | `internal/ocr/umi` | 低 |
| 23 | `audio_capture.py` | 麦克风 + 回环 → Vosk | `internal/capture/audio`：cgo Vosk 或 whisper.cpp | **高** |
| 24 | `node_edit.py` | 节点编辑 / LLM 改写 | `internal/memory` | 低 |
| 25 | `pet_controller.py` | 纯状态机 | `internal/pet` + 前端状态 | 低 |
| 26 | `desktop_pet.py` | 桌宠 UI | `frontend/`（Vue 3）+ Wails bindings | 高 |
| 27 | `control_center.py` | 控制中心 UI | `frontend/`（Vue 3）+ Wails bindings | 高 |
| 28 | `memory_chat.py` | 只读对话 | `internal/chat` + `frontend/` | 中 |
| 29 | `review_cli.py` | CLI 复习 | `cmd/amc review`（可选保留 CLI） | 低 |
| 30 | `demo.py` / `setup_*` | 演示与环境安装 | `cmd/amc demo` / `internal/setup` | 低 |

### 3.1 建议的 Go 包结构

```
amc/
├── cmd/amc/                 # CLI（pipeline/nightly/review/import）
├── internal/
│   ├── config/ store/ privacy/ textutil/ llm/
│   ├── agent/{digest,docreader,manager}
│   ├── graph/ scheduler/ review/ nightly/ ingest/ document/ import/
│   ├── capture/{screen,audio} ocr/{sidecar,umi,system}
│   ├── memory/ chat/ pet/ setup/
├── frontend/                # Vue 3 + Vite
├── models/                  # 外置：Vosk 模型（不提交）
├── vendor/ocr_engines/      # 外置：RapidOCR（不提交）
└── build/                   # wails 产物、打包脚本
```

### 3.2 建议的 Wails 绑定面（前端只能通过它访问能力）

```go
type API struct{}
func (a *API) ListNodes(filter Filter) ([]Node, error)
func (a *API) GetNode(id int64) (NodeDetail, error)
func (a *API) SaveNode(req NodeEdit) error
func (a *API) DeleteNode(id int64) error
func (a *API) TodayQueue() ([]Card, error)
func (a *API) SubmitFeedback(nodeID int64, cardType, feedback string) error
func (a *API) SetImportance(nodeID int64, level string) error
func (a *API) ImportDocument(path string, deferIt bool) (Report, error)
func (a *API) RunNightly(date string) (NightlyReport, error)
func (a *API) StartCapture(kind string, opts CaptureOpts) error
func (a *API) StopCapture(kind string) error
func (a *API) Chat(question string) (ChatReply, error)
func (a *API) Stats() (Stats, error)
```

> 前端不直接碰 SQLite；所有写入仍收敛到 `internal/graph` 的单事务入口，与现状 `memory_apply` 的设计一致。

---

## 4. 技术选型建议

| 领域 | 推荐 | 备选 | 理由 |
|---|---|---|---|
| Wails 版本 | **v2（稳定线）** | v3（2026 已发布） | v2 生态/文档成熟，v3 迁移成本未验证 |
| 前端 | **Vue 3 + Vite** | Svelte / React | 生产包 ~100–150 KB，团队上手快 |
| SQLite | **modernc.org/sqlite（纯 Go）** | mattn/go-sqlite3（cgo，+~2 MB，需 MinGW） | 实测 +3.84 MB；无需 C 工具链，交叉编译简单 |
| LLM | `net/http` + `encoding/json` | 官方 SDK | 与现状 stdlib urllib 思路一致，零额外体积 |
| OCR 默认 | **RapidOCR-json sidecar**（沿用） | Windows.Media.Ocr / onnxruntime-go | 零重写、体积不变；系统 OCR 为 Lite 档默认 |
| ASR | **Vosk cgo**（沿用模型） | whisper.cpp（模型更大）/ 云 ASR（违背离线） | 模型与准确率现状持平 |
| 截屏 | `x/sys/windows`（BitBlt + aHash） | 纯 Go 图像库 | 避免 PIL/numpy；Win32 直接调用 |
| PDF | `pdfcpu`（纯 Go） | `go-fitz`（cgo，质量更高但 +体积） | 纯 Go 优先 |
| DOCX | `archive/zip` + `encoding/xml` | — | 标准库即可 |
| 热键 | `RegisterHotKey`（x/sys/windows） | — | 与现状 Ctrl+Alt+E 对齐 |
| 打包 | `wails build` + NSIS / zip + 模型外置 | — | 见第 6 节 |

### 4.1 关键技术风险点

1. **Vosk 的 Go 绑定依赖 cgo**：需要 MinGW-w64 工具链；Windows 下仍需 `libvosk.dll` + `libstdc++-6.dll`（约 50.6 MB）。本机当前 `CGO_ENABLED=0`，需先搭交叉编译环境。
2. **OCR 若改纯 Go（onnxruntime-go）**：需自带 `onnxruntime.dll`（约 15–20 MB）并自写 DB 后处理，工作量与体积都会上升；首版建议继续用 sidecar。
3. **WebView2**：见 6.2。

---

## 5. 数据与兼容

- **schema 完全不改**：继续使用 `SCHEMA_VERSION = 2` 与 `data/memory.db`，表结构、字段、图不变量保持不变。
- **迁移策略**：Go 版首次启动对现有库做只读校验（列/索引/版本），校验通过后直接接管；不通过则提示并停止写入。
- **双跑验证**：阶段 P1–P3 期间，Go 版只读同一份数据库，与 Python 版输出做逐条 diff（节点数、边数、due_at、daily_card 哈希）。
- **占位符映射**：`placeholder_map` 逻辑不变；脱敏后的文本才可出网。
- **兼容性边界**：`--legacy`（`memory.py`）不迁移；如仍需旧路径，保留 Python CLI 作为独立工具。

---

## 6. 打包与分发策略

### 6.1 产物结构（外置模型）

```
AI-Memory-Companion/
├── AI-Memory-Companion.exe     # Wails 单 exe（15–20 MB，含前端资源/SQLite/业务）
├── models/                     # 外置，按需下载
│   └── vosk-model-small-cn-0.22/   (65.1 MB)
├── vendor/ocr_engines/         # 外置
│   └── rapid/                      (31.6 MB，仅中文 3 件)
└── data/                       # 运行时生成
```

不把模型塞进 exe 的原因：a) 首次启动即可判定是否需要下载；b) 模型可独立升级；c) 便于做 Lite/Standard/Full 三档。

### 6.2 WebView2 策略

| 场景 | 做法 | 体积影响 |
|---|---|---|
| Windows 11 / 多数 Win10 | 直接依赖系统 Evergreen Runtime | 0 |
| 缺失且允许联网 | `-webview2 embed` 内置 bootstrapper | **+~150 KB**（官方数据） |
| 内网 / 离线机器 | 单独分发 Fixed Version Runtime | **+250 MB 以上**（微软官方警告） |

> **评审重点**：如果产品必须覆盖无网、无 WebView2 的政企终端，Wails 的体积优势将完全消失，需与 Electron/自带 WebView 方案重新比较。

### 6.3 模型下载器（Lite 档）

- 安装包内置 `manifest.json`：模型名、URL、sha256、解压后大小。
- 首启检测缺失 → 弹窗说明 → 断点续传下载 → 校验 sha256 → 解压到 `models/`。
- 失败可重试；无网时降级为「仅手动文本 + 本地模板出题」。
- 国内分发建议同时提供镜像地址（与现有清华 pip 镜像策略一致）。

### 6.4 代码签名与杀软

- UPX 压缩可再降约 50%，但 Defender 误报率高，**不建议默认开启**。
- 正式发行应做 Authenticode 签名；否则 184→110 MB 的收益可能被「未知发布者」警告抵消。

---

## 7. 实施阶段与工作量

| 阶段 | 内容 | 产出 | 人日 |
|---|---|---|---|
| **P0 骨架** | Wails 项目、Go 包结构、CI、打包脚本、日志 | 可构建的空壳 + Lite/Full 打包流水线 | 5 |
| **P1 数据与基础设施** | store（schema v2 + 迁移校验）、config、privacy、textutil、llm | 可对现有 db 只读校验；脱敏/LLM 单测 | 10 |
| **P2 记忆整合** | digest / docreader / manager / graph / pipeline / nightly | 端到端：segment → node/edge/daily_summary | 15 |
| **P3 复习** | review / scheduler / 卡片缓存 / 编辑 / 记忆助手 | 复习闭环 + 反馈写回 | 10 |
| **P4 采集** | Win32 截屏 + aHash + OCR sidecar + 热键 + 文档导入 + ASR | 四路采集与去重对齐 | 15 |
| **P5 前端** | 桌宠、控制中心、记忆助手（Vue 3） | UI 功能等价 | 20 |
| **P6 测试与发布** | 151 用例迁移、双跑 diff、签名、三档打包 | 发布候选 | 10 |
| **合计** | — | — | **85 人日（约 4 人月）** |

估算区间：75–90 人日。不含外部依赖（Vosk cgo 工具链、WebView2 企业分发）联调与产品设计评审。

### 7.1 渐进路线（推荐）

| 步骤 | 内容 | 人日 | 体积 |
|---|---|---|---|
| S1 | Wails + **Python sidecar**：Python 业务通过本地 HTTP 暴露 API，前端只重写 UI | 15–20 | ≈215–230 MB |
| S2 | 把 store / privacy / llm / review 换成 Go（sidecar 缩小） | 15 | ≈190 MB |
| S3 | 把 agent / scheduler / nightly 换成 Go | 20 | ≈175 MB |
| S4 | 把 capture / import 换成 Go，移除 Python 运行时 | 20 | ≈165 MB |
| S5 | 切 Windows OCR / 模型按需，落 Lite 档 | 10 | ≈20 MB |

> S1 即可上线并验证 UX；每步都可独立回滚，风险显著低于一次性全量重写。

---

## 8. 风险登记

| # | 风险 | 影响 | 缓解 |
|---|---|---|---|
| R1 | WebView2 Fixed Runtime >250 MB | 离线部署体积优势消失 | 明确目标终端；内网单独分发 runtime；保留 PyQt6 版作为备选 |
| R2 | Vosk cgo 需 MinGW，交叉编译/CI 复杂 | 构建不稳定 | 固定工具链镜像；sidecar 进程隔离 ASR |
| R3 | 重写引入行为回归（复习/合并语义） | 数据错乱 | schema 不变 + 双跑 diff + 逐条算法对照测试 |
| R4 | Windows 内存占用上升 | 低配机器体验下降 | 实测基线（private ≈205 MB）；限制 WebView 进程数；提供「轻量模式」 |
| R5 | UPX/未签名被杀软拦截 | 安装失败 | 默认不开 UPX；代码签名 |
| R6 | 前端与后端绑定面膨胀 | 难以维护 | 绑定面限定第 3.2 节 API；写入统一走 graph |
| R7 | 一次性重写周期长、功能冻结 | 迭代停滞 | 采用 7.1 渐进路线 |

---

## 9. 验收标准

1. **体积**：Full ≤120 MB zip；Standard ≤95 MB；Lite ≤10 MB。
2. **功能等价**：手动文本/屏幕/录音/文档四路采集、夜间整合、次日复习、节点编辑、记忆助手全部可用。
3. **数据兼容**：可直接打开现有 `memory.db`，schema v2 校验通过，图不变量成立。
4. **测试**：现有 151 个用例等价迁移并通过；新增双跑 diff 用例。
5. **隐私**：仍只有脱敏文本出网；占位符映射仅存本机；原始音频/截图不落盘。
6. **性能**：缓存完整时启动 <1.5 s；空队列不发起云请求。

---

## 10. 结论

1. **Wails 重写的体积收益是「减半」，不是「数量级」**：328.7 → ≈165 MB（功能等价），因为 60% 的体积是 Vosk 与 OCR 模型。
2. **真正的体积杠杆是模型策略**：中文 OCR 裁剪（-49 MB）+ Windows 系统 OCR + 模型按需下载，三者与是否使用 Wails 无关。
3. **若目标是现代化 UI 与去 Python 运行时**：推荐 **S1（Wails + Python sidecar）先上线**，再按 7.1 逐模块 Go 化。
4. **若目标只是减小安装包**：先在现有 PyInstaller 上裁模型与 Qt 冗余（1 人日，约 -35 MB zip），性价比最高。
5. **决策前必须确认**：目标终端是否保证有 WebView2、是否允许首启联网下载模型、是否接受 Windows 下内存上升。

---

## 附录 A：体积测算明细

### A.1 实测

| 项目 | 数值 | 来源 |
|---|---|---|
| Wails vanilla exe | 11.38 MB | 本机构建 |
| Wails + modernc sqlite exe | 15.22 MB | 本机构建 |
| 现状包解压 | 328.7 MB | Release zip 实测 |
| 现状包 zip | 184.45 MB | GitHub Release |
| Vosk 模型 | 65.1 MB | zip 条目聚合 |
| libvosk + libstdc++ | 50.6 MB | zip 条目聚合 |
| RapidOCR 全语言 | 80.8 MB | zip 条目聚合 |
| RapidOCR 中文 3 件 | 31.6 MB | 条目相加 |

### A.2 估算公式

```
Full   = 20 (exe) + 65.1 (model) + 50.6 (vosk libs) + 31.6 (ocr cn) ≈ 167 MB
Standard = Full - 31.6 ≈ 135 MB
Lite   = 20 MB（模型首启下载）
zip ≈ 0.55 × (exe+libs) + 0.75 × (models)
```

---

## 附录 B：参考

- Wails Windows 指南（WebView2 Download/Embed/Browser/Error、Fixed Version）：https://v2.wails.io/docs/guides/windows/
- Wails WebView2 体积讨论：https://github.com/wailsapp/wails/discussions/736
- 框架体积/内存基准（2026）：Elanis web-to-desktop-framework-comparison；Dawloom Tauri/Electron/WPF 实测
- 现有项目架构：`read1.md`、`CLAUDE.md`、`README.md`