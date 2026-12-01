# AI Memory Companion · AI 记忆增强伙伴

一个以本地隐私为前提的 AI 记忆增强桌面伙伴：白天采集，夜间整合成记忆图，次日按遗忘规律提问。

> 完整安装、配置、每日流程、命令参考和故障排查见 [USAGE.md](USAGE.md)。  
> 最终项目架构、详细数据流、各文件职责和产品功能见 [read1.md](read1.md)。

## 两种实现

仓库里有两套可运行的实现，共用同一份 SQLite schema（v2），可以直接打开同一份 `data/memory.db`：

| 实现 | 位置 | 运行环境 | 分发包 |
|---|---|---|---|
| Python + PyQt6（原版） | `backend/` | Python 3.11+、PyQt6 | PyInstaller 目录 / zip（约 184 MB） |
| Go + Wails v2 + Vue 3（重写版） | `amc/` | 无需 Python，需系统 WebView2 | 单个 `amc.exe` / NSIS 安装包（约 55 MB） |

- 重写版的架构、构建与打包流程见 [amc/README.md](amc/README.md)
- 直接下载见 [Releases](https://github.com/wondusk/AI-memory-companion/releases)
- 首次使用在界面「概览 → API Key」填入 DeepSeek key（只写入本机 `.env`）；不填也能用本地模板出题与演示数据

> 下文（安装 / 配置 / 运行 / 每日使用顺序）描述的是 **Python 版**的用法；Go 版的等价入口是 `amc <子命令>`（`amc ingest`、`amc nightly`、`amc review`、`amc ocr` 等），详见 `amc/README.md`。

## 当前进度

- **里程碑 1（已实现）**：手动粘贴文字 → 本地脱敏 → DeepSeek 整合 → 写入 SQLite 记忆图。
- **多智能体记忆库（已实现）**：每日摘要 subagent 先压缩当天新记忆；记忆管理 agent 初始只看节点 `summary` 简略索引，需要时请求完整节点详情；整份 PDF 由一个逻辑文档阅读 agent 读完。旧管线保留为 `--legacy`。
- **MemoryCopilot 记忆助手（已实现，只读）**：控制中心“记忆助手”页签或 `python -m backend.memory_chat`，可以多轮提问、搜索/读取记忆并在回答中标注依据节点；暂不修改记忆。
- **里程碑 2 核心（已实现）**：复习队列、云端出题、三按钮反馈、间隔调度与 `review_log`。
- **重要度与删除（已实现）**：复习时可标记“很重要 / 重要 / 一般 / 不重要”；标为不重要会移出复习，并可确认删除该记忆。
- **节点编辑接口（已实现）**：桌宠卡片下方有“修改”按钮，可直接改标题/内容/类型/重要度，也可以填写要求让 LLM 改写后提交；输入输出都经过本地脱敏。
- **手动截图与文档导入（已实现）**：桌宠运行时按 `Ctrl+Alt+E` 手动读当前窗口；可导入 PDF/DOCX/TXT/Markdown 并整合成记忆节点。
- **集中控制中心（已实现）**：PyQt6 主界面集中查看统计、记忆库、采集开关、导入、夜间任务和功能说明。
- **次日卡片预生成（已实现）**：夜间整合未处理片段并把明天的题写入本地 `daily_card`，桌宠次日直接读缓存。
- **屏幕读取基础版（已实现）**：默认只读当前前台窗口，项目私有 PaddleOCR-json/RapidOCR-json 引擎（Paddle 启用 MKL-DNN）、变化检测、敏感行丢弃，脱敏后写入 `segment(source='screen')`；不需要用户运行 Umi-OCR。
- **录音链路基础版（已实现）**：麦克风 + 系统声音回环 → Vosk 本地转写 → 脱敏 → 写入 `segment(source='microphone'/'system')`，音频只在内存中。
- **PyQt6 复习伙伴（已实现）**：无边框置顶窗口、日期栏、控制中心风格卡片、主题标签、具体情境题与三按钮反馈。

## 多智能体记忆库

默认整合不再把原始片段直接丢给决策模型，而是分成四个角色：

1. **每日摘要 subagent**（`backend/digest_agent.py`）：把当天片段压缩成若干 `parts`，不接触记忆库。
2. **文档阅读 agent**（`backend/document_reader.py`）：一份 PDF 由一个逻辑 agent 读完；超大 PDF 先分段摘要再综合。
3. **记忆库管理 agent**（`backend/memory_manager.py`）：初始只读取节点的 `id/type/title/summary/importance`；需要时发起 `detail_requests`，拿到完整 `content` 和边后再决定 create/merge/link/ignore/supersede。
4. **MemoryCopilot**（`backend/memory_chat.py`）：面向用户的只读对话角色，复用 `search_nodes` / `get_node` / `list_due` / `list_recent` 工具，回答带节点引用；thinking 失败时自动降级为快速模式。

图写入统一走 `backend/memory_apply.py` 的单事务；旧路径 `backend/memory.py` 仍可用 `--legacy`。数据库 schema v2 增加 `node.summary/document_id/part_index`、`segment.document_id` 和 `document` 表；升级后可用 `python -m backend.agentic_memory --backfill-summaries` 为旧节点生成摘要。

## 安装

```bash
python -m pip install -r requirements.txt
```

`setup.bat` 会依次尝试清华、阿里云、腾讯云和官方 PyPI，前一个失败自动换下一个；
也可以用 `AMC_PIP_INDEX_URL` 指定自己的镜像。手动安装时若某个镜像不可用，直接换一个：

```bash
python -m pip install -r requirements.txt -i https://mirrors.aliyun.com/pypi/simple/
```

## 配置

复制 `.env.example` 为 `.env`，填入 DeepSeek API key（`.env` 已被 gitignore）：

```
ANTHROPIC_BASE_URL=https://api.deepseek.com/anthropic
ANTHROPIC_AUTH_TOKEN=sk-...
DEEPSEEK_MODEL=deepseek-flash
```

## 运行

```bash
# 粘贴一段文字：默认走“每日摘要 subagent → 记忆管理 agent”
python -m backend.pipeline --text "今天高数课学了洛必达法则……"
python -m backend.pipeline --text "……" --legacy   # 旧的两步整合

# 指定日期、从文件读取、顺便脱敏已知姓名
python -m backend.pipeline --file notes.txt --date 2026-11-10 --name 张三

# 查看当前记忆图
python -m backend.pipeline --list-nodes

# 查看/编辑记忆节点
python -m backend.node_edit --list
python -m backend.node_edit --id 3 --show
python -m backend.node_edit --id 3 --title "新标题" --content "新内容"
python -m backend.node_edit --id 3 --summary "供管理器索引的简略摘要"
python -m backend.node_edit --id 3 --instruction "把这条记忆改得更简洁"

# 导入 PDF/DOCX/TXT/Markdown 制作记忆（文件可在任意位置）
python -m backend.import_doc --pick              # 打开文件选择器
python -m backend.import_doc "D:/资料/讲义.pdf"  # 整份文档交给文档阅读 agent
python -m backend.import_doc notes.pdf --defer   # 生成待处理文档，等 nightly
python -m backend.import_doc notes.pdf --force   # 重跑已导入过的同一份文档
python -m backend.import_doc notes.pdf --legacy  # 旧的 4000 字逐块整合
# 同一份文档按脱敏文本 sha256 去重；失败/--defer 的文档会在 nightly 重试。

# 查看记忆管理 agent 初始看到的简略索引；为旧节点 LLM 回填摘要
python -m backend.agentic_memory --show-index
python -m backend.agentic_memory --backfill-summaries

# 只读记忆助手：多轮对话、搜索/读取记忆、回答带节点引用
python -m backend.memory_chat
python -m backend.memory_chat --question "我最近学了哪些线性代数内容？"

# 今日复习：先自己想，按回车看答案，再按 1/2/3 反馈
python -m backend.review_cli
python -m backend.review_cli --list       # 只看题目和答案
python -m backend.review_cli --offline    # 本地模板出题，不调用云端

# 每晚运行：处理待处理文档 + 整合未处理片段，并预生成明天的复习卡片
python -m backend.nightly
python -m backend.nightly --date 2026-11-13  # 指定“当晚”，卡片生成到 11-14
python -m backend.nightly --legacy           # 旧的两步整合（不处理待处理文档）
python -m backend.nightly --offline           # 跳过整合，只用本地模板出题

# 桌宠界面（可拖动，右键菜单可重新加载/退出）
# 昨晚已生成卡片时直接读本地缓存，不再等云端；缓存缺失才后台补题
python -m backend.desktop_pet
python -m backend.desktop_pet --offline   # 不调用云端
python -m backend.desktop_pet --smoke-test --screenshot shot.png

# 自动读屏（默认项目私有 OCR 引擎；截图只在内存，不落盘）
python -m backend.setup_local_ocr --check           # 检查私有引擎是否就绪
python -m backend.local_ocr --check                 # 查看引擎/mkldnn/线程
python -m backend.screen_capture --self-test        # 自检截图和 OCR
python -m backend.screen_capture --once --dry-run   # 只识别一次，不写库
python -m backend.screen_capture                    # 持续读取，默认每 2 秒检查画面
python -m backend.screen_capture --ocr-engine rapid # 指定 Rapid
python -m backend.screen_capture --ocr-backend umi  # 可选：用户自己的 Umi HTTP
python -m backend.screen_capture --ocr-backend windows  # 备用 Windows OCR
python -m backend.screen_capture --full-screen      # 整屏读取（隐私风险更高）

# 录音链路（本地 Vosk；需先按 USAGE.md 下载模型）
python -m backend.audio_capture --list-devices
python -m backend.audio_capture --wav data/asr_test.wav --dry-run --show-text
python -m backend.audio_capture --once --seconds 10
python -m backend.audio_capture --source both       # 麦克风 + 系统声音
python -m backend.audio_capture --source system     # 只看系统声音

# 集中控制中心
python -m backend.control_center

# 运行测试（测试使用假 LLM，不消耗 API）
python -m pytest -q
```

数据库默认位于 `data/memory.db`，可用 `MEMORY_DB` 或 `--db` 覆盖。

## 一键安装

第一次使用先双击 `setup.bat`：

- 安装 `requirements.txt`（自动尝试多个 PyPI 镜像）
- 创建 `.env` 并提示输入 DeepSeek key
- 自动寻找/复制 Umi 的 Paddle/Rapid OCR 插件到 `vendor/`
- 下载并解压 Vosk 中文小模型到 `models/`

也可以只检查环境：

```bash
python -m backend.setup_all --check
```

## 一键启动

双击 `start.bat`，会显示菜单：

1. 启动桌宠（真实数据）
2. 演示模式（自动生成 3 张今天的示例卡片）
3. 启动屏幕读取
4. 启动录音
5. 运行测试
6. 打开使用说明
7. 导入 PDF/DOCX/TXT/Markdown（文件选择器，可选任意位置）
8. 查看记忆节点（可继续输入 id 看详情）
9. 运行 nightly（整合片段 + 生成次日卡片）
10. 打开控制中心（功能最完整的管理界面）
11. 安装/检查 OCR、Vosk 和 .env

只想快速看效果，直接双击 `start_demo.bat`：它会重建
`data/demo_start.db`（不会碰真实库）并打开桌宠。

桌宠运行时按 `Ctrl+Alt+E` 可以对当前窗口做一次手动 OCR 截图；
也可以右键桌宠选择“手动截图”。

也可以直接双击 `start_center.bat` 打开控制中心。

## 每日使用顺序

1. 白天可让 `python -m backend.screen_capture` 和 `python -m backend.audio_capture` 在后台运行：屏幕默认每 2 秒检查一次前台窗口，录音同时监听麦克风和系统声音；两者都只在内存中处理，变化/说话时才转写并脱敏写入 `segment`。
2. 打开桌宠，复习昨晚生成的卡片；缓存完整时不会调用云端。
3. 晚上运行 `python -m backend.nightly`：先处理 `--defer`/失败的待处理文档，再把当天未处理片段（手动文本 + 屏幕片段 + 录音片段）交给每日摘要 subagent 和记忆管理 agent，最后生成第二天的卡片。
4. 第二天重复第 2 步。若某天忘记运行夜间任务，桌宠会自动回退到本地模板，并在后台尝试补题。

## 屏幕读取说明

- 默认使用项目私有的 **PaddleOCR-json / RapidOCR-json**（`vendor/ocr_engines/`），由本项目的隐藏子进程运行；不占用用户 Umi-OCR 的端口、进程或设置。
- 控制中心“采集”页可以把 **OCR 后端** 切到 **Windows 自带 OCR**，不需要 `vendor/`；需要系统安装中文 OCR 语言包。
- Paddle 默认 `enable_mkldnn=true`；Rapid 更省内存但不支持 mkldnn。用 `--ocr-engine paddle|rapid` 选择。
- 把 Umi-OCR 的插件目录复制为私有引擎：
  ```bash
  python -m backend.setup_local_ocr \
    --paddle-from "D:/Umi-OCR_Paddle/UmiOCR-data/plugins/win7_x64_PaddleOCR-json" \
    --rapid-from "D:/Umi-OCR_Rapid/UmiOCR-data/plugins/win7_x64_RapidOCR-json"
  ```
  `vendor/` 已被 gitignore；引擎为 MIT 许可。
- 也可以改用用户自己的 Umi HTTP 服务：`--ocr-backend umi`；`python -m backend.umi_ocr --check` 查看引擎/mkldnn。
- 没有私有引擎或 Umi 时可用 `--ocr-backend windows` 回退到 Windows 自带 OCR。
- **默认只读当前前台窗口**，不读整块屏幕；窗口标题/进程命中排除规则时直接跳过。
- 默认排除密码管理器、银行/支付、无痕/隐私浏览、登录页等；可在 `data/screen_exclusions.json` 中追加：
  ```json
  {"title_keywords": ["我的私人页面"], "processes": ["someapp.exe"]}
  ```
- 密码、API key、JWT、私钥、长令牌、银行卡号等敏感行整行丢弃；其余文本复用 `scrub.mask` 脱敏。
- 截图只在内存中处理，不保存文件；OCR 原文不落库，只有脱敏文本写入 `segment`。
- `--full-screen` 会读到背景窗口，隐私风险更高，仅在你明确需要时使用。
- 目前没有桌宠录音/采集指示灯，按 `Ctrl+C` 停止读取。

## 录音说明

- 需要先下载 Vosk 中文小模型到 `models/`，步骤见 [USAGE.md](USAGE.md)。
- 默认 `--source both`：麦克风和系统声音回环同时监听；同一个声音被两边录到时按文本相似度去重。
- Vosk 使用 16 kHz 单声道 PCM；音频只存在内存，转写后丢弃，不落盘。
- 转写文本复用与屏幕相同的脱敏/敏感行丢弃规则。
- 小模型准确率有限；可用 `--model-path` 换成更大的 Vosk 模型。

## 隐私边界

原始音频、原始转写、屏幕截图、OCR 原文、真实姓名均留在本机。云端只会收到由
`backend/scrub.py` 生成的脱敏文本；`[人物1]` 等占位符与真实值的映射只写入本机
`placeholder_map` 表。

## 许可证

本项目以 [MIT 许可证](LICENSE) 发布。`vendor/` 下的 PaddleOCR-json / RapidOCR-json
引擎按各自的上游许可证（MIT / Apache-2.0）分发，不属于本仓库内容，也不随仓库提交。
