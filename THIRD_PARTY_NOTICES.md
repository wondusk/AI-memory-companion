# 第三方组件与许可

本仓库以 MIT 发布（见 [LICENSE](LICENSE)）。`amc/`（Go + Wails 重写版）在运行时或分发包里
会用到下列第三方组件，它们不属于本仓库代码，按各自上游许可证分发。

> 本文件为手工整理的可读版本。完整依赖清单（含传递依赖与精确版本）可用
> `scripts/gen-third-party.ps1` 自动生成并对照；直接依赖见 `amc/go.mod`、`amc/frontend/package.json`。

## 运行时/分发包内组件

| 组件 | 用途 | 许可证 | 上游 |
|---|---|---|---|
| Vosk（`libvosk.dll`） | 离线语音识别运行时 | Apache-2.0 | https://github.com/alphacep/vosk-api |
| vosk-model-small-cn-0.22 | 中文小模型（内嵌/下载） | Apache-2.0 | https://alphacephei.com/vosk/models |
| `libstdc++-6.dll` | Vosk 的 C++ 运行时依赖（随包分发） | GPL-3.0 **WITH GCC Runtime Library Exception** | https://gcc.gnu.org/onlinedocs/libstdc++/manual/license.html |
| `libgcc_s_seh-1.dll` | Vosk 的 GCC 运行时依赖（随包分发） | GPL-3.0 **WITH GCC Runtime Library Exception** | https://gcc.gnu.org/onlinedocs/gcc/Exception-Handling.html |
| `libwinpthread-1.dll` | Vosk 的线程运行时依赖（随包分发） | MIT（mingw-w64 winpthreads） | https://www.mingw-w64.org |
| llama.cpp（`llama-server.exe`） | 本地语义向量运行时（按需下载） | MIT | https://github.com/ggml-org/llama.cpp |
| bge-small-zh-v1.5（GGUF 量化） | 中文语义向量模型（按需下载） | MIT | https://huggingface.co/CompendiumLabs/bge-small-zh-v1.5-gguf |
| RapidOCR-json / PaddleOCR-json | 本地 OCR 子进程引擎（可选，一键部署） | Apache-2.0 / MIT | https://github.com/hiroi-sora/RapidOCR-json 、 https://github.com/hiroi-sora/PaddleOCR-json |
| WebView2 Runtime | Windows 系统内置浏览器内核 | Microsoft 许可 | https://developer.microsoft.com/microsoft-edge/webview2/ |
| Nunito 字体 | 界面字体 | SIL OFL 1.1（见 `amc/frontend/src/assets/fonts/OFL.txt`） | https://fonts.google.com/specimen/Nunito |

> **关于 MinGW 运行时例外**：`libstdc++-6.dll`、`libgcc_s_seh-1.dll` 以动态链接方式随 Vosk
> 分发包携带。GCC Runtime Library Exception 允许在闭源/不同许可的程序中动态链接这些运行时库，
> 不强制本仓库或使用方以 GPL 授权。`libwinpthread-1.dll` 采用 MIT 许可。三者的精确版本可从
> 随包 DLL 的版本资源或 Vosk `0.3.45` 发行包核对（见 `.github/vosk-dlls.sha256`）。

## Go 直接依赖（`amc/go.mod`）

| 模块 | 用途 | 许可证 | 上游 |
|---|---|---|---|
| github.com/wailsapp/wails/v2 | 桌面应用框架 | MIT | https://github.com/wailsapp/wails |
| modernc.org/sqlite | 纯 Go SQLite 驱动 | BSD-3-Clause | https://gitlab.com/cznic/sqlite |
| github.com/mutecomm/go-sqlcipher/v4 | SQLCipher 支持（可选变体） | BSD-3-Clause | https://github.com/mutecomm/go-sqlcipher |
| github.com/gen2brain/malgo | miniaudio 绑定（录音） | Unlicense | https://github.com/gen2brain/malgo |
| github.com/jh125486/pdf | PDF 文本抽取（`ledongthuc/pdf` 的安全加固分支，合并上游多个 panic/资源上限修复） | BSD-3-Clause | https://github.com/jh125486/pdf |
| github.com/bodgit/sevenzip | 7z 解压（OCR 引擎安装） | BSD-3-Clause | https://github.com/bodgit/sevenzip |
| github.com/klauspost/compress | zstd 解压（微信消息正文） | BSD-3-Clause | https://github.com/klauspost/compress |
| github.com/andybalholm/brotli | Brotli 解压 | MIT | https://github.com/andybalholm/brotli |
| fyne.io/systray | 系统托盘 | Apache-2.0 | https://github.com/fyne-io/systray |
| git.sr.ht/~jackmordaunt/go-toast/v2 | Windows 通知 | BSD-3-Clause | https://git.sr.ht/~jackmordaunt/go-toast |
| golang.org/x/crypto | 加密原语 | BSD-3-Clause | https://pkg.go.dev/golang.org/x/crypto |
| golang.org/x/sys | 系统调用 | BSD-3-Clause | https://pkg.go.dev/golang.org/x/sys |
| golang.org/x/net | 网络（传递依赖） | BSD-3-Clause | https://pkg.go.dev/golang.org/x/net |
| golang.org/x/text | 文本处理（传递依赖） | BSD-3-Clause | https://pkg.go.dev/golang.org/x/text |

其余 Go 传递依赖（如 `modernc.org/libc`、`ulikunitz/xz`、`pierrec/lz4` 等）的清单与许可证见自动生成结果；
它们的许可证均要求保留版权声明，发布二进制时请保留本文件与各自的 LICENSE 文本。

## 前端运行时依赖（`amc/frontend/package.json` → `dependencies`，随 webview 打包）

| 组件 | 用途 | 许可证 | 上游 |
|---|---|---|---|
| vue | 前端框架 | MIT | https://github.com/vuejs/core |
| dompurify | HTML 净化（XSS 防护） | Apache-2.0 OR MPL-2.0 | https://github.com/cure53/DOMPurify |
| katex | 数学公式渲染 | MIT | https://github.com/KaTeX/KaTeX |
| marked | Markdown 渲染 | MIT | https://github.com/markedjs/marked |

> `devDependencies`（vite、@vitejs/plugin-vue、@playwright/test 等）不进入运行时产物，不随包分发。

## 维护

- 发布二进制时请保留本文件。
- 不要把 `models/`、`third_party/`、`internal/assets/*.zip`、`internal/assets/vosk-dlls/`
  提交进仓库（已在 `.gitignore` 中忽略）。
- 依赖升级后运行 `scripts/gen-third-party.ps1` 重新生成完整清单并对照本文件。
