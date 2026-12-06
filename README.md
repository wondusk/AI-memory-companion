# AI 记忆增强伙伴 · AI Memory Companion

一个**本地优先、隐私优先**的 AI 记忆增强桌面伙伴：白天采集你在电脑上的学习与工作痕迹，夜间用多智能体把碎片整合成一张记忆图，次日按遗忘曲线向你提问，帮你把「看过」变成「记住」。

> 当前发布版：**0.3.0**（Go + Wails v2 + Vue 3 桌面应用）。
> 安装 / 每日流程 / 完整命令 / 故障排查见 [USAGE.md](USAGE.md)；架构与数据流见 [read1.md](read1.md)；构建与打包见 [amc/README.md](amc/README.md)；版本历史见 [CHANGELOG.md](CHANGELOG.md)。

## 核心闭环

1. **采集**：屏幕 OCR（默认只读当前前台窗口）、麦克风 / 系统回环录音（Vosk 本地转写）、手动截图、粘贴文本、导入 PDF/DOCX/TXT/Markdown。
2. **本地脱敏**：所有原文在本机脱敏，真实姓名换成 `[人物1]` 等占位符，映射只存本机。
3. **夜间整合**：每日摘要 subagent → 记忆库管理 agent（先看简略索引、按需取详情）→ 单事务写入记忆图。
4. **次日复习**：按 1/3/7/14/30/60/120 天的间隔阶梯出题，三按钮反馈（模糊 / 记住了 / 很简单），重要度低的自动移出复习。

## 现在可用的功能

桌面应用有这些页签：**概览 · 记忆库 · 记忆助手 · 写作 · 精选 · 热榜 · 采集 · 图谱 · 报告 · 日历 · 通知 · 功能说明 · 设置**。

- **全局搜索**：`Ctrl+K` 命令面板，跨记忆、精选、热榜、聊天片段、文档与页面跳转统一检索。
- **记忆日历**：按月查看每天新增记忆、到期待办与复习卡片密度，点日期看当天节点。
- **通知中心**：夜间整合、待办到期、精选与更新提醒留档，支持未读筛选 / 全部已读 / 跳转来源。

- **记忆库**：检索（BM25 + 本地语义向量混合排序）、编辑、AI 改写、重要度调整、回收站（归档 / 恢复 / 永久删除）。
- **记忆助手**：多轮对话、按需检索记忆，回答标注依据节点，可提议修改 / 删除（确认后落库）。
- **写作**：按一句需求从记忆里取材，生成学习总结 / 主题报告 / 复习提纲等 Markdown（带 `[#id]` 引用），可导出 A4 手写风 HTML。
- **精选**：订阅 RSS / Atom 与内置源（20 个，含历史今天、每日诗词、Bing 壁纸、新闻、科技、AI、工程博客），每天定时抓取、脱敏、打分，推送「今日精选」。
- **热榜**：直连 6 家平台实时榜单（必应热搜 / 百度热搜 / 知乎热榜 / B站排行 / 头条热榜 / 抖音热榜），同事件跨平台去重、与订阅长文统一排序。
- **推荐偏好**：把「关心 / 不关心」的主题填进设置，打分按偏好加权；对单条标「有用 / 没用」会调权重或静音该源。
- **采集**：屏幕读取（PaddleOCR / RapidOCR 私有引擎、Windows 系统 OCR 或 Umi 三种后端）、录音、窗口排除规则、手动截图（`Ctrl+Alt+E`）。
- **聊天读取与导入**：读取微信 / QQ 聊天窗口（滚动 OCR，前台）、导入官方导出的聊天记录文件（txt/html/mht）；另有**微信直连 / QQ 直连**（⚠ 高风险）直接读取本机聊天库，支持「全部 / 仅群聊 / 仅私聊」筛选与多选特定群聊后批量分析（只读取所选会话），详见下方「高风险功能与免责声明」。
- **图谱**：按日期 / 关系可视化记忆图。
- **数据与隐私工具**：API Key 用 Windows DPAPI 加密、每日自动备份（保留 7 份）、口令加密备份（Argon2id + AES-256-GCM）、WebDAV 上传与恢复、整库 Markdown 导出、存储分类统计与自动清理、数据库自检与自愈、LLM 用量统计。
- **系统集成**：托盘菜单、关窗隐藏到托盘、单实例、开机自启（HKCU）、待办到期与夜间完成系统通知、自动更新（安装前等待旧进程退出）。

