# Wails (Go + Vue) 重写版说明

本 PR 在原 Python 版之外新增 `amc/` 目录：一个 **Go + Wails v2 + Vue 3** 的完整重写实现，与原版共用同一份 SQLite schema v2（可直接打开旧的 `data/memory.db`）。

## 为什么

- 原版需要 Python 运行时 + PyQt6，Release 分发包 184 MB；
- 重写后是单个 exe（模型与 ASR 运行时内嵌），安装包 55 MB，无需 Python 环境；
- 白天采集 → 本地脱敏 → 夜间多智能体整合 → 次日间隔复习的完整闭环保持不变。

## 目录结构

```
amc/
├── main.go / app.go          Wails 窗口与绑定 API
├── cmd/amc/                  CLI 入口（与 GUI 共用同一 exe）
├── internal/
│   ├── store/                SQLite schema v2、迁移与索引
│   ├── privacy/              脱敏、敏感行丢弃、采集清洗
│   ├── graph/                唯一图写入层（单事务）
│   ├── agent/                摘要 / 文档阅读 / 记忆管理 / 索引缓存
│   ├── legacy/               旧的两步整合路径
│   ├── pipeline/             整合编排、摘要回填
│   ├── review/ scheduler/    间隔阶梯 1/3/7/14/30/60/120、卡片缓存、反馈写回
│   ├── importdoc/            PDF（逐页 [[p.N]]）/DOCX/TXT/MD 导入
│   ├── ocr/                  PaddleOCR/RapidOCR 子进程、Windows 系统 OCR、Umi HTTP、引擎一键部署
│   ├── capture/              前台窗口截屏 + aHash + 入库
│   ├── asr/                  Vosk（运行时动态加载 libvosk，无静态导入）
│   ├── memory/               节点编辑、详情、MemoryCopilot 提议修改
│   ├── schedule/ hotkey/ tray/ demo/ logging/
│   └── assets/               模型与 Vosk 运行时的内嵌、解压、按需下载
├── frontend/                 Vue 3 + Vite（概览/记忆库/记忆助手/采集/功能说明/桌宠）
└── packaging/                构建、打包、安装器与验证脚本
```

## 体积对比

| 口径 | 原版 Python | 本实现 |
|---|---|---|
| 分发包 | 184.45 MB（zip） | **55.3 MB**（NSIS 安装包）/ 62.5 MB（便携 zip） |
| 程序本体（解压） | 328.7 MB（含 Python + PyQt6 + 引擎 + 模型） | **111.8 MB**（模型 + Vosk 运行时压缩内嵌） |
| 配齐 + RapidOCR 引擎 | 328.7 MB | 319.4 MB |
| 仅用 Windows 自带 OCR | 328.7 MB | 228.4 MB |

技术点：

- `libvosk` 官方只提供导入库，静态链接不可行；改为 `LoadLibraryExW` + `GetProcAddress` 运行时加载，exe 导入表只剩 KERNEL32/UCRT，**删除全部 DLL 也能启动**。
- 语音模型（41.9 MB zip）与 Vosk 运行时（51.5 MB）用 `go:embed` 内嵌，首启原子解压/释放。
- cgo 部分（录音 miniaudio）用 Zig 静态链接，`-s -w -H windowsgui` 生成无控制台窗口的 GUI 子系统 exe。

## 功能对照

采集（前台窗口 OCR / 麦克风 / 系统回环）/ 本地脱敏 / agentic 整合（摘要 → 记忆管理 → 二次详情）/ legacy 两步整合 / 间隔复习与卡片缓存 / 夜间任务与每日定时 / PDF·DOCX·TXT·MD 导入（PDF 保留页码）/ 节点编辑与 AI 改写 / MemoryCopilot / 全局热键 / 系统托盘 / 桌宠复习 / 演示数据 / CLI 全套。

## 构建

```bash
# 默认（纯 Go，无 cgo）
wails build -clean
go build -o build/bin/amc-cli.exe ./cmd/amc

# 单文件全内嵌（需要 Zig 与 third_party/vosk 运行时 DLL；二进制不入库）
powershell -ExecutionPolicy Bypass -File packaging/build-embedded.ps1
powershell -ExecutionPolicy Bypass -File packaging/package.ps1
powershell -ExecutionPolicy Bypass -File packaging/build-installer.ps1
```

依赖：Go 1.26+、Node 18+、Wails CLI v2；cgo 构建需要 Zig（`winget install -e --id zig.zig`）。

## 验证

- `go vet ./...` 无告警；`go test ./...` 11 个包通过
- `packaging/verify-offline.py`：25 项离线端到端（脱敏、导入、索引、复习、OCR、转写、GUI 启动、单 exe CLI 分流）
- `packaging/verify-cloud.py`：16 项真实云端（agentic 整合、云端出题、反馈阶梯、PDF 整文档阅读、MemoryCopilot、AI 改写），内置限流节流

## 已知差异

- 桌宠为 Vue 卡片式界面，没有原版的立绘动画、窗口位置记忆与吸附角落
- 未使用原生 function calling，仍为显式 JSON 工具循环
- 相似检索为 bigram + 词项混合评分，未接本地 embedding

## 不入库的二进制

`models/`、`third_party/`、`internal/assets/vosk-model.zip`、`internal/assets/vosk-dlls/`、`build/bin/`、`dist/` 均在 `.gitignore` 中；构建脚本会提示如何获取。
