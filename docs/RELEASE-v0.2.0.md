# v0.2.0 · Go + Wails 重写版首次发布

`amc/` 是 **Go + Wails v2 + Vue 3** 的完整重写实现，与 Python 版共用同一份 SQLite schema v2，
可以直接打开旧的 `data/memory.db`。

## 下载

| 文件 | 大小 | SHA256 |
|---|---|---|
| `AI-Memory-Companion-0.2.0-portable.zip` | 62.46 MB | `842D51E44845C2B5270546E7898CD5EA10A1C8D3E7BD1CF80AB66119D0B719AC` |

解压后双击 `amc.exe` 即可（首次启动会把内嵌的语音模型解压到 `models/`，约 65 MB，稍等十几秒）。
不需要安装 Python，也不需要额外下载 DLL；只依赖系统自带的 WebView2（Win11 自带，Win10 多数已装）。

## 本次变化

### 新增（相对 v0.1.0 的 Python 版）

- 单个 `amc.exe`：语音模型与 Vosk 运行时压缩内嵌，首启原子解压/释放，**无外部 DLL 依赖**
- GUI 与 CLI 是同一个 exe：`amc ingest / nightly / review / chat / screen / ocr / stats / logs …`
- 系统托盘 + 桌面通知；每日 22:00 自动 nightly（可在概览页关闭）
- todo 截止提醒
- MemoryCopilot 支持「提议修改 / 提议删除」，用户确认后才写库
- OCR 引擎一键下载部署（RapidOCR / PaddleOCR），未部署时自动回退 Windows 系统 OCR
- 运行日志 `data/app.log`；概览页可直接打开数据目录 / 日志

### 修复

- **模型目录替换改为原子操作**：替换失败会回滚，不再出现「新安装/升级后丢失已配置模型」
- 模型可用性改为校验关键文件 + marker，解压中断的半成品目录不会再被当成可用模型
- 应用根目录不再因为「当前目录恰好有 go.mod」而漂移（只有 `go run`/`go test` 临时构建才回退当前目录）
- 安装器不再生成 `.env.preinstall` 明文备份（安装包本来就不会覆盖 `.env`）
- 版本号统一为 0.2.0 并从 `installer.nsi` 单点读取

### 仓库

- 新增 CI：Python 测试 / `go vet` / `go test` / 前端构建
- 新增 `THIRD_PARTY_NOTICES.md`（Vosk、RapidOCR/PaddleOCR、Nunito、WebView2 等许可）
- 新增 `CHANGELOG.md`、`CONTRIBUTING.md`、本发布说明
- 根 `README.md` 增加「两种实现」对照；修正 `.gitignore` 乱码注释

## 从 v0.1.0（Python 版）升级

- 数据库：schema v2 兼容，把旧 `data/memory.db` 放进新目录的 `data/` 即可
- 配置：API Key 写在 exe 同目录 `.env`（界面「概览 → API Key」可填），重装不会覆盖
- 模型：内嵌版首启自动解压；旧的 `models/vosk-model-small-cn-0.22` 可直接拷过来复用
- OCR：不再读 `vendor/`，用「采集页 → 下载并部署 Rapid」，或直接用 Windows 系统 OCR

## 已知限制

- 录音需要 cgo 构建（发布版已包含）；系统回环依赖 WASAPI，无回环设备时「两者」模式自动降级为仅麦克风
- 系统 OCR 后端会短暂写 `%TEMP%\amc-ocr-*.png` / `amc-ocr-*.ps1`（用完即删）
- 依赖系统 WebView2
- 桌宠为 Vue 卡片界面，没有 Python 版的立绘动画与窗口位置记忆
- 相似检索是 bigram + 词项混合评分，尚未接本地 embedding

## 校验

```powershell
Get-FileHash .\AI-Memory-Companion-0.2.0-portable.zip -Algorithm SHA256
# 842D51E44845C2B5270546E7898CD5EA10A1C8D3E7BD1CF80AB66119D0B719AC
```

## 构建（维护者）

```powershell
cd amc
powershell -ExecutionPolicy Bypass -File packaging/build-embedded.ps1   # 单文件全内嵌 exe
powershell -ExecutionPolicy Bypass -File packaging/package.ps1          # 便携 zip
powershell -ExecutionPolicy Bypass -File packaging/build-installer.ps1  # NSIS 安装包（需 NSIS）
```

本次发布由 Go 1.27.0 + Wails v2.17.1 + Zig 0.13.0 构建，`go vet ./...`、`go test ./...` 全绿。