## 界面

套用 **Lumen** 设计系统：10 套配色 × 浅色 / 深色 / 跟随系统（保留同一色相，只切深浅）、可选液态玻璃质感、可调圆角、默认最大化。

## 下载与安装

从 [Releases](https://github.com/wondusk/AI-memory-companion/releases) 下载：

| 包 | 说明 |
|---|---|
| `AI-Memory-Companion-Setup-<版本>.exe` | NSIS 安装包，按用户安装（无需管理员），桌面 + 开始菜单快捷方式，可在「应用和功能」卸载 |
| `AI-Memory-Companion-<版本>-portable.zip` | 便携版，解压即用；模型与 Vosk 运行时已内嵌，首启自动释放 |

- 需要系统 **WebView2**（Win11 自带；Win10 多数已装）。
- 首次使用在「设置 → API 与连接」填入 DeepSeek key（写入本机 `.env`）；**不填也能用**本地模板出题、手动入库与演示数据。
- 便携版若未部署本地 OCR 引擎，会自动回退到 Windows 系统 OCR，无需手工折腾。

## 从源码构建

```powershell
cd amc
wails build -clean            # 默认纯 Go 构建（无需 C 工具链）
# 发布版（内嵌模型 + Vosk 运行时，单文件）：
powershell -ExecutionPolicy Bypass -File packaging/build-embedded.ps1
powershell -ExecutionPolicy Bypass -File packaging/package.ps1
```

依赖 Go 1.26+、Node 20.19+、Wails CLI v2。完整构建、打包、测试与验证流程见 [amc/README.md](amc/README.md)。

## Python 原版（已冻结，仅参考）

`backend/` 是项目的原始 Python + PyQt6 实现，**已冻结（FROZEN）**：后续只维护 Go 版，Go 是唯一的 schema owner（SQLite 迁移到 v10），schema 版本号只由 Go 演进。Python 侧保留作参考实现、控制中心（`python -m backend.control_center`）与聊天消息重要性筛选（`backend/highpriority_filter.py`，纯本地启发式打分）等独立实验，**不再演进 schema**；两者的 `schema_meta.version` 语义从第 3 版起已分叉，请勿让 Python 与 Go 写同一份 `memory.db`。日常请使用 Go 桌面版。

```bash
python -m pip install -r requirements.txt
python -m backend.control_center     # 控制中心
python -m pytest -q                  # 测试（使用假 LLM，不消耗 API）
```

## 隐私边界

原始截图、音频、OCR 原文、真实姓名都不出本机；云端只接收由本地脱敏生成的文本。截图默认只在内存处理（Windows 系统 OCR 后端会短暂写临时文件并立即删除）。`placeholder_map` 只在本地数据库。聊天直连的解密与读取链路同样全程不联网；唯一例外是你显式勾选「生成 AI 摘要」时，所选会话文本会发送到你配置的模型服务商（界面已标注）。API Key 默认以 Windows DPAPI（当前用户作用域）加密存储，用户级配置备份亦为 DPAPI 加密。

## 高风险功能与免责声明

「微信直连」「QQ 直连」会读取**你本人正在运行且已登录的**微信 / QQ 进程内存以提取本地聊天库密钥，并把本机数据库解密为临时副本供本机分析。它只读（不注入、不改聊天库）、解密与读取不联网、密钥不落盘、解密副本断开即删；GUI 每次连接需二次确认，CLI 需显式 `--yes`。

**该能力仅限备份与分析你本人账号的数据，禁止用于获取他人聊天记录。** 此类实现可能违反微信 / QQ 用户协议（账号风控风险自负）；未经同意获取他人聊天记录可能触犯《个人信息保护法》《刑法》第二百五十三条之一等法律。完整条款见 [docs/DISCLAIMER.md](docs/DISCLAIMER.md)，使用本软件即表示你已阅读并同意。

## 许可证

本项目以 [MIT 许可证](LICENSE) 发布。`vendor/` 下的 PaddleOCR-json / RapidOCR-json 引擎按各自上游许可证分发，不属于本仓库内容，也不随仓库提交。第三方组件许可见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。
