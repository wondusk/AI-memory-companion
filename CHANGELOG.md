# 更新日志

## 未发布

### 构建与维护

- 版本号唯一来源改为 `amc/wails.json` 的 `info.productVersion`：打包与安装器脚本自动读取并校验，NSIS 通过 `/DAPP_VERSION` 传入，Release 工作流校验 tag / 手动输入与之一致
- `setup.bat` 安装依赖时依次尝试清华、阿里云、腾讯云和官方 PyPI，某个镜像不可用时自动换下一个；可用 `AMC_PIP_INDEX_URL` 指定固定镜像
- CI 的「前端 dist 是否最新」检查改为强制（忽略行尾差异），前端改动忘记提交 `frontend/dist` 会直接失败
- 新增 Go 核心包测试：`internal/agent`（摘要解析/分批合并/详情请求/文档阅读）、`internal/pipeline`（日期筛选/整合写图/文档导入/摘要回填）、`internal/nightly`（离线卡片/云端整合/legacy 待处理文档提示）

## v0.2.1 — 2026-11-30

### 修复

- **保存 API Key 不再覆盖已配置的模型与网关**：界面表单以前预填默认值，点保存会把 DEEPSEEK_MODEL / ANTHROPIC_BASE_URL 改回默认；现在只覆盖明确填写的字段，留空即保留原值，写前备份 .env.bak
- 概览页预填当前配置，并新增「测试连接」按钮（TestLLM），直接验证 key / 模型 / 网关

### 发布

- Release 同时提供 NSIS 安装包与便携 zip
- 新增 Release build 工作流：windows-latest 上自动装 Zig / Vosk 运行时 / 模型并构建两种产物

## v0.2.0 — 2026-11-30

Go + Wails v2 + Vue 3 重写版首次发布（`amc/`），与 Python 版共用 SQLite schema v2。

### 新增

- 单个 `amc.exe`：语音模型与 Vosk 运行时压缩内嵌，首启原子解压/释放，无需 Python、无需外部 DLL
- GUI 与 CLI 同一个 exe（`amc ingest / nightly / review / chat / screen / ocr / stats / logs …`）
- 系统托盘 + 桌面通知；每日 22:00 自动 nightly（可在概览页关闭）
- todo 截止提醒
- MemoryCopilot 支持「提议修改 / 提议删除」，用户确认后才写库
- OCR 引擎一键下载部署（RapidOCR / PaddleOCR），未部署时自动回退 Windows 系统 OCR
- 运行日志 `data/app.log`；概览页可直接打开数据目录 / 日志
- NSIS 安装包（按用户安装、无需管理员、桌面快捷方式、可在「应用和功能」卸载）
- 仓库补上 CI（Python 测试 / `go vet` / `go test` / 前端构建）、第三方组件许可说明、发布说明模板

### 修复

- 模型目录替换改为原子操作：替换失败会回滚，不再出现「新安装/升级后丢失已配置模型」
- 模型可用性改为校验关键文件 + marker，避免把解压中断的半成品目录当成可用模型
- 应用根目录不再因为「当前目录恰好有 go.mod」而漂移（只有 `go run`/`go test` 临时构建目录才回退到当前目录）
- 安装器不再生成 `.env.preinstall` 明文备份（安装包本来就不会覆盖 `.env`）
- 版本号统一为 0.2.0，并从 `installer.nsi` 单点读取，避免安装包 / 便携 zip / exe 属性各写一份
- 根 `.gitignore` 的乱码注释修正

### 文档

- 根 `README.md` 增加「两种实现」对照（Python / Go），并说明各自入口与下载方式
- `amc/README.md` 补充升级/重装行为、隐私边界（系统 OCR 临时文件路径）
- 新增 `THIRD_PARTY_NOTICES.md`、`CONTRIBUTING.md`

## v0.1.0 — 2026-11-29

Python + PyQt6 版首个可运行版本：手动文字 / 屏幕读取 / 录音 → 本地脱敏 → 夜间 agentic 整合 →
次日间隔复习的完整闭环；151 个离线测试。
