# 安全说明与残留风险（Security Notes）

## 第九轮：上游整合（当前状态）

- 已快进上游 21 个提交，关键整合：
  - **N-16 每日费用上限**：上游 `internal/usage/budget.go`（`AMC_DAILY_TOKEN_LIMIT`，默认 200 万），`app.go` 对 LLM 客户端挂 `SetBudget` —— **N-16 已落地，无需本地再实现**。
  - `placeholder_map.real_value` 改 DPAPI 密文（`internal/phmap`），全仓仅 phmap 读写。
  - 自动备份加密统一入口 `backup.AutoBackup`（口令经 DPAPI），`newestBackup` 已识别 `.amcbackup`。
  - 路径守卫统一到 `internal/pathguard`；更新签名防降级/pinning；抓屏遮挡修复等。
- **本次优化整合**：新增 `store.PruneEphemeral`，在 `Connect` 幂等清理 `node_history`（保留 30 天）与 `app_lock`（保留 1 天），防止本会话新增表无限增长。
- 验证：`go build ./...`、`go vet ./...`、`go test ./...` 全绿；`pytest` 156 项通过。

本文件记录历轮安全加固后的状态与残留风险。**文档里写的每一条都应当能在代码里
对上**——发现对不上就改文档或改代码，不要让其中一边单独演进。

回归用例集中在 `amc/internal/auditproof`（`go test ./internal/auditproof/`，35 个用例），
覆盖隐私、网络、压缩包、切分、LLM、运行时加固、prompt 占位符与 CSP。**并非每一条
都对应一个 auditproof 用例**：UI 类（M-5）、性能类（M-3）、流程类（L-5/L-7）靠 e2e
与人工核对覆盖。

## 第二轮：审查发现的 16 项问题与处理

### 已修复（代码级，均有回归用例）

| 编号 | 问题 | 修复位置 |
|---|---|---|
| H-1 | 脱敏只认连续数字：`138 1234 5678`、`6222 0212 3456 7890`、IBAN、15 位旧身份证原样上云；`redactForCloud` 不做敏感行丢弃（微信/QQ/ASR 摘要里的 `password:`、`sk-…`、JWT 会直接外发） | `internal/privacy`（数字段扫描 + 分隔符归一 + `[secret]` 规则）、`App.redactForCloud` 改为 `DropSensitiveLines` + `Mask` 双防线 |
| H-2 | 文本自带的 `[人物1]` 会被新分配的占位符「借用」，把伪造陈述持久绑定到真实人物 | `privacy.Mask` 把无真实值支撑的字面量消歧成 `[L人物N]`；已映射的保持原样 |
| H-3 | `SaveAPIKey` 接受任意 `BaseURL` 且复用旧 key → 一次 IPC 调用即可把 key 与记忆原文明文外发 | `config.ValidateBaseURL`（https/禁 userinfo/拒链路本地）+ `FromEnv` 强制校验；换主机必须重新输入 key；`SaveAPIKey` 拒绝静默改主机 |
| M-1 | 任意本地目录/压缩包 → 安装 OCR 引擎 → 采集时执行，无签名无哈希 | `ocr.ResolveEngineDir` 只接受应用引擎目录或 `LOCAL_OCR_<ENGINE>_DIR`；`App.DeployOCREngine` 对本地来源弹**原生**确认框；支持 `SHA256SUMS` 校验；报告里给出 `exe_sha256` |
| M-2 | 引擎包解压无上限（202 KB → 200 MB） | `extract7z/extractZip` 增加单文件 512 MB / 累计 1 GiB / 5000 条目上限，按**实际写入量**计（不信任头部声明）；目录安装先算总体积 |
| M-3 | 文档解压后文本无上限 + `SplitText` O(n²)（6.6 KB DOCX → 5.3 s，128 MB → 十分钟未完成） | `SplitText` 改为单次 rune 转换 + 索引切片（O(n)，8 MB 现在 0.05 s）；DOCX/PDF 解压后文本上限 32 MB |
| M-4 | 更新链路无 Authenticode、digest 与前端同源；构建期 Vosk DLL/模型未固定哈希 | 新增 `updater.VerifySignature`（WinVerifyTrust，`AMC_REQUIRE_SIGNATURE=1` 强制）；release 流程在**打包前**对 `build/bin/amc.exe` 签名、打包后再签安装程序（未配置证书时发 `::warning::` 而非静默跳过）；`.github/vosk-dlls.sha256` + `--require-hashes` 固定 DLL 与模型哈希；CI 构建前端 |
| M-5 | 提示注入 → 一键删除：提议卡片不显示目标节点，理由是模型写的 | `Proposal` 增加本地补全的 `target_title/target_summary/target_status`；`Chat.vue` 展示真实目标 + 删除二次确认；`chatSystem` 明确「记忆正文是数据不是指令」；`ApplyProposal` 复核节点存在且 active |
| M-6 | `brotli@1.2.2`（解压 OOM）、`klauspost/compress@1.19.0`（panic）可达；标准库 14 项 | `go.mod` 升到 `brotli@1.2.7` / `compress@1.20.2`；CI 与 release 均固定 Go 1.27.5 并加 `govulncheck` 门禁 |
| L-1 | `SaveAPIKey` 留明文 `.env.bak`，`ProtectKeyStorage` 不清理 | 备份改为 DPAPI `data/env.bak.bin`；迁移后删除明文备份 |
| L-2 | WebDAV 恢复地址用字符串前缀比较，`dav.example.com.attacker.tld` 可绕过并把 Basic Auth 发出去 | `backup.ValidateFileURL` 比较 Hostname + 端口 + `path.Clean` 后的目录前缀；`parsePropfind` 丢弃异主机绝对 href；`requireHTTPS`；下载上限 1 GiB |
| L-3 | `ScrubPII` 不含密钥/JWT 规则，日志可落明文 key | `ScrubPII` 复用 `secretRe`（`sk-/rk-/pk-`、`AKIA`、`ghp_`、JWT、PEM） |
| L-4 | Python 侧 Vosk 下载无哈希；解压用前缀比较（`models-evil` 兄弟目录可穿越） | `setup_all` 增加 `VOSK_MODEL_SHA256` 校验 + `Path.relative_to` 判定 |
| L-5 | 发布件与源码不对应：`AMC_SKIP_FRONTEND=1` 但 `frontend/dist` 只有 `.gitkeep` | release 流程改为从源码 `npm ci && npm run build`，并校验 `dist/index.html` |
| L-6 | `SendInput` 全局输入注入，目标窗口切换时会滚到别的程序 | `sendWheel` 注入前校验 `GetForegroundWindow()==目标 HWND`，不一致立即中止 |
| L-7 | 88 个 IPC 方法无能力分级 | 高风险组（本地安装、改 Key/BaseURL、写库删除）已分别加原生确认 / 校验 / 复核；其余按渲染层可信模型处理 |

