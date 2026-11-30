# v0.2.1 — 配置保存修复 + 安装包

## 下载

| 文件 | 说明 | 大小 |
|---|---|---|
| `AI-Memory-Companion-Setup-0.2.1.exe` | **安装包**（推荐）：双击安装，自动创建桌面/开始菜单快捷方式，可在「应用和功能」卸载 | 约 55 MB |
| `AI-Memory-Companion-0.2.1-portable.zip` | **便携版**：解压到任意目录，双击 `amc.exe` 即用，不写注册表 | 约 62 MB |

两个包里的程序完全一样（都是一个 `amc.exe`），区别只在安装方式：

- 安装包装到 `%LOCALAPPDATA%\Programs\AIMemoryCompanion`（按用户安装，不需要管理员），带卸载入口；
- 便携版不写系统，数据、模型、`.env` 都在解压目录里，适合放 U 盘或换机器。

静默安装：`Setup-0.2.1.exe /S /D=C:\path`；静默卸载：`uninstall.exe /S`（默认保留数据），
`uninstall.exe /S /PURGEDATA` 连数据一起删。

## 本版修复

- **保存 API Key 不再覆盖已配置的模型与网关**：以前界面表单预填了默认值，点保存会把
  `DEEPSEEK_MODEL` / `ANTHROPIC_BASE_URL` 改回默认；现在只覆盖你明确填写的字段，留空即保留原值，
  写前还会把旧 `.env` 备份成 `.env.bak`
- 概览页表单预填当前配置，并新增「测试连接」按钮（`TestLLM`），直接验证 key / 模型 / 网关是否可用
- 新增单测覆盖「只改 key」「全部留空」「显式改模型/网关」三种保存场景
- 打包脚本修正版本号读取与 NSIS 定位，Release 现在同时产出安装包与便携 zip

## 从 v0.2.0 升级

- 安装包覆盖安装同一目录即可，`data/`、`models/`、`.env` 原地保留
- 便携版替换 `amc.exe` 即可，数据在同目录

## 已知限制

- 录音需要 cgo 构建（发布版已包含）；系统回环依赖 WASAPI，无回环设备时自动降级为仅麦克风
- 系统 OCR 后端会短暂写 `%TEMP%\amc-ocr-*.png` / `amc-ocr-*.ps1`（用完即删）
- 依赖系统 WebView2（Win11 自带，Win10 多数已装）
- 桌宠为 Vue 卡片界面，没有 Python 版的立绘动画与窗口位置记忆

## 构建

本次由 GitHub Actions `Release build` 工作流在 windows-latest 上构建：
Go 1.26 + Wails v2.17.1 + Zig 0.13.0 + NSIS 3.x。
