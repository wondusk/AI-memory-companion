# AI 记忆增强伙伴 · Wails 重写版

Go + Wails v2 + Vue 3 的完整重写：白天采集 → 本地脱敏 → 夜间多智能体整合 → 次日间隔复习。当前发布版 **0.3.0**。

与原 Python 版共用 SQLite 基线（Python 版 schema **v3**；Go 版迁移到 **v10**，新增列/表由启动迁移补齐），可直接打开旧的 `data/memory.db`。

界面套用 **Lumen** 设计系统：10 套配色 × 浅色 / 深色 / 跟随系统（同色相只切深浅）、可选液态玻璃质感、可调圆角、默认最大化。

## 体积

| 构建 | exe | 外部依赖 | 说明 |
|---|---|---|---|
| 默认（纯 Go） | **16.6 MB** | 无 | 屏幕 OCR、复习、整合、文档导入；模型按需下载 |
| `-tags vosk` | **19.2 MB** | 4 个 Vosk DLL | 额外包含麦克风/系统回环录音 + Vosk 转写 |
| `-tags vosk,embedded`（发布版） | **112.4 MB** | **无** | 模型 + Vosk 运行时全部内嵌，单文件分发 |

发布版 `dist/AI-Memory-Companion-<版本>-portable.zip` 里包含 `amc.exe`、`README.md`、`LICENSE` 与 `THIRD_PARTY_NOTICES.md`：