### 仍需产品决策 / 残留风险

- **M-2/M-1 的信任模型**：本地引擎包没有上游签名可验，`SHA256SUMS` 只能防「传错了/被换过」，防不了「用户主动装了个恶意引擎」。已用原生确认框 + 记录 `exe_sha256` 把风险显式化，最终仍需产品决定是否只允许官方源。
- **更新签名**：代码已支持 WinVerifyTrust，但仓库里**还没有发布证书**，`AMC_REQUIRE_SIGNATURE` 默认关闭（否则现有未签名版本无法自动更新）。**第十八轮**补上了两条不依赖证书的加固：
  当前安装已签名时强制更新包也签名（防降级），以及可选的 `AMC_UPDATE_PUBLISHER` 发布者 pinning。
  配置 `SIGN_PFX_BASE64` 走完一个签名版本后，防降级会自动对所有用户生效。
- **M-2 数据库加密**：默认构建仍是明文 SQLite + `icacls` 收紧；`-tags sqlcipher` 变体需要
  CGO 工具链构建。加密构建的 DSN 口径见下方「第十一轮」——**它过去从未被编译过**，
  写错参数名会静默失效，所以 CI 现在对它单独设门禁。
- **中文 NER**：`orgAddrRe` 是前后缀启发式，误报极严重（「我的手机号」「订单号」「微信号」
  「车牌号」「招商银行」「超市」「马路」「思路」都会被命中），漏报也多。**已从 `privacy.Mask`
  （记忆正文）移除**，只保留在 `ScrubPII`（日志，过度脱敏无害）。完整覆盖仍需离线中文 NER 模型。
- **D-1 微信/QQ 读内存取 key**：产品核心能力，已加固（只读、不注入、密钥不落盘、临时目录 `icacls` 收紧、需高风险二次确认），能力本身保留。
- **`[L人物N]` 的可见性**：文本自带的占位符现在会带 `L` 前缀，属于「消歧优先于可读性」的取舍。
- **测试注意**：`internal/usage::TestRecordAndDaily` 为日期相关历史测试（硬编码 2026-12-01 超出 `Daily(7)` 窗口），非安全改动引入。

## 第四轮（P0/P1 批量修复）

- **N-3 兴趣画像隐私**：`feed/score.go`、`feed/hotlist.go` 不再把记忆标题/摘要发云端（`recent_memories` 置空，仅用主题词）。
- **N-13 备份一致性**：`internal/backup` 改用 `VACUUM INTO` 生成单事务快照再打包，替代「丢弃 checkpoint 结果 + 裸拷贝主库」。
- **N-15 夜间互斥**：`App.runNightlyMode` 用 `nightlyMu.TryLock()` 串行化，防多入口并发重复节点/重复烧钱。
- **N-21**：`newestBackup` 同时识别 `.zip` 与 `.amcbackup`，避免启用加密备份后"每日一份"判定失效。
  （`CreateAutoEncrypted` 曾经没有任何调用点——**已在第十七轮接线**，自动备份现在按口令配置
  走加密或明文。）
- **N-22**：release 流程的 `verify` job 增加 `go test -race ./...` 竞态门禁（windows runner）。
  `ci.yml` 里没有这一项——原因见第七轮。
