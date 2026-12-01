# 更新日志

## v0.2.2 — 2026-12-01

### 新增

- **写作：按需求生成文档**（`写作` 页 / `amc doc`）：选体裁（学习总结 / 主题报告 / 复习提纲 / 手记 / 问答整理），写一句需求，程序挑最相关的脱敏记忆写成带 `[#id]` 引用的 Markdown，可保存 `.md`
- **手写笔记导出**（`amc handwriting` / 写作页按钮）：A4 横线/方格/空白纸 + 手写体 CSS，浏览器打印即得 PDF；也可把文本交给 text-to-handwriting 之类开源项目继续美化
- **记忆图谱**：新「图谱」页用 SVG 力导向布局画节点与关联边，节点大小按重要度、颜色按类型，点击直达记忆库；安装语义检索后还会用虚线连出相似近邻
- **本地语义检索**：设置页可下载 llama.cpp 运行时与 `bge-small-zh-v1.5` 量化模型（约 26 MB，按需下载，模型与运行时都做 sha256 校验），后台把记忆转成 512 维向量；搜索与记忆助手改用「0.6 语义 + 0.4 BM25」混合排序，未安装时自动回退关键词检索；新增 `amc embed [--status] [--download] [--backfill] [--limit N]`
- **BM25 检索**：字符 2/3-gram + 英文词，词频饱和 / 逆文档频率 / 长度归一化，标题命中额外加权，记忆库、助手与夜间整合统一使用
- **回收站**：删除改为移入回收站（`status=archived`），可在记忆库「回收站」恢复（次日重新进入复习）或永久删除；聊天助手提议的删除也走归档
- **数据备份 / 整库导出**：概览页一键生成 zip 备份（数据库 + `.env` + 设置 + 采集排除规则），或把全部记忆导出成 Markdown
- **采集排除规则可视化**：采集页显示当前前台窗口，可一键忽略此进程/标题；自定义规则以 chip 展示，点击即删，写回 `data/screen_exclusions.json`
- **自动更新**：设置页检查 GitHub Release、下载安装包并校验 sha256；安装版可一键静默安装并重启，便携版跳转下载页；默认每天自动检查（可关）
- **常驻与自动化**：关窗隐藏到托盘、开机自启（`--background` 静默启动）、单实例运行；托盘显示采集/录音状态与最近采集时间，可直接开关
- **提醒**：每天 09:00 / 20:00 检查到期卡片发系统通知；待办到期与明天到期提醒（同一项每天只提醒一次）；夜间整合完成也发通知
- **原生 tool calling**：记忆管理 agent 优先用 `read_node_details` / `submit_decisions` 工具循环，网关不支持时自动回退 JSON 路径；`AMC_NATIVE_TOOLS=0` 可强制旧路径
- **文档归档 / 恢复**：归档后不再参与夜间自动重试，统计与列表区分显示，可恢复或彻底删除
- **API Key DPAPI 加密**：保存 key 时优先用 Windows DPAPI 加密到 `data/secret.bin`（仅当前用户可解，换机器无效），`.env` 不再落明文；概览页显示存储方式并可一键迁移/移除
- **卡片质量反馈**：桌宠里「这题不好 / 太简单」，作废缓存卡下次重新出题（太简单时提升一档题型）
- **桌宠**：空格显示答案、`1/2/3` 反馈、`Esc` 跳过；窗口位置记忆
- **引用跳转**：记忆助手的 `#id` 引用可点击，直接跳到记忆库并选中该节点
- **深色主题**：标题栏切换浅色/深色，选择会记住
- **用量与隐私面板**：概览页显示本次运行调用次数与 token 数；列出云端接口、外部下载域名与本机数据位置
- **开机自启**：概览页开关，写 HKCU Run 键，不需要管理员

### 修复

- 修复发布版（GUI 子系统）里 mc list / --version 等命令**没有输出**的问题：附加控制台后按句柄重建 stdout/stderr
- 修复 `internal/llm`、`internal/ocr/deploy` 里 14 处中文乱码（用户可见的错误信息变成 `?`）
- OCR 引擎分片下载：服务端忽略 Range（返回 200）时回退单流下载，避免拼出 4 倍大小的坏包；下载请求加超时
- `.env` 备份/恢复不再因为地址里有 `localhost` 就拒绝（本地网关用户会被误伤）
- `.env.bak` / `.env.preinstall` 加入 `.gitignore`，避免明文 key 被提交
- `amc --help` / `amc --version` 不再启动 GUI
- 安装器未传 `APP_VERSION` 时给出警告，不再静默产出 `Setup-0.0.0.exe`
- 更新安装包时校验 GitHub Release 的 sha256 digest，不匹配立即删除
- 修复记忆库「深搜」调用不存在的 `SearchNodes` 绑定、直接报「Wails 绑定尚未就绪」的问题
- `import --force` 重跑会先清理该文档生成的旧 part 节点（边级联删除）并同步 `daily_summary`，不再残留重复记忆
- `capture` 包自带的 `rootDir` 改为复用 `config.RootDir`，避免从源码目录启动时排除规则文件路径漂移
- `document` 表的 `archived` 列与 `node.embedding_model` 列由自动迁移补齐（schema 版本仍保持 v2，兼容 Python 版）
- 清理 `cli.go` 注释里残留的控制字符

### 发布

- Release 同时提供 NSIS 安装包（`AI-Memory-Companion-Setup-0.2.2.exe`）与便携 zip（`AI-Memory-Companion-0.2.2-portable.zip`）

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
