# 安全说明与残留风险（Security Notes）

本文件记录本次安全加固后的状态与残留风险。

## 已修复（代码级）
- H-1 微信/QQ 摘要：发往云端前经 `App.redactForCloud` 脱敏。
- N-1 ASR 转写纠错：发往云端前脱敏。
- H-2 OCR 引擎：自定义 URL 必须 https + 公网 + 显式 SHA256；禁止「下载即执行」。
- D-2 PDF 解析：改用已修复 fork `github.com/jh125486/pdf`，并加 64MB 文件上限。
- M-1 API Key：launcher 用 Windows DPAPI 加密存 `data/secret.bin`，`.env` 不再存明文；backend 优先 DPAPI 解密读取。
- M-3 WebDAV：强制 https；恢复下载限制在已保存主机之下（防 SSRF）。
- L-1 更新包：强制非空 SHA256；L-4 安装路径非法字符校验。
- L-3 `start.bat` 节点 id 数字校验 + 引号。
- L-5 DOCX：优先 `defusedxml` + 拒 DTD/ENTITY + 限大小。
- Z-1 备份解压：`memory.db` 上限。
- F-1 Feed：连接期按已校验 IP 拨号，闭合 DNS-rebinding。
- D-1 微信解密：启动清理陈旧 `amc-wxdump-*` + 临时目录 `icacls` 收紧。
- **L-2 Vosk 模型**：已固定官方 SHA256（`3af8b0e7e0f835ae9d414ce5df580237a3cfb08d586c9fbbb0f7ff29ad5b14ba`，43898754 字节，多源核对），下载后强制校验。
- **W-1 / M-2 缓解**：新增 `internal/securefs.LockDownDir`，在 `store.Connect` 对 `data/` 目录用 `icacls` 去除继承、仅授予当前用户完全控制；微信解密临时目录同样收紧。
- **M-4 部分**：脱敏正则增补护照号、IPv4、机构/地址启发式（非 NER，可能误报/漏报）。

## 仍需产品决策 / 残留风险
- **M-2 数据库加密（可插拔驱动，已落地架构）**：`internal/store` 现分两个构建：
  - `driver_default.go`（`!sqlcipher`）：modernc 纯 Go、**明文**、无需 CGO（默认构建）。
  - `driver_sqlcipher.go`（`sqlcipher`）：SQLCipher 整库加密，DSN 追加 `_pragma_key`（取自 `AMC_DB_KEY`）。
  启用加密需在具备 C 工具链的机器上：`set CGO_ENABLED=1; go get github.com/mutecomm/go-sqlcipher/v4; go build -tags sqlcipher ./...`。
  **限制**：本机 `CGO_ENABLED=0`、无 gcc、EFS 不支持（cipher 报"不支持该请求"），故无法在本环境构建/运行加密变体；默认仍是明文 + `icacls` 收紧。
- **M-4 完整中文 NER**：仍需离线中文 NER 模型才能可靠覆盖姓名/复杂地址/机构；当前为规则启发式。
- **D-1 dual-use**：微信「读内存提 key + 解密聊天库」能力属产品核心功能，已加固清理与权限，但能力本身保留，需 UI 明确高风险二次确认。
- **依赖 CVE**：建议 CI 接入 `govulncheck` / `pip-audit` / `npm audit` / `osv-scanner`。
- **测试注意**：`internal/usage::TestRecordAndDaily` 为日期相关历史测试（硬编码 2026-12-01 超出 `Daily(7)` 窗口），非本次改动引入。