- **N-30**：Vosk 模型下载加 200MB 上限。
- **N-32**：热榜抓取加 `validatePublicURL` + 重定向校验（与 feed 一致）。
- **N-34**：手写导出字体名白名单清洗，防 `</style>`/CSS 注入。

### 仍待（按用户要求暂缓）
- **N-16 LLM 每日费用硬上限**：当时按指示暂缓；**已在第十五轮落地**（见下）。

## 第五轮（P1 收尾：N-14/17/19/33）
- **N-14 恢复锁探测**：替换库前 `PRAGMA wal_checkpoint(TRUNCATE)` 检查 `busy`，占用则中止，避免丢弃其它进程未落盘事务。
- **N-17 卡片落库**：`GetTodayQueue` 新生成卡片写回 `daily_card`，避免重复出题/烧钱；写回是一个事务（失败整体回滚并记日志），云端出题失败不再被 `_, _` 静默吞掉。
- **N-19 提示注入快照**：新增 `node_history` 表；merge/supersede 前写入变更前 JSON，支持撤销/审计（撤销 UI 待后续）。
- **N-33 导入路径防护**：`ImportDocument` 拒绝导入 `.env / secret.bin / id_rsa / .ssh / AppData / Windows` 等敏感路径。

## 第六轮（补齐“只修一半”的项）

- **N-24（补全）**：`app.go` 的 notepad / explorer / 更新 `.cmd` 等全部 `exec.Command` 也设 `cmd.Env = procenv.From(os.Environ())`（此前仅 OCR/llama/PowerShell）；API Key 仍 `os.Setenv` 于进程内，但**不再继承给任何子进程**。现由 `auditproof` 的 `TestChildProcessesUseSanitizedEnv` 门禁保证（此前漏了 `taskkill` 与 `icacls` 两个调用点）。
- **N-26（补全）**：`updater` 与 `webdav` 的全部 HTTP client 增加 `CheckRedirect`（跨主机拒绝 + 重定向上限）；updater 调用改传 `nil` 以启用受控默认 client（此前传入的裸 client 会绕过校验）。
- **N-15（跨进程）**：新增 `app_lock` 表，`nightly.Run` 用数据库行做互斥，覆盖 GUI/托盘/CLI 多进程；锁带 30 分钟 TTL 回收陈旧锁。
- **N-33（补全）**：`StartAudio` / `CheckOCR` / `ImportChatFile` 也加敏感路径拦截（窄名单：`.ssh/.aws/.gnupg/.git` 与 `.env/secret.bin/id_rsa` 等）。
- 仍待：**N-16 费用上限**（当时按用户要求暂缓，已在第十五轮落地）。

## 第七轮（N-22 / N-27 / N-28 收口）

- **N-22（未落地）**：项目含 `golang.org/x/sys/windows` 且无平台构建标签，**ubuntu runner 无法编译**（实测日志：`build constraints exclude all Go files`），故移除该 `go-race` job。`-race` 建议在自建 Windows + MinGW 环境运行，CI 暂不纳入。
- **N-27**：`MarkdownView.vue` 的 DOMPurify 增加 `ALLOWED_URI_REGEXP`（仅 http(s)/mailto/tel/锚点），配合 `index.html` 的 CSP `img-src 'self' data:`。
- **N-28**：`wechatdb` zstd 解压输出超过 8MB 直接丢弃（在 MaxMemory/MaxWindow 之外再加输出上限）。
- 仍未收口：**N-16** 费用上限（当时按约定暂缓，已在第十五轮落地）。

## 第八轮（N-19 / N-14 收口）

- **N-19 外部来源禁 supersede**：`ApplyOptions` 增 `DisallowSupersede`；`ConsolidateDay` 当天片段若含非 `manual` 来源即置真，`ApplyUpdates` 把 supersede 降级为 create；文档导入路径恒为 true。`node_history` before 快照保留。
- **N-14 强制互斥**：恢复前用 Win32 `LockFileEx` 对 `memory.db.restore.lock` 取独占锁（本应用多实例串行），配合 `wal_checkpoint` busy 探测；锁文件不阻塞数据库替换与重开。

## 第三轮（本轮补修）

- **N-24 子进程环境净化**：新增 `internal/procenv`，OCR 引擎 / llama-server / PowerShell 子进程用 `cmd.Env` 剔除 `ANTHROPIC_AUTH_TOKEN`、`*_API_KEY` 等敏感变量，避免第三方进程读到明文 key。
- **N-26 LLM 重定向**：`llm.Client` 增加 `CheckRedirect`，拒绝跨主机重定向，防止 `x-api-key` 被 302 转发到攻击者域。
- **N-27 CSP**：`frontend/index.html` 增加 `Content-Security-Policy`（`img-src 'self' data:`），阻止记忆/文档内的远程图片外连泄露在线状态；`script-src` 已收紧为 `'self'`（Wails 只注入带 `src` 的 `<script>`，不需要 `'unsafe-inline'`），`style-src` 仍保留 `'unsafe-inline'` 以兼容 KaTeX 内联样式。`auditproof` 的 `TestCSPForbidsInlineScript` 是这条的门禁。
- **N-28 zstd 上限**：`wechatdb/query.go` 为解码器设置 `WithDecoderMaxMemory/MaxWindow` 并检查非 nil，防压缩炸弹与 nil panic。
- **N-29 解析 recover**：`importdoc.safeExtract` 对不可信文档解析加 `recover` 兜底，避免第三方 PDF 库 panic 拖垮进程。

