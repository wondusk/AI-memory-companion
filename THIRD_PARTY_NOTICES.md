# 第三方组件与许可

本仓库以 MIT 发布（见 [LICENSE](LICENSE)）。`amc/`（Go + Wails 重写版）在运行时或分发包里
会用到下列第三方组件，它们不属于本仓库代码，按各自上游许可证分发：

| 组件 | 用途 | 许可证 | 上游 |
|---|---|---|---|
| Vosk（`libvosk.dll` 及依赖 DLL） | 离线语音识别运行时 | Apache-2.0 | https://github.com/alphacep/vosk-api |
| vosk-model-small-cn-0.22 | 中文小模型（内嵌/下载） | Apache-2.0 | https://alphacephei.com/vosk/models |
| llama.cpp（`llama-server.exe`） | 本地语义向量运行时（按需下载） | MIT | https://github.com/ggml-org/llama.cpp |
| bge-small-zh-v1.5（GGUF 量化） | 中文语义向量模型（按需下载） | MIT | https://huggingface.co/CompendiumLabs/bge-small-zh-v1.5-gguf |
| RapidOCR-json / PaddleOCR-json | 本地 OCR 子进程引擎（可选，一键部署） | Apache-2.0 / MIT | https://github.com/hiroi-sora/RapidOCR-json 、 https://github.com/hiroi-sora/PaddleOCR-json |
| Wails v2 | Go 桌面应用框架 | MIT | https://github.com/wailsapp/wails |
| WebView2 Runtime | Windows 系统内置浏览器内核 | Microsoft 许可 | https://developer.microsoft.com/microsoft-edge/webview2/ |
| fyne.io/systray | 系统托盘 | Apache-2.0 | https://github.com/fyne-io/systray |
| go-toast | Windows 通知 | BSD-3-Clause | https://git.sr.ht/~jackmordaunt/go-toast |
| modernc.org/sqlite | 纯 Go SQLite 驱动 | BSD-3-Clause | https://gitlab.com/cznic/sqlite |
| gen2brain/malgo | miniaudio 绑定（录音） | Unlicense | https://github.com/gen2brain/malgo |
| jh125486/pdf | PDF 文本抽取（`ledongthuc/pdf` 的安全加固分支，合并上游多个 panic/资源上限修复） | BSD-3-Clause | https://github.com/jh125486/pdf |
| Nunito 字体 | 界面字体 | SIL OFL 1.1（见 `amc/frontend/src/assets/fonts/OFL.txt`） | https://fonts.google.com/specimen/Nunito |

发布二进制时请保留本文件；不要把 `models/`、`third_party/`、`internal/assets/*.zip`、
`internal/assets/vosk-dlls/` 提交进仓库（已在 `.gitignore` 中忽略）。
