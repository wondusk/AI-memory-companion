# 更新日志

## 未发布

### 新增

- **文档生成**（`写作` 页 / `amc doc`）：按你的需求 + 记忆库节点写成 Markdown（学习总结 / 主题报告 / 复习提纲 / 手记 / 问答整理），可保存 `.md`
- **手写笔记导出**（`amc handwriting` / 写作页按钮）：A4 横线/方格纸 + 楷体手写风的 HTML，浏览器打印即可存成 PDF；也可把文本交给 text-to-handwriting 等开源项目继续美化
- LLM 用量统计：客户端解析 `usage`，日志逐次记录，概览页显示「本次运行 X 次调用 / Y tokens」
- 桌宠键盘操作：空格显示答案、`1/2/3` 反馈、`Esc` 跳过
- 托盘新增「暂停/继续采集」「打开运行日志」，采集状态显示在托盘提示里
- 复习提醒：每天 09:00 / 20:00 检查到期卡片并发 Windows 通知（设置可关）

- **回收站**：删除改为移入回收站（status=archived），可在记忆库的「回收站」里恢复（次日重新进入复习）或永久删除；聊天助手提议的删除也走归档
- **数据备份 / 整库导出**：概览页一键生成 zip 备份（数据库 + .env + 设置 + 采集排除规则），或导出全部记忆为 Markdown
- **开机自启**：概览页开关，写 HKCU Run 键，不需要管理员
- **深色主题**：标题栏切换浅色/深色，选择会记住
- **桌宠位置记忆**：下次进入桌宠回到上次的位置
- **引用跳转**：记忆助手的 #id 引用可点击，直接跳到记忆库并选中该节点

- **采集排除规则可视化**：采集页可忽略当前前台窗口（按进程/标题），chip 形式删除自定义规则，写回 `data/screen_exclusions.json`
- **卡片质量反馈**：桌宠里多了「这题不好 / 太简单」，会作废缓存卡下次重新出题（太简单时提升一档题型）
- **隐私面板**：概览页列出云端接口、外部下载域名与本机数据位置，配合用量统计看清外发内容

### 修复
- capture 包自带的 rootDir 改为复用 config.RootDir，避免从源码目录启动时排除规则文件路径漂移

- 修复 `internal/llm`、`internal/ocr/deploy` 里 14 处中文乱码（用户可见的错误信息变成 `?`）
- OCR 引擎分片下载：服务端忽略 Range（返回 200）时回退单流下载，避免拼出 4 倍大小的坏包；下载请求加超时
- `.env` 备份/恢复不再因为地址里有 `localhost` 就拒绝（本地网关用户会被误伤）
- `.env.bak` / `.env.preinstall` 加入 `.gitignore`，避免明文 key 被提交
- `amc --help` / `amc --version` 不再启动 GUI
- 安装器未传 `APP_VERSION` 时给出警告，不再静默产出 `Setup-0.0.0.exe`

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