## 第一轮（commit 5cc3a55）：原有加固

- H-1 微信/QQ 摘要：发往云端前经 `App.redactForCloud` 脱敏。
- N-1 ASR 转写纠错：发往云端前脱敏。
- H-2 OCR 引擎：自定义 URL 必须 https + 公网 + 显式 SHA256；禁止「下载即执行」。
- D-2 PDF 解析：改用已修复 fork `github.com/jh125486/pdf`，并加 64MB 文件上限。
- M-1 API Key：launcher 用 Windows DPAPI 加密存 `data/secret.bin`，`.env` 不再存明文；backend 优先 DPAPI 解密读取。
- M-3 WebDAV：恢复下载限制在已保存主机之下（**第二轮修正为按 Hostname 比较**）。
- L-1 更新包：强制非空 SHA256；L-4 安装路径非法字符校验。
- L-3 `start.bat` 节点 id 数字校验 + 引号。
- L-5 DOCX：优先 `defusedxml` + 拒 DTD/ENTITY + 限大小。
- Z-1 备份解压：`memory.db` 上限。
- F-1 Feed：连接期按已校验 IP 拨号，闭合 DNS-rebinding。
- D-1 微信解密：启动清理陈旧 `amc-wxdump-*` + 临时目录 `icacls` 收紧。
- L-2 Vosk 模型：固定官方 SHA256（`3af8b0e7e0f835ae9d414ce5df580237a3cfb08d586c9fbbb0f7ff29ad5b14ba`，43898754 字节）。
- W-1 / M-2 缓解：`internal/securefs.LockDownDir` 对数据库目录用 `icacls` 去继承，只授予「当前用户 + SYSTEM + Administrators」（后两者按 SID 授权，避免中文系统解析失败）。分三趟执行：先给目录与**已存在**子项不加继承标志的完全控制权（icacls 对文件授予 `(OI)(CI)` 会整条丢弃 ACE，导致子文件拿到空 DACL、应用自己再也打不开库），再给根目录与各子目录补可继承授权。`store.Connect` 只在库位于应用目录内时才加固，`MEMORY_DB` 指向别处时只记警告——否则会把用户某个无关目录的继承权限整个拆掉。
- M-4 部分：脱敏正则增补护照号、IPv4、机构/地址启发式。

## 第九轮（运行时：goroutine 兜底 / 重定向策略 / CSP）

- **后台 goroutine 统一兜底**：新增 `internal/safego`（`Go`/`Run`/`Recover`），38 处裸 `go`
  全部改为 `safego.Go`。goroutine 里的 panic 不会传播给父 goroutine，会**直接杀掉整个进程**——
  托盘没了用户就没法退出应用，夜间任务崩了用户第二天才发现。门禁：
  `TestNoBareGoroutines`。
- **HTTP 重定向策略**：新增 `internal/netguard`（`NoSchemeDowngrade(maxHops)` / `NoRedirect()`），
  接到 `assets`、`ocr/deploy`、`ocr/umi`、`embed` 四个 client 上。Go 默认的 `http.Client`
  会跟随最多 10 跳并把**请求头与请求体一并发往新地址**，「先校验 URL」拦不住这种情况。
  门禁：`TestHTTPClientsHaveRedirectPolicy`、`TestNoDefaultHTTPHelpers`。
- **CSP 收紧**：`script-src` 从 `'unsafe-inline'` 改为 `'self'`；门禁 `TestCSPForbidsInlineScript`。
- **prompt 占位符口径单一来源**：`privacy.PlaceholderRule` 一处定义，17 处云端 prompt 统一拼接；
  门禁 `TestCloudPromptsCarryPlaceholderRule`（按字符串字面量匹配，避免把注释误判成 prompt）。
  背景：Mask 会把「文本自带、无真实值支撑」的占位符改写成 `[L人物1]`，模型若顺手「纠正」回
  `[人物1]`，同一段文本里两个实体共用一个占位符，回灌到库里就是永久性的身份混淆。

## 第十轮（存储与恢复）

- **目录加固不再锁死已有库**：`securefs.LockDownDir` 改三趟 icacls（见第一轮 W-1/M-2 条目）。
  新增回归 `TestLockDownDirKeepsChildrenUsable`：收紧后当前用户必须仍能读写既有文件与各层新建
  文件——只断言「没有 Everyone」发现不了空 DACL。
- **`store.Connect` 只加固应用目录内的库**（`securefs.IsUnder(config.RootDir(), dir)`）。
- **恢复失败可回滚**：恢复前自动备份失败改为**中止**（过去只塞 `Warning`，而界面是在库被替换
  之后才显示那句警告）；旧库主文件/`-wal`/`-shm` 先挪走而不是删除，重命名失败或新库打不开时
  整体回滚；`db.Close()` 的错误不再忽略。
