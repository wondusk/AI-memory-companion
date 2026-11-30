# v0.2.0 · Go + Wails 重写版首次发布（草稿）

> 本文件是发布草稿。发布时把它粘到 GitHub Release 描述里，按实际情况删改「已知问题」一节。

## 本次变化

`amc/` 是 **Go + Wails v2 + Vue 3** 的完整重写实现，与 Python 版共用同一份 SQLite schema v2，
可以直接打开旧的 `data/memory.db`。

- 单个 `amc.exe`：模型与 Vosk 运行时压缩内嵌，首启原子解压/释放，**无需 Python、无需外部 DLL**
- GUI 与 CLI 是同一个 exe：`amc ingest / nightly / review / chat / screen / ocr / stats / logs …`
- 系统托盘 + 桌面通知；每日 22:00 自动 nightly（可在概览页关闭）
- todo 截止提醒
- MemoryCopilot 支持「提议修改 / 提议删除」，用户在界面确认后才写库
- OCR 引擎一键下载部署（RapidOCR / PaddleOCR），未部署时自动回退 Windows 系统 OCR
- 运行日志 `data/app.log`，概览页可直接打开数据目录 / 日志
- 采集、脱敏、agentic 整合（摘要 → 记忆管理 → 详情请求）、间隔复习、卡片缓存、PDF/DOCX/TXT/MD 导入
  全部与 Python 版对齐；旧两步整合保留为 `--legacy`

体积对比（详见 `amc/README.md`）：

| 口径 | Python 版 | 本版 |
|---|---|---|
| 分发包 | 184.45 MB（zip） | 约 55.3 MB（NSIS 安装包）/ 62.5 MB（便携 zip） |
| 程序本体 | 328.7 MB | 111.8 MB（模型 + Vosk 运行时内嵌） |

## 下载

- `AI-Memory-Companion-Setup-0.2.0.exe` —— 双击安装（按用户安装，无需管理员）
- `AI-Memory-Companion-0.2.0-portable.zip` —— 解压即用（首启会解压模型到 `models/`）

安装/卸载参数：`/S` 静默安装、`/D=路径` 指定目录；`uninstall.exe /S` 静默卸载（默认保留 `data/ models/ .env`），
`uninstall.exe /S /PURGEDATA` 连数据一起删。

## 从 v0.1.0（Python 版）升级

- 数据库：schema v2 兼容，把旧 `data/memory.db` 放进新安装目录的 `data/` 即可
- 配置：API Key 写在 exe 同目录 `.env`（界面可填）；重装不会覆盖已有 `.env`
- 模型：内嵌版首启会自动解压；如果你之前手动准备的 `models/vosk-model-small-cn-0.22` 还在，会直接复用
- OCR 引擎：不再从 `vendor/` 读取，改用「采集页 → 下载并部署 Rapid」，或继续用 Windows 系统 OCR

## 已知问题（发布前逐条确认）

- **升级/新安装后可能"丢失已配置的语音模型"**：待修（见 PR 讨论）。临时规避：安装前把旧 `models/` 与 `.env` 备份，安装后放回。
- 语音识别依赖 cgo 构建（`-tags vosk`）；默认构建不含录音
- Windows 系统 OCR 后端会短暂写入 `%TEMP%\amc-ocr-*.png`、`amc-ocr-*.ps1`（用完即删）
- 依赖系统 WebView2（Win11 自带；Win10 多数已安装，缺失时会提示下载）
- 桌宠为 Vue 卡片界面，没有原 Python 版的立绘动画 / 窗口位置记忆

## 校验

```powershell
Get-FileHash AI-Memory-Companion-Setup-0.2.0.exe -Algorithm SHA256
Get-FileHash AI-Memory-Companion-0.2.0-portable.zip -Algorithm SHA256
```

## 构建（维护者）

```powershell
# 全内嵌单文件（需要 Go 1.26+、Node 18+、Wails CLI、Zig、third_party/vosk 运行时 DLL）
powershell -ExecutionPolicy Bypass -File amc/packaging/build-embedded.ps1
powershell -ExecutionPolicy Bypass -File amc/packaging/package.ps1        # 便携 zip
powershell -ExecutionPolicy Bypass -File amc/packaging/build-installer.ps1 # NSIS 安装包
```