- 模型（65.1 MB，zip 41.9 MB）经 `go:embed` 内嵌，首启解压到 exe 同目录的 `models/`。
- Vosk 运行时（`libvosk.dll` 等 4 个 DLL，共 51.5 MB）同样内嵌，首启释放到 `%LOCALAPPDATA%\AI-Memory-Companion\vosk-runtime\`。
- `libvosk.dll` **不再出现在 exe 导入表**：改用 `LoadLibraryExW` + `GetProcAddress` 运行时加载，所以删掉全部 DLL 也能启动，只在真正录音时才用到运行时。

OCR 引擎是可选外置资源：`third_party/ocr_engines/{rapid,paddle}`（或 `LOCAL_OCR_PADDLE_DIR` 等环境变量）。

界面里可**一键下载并部署**：采集页「当前配置 → 下载并部署 Rapid（约 70 MB）」，后台自动下载官方发行包、按官方 SHA256 校验、解压 7z、确认可执行文件并切换为本地引擎，全程显示下载百分比。命令行等价：

```
amc ocr --deploy rapid        # 或 paddle
amc ocr --deploy rapid --url <镜像地址>
amc ocr --deploy rapid --from D:/Umi-OCR/...   # 从本地目录复制
```

未部署本地引擎时不用手工折腾：采集页会检测到并**自动回退到 Windows 系统 OCR**（`Windows.Media.Ocr`，系统自带），同时显示引擎目录的完整路径与「打开引擎目录」按钮。概览页的「未配置 API Key」指的是 DeepSeek API Key，与已内嵌的语音模型无关。

### 体积对照

| 方案 | exe 体积 | 首次启动 | 外部依赖 |
|---|---|---|---|
| 外置模型 + 按需下载 | 16.6 MB | 联网下载 42 MB | 无（需另装 DLL 才能录音） |
| 压缩内嵌 + 运行时 DLL | 61.1 MB | 本地解压 65 MB | 4 个 DLL |
| 全内嵌（当前发布版） | 112.4 MB | 解压 65 MB + 释放 51 MB | **无** |
| 全内嵌 + RapidOCR 引擎 | 112.4 MB | 上述 + 91 MB 引擎 | 无（引擎可界面一键部署） |
| Windows 系统 OCR | 0 MB | 无 | 无 |

实测数据：

- Vosk 中文小模型原 65.1 MB，zip 后 **41.9 MB**（压缩率约 64%）。
- **不能删除 `ivector/` 压缩模型**：实测会触发 `Ivector feature dimension mismatch` 崩溃，模型必须完整。
- OCR 若改用系统 OCR（`Capture → OCR 引擎 → Windows 系统 OCR`），可完全省掉 RapidOCR 的 16 MB 引擎 + 31 MB 中文模型。
- 内嵌实现：`internal/assets` 用 `go:embed` 打包 `vosk-model.zip` 与 `vosk-dlls/*.dll`；解压与释放都先写临时路径再改名，避免半成品目录被误判为可用。zip 由 `packaging/build-embedded.ps1` 生成。

## 构建

```powershell
# 默认构建（纯 Go，无需 C 工具链）
wails build -clean
go build -o build/bin/amc-cli.exe ./cmd/amc

# 全内嵌单文件构建（发布用；需要 Zig 与 third_party/vosk 的运行时 DLL）
powershell -ExecutionPolicy Bypass -File packaging/build-embedded.ps1
powershell -ExecutionPolicy Bypass -File packaging/package.ps1   # 产出 dist/AI-Memory-Companion-<版本>-portable.zip

# 仅带录音（DLL 外置）
powershell -ExecutionPolicy Bypass -File packaging/build-vosk.ps1

# 生成 Windows 安装包（NSIS）
powershell -ExecutionPolicy Bypass -File packaging/build-installer.ps1

# 测试
go test ./...
go vet ./...

# 前端构建与浏览器回归（首次先安装 Chromium：npm run e2e:install）
cd frontend
npm ci
npm run build
npm run e2e
```

依赖：Go 1.26+、Node 20.19+、Wails CLI v2；cgo 构建额外需要 Zig（`winget install -e --id zig.zig`）与 `third_party/vosk/` 下的运行时 DLL（`libvosk.lib` 已不再链接）。

版本号唯一来源是 `wails.json` 的 `info.productVersion`：`package.ps1` 与
`build-installer.ps1` 会自动读取并校验；手动运行 `makensis` 时需传
`/DAPP_VERSION=x.y.z`，否则使用 `0.0.0` 占位值。Release 工作流会校验
tag / 手动输入与 `wails.json` 一致。

Go 代理不可用时：

```powershell
$env:GOPROXY="https://goproxy.cn,direct"
```

## 安装包

`dist/AI-Memory-Companion-Setup-<版本>.exe`（NSIS + LZMA）：

- 按用户安装（`RequestExecutionLevel user`，无需管理员）到 `%LOCALAPPDATA%\Programs\AIMemoryCompanion`
- 桌面快捷方式 + 开始菜单（含「卸载 AI 记忆增强伙伴」）
- 注册表写入 `HKCU\...\Uninstall\AIMemoryCompanion`，可在「应用和功能」里卸载
- **重装不丢配置**：安装包不含 `.env`，因此不会覆盖旧配置；安装时只清理历史遗留的 `.env.preinstall`。卸载默认保留 `data/`、`models/`、`.env`，只有用户明确选择"删除"或传 `/PURGEDATA` 才会清空
- 额外保险：保存 API Key 时会把配置同步备份到 `%APPDATA%\AI-Memory-Companion\.env`；若安装目录的 `.env` 丢失（换目录重装、误删），启动时自动恢复
- 静默安装：`AI-Memory-Companion-Setup-<版本>.exe /S /D=C:/path`；静默卸载：`uninstall.exe /S`（保留配置）；`uninstall.exe /S /PURGEDATA`（连数据一起删）

## 运行

```powershell
.\build\bin\amc.exe
```

exe 为 **windowsgui 子系统**：双击只开界面，不会弹黑色控制台；带子命令（如 `amc.exe stats`）时才会附加/新建控制台输出。

关闭窗口只会隐藏到托盘，后台采集、录音和每日定时整合继续运行；托盘菜单可开关屏幕采集 / 录音、手动截图、运行 nightly，退出走托盘「退出」或「设置 → 关于与更新 → 退出应用」。单实例运行，重复双击只唤起已有窗口。开机自启可在「设置 → 自动化与提醒」开启（注册 `amc.exe --background`，静默到托盘）；待办到期和夜间整合完成都会发系统通知。安装版可在「设置 → 关于与更新」检查并安装新版本，便携版会跳转 Releases 下载页。

设置 →「模型与存储」可下载 llama.cpp 运行时与 `bge-small-zh-v1.5` 量化模型（约 26 MB，模型放在 `models/`，运行时放在 `%LOCALAPPDATA%`）：下载后后台自动回填向量，搜索与记忆助手使用语义 + BM25 混合排序；未安装或关闭开关时自动退回关键词检索。

首次使用在「设置 → API 与连接」填入 DeepSeek key（写入同目录 `.env`）。不填也能用本地模板出题、手动入库与演示数据。

## 信息源订阅

「精选」页可以订阅外部信息源：可从内置目录一键添加已实测可用的源，也可以自己填任意 RSS / Atom 地址；程序每天定时抓取、本地脱敏、按重要性打分，并推送一条「今日精选」通知。

内置目录（20 个，均于 2026-12-02 实测可直接抓取）：

- **每日精品**：历史上的今天、每日一文（今日诗词）、Bing 每日壁纸
- **新闻**：人民网 · 时政、中国新闻网 · 滚动、IT之家、36氪
- **科技**：少数派、爱范儿、极客公园、雷峰网、InfoQ 中文、开源中国、Solidot、Appinn 小众软件
- **AI**：量子位、OpenAI News
- **工程**：阮一峰、GitHub Blog、Cloudflare Blog

其中「每日精品」三类是 JSON 接口，通过内置字段映射转成条目（`amc feed --provider poetry` 等）。平台热榜不在这里，走「热榜」页。

- **精选不进记忆库**：外部条目默认只停留在精选层，不参与出题；点「存入记忆库」才写入片段并走现有整合，写入后会回指生成的节点。
- **打分参考兴趣画像**：把记忆库里重要度最高的节点与近 10 天主题作为上下文；`reason` 不超过 30 字且必须引用条目里的具体内容。
- **反馈调权重**：每条可标「有用 / 没用」，有用提高该源权重，没用静音该条并降低权重。
- **无 Key 也能用**：未配置 API Key 或云端不可用时按兜底分排序，正文照常可读。
- **隐私**：正文入库前统一脱敏（手机号 / 邮箱 / 证件号 / 卡号），云端只接收脱敏文本；抓取层拒绝云元数据与链路本地地址，8 MB 上限、20 秒超时、最多 3 次重定向。

命令行等价：

```powershell
amc feed --add https://example.com/feed.xml --name 示例博客
amc feed                     # 列出订阅源
amc feed --run               # 立即抓取并打分
amc feed --items             # 查看今天的精选
amc feed --status            # 各源健康状态
```

设置 →「信息源」分为三块：

- **内置源**：按「每日精品 / 新闻 / 科技 / AI / 工程」分类，点「添加」即可（加入前会先真实抓取一次，抓不到不会入库）。
- **自定义源**：填任意 RSS / Atom 地址，先「检测」再「添加」。
- **RSSHub**：填实例地址 + 选个人账号路由（B站 UP 主投稿 / 动态、知乎用户动态、微博用户、小红书笔记），拼出订阅地址后检测添加。推荐自建：`docker run -d -p 1200:1200 diygod/rsshub`，实例地址填 `http://127.0.0.1:1200`。

### 平台热榜（「热榜」页）

不依赖 RSS，直连 6 家平台的实时榜单：**必应热搜、百度热搜、知乎热榜、B站排行、头条热榜、抖音热榜**。每个平台可单独开关是否抓取；同一事件在多平台出现时会合并成一条，并与「精选」里订阅的长文统一打分排序，可选「只看多平台热议」。

```powershell
amc hot                          # 查看各平台热榜状态
amc hot --refresh                # 立即刷新
amc hot --items [--platform zhihu]
```

### 推荐偏好

设置 →「推荐偏好」：把「关心 / 不关心」的主题（关键词）填进去，精选与热榜的打分按偏好加权；对单条可标「有用 / 没用」，有用提高该源权重，没用静音该条并降权，被静音的可在同一处恢复。

### 个人账号（B站 / 知乎 / 微博 / 小红书）

知乎热榜、B站热门已由热榜页直连；B站 UP 主投稿 / 动态、知乎用户动态、微博用户、小红书用户笔记这类**个人账号内容**不提供原生 RSS，走 RSSHub 路由：在「设置 → 信息源 → 通过 RSSHub 订阅平台账号」里填实例地址并选路由即可。公共实例经常限流，微博 / 小红书 / B站动态等路由还需要实例带完整浏览器，推荐自建：`docker run -d -p 1200:1200 diygod/rsshub`（默认预置公共实例 `https://rsshub.liumingye.cn`，可替换）。

### LLM 网关与 API 配置

Base URL 支持两种写法，客户端会自动补全：

| 填写 | 实际请求 |
|---|---|
| `https://api.deepseek.com/anthropic` | `.../anthropic/v1/messages` |
| `https://models.sjtu.edu.cn/api/v1` | `.../api/v1/messages`（已含 `/v1`，不再重复） |
| `https://xxx/v1/messages` | 原样使用 |

保存配置时只覆盖你**明确填写**的字段：Key 留空则保留已保存的 Key，模型 / Base URL 留空则保留原值——不会像以前那样被表单默认值覆盖。表单会预填当前配置，并提供「测试连接」按钮（`TestLLM`）直接验证 key、模型与网关是否可用。

网关限流（如 10 次/分钟）会返回 429：客户端自动退避重试 2 次；文档导入失败会标记 `pending` 并记录 `last_error`，夜间任务会自动重试，不会丢数据。每次保存前还会把旧 `.env` 备份为 `.env.bak`。

### 离线全功能验证

```powershell
go build -tags vosk -o .tools/amc-verify.exe ./cmd/amc
python packaging/verify-offline.py --exe .tools/amc-verify.exe --gui-exe build/bin/amc.exe --models models
```

覆盖 30 项：脱敏入库与数据库层校验、演示数据、模拟到期、离线出题、次日卡片、复习列表、索引与回填、txt/md/docx/pdf 导入（PDF 逐页）、去重与 force、OCR 列表/错误路径、Windows 系统 OCR 采集、Vosk 转写、音频设备、日志、用量与自检、信息源列表/新增/抓取/精选/健康、GUI 子系统与首启自解压、单 exe CLI 分流。除云端 LLM 调用外全部离线执行。

### 云端全量验证

```powershell
go build -tags vosk -o .tools/amc-cloud.exe ./cmd/amc
python packaging/verify-cloud.py --exe .tools/amc-cloud.exe `
  --env-file "$env:LOCALAPPDATA/Programs/AIMemoryCompanion/.env" `
  --models-dir "$env:LOCALAPPDATA/Programs/AIMemoryCompanion/models" --vosk-dir third_party/vosk
```

用安装目录的 `.env`（真实 LLM），在临时数据目录里跑 16 项：连通性、agentic 整合、库内无明文 PII、当日摘要、云端出题、反馈写回阶梯、PDF 整文档阅读、MemoryCopilot 检索、AI 改写、系统 OCR、Vosk 转写、最终统计。脚本内置节流与 429 重试，不会污染安装目录的记忆库。

### CLI

GUI 与 CLI 是**同一个 exe**：带子命令（如 `amc stats`）直接走命令行，无参数则启动界面。

```powershell
amc ingest --text "今天学了洛必达法则…" [--legacy]
amc list / show --id 2
amc edit --id 2 --instruction "改得更简洁"
amc import notes.pdf [--defer] [--legacy] [--force] [--dry-run]
amc index [--date 2026-11-30] [--backfill]
amc nightly [--legacy] [--offline]
amc review --offline
amc chat --question "我最近学了什么"
amc screen --once [--dry-run] [--full-screen] [--self-test] [--ocr-backend local|umi|windows]
amc ocr [--engine auto|paddle|rapid|windows|umi]
amc ocr --install [--paddle-from <dir>] [--rapid-from <dir>]
amc ocr --deploy rapid|paddle [--url <镜像>] [--from <本地目录>]
amc ocr --list-engines
amc transcribe --wav data/asr_test.wav   # 需 -tags vosk
amc record [--source microphone|system|both] [--seconds 10]   # 需 -tags vosk
amc audio --list-devices               # 需 -tags vosk
amc demo / stats
amc doc --prompt "把最近两周的线性代数整理成复习提纲" [--kind summary|report|outline|blog|faq] \
        [--query 关键词] [--ids 1,2] [--from 2026-11-01] [--to 2026-11-30] [--out notes.md]
amc handwriting notes.md --out note.html [--paper lined|grid|plain] [--title 标题]
```


## 写作与手写笔记

- **按需求生成文档**：`写作` 页或 `amc doc`。选体裁（学习总结 / 主题报告 / 复习提纲 / 手记 / 问答整理），
  写一句需求，程序会挑最多 N 个最相关的记忆节点（已脱敏）交给云端，产出带 `[#id]` 引用的 Markdown，可直接保存 `.md`。
- **导出成手写笔记**：`写作` 页的「导出手写笔记」或 `amc handwriting notes.md --out note.html`，
  生成 A4 横线/方格/空白纸 + 楷体手写风的 HTML，浏览器「打印 → 另存为 PDF」即得一页手写笔记。
  想更像真人笔迹，可以把导出的文本交给开源项目
  [text-to-handwriting](https://github.com/saurabhdaware/text-to-handwriting) 之类工具生成图片。

> 写作只会发送脱敏文本，且不会把生成结果自动写回记忆库（避免污染你的记忆）。

## 数据与隐私工具

- **API Key 加密**：保存 key 时优先用 Windows DPAPI 加密写入 data/secret.bin（只有当前 Windows 用户能解），.env 只保留 base_url/model；「设置 → API 与连接」显示当前存储方式，可一键迁移。

- **备份**：设置 →「数据与备份」→ `data/backups/amc-backup-时间.zip`（数据库 + 设置 + 采集排除规则；Key 已用 DPAPI 加密时不含 `.env`，否则会提示包含明文密钥）。每天自动备份一次并保留最近 7 份；「从备份恢复…」会先自动备份当前库再替换，`amc doctor --restore` 可在 GUI 关闭时恢复。勾选「口令加密备份」会输出 `.amcbackup`（Argon2id 派生密钥 + AES-256-GCM 分块流式加密），适合上传到第三方 WebDAV；恢复时需同一口令（CLI 用 `AMC_BACKUP_PASSPHRASE`）
- **WebDAV**：设置 → 数据与备份填写地址 / 用户 / 密码（DPAPI 加密），支持「备份并上传」「从 WebDAV 恢复」（列出远端 `.zip` / `.amcbackup`，恢复前自动备份当前库）
- **存储管理**：设置 → 模型与存储按类统计数据库 / 备份 / 日志 / 运行时 / 模型 / OCR 引擎占用；可手动清理，或按「关闭 / 每次启动 / 每天 / 每周」自动清理日志归档与超出 7 份的自动备份（手动备份与数据库永不自动删除）
- **导出**：「设置 → 数据与备份 → 导出全部 Markdown」把全部活跃记忆导成一个 `.md`
- **回收站**：删除节点会先进入回收站（`status=archived`），可在记忆库切到「回收站」恢复；恢复后次日重新进入复习
- **用量**：「设置 → API 与连接」显示本次运行调用了多少次、输入/输出多少 token，`data/app.log` 里每次调用都有一行 `[LLM] model=… in=… out=…`
- **采集排除规则**：采集页可直接忽略当前前台窗口（按进程或标题），规则写回 `data/screen_exclusions.json`
- **开机自启**：「设置 → 自动化与提醒」开关，写 HKCU Run 键，不需要管理员

## 性能

- 检索：BM25 预分词倒排索引 + 30 秒缓存（节点写入主动失效）。实测 5,000 节点搜索约 1.6ms，20,000 节点约 6.8ms（首次构建索引约 215ms）。
- 图谱：只加载当前展示节点的向量、只查询节点之间的边，不再随库大小解码全部 embedding。
- 数据库：WAL + 4 个连接（`foreign_keys` / `busy_timeout` 通过 DSN 对每个连接生效），夜间整合时界面查询不再长时间排队；并发首次请求只初始化一次，定时任务防重入且停止后不再启动。
- 常驻资源：llama-server 空闲 15 分钟自动停止（`AMC_EMBED_IDLE_MIN` 可调）；向量回填只取有限正文、托盘状态不变时不刷新；索引构建复用词频表，分配减半。
- 截图：PNG 全程使用二进制缓冲，RGBA 哈希直接读取像素，避免字符串转换与逐像素接口开销。
- 前端：页面与 Markdown/公式引擎按需加载，公式样式不再进入首屏全局 CSS；状态轮询串行执行并在页面卸载后停止。

## 架构

```
amc/
├── main.go / app.go          Wails 窗口与绑定 API
├── app_feed.go / app_hot.go  精选订阅与平台热榜绑定
├── demo.go                   Wails 演示入口
├── cmd/amc/                  CLI
├── internal/
│   ├── config/               .env、DB 路径、LLM 配置
│   ├── store/                SQLite schema v10（兼容 Python v3 基线）、迁移与索引
│   ├── privacy/              脱敏、敏感行丢弃、采集清洗
│   ├── textutil/             规范化、截断与切块
│   ├── llm/                  DeepSeek Anthropic 兼容客户端
│   ├── graph/                唯一图写入层（单事务）
│   ├── agent/                摘要 / 文档阅读 / 记忆管理（含索引缓存）
│   ├── legacy/               旧的两步整合路径
│   ├── pipeline/             整合编排、摘要回填
│   ├── review/               间隔阶梯 1/3/7/14/30/60/120
│   ├── scheduler/            到期选择、卡片缓存、反馈写回
│   ├── nightly/              夜间任务
│   ├── schedule/             每日定时器（默认 22:00）
│   ├── document/             document 表与文档片段
│   ├── importdoc/            PDF/DOCX/TXT/MD 导入
│   ├── ocr/                  PaddleOCR/RapidOCR 子进程 + Windows 系统 OCR
│   ├── capture/              前台窗口截屏 + aHash + 入库
│   ├── asr/                  Vosk cgo 转写与录音（-tags vosk）
│   ├── memory/               节点编辑、详情、记忆助手（含提议修改）
│   ├── hotkey/               全局热键 Ctrl+Alt+E
│   ├── tray/                 系统托盘菜单（采集/录音状态与开关）
│   ├── reminder/             待办到期提醒去重
│   ├── retrieval/            BM25 + 语义向量混合排序
│   ├── embed/                llama.cpp sidecar、模型下载、向量存取
│   ├── feed/                 RSS/Atom/JSON 订阅、平台热榜、聚类与偏好打分
│   ├── updater/              GitHub Release 检查与安装包下载
│   └── demo/                 演示数据
└── frontend/                 Vue 3 + Vite（Lumen 设计系统）
```

### 图不变量

- 每个日期一个 `day` 节点；记忆节点 `part_of` 连到当天。
- 文档 = 1 个 `concept` overview（`part_index=0`）+ N 个 part。
- 只有 `active` 节点参与检索与复习。
- 新可复习节点 `step=0`，次日到期；重要度 < 0.3 移出复习。

## 功能对照

| 原 Python | Go 版 | 状态 |
|---|---|---|
| 手动文本整合 | `pipeline` + `IngestText` | ✅ |
| 每日摘要 / 文档阅读 / 记忆管理 | `agent` | ✅ |
| 旧两步整合 `--legacy` | `legacy` + `RunNightlyLegacy` | ✅ |
| 单事务图写入 | `graph.ApplyUpdates` | ✅ |
| 间隔复习 / 卡片缓存 | `review` / `scheduler` | ✅ |
| 夜间任务 | `nightly` | ✅ |
| 自动 nightly（每日定时） | `schedule` + 设置页 | ✅ |
| 记忆检索 | `retrieval`（BM25） | ✅ |
| 本地语义检索 | `embed` + 混合排序（按需下载模型） | ✅ |
| 图谱语义相似边 | `memory.SimilarEdges` | ✅ |
| 文档归档 / 恢复 | `document.archived` + 设置页 | ✅ |
| todo 截止提醒 | 概览提醒 + 每日系统通知（`reminder`） | ✅ |
| PDF/DOCX/TXT/MD 导入（PDF 逐页保留 `[[p.N]]`） | `importdoc` | ✅ |
| 屏幕 OCR（前台窗口 + aHash） | `capture` + `ocr` | ✅ |
| Windows 系统 OCR 后端 | `ocr.WindowsEngine` | ✅ |
| Umi-OCR HTTP 后端 | `ocr.UmiEngine` | ✅ |
| 录音 + Vosk 本地转写 | `asr`（`-tags vosk`） | ✅ |
| 系统回环录音（WASAPI loopback） | `malgo.Loopback` | ✅ |
| 模型按需下载 / 内嵌 | `assets`（`-tags embedded`） | ✅ |
| 全局热键 Ctrl+Alt+E | `hotkey` | ✅ |
| 系统托盘菜单 | `tray`（含采集/录音状态与开关） | ✅ |
| 关窗隐藏到托盘 / 单实例 | `HideWindowOnClose` + `SingleInstanceLock` | ✅ |
| nightly / 待办系统通知 | `notify` + `reminder` | ✅ |
| 原生 tool calling | `llm.CallTools` + 自动回退 | ✅ |
| 自动更新 | `updater` + 设置页 | ✅ |
| 节点编辑 / AI 改写 | `memory` | ✅ |
| MemoryCopilot（提议修改/删除） | `memory.ChatAgent` + `ApplyProposal` | ✅ |
| 桌宠 / 控制中心 | Vue 单页 + 窗口模式切换 | ✅ |
| 演示数据 | `demo` | ✅ |
| 文档生成（按需求写总结/报告/提纲） | `docgen` + `amc doc` | ✅ |
| 手写笔记导出（A4 手写风 HTML） | `handwriting` + `amc handwriting` | ✅ |
| 回收站（归档 / 恢复 / 永久删除） | `memory.ArchiveNode` + 记忆库「回收站」 | ✅ |
| 备份 / 整库 Markdown 导出 | `backup` | ✅ |
| LLM 用量记账 / CSV | `usage` + `amc usage` | ✅ |
| 数据库自检 / 自动备份 / 恢复 | `store.QuickCheck` + `backup` + `amc doctor` | ✅ |
| 开机自启 | `autostart`（HKCU Run） | ✅ |
| 采集排除规则编辑 | 采集页「窗口排除规则」 | ✅ |
| 复习提醒（桌面通知） | `notify` + `schedule` | ✅ |
| 通知中心（落库 / 未读 / 跳转） | `notification` + 通知页 | ✅ |
| 全局搜索命令面板（Ctrl+K） | `PaletteSearch` + 前端 | ✅ |
| 记忆日历（月视图 / 密度） | `CalendarMonths` + 日历页 | ✅ |
| 口令加密备份（Argon2id + AES-GCM） | `backup/crypt.go` | ✅ |
| 存储统计与自动清理 | `StorageAudit` + 设置页 | ✅ |
| 前端 E2E（Playwright + mock） | `frontend/e2e` + CI | ✅ |
| LLM 用量统计 | `llm.Usage` + 设置页 | ✅ |
| 信息源订阅（RSS/Atom/JSON + 20 内置源） | `feed` + 精选页 | ✅ |
| 平台热榜（6 平台直连 + 跨平台去重） | `feed.hotlist` + 热榜页 | ✅ |
| 推荐偏好 / 打分加权 / 静音恢复 | `feed.preference` + 设置页 | ✅ |
| Lumen 界面（10 配色 × 浅深 × 玻璃 × 圆角） | 前端 `lumen.css` | ✅ |
| 桌宠位置记忆 / 引用跳转 | 前端设置 | ✅ |


## 已知限制

- **录音需要 cgo 构建**：默认 exe 不含 ASR；`-tags vosk` 或 `vosk,embedded` 才带录音。发布版已自带运行时，无需外部 DLL。
- 系统回环录音依赖 WASAPI，需要系统有可用的回环设备；失败时“两者”模式会自动降级为仅麦克风。
- 语义检索需要一次性下载运行时与模型（约 50 MB 合计）；未下载时自动使用 BM25。夜间管理 agent 的节点索引仍以 BM25 为主，用户侧搜索与记忆助手使用混合排序。
- 原生 tool calling 依赖网关支持；HTTP 400 或模型不按协议调用时自动回退旧 JSON 路径。
- 依赖系统 WebView2（Win11 自带；Win10 多数已安装）。
- 单窗口通过运行时切换「桌宠 / 控制中心」，没有多窗口。
- 升级/重装：安装包只覆盖 `amc.exe`、`README.md`、`.env.example`，不碰 `data/`、`models/`、`.env`；卸载默认也保留它们（`/PURGEDATA` 才删）。
- 旧版便携目录里的模型不会自动迁移：把 `models/vosk-model-small-cn-0.22` 拷到新安装目录即可；内嵌版首启也会自动解压，两者都缺时才需要手动下载。

## 隐私

原始截图、音频、OCR 原文、真实姓名不出本机；云端只接收脱敏文本。截图默认只在内存处理
（Windows 系统 OCR 后端会短暂写 `%TEMP%\amc-ocr-*.png` 和 `amc-ocr-*.ps1`，用完立即删除；
本地 Rapid/Paddle 引擎不落盘）。`placeholder_map` 仅存本机。