- **迁移并发容忍**：`addColumn` 把 `duplicate column name` 视为成功（CLI 与 GUI 同时启动时
  两边都会 ALTER），其余错误照常上抛。
- **残留转储清理**：`privacy.CleanStaleDumpsIn` 比对进程创建时间，避免 PID 复用让解密后的
  数据库副本永久留在 `%TEMP%`。
- **发布签名顺序**：见 M-4——签名移到打包之前，`portable zip` 与安装包里的 `amc.exe` 才是
  签过名的（过去只签了 Setup 外壳，包内 exe 未签名，安装包签名无法证明包内 exe 未被替换）。

## 第十一轮（加密构建的 DSN 口径）

`-tags sqlcipher` 这条构建路径此前**从未被任何 CI 编译过**，于是两个「看起来没问题」的缺陷
一直躺在代码里：

- **`Connect` 的 pragma 写法对加密驱动无效**：`store.Connect` 把
  `_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)`（modernc 写法）写死在 DSN 里，
  而 go-sqlcipher 是 mattn/go-sqlite3 的分支，只认 `_foreign_keys` / `_busy_timeout`。
  加密构建因此**外键关闭**（`edge`/`review_log` 的 `ON DELETE CASCADE` 失效，删节点留孤儿行）
  且**没有 busy_timeout**（并发访问直接 `database is locked`）。现在按驱动拆成
  `driver_default.go` / `driver_sqlcipher.go` 各自的 `dsnPragmas()`。
- **`_pragma_kdf_iter=256000` 是无效参数**：驱动 DSN 解析里没有这一项，写了被静默忽略，
  留下「KDF 已加固」的假象。已删除；SQLCipher 4 默认即 256000 次 PBKDF2，行为不变。
  （教训：写成驱动不认识的参数不会报错，只会悄悄不生效——两个缺陷都是靠**实跑**才发现的。）
- **无密钥时静默退化明文**：用户按「加密构建」编译却忘了设 `AMC_DB_KEY`，得到的是明文库，
  而他以为做了静态加密。现在每次连接都 `logging.Warn`。
- 门禁：`ci.yml` 的 go job 增加 `go vet -tags sqlcipher ./internal/store/` 与
  `go test -tags sqlcipher ./internal/store/`；用例在 `internal/store/dsn_sqlcipher_test.go`
  （FK 必须为 1、busy_timeout 必须 >0、文件头不得是 `SQLite format 3`、无密钥必须告警）。
  只编 `store` 包是为了不让 CGO 编译 sqlite3.c 拖慢整条 CI。

## 第十二轮（前端依赖门禁 + 明文转储清理收口）

- **`npm audit` 门禁**：`ci.yml` 的 frontend job 在 `npm ci` 之后加
  `npm audit --audit-level=high --registry=https://registry.npmjs.org/`。
  必须显式指官方 registry——国内镜像（npmmirror）不实现 `/-/npm/v1/security/*`，
  在它上面跑会直接报 `[NOT_IMPLEMENTED] ... audit endpoint returned an error`，
  **看起来像「没有漏洞」其实是门禁根本没执行**。本地实测当前 0 漏洞。
- **明文转储清理统一**：`wechatdb` 里有第二份自己的 `cleanupStaleDumps`——删除所有
  超过 1 小时的 `amc-wxdump-*`。它比 `privacy.CleanStaleDumpsIn` 弱得多：目录 mtime
  只在目录内增删文件时变化，一个打开超过 1 小时、期间没再写新库的长会话会被它当成
  「上次异常退出的残留」删掉；它也完全不看 PID，**另一个正在运行的实例**的转储目录
  同样会被删。已删除，改调 `privacy.CleanStaleDumps("amc-wxdump-")`。
- **解密转储的 `FILE_ATTRIBUTE_TEMPORARY`：评估后未加。** 该标志只是缓存管理器的提示
  （倾向留在缓存、少落盘），**不是机密性控制**——文件照样会写入磁盘、照样受目录 ACL 约束。
  转储目录已由 `securefs.LockDownDir` 收紧、`Close` 必删、下次启动按「PID + 进程创建时间」
  清理残留，真正的防线在这三处；再加一个不提供保证的标志，只会让读代码的人误以为多了
  一层保护。
  门禁：`internal/wechatdb/dumpclean_test.go` 断言本包只允许在 `Close` 里删 `r.dir`，
  且必须调用 `privacy.CleanStaleDumps(`；`privacy` 侧把判定拆成纯函数
  `stillOwnedByLiveProcess`（进程创建时间在测试里造不出来，只能喂时间戳），
  覆盖「长会话保留 / PID 复用删除 / 进程已退出删除」三个分支。

## 第十三轮（截屏区域 vs 排除规则：M-7）

