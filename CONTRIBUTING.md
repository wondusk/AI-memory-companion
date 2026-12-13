# 参与开发

仓库里有两套实现，改哪一套就先看哪一套的说明：

| 实现 | 目录 | 入口文档 | 测试 |
|---|---|---|---|
| Python + PyQt6 | `backend/`, `tests/` | `README.md`、`USAGE.md` | `python -m pytest -q`（假 LLM/Umi，不联网） |
| Go + Wails v2 + Vue 3 | `amc/` | `amc/README.md` | `go vet ./... && go test ./...`；前端 `cd amc/frontend && npm ci && npm run build` |

两边共用同一份 SQLite schema v2，`data/memory.db` 可以互相打开。

## 环境

- Python 3.12+：`python -m pip install -r requirements.txt`（国内用清华镜像）
- Go 1.26+、Node 18+、Wails CLI v2：见 `amc/README.md`
- 完整内嵌构建额外需要 Zig（`winget install -e --id zig.zig`）、`third_party/vosk/` 下的
  运行时 DLL、以及 `amc/models/vosk-model-small-cn-0.22/`（都在 `.gitignore` 里，不入库）

## 提交前

1. Python 侧：`python -m pytest -q`
2. Go 侧：`cd amc && go vet ./... && go test ./...`
3. 前端如果改了界面：`cd amc/frontend && npm run build`；`amc/frontend/dist/` **不入库**（`.gitignore` 已忽略，仓库里只有 `dist/.gitkeep` 占位），发布流程会从源码重新构建

> `amc/frontend/wailsjs/` 是 Wails 生成的绑定，**需要提交但不要手改**（CI 会 `git diff` 校验）。
> `amc/frontend/dist/` 不入库，不要提交构建产物。

## 版本与发布

- 版本号单一来源是 `amc/wails.json` 的 `info.productVersion`，`amc/internal/version/version.go` 必须与之一致（CI 会校验）；`installer.nsi` 的 `APP_VERSION` 只是 `!ifndef` 占位
- 打包顺序：

```powershell
cd amc
powershell -ExecutionPolicy Bypass -File packaging/build-embedded.ps1   # 单文件全内嵌 exe
powershell -ExecutionPolicy Bypass -File packaging/package.ps1          # 便携 zip
powershell -ExecutionPolicy Bypass -File packaging/build-installer.ps1  # NSIS 安装包
```

- 产出：`amc/dist/AI-Memory-Companion-Setup-<version>.exe`、`amc/dist/AI-Memory-Companion-<version>-portable.zip`
- 发版：打 tag `v<version>` → `gh release create`（描述可参考 `docs/RELEASE-*.md`），上传上面两个文件
- **发布页无需再改**：`site/index.html` 由 `site/assets/site.js` 在页面加载时读取 GitHub Releases，自动更新版本号、
  渠道（正式版 / 预发布）、两个包的体积与下载直链，并用 Release 正文重排「最近的变化」（只放行
  标题 / 列表 / `行内代码` / **粗体** / [链接](地址)，正文先整体转义，防 XSS）。所以发版只改
  `installer.nsi` 的版本号、打 tag、传产物三件事
- 需要跟着产物命名一起改的地方：产物改名时同步 `site/assets/site.js` 的 `pickAsset()` 正则，
  以及 `site/index.html` 里的兜底文案（接口限流 / 离线时页面就显示它，不能留旧版本号误导）
- 发布页调试：`npx serve site` 后打开 `http://localhost:3000`；直接双击 `site/index.html`
  （`file://`）不会打接口，只会显示兜底内容

## 约定

- 不要把 `.env`、`data/`、`models/`、`third_party/`、`internal/assets/*.zip`、`internal/assets/vosk-dlls/` 提交进仓库
- 隐私边界不变：只有脱敏文本可以出本机；新增外发请求要在 README 的隐私一节写明
- 破坏性改动（数据库 schema、配置文件名）必须在 `CHANGELOG.md` 和发布说明里写清楚迁移方式