- **M-7 排除规则只管前台窗口**：截屏采的是**屏幕像素**，不是「前台窗口的像素」。
  旧实现只在 `IsExcluded(info)` 里判前台窗口本身——密码管理器弹窗、验证码通知、
  另一个置顶聊天窗只要叠在前台窗口之上，就会一起被截、一起 OCR、一起进记忆库；
  `Reader.FullScreen` 更直接，把截取区域换成整屏，规则覆盖范围从「一个窗口」变成
  「桌面上的一切」，而排除名单对此完全无效。
- **修复**：新增 `internal/capture/overlap.go`。截取前按 Z 序枚举可见顶层窗口
  （`GetTopWindow` + `GetWindow(GW_HWNDNEXT)`，**不用 `EnumWindows`+`NewCallback`**——
  Go 的回调槽固定且不回收，每秒级采集会把槽耗尽后 panic），凡是落在截取区域内、
  且未被更高层窗口**整块**遮住的窗口，都按同一套排除规则再判一遍，命中就不截。
  `Reader.captureInfo`（普通与 FullScreen 两条路径）与 `ScrollScan.ScrollForWindow`
  都已接入；滚动抓取**每页都重新检查**，中途弹出的窗口同样拦下。
  `ScrollScan` 新增 `Exclusions` / `OwnProcess` 字段，`app_chat.go` 与 CLI 两个调用点已接线。
- **遮挡判定**只认「单个更高层窗口整块覆盖」，被多个窗口拼起来盖住算「未遮住」，
  宁可多拦一次；只遮住一部分也算可见。
- **桌面/任务栏窗口不参与判定**（`Progman` / `WorkerW` / `Shell_TrayWnd`）：
  默认规则里有 `program manager`，而桌面窗口几乎总是可见且铺满屏幕，不跳过的话
  FullScreen 采集会被桌面永久挡掉。
- 门禁：`overlap_test.go`（可见 / 被遮住 / 部分遮住 / 不相交 / 自身进程 / 前台窗口 /
  桌面窗口 / 空规则 + 几何判定 + 真实桌面枚举冒烟 + 「两条截屏路径都必须调用
  `excludedOverlapReason(`」的源码扫描）。三条反向验证均已复现旧行为下测试失败。
- **残留风险**：
  1. ~~把任何可见窗口都当不透明处理~~ → **已在第十六轮收口**（透明窗口不再充当遮挡者）。
  2. ~~FullScreen 模式下桌面与任务栏像素仍会被截~~ → **已在第十六轮收口**
     （整屏采集前检查屏幕是否被非桌面窗口完整铺满，未铺满则跳过）。
  3. 每次采集多一次窗口枚举（几十个窗口、每个一次 `QueryFullProcessImageName`），
     开销在毫秒级，但未做基准测试。

## 第十四轮（placeholder_map 真实值加密落库）

- **问题**：`placeholder_map.real_value` 是脱敏的逆向表（`[人物1]` → 「张三」），也是**全库唯一
  一处故意保存明文 PII 的地方**。库是明文 SQLite，任何拿到 `data/memory.db` 的人
  （或被同步盘、备份带走的副本）都能直接读出全部真实姓名、手机号、邮箱、证件号。
  原有的缓解只是调度器清理「无引用的映射」，被引用的仍明文。
- **修复**：新增 `internal/phmap`，真实值一律 `secret.Protect`（DPAPI，当前用户作用域）
  后以 `amcv1:<base64>` 落库；读取时解密，解不开的行**跳过并告警**（换机器/换用户恢复
  备份后，这些占位符还原不出真实值，正文保持脱敏——安全方向上的失败）。
  8 处调用点（`app.go`、`capture`、`cli`、`importdoc`、`memory`、`pipeline`）全部改走 phmap。
- **`store.InitDB` 里做数据迁移**：任何入口（GUI / 托盘 / CLI）打开库都会把残留明文行
  改写成密文，漏接线的路径不存在；失败只告警（读路径兼容明文行，不影响启动）。
- **UNIQUE(real_value) 不再等价于「真实值不重复」**：DPAPI 密文带随机 IV，同一明文每次
  加密结果不同。`phmap.Save` 改为事务内先把已有真实值解密成集合做去重，语义与旧实现一致。
- **写入失败不退回明文**：`phmap.Save` 任何一步失败都整体返回错误。
- **顺带修掉一处静默吞错**：`app.maskAndSave` 原来用 `_, _ =` 忽略占位符写入失败，
  映射没落库时同一个真实值下次会拿到新编号；现在告警。
- 门禁：`internal/phmap` 6 个用例（密文落库 / 去重 / 读旧明文 / 迁移幂等 / 解不开的行跳过 /
  **源码扫描：除 phmap、scheduler 的按占位符 DELETE、store 的建表外，任何包不得直接 SQL
  访问 `placeholder_map`**）+ `store` 的「重新打开库后明文行已改写」接线用例。
  四条反向验证均已复现（去掉加密 → 明文断言失败；去掉去重 → 行数 2；绕过 phmap → 门禁报行号）。
- **残留风险**：备份/换机器恢复后，旧占位符**无法还原真实值**（正文保持脱敏，但同一真实值
  之后会分配新编号，与历史记忆对不上）。这是「宁可脱敏到底」的有意取舍。

## 第十五轮（N-16：LLM 每日 token 硬上限）

- **问题**：云端调用没有任何总量约束。重试风暴、提示注入诱导的反复调用、调度器并发重复跑，
  都可能一天烧掉几十美元，而用户只能在事后看用量报表。
- **实现**：`internal/usage/budget.go` 新增 `Budget`（按 `llm_usage` 当天 input+output 之和判定，
  默认上限 `2,000,000` tokens，`AMC_DAILY_TOKEN_LIMIT` 可调、设 `0` 关闭）。
  `llm.Client` 增加 `SetBudget` 与 `checkBudget`，在 **入口 + 每次重试尝试前**检查——
  超限直接失败，**一个请求都不发、也不重试**（重试只会继续烧钱）。
  Anthropic 与 OpenAI 两条风格路径都覆盖（`oaPost` 是后者的唯一出口）。
  `app.rebuildLLM` 与 CLI 均已接线。
- **口径与取舍**：在途并发调用不计入，可能小幅超出上限——硬上限要挡的是失控循环，
  不是精确记账；读取用量失败时**放行并告警**（DB 短暂占用不该让整机停摆）。
- 门禁：`internal/usage` 5 个用例（超限拒绝 / 未超放行 / 只算当天 / 关闭与 nil / 环境变量解析），
  `internal/llm` 2 个用例（超限时**零请求**；每次尝试前都重新检查）。
  反向验证：让 `checkBudget` 恒返回 nil → 两个 llm 用例同时失败。

## 第十六轮（截屏残留口径：透明遮挡者 + 整屏桌面像素）

第十三轮留下的两条残留风险在本轮收口：

- **透明置顶窗口不再充当遮挡者**：`scanVisibleWindows` 现在为每个窗口判定 `Opaque`
  （`WS_EX_LAYERED` + `GetLayeredWindowAttributes`：无分层样式→不透明；取不到属性→
  保守当透明；带 `LWA_COLORKEY`→透明；`alpha < 255`→透明）。`overlappingExcluded`
  只把**不透明**窗口放进遮挡集合，所以录屏框/悬浮球之下压着的密码管理器弹窗、验证码
  通知仍会被拦下。判定顺序同时修正：窗口自身先判定、后才加入遮挡集合——旧写法会把
  窗口自己算成「已被遮住」而跳过检查。
- **整屏采集不再截桌面像素**：新增 `coveredByUnion`（坐标压缩 + 逐格判定，允许多个窗口
  拼起来盖满）与 `desktopVisible`；`Reader.captureInfo` 在 `FullScreen` 下先调用
  `DesktopVisibleInRect`，屏幕没有被「非桌面、不透明」窗口完整铺满时直接返回
  `desktop-visible: …` 并跳过本次采集。任务栏（`Shell_TrayWnd`）算遮挡者，桌面壁纸窗口
  （`Progman`/`WorkerW`）不算——这正是「桌面像素不该进记忆库」与「任务栏是真实窗口」之间
  的分界。
- 门禁：`overlap_test.go` 新增 `TestTransparentWindowDoesNotOcclude`（透明遮挡者必须
  漏不过去 + 不透明对照）、`TestCoveredByUnion`（拼满 / 留缝 / 空集 / 区域外 / 裁剪）、
  `TestDesktopVisible`（铺满 / 未铺满 / 透明窗口不算遮挡）、
  `TestFullScreenPathChecksDesktop`（源码门禁：整屏路径必须真的接线到桌面检查）。
  三条反向验证均已复现旧行为下测试失败。
- **残留风险**：
  1. `GetLayeredWindowAttributes` 取不到属性的分层窗口一律当透明处理——若它其实不透明，
     只会导致多拦一次（保守方向），不会漏拦。
  2. 最大化窗口与屏幕边缘之间差一两个像素的缝隙也会被 `coveredByUnion` 判成「露出桌面」
     从而跳过整屏采集——宁可少采一次。
  3. `coveredByUnion` 未做基准测试；窗口上百时坐标压缩后的格数仍然有限，但未实测。

## 第十七轮（自动备份加密接线：N-21）

- **问题**：`backup.CreateAutoEncrypted` 一直没有任何调用点——每日自动备份永远是明文 zip，
  而界面只提供「手动备份可加密」。用户勾了加密、每天的自动备份却仍是明文，属于
  「功能看起来存在、实际没接线」。
- **口径**：备份口令必须是**可移植**的（不能用 API Key 那份 DPAPI 密文：它绑死本机 + 当前
  Windows 用户，拷到别的机器解不开，等于把备份废掉）。新增 `internal/backup/passphrase.go`：
  用户显式设置的口令经 `secret.Save`（DPAPI，当前用户作用域）存到 `data/backup_key.bin`，
  与 `data/secret.bin` 完全独立；口令本身由用户掌握，因此备份可在任意机器上恢复。
- **`backup.AutoBackup` 是自动备份唯一入口**：已配置口令 → `CreateAutoEncrypted`；
  未配置 → 明文 `CreateAuto`（历史行为）；**口令文件存在却解不开 → 直接报错、不生成任何备份**
  （绝不静默降级为明文）。`app.autoBackupDaily` 已改为调用它；CLI 走
  `amc doctor --set-backup-passphrase` / `--clear-backup-passphrase`（口令只从环境变量
  `AMC_BACKUP_PASSPHRASE` 读，不走 argv——argv 会留在进程列表里）；界面在「设置 → 数据」
  新增两个按钮与状态行（状态接口只回传是否配置与错误信息，不回传口令本身）。
- **口令校验**：8~256 字符；写入后立即回读比对，DPAPI 不可用或回读不一致时撤销写入，
  不留「看起来配好了、其实解不开」的文件。备份包里**不包含** `backup_key.bin` / `secret.bin`。
- 门禁：`internal/backup` 新增 7 个用例（长度口径 / 存取往返 / 弱口令不落盘 / 文件内无明文 /
  配置后加密且可解回、未配置仍明文 / 口令解不开时零备份 / 备份包不含密钥文件），
  `amc` 包 `TestAutoBackupUsesStoredPassphrase`（源码门禁：自动备份不得绕过 `AutoBackup`，
  三个 IPC 方法必须存在）。四条反向验证均已复现旧行为下测试失败。
- **残留风险**：
  1. 口令以 DPAPI 保护存于本机：同一 Windows 用户下的任何进程都能解密它（与 API Key 同一
     信任级别）。
  2. 口令遗忘/丢失 → 已生成的加密自动备份无法恢复（界面与日志均明示）。
  3. 启用加密后，历史明文自动备份不会被主动删除，只会被 `Prune` 滚动淘汰（保留最近 7 份）。
  4. 口令文件解不开时自动备份会**停止**而不是降级——刻意取舍，需要用户重新设置口令。

## 第十八轮（更新签名：防降级 + 发布者 pinning）

- **问题**：签名校验默认只告警。即使将来发了签名版本，攻击者仍可以把更新包换成未签名版本
  （GitHub 上的 digest 一起换），而现有校验不会拦——签名这条闸只在用户显式设了
  `AMC_REQUIRE_SIGNATURE=1` 时才真正生效。
- **修复**：
  - `currentSignaturePolicy`（`internal/updater`）集中给出策略：
    **当前运行的 exe 已通过 Authenticode 校验 → 强制要求更新包也签名（防降级）**；
    `AMC_REQUIRE_SIGNATURE=1` 仍是显式开关；`AMC_UPDATE_PUBLISHER` 非空 → 强制签名且
    签名主体必须包含该子串；历史未签名安装保持「只告警」，不会把现有用户锁死。
  - 新增 `SignerSubject`：CryptQueryObject → CMSG_SIGNER_CERT_INFO_PARAM →
    CertFindCertificateInStore → CertGetNameStringW（直接复用系统返回的 CERT_INFO，
    不在这里手写结构体）。任何一步失败都返回错误，调用方按**失败即拒绝**处理。
- 门禁：`updater` 4 个新用例（策略表 / 当前已签名时拒绝未签名包 / 配置 pinning 后拒绝 /
  未签名文件读不到主体），3 条反向验证均已复现旧行为下测试失败。
- **残留风险**：
  1. 仓库仍没有发布证书 → 防降级要等第一个签名版本发布后才生效（当前安装未签名时仍只告警）。
  2. `SignerSubject` 的主体读取路径**本机没有签名样本可实跑**，只验证了「未签名文件返回错误」
     这一侧；主体比对要等有签名包后实机复核。
  3. WinVerifyTrust 仍用 `wtdRevokeNone`，不查吊销。
  4. 发布者 pinning 是不区分大小写的子串匹配，配置值应包含足够独特的组织名。

## 依赖与工具链

- Go 依赖：`github.com/andybalholm/brotli v1.2.7`、`github.com/klauspost/compress v1.20.2`（已避开 GO-2026-6888 / GO-2026-6865）。
- 标准库：`govulncheck` 显示修复在 **go1.27.5**（1.27.0 有 14 项 net/http、crypto/tls、encoding/json 等 CVE），CI 与 release 均固定 `1.27.5`。
- 门禁：`ci.yml`（push main / PR）跑 `pip-audit`、`pytest`、`go vet`、`go test`、
  `go vet/test -tags sqlcipher ./internal/store/`、`govulncheck`、`npm audit --audit-level=high`、
  THIRD_PARTY_NOTICES 一致性检查、版本来源检查、前端构建与 Playwright e2e。
  **仍然没有 `go test -race`**（项目依赖 `golang.org/x/sys/windows` 且无平台构建标签，
  ubuntu runner 编不过，见第七轮）。
  `release-build.yml`（`push: tags: v*` 与手动触发）**自带 `verify` job**：`pip-audit`、
  `pytest`、`go vet`、`go test`、`go test -race`（windows runner）、`govulncheck`，
  构建 job 必须 `needs: verify`——打 tag 不再绕过闸门。
- 构建期第三方产物：Vosk 模型与 4 个 DLL 均固定 SHA256 并逐条核对（`.github/vosk-dlls.sha256`、`.github/requirements-vosk.txt`）。