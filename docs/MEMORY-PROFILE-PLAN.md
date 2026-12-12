# 记忆管理与用户画像自适应 · 下一阶段计划

> 状态：草案，待评审 · 目标版本：v0.4.0 · 范围：仅 Go 桌面版（`amc/`），Python 侧已冻结不动

## 1. 为什么做这一阶段

当前记忆系统本质是「存 + 取」：

- **合并靠 LLM 撞大运**：夜间 manager agent 决定 `create/merge/link/ignore/supersede`，但它看到的候选是
  `agent.BuildNodeIndex`（`amc/internal/agent/manager.go:173`）产出的简略索引——只有 id/type/title/summary/importance/updated_at，
  **没有 content**，超过 200 个节点（`NodeIndexLimit`，`manager.go:22`）时只用 BM25 粗排。记忆库变大后，该合并的旧节点很可能根本不在视野里。
- **重要度没有任何本地信号**：`node.importance` 只由 LLM 赋值、合并时取 max（`amc/internal/graph/graph.go:398`）、
  或用户在 UI 手动四档（`amc/app.go:1189`）。复习反馈、重复出现次数、助手纠错全都不参与。
- **画像是每次现算的关键词汤**：`feed.LoadInterest`（`amc/internal/feed/score.go:48`）取重要度最高的 12 个节点标题/摘要
  + 近 10 天 topics，无结构、无衰减、无持久化；推荐反馈只改全局 bigram 权重（`amc/internal/feed/preference.go:37`），**与记忆节点无关联**。

本阶段目标（按优先级）：

1. **记忆质量**：同一事实不重复存；重复出现被识别并转化为重要度。
2. **反馈闭环**：已有的三处反馈信号（复习三键、助手纠错、推荐有用/没用）回流到记忆重要度。
3. **画像自适应**：结构化、可衰减、用户可见可编辑的画像，并反向作用于打分、出题、问答。

**明确不做**：新采集源、新页面、账号体系、Python 侧同步。外围功能冻结扩张，把已有信号收拢。

## 2. 现状基线（已核对的代码事实）

| 能力 | 现状 | 缺口 |
|---|---|---|
| 节点存储 | `node` 表含 importance/status/embedding/review 状态列（`amc/internal/store/store.go:40`） | 无反馈计数列，无软删除（只有 active/archived/superseded） |
| 关系 | `edge` 表，relation ∈ related/part_of/causes/same_as（`store.go:66`） | 无 same_as 自动判定 |
| 向量 | `node.embedding` 内联 BLOB，`embed.LoadVectorsFor`（`amc/internal/embed/store.go:182`） | 可选（`Settings.SemanticSearch`）、可能未回填，内容写入即置空 |
| 混合检索 | `retrieval.RankHybrid`（`amc/internal/retrieval/retrieval.go:84`），语义 0.6 / 词法 0.4 | 没有「按 id 找相似节点」的入口；`SimilarEdges`（`amc/internal/memory/graphview.go:141`）只服务图谱展示、不写库 |
| 夜间写入 | 单事务 `graph.ApplyUpdates`（`amc/internal/graph/graph.go:314`） | 候选选择质量低（见上） |
| 复习反馈 | `scheduler.SubmitFeedback`（`amc/internal/scheduler/scheduler.go:440`）只改 step/interval/due/reps/lapses + 写 `review_log` | **从不触碰 importance**；`review_log` 从不被读取用于打分 |
| 卡片标记 | `App.FlagCard`（`amc/app.go:2269`）删 `daily_card`、too_easy 时 step+1 | reason 只写日志（`app.go:2291`），不落库 |
| 画像 | `feed.LoadInterest`（`score.go:48`）每次现算 | 无持久化、无衰减、无反馈校正 |
| 迁移 | `LatestSchemaVersion = 11`（阶段一已升版），`steps` 切片 + `addColumnIfMissing` | 新增表/列按同一模式追加即可 |

## 3. 阶段一：记忆去重与合并（P0）

### 3.1 候选召回（本地，不调 LLM）

- 新增 `agent.BuildPartCandidates(db, parts)`（`amc/internal/agent/manager.go`）：对每个 part 用
  `title + summary`（都为空时回退到 content）做查询，对全量活跃节点跑 `retrieval.Rank`（BM25 覆盖 title/summary/**content**），
  每个 part 取 Top-K（`MaxPartCandidates = 5`），正文截断到 `MaxCandidateContent = 600` 字。
- **不放在 `memory` 包**：`internal/memory/search_cache.go` 已经 import `internal/agent`，`agent` 反向 import `memory` 会成环。
- **必须容忍向量缺失**：阶段一直接用含 content 的 BM25，不接语义向量；语义接线需要 app → nightly → pipeline → agent 的参数链，
  留到后续（届时改用 `retrieval.RankHybrid` + `embed.LoadVectorsFor`，关闭 `SemanticSearch` 时自动退化为 BM25）。
- `memory.SimilarEdges` 已有 cosine ≥ 0.62 的阈值经验值（`graphview.go:141`），可作为后续语义召回的起点。

### 3.2 合并决策（LLM，但只给候选）

- `part_candidates` 作为新字段进入两条 manager 路径（JSON 两步路径 `PlanUpdates`、原生 tools 路径 `planUpdatesWithTools`），
  候选 node id 同时进入允许的 `target_node_id` / `detail_requests` 集合；全量简略索引保留作兜底。
- 保持现有动作语义与单事务写入边界不变（`graph.ApplyUpdates`），只提升候选质量，不改写入协议。

### 3.3 重复 → 重要度（本地规则）

- 新增表 `node_signal(id, node_id, kind, delta, source, created_at)` + `idx_node_signal_node(node_id, kind)`，kind 枚举见 §4。
- 新增包 `internal/signal`：`Record` / `Count` / `RepeatBonus`；`RepeatStep = 0.05`、`RepeatCap = 0.15`。
- merge 时（`graph.go` merge 分支）写入 `kind=repeat`；importance 由「取 max」改为「max + 重复加成」。
  加成只补**累计差值** `RepeatBonus(n+1) - RepeatBonus(n)`：节点基数里已含历史加成，若每次直接加固定值，
  `RepeatCap` 形同虚设。
- 所有新写路径统一失效缓存：`memory.InvalidateSearchCache()`（`amc/internal/memory/search_cache.go:27`）+ `invalidateVectorCache()`（`amc/app.go:2352`）。

### 3.4 迁移

- 新增 `migrateV10ToV11`（参照 `migrateV9ToV10`），追加到 `steps`，`LatestSchemaVersion` 10 → 11。
- **只在 Go 侧演进**，Python 侧不写同一份 `memory.db`。

### 3.5 阶段一实施记录（已完成）

- schema v11 + `node_signal`；`internal/signal`；merge 重复加成（带上限）；per-part 候选召回接入两条 manager 路径。
- 测试：`internal/signal`（记录/计数/上限）、`internal/graph`（5 次 merge 后加成封顶在 0.15）、
  `internal/agent`（按正文召回、无关节点不召回、每 part 截断、payload 含 `part_candidates`）。
- `go vet ./...` 与 `go test ./...` 全绿。

## 4. 阶段二：反馈信号回流（P0）

统一信号表 `node_signal`，kind 与方向：

| 来源 | 现有位置 | 信号 |
|---|---|---|
| 复习「记得」 | `scheduler.SubmitFeedback`（`scheduler.go:440`） | `review_remembered` + |
| 复习「模糊」 | 同上 | `review_fuzzy` 0（仅记录） |
| 复习「不记得」 | 同上 | `review_forgot` −（lapses 越高惩罚越大） |
| 「太简单」 | `App.FlagCard`（`app.go:2269`） | `flag_too_easy` +（step 提升已有） |
| 「这题不好」 | 同上 | `flag_bad` −，并能反查来源片段 |
| 助手改写/编辑 | `ApplyProposal` / `memory.UpdateNode` | `edited` 弱 +（说明用户在意） |
| 删除 / 归档 | `DeleteNode` / `ArchiveNode` | `deleted` / `archived` 强 − |
| 同一事实重复入库 | 阶段一 | `repeat` + |

**重要度重算（本地，不调 LLM）**：新增 `scheduler.RecomputeImportance(db)`，夜间跑一次：

```
importance = clamp(base_llm + Σ(信号 × 时间衰减), 0, 1)
```

- 用户手动设置的值写入 `kind=manual` 并锁定，不被自动重算覆盖。
- 推荐反馈（`App.FeedFeedback` / `HotFeedback`，`amc/app_feed.go:246`）本阶段只做**主题级**弱关联：条目命中的主题词给画像加权，不做节点级精确归因。

## 5. 阶段三：结构化画像自适应（P1）

### 5.1 存储

- 新增 `profile(key, kind, weight, evidence, pinned, updated_at)`，kind ∈ {interest, role, tool, project, schedule}，
  `evidence` 存来源 node ids（JSON）。
- 可选 `profile_log`：记录每次权重变化，用于解释「画像为什么这么认为」。

### 5.2 更新

- 夜间 digest 之后增量更新：LLM 从当天 parts 抽取候选 → 与现有 profile 合并（同 key 加权、异 key 新增）
  → 时间衰减（约 30 天半衰期）+ 负反馈降权。
- 用户手写关心/不关心词（`Settings.InterestTopics` / `BlockedTopics`）写入 profile 并标 `pinned=1`，
  **永不被自动更新覆盖**。

### 5.3 作用点

- 替换 `feed.LoadInterest`（`score.go:48`）：从 profile 读，不再每次扫 12 个节点。
- 复习出题侧重：`TodayQueue` 按 profile 权重 + due 排序。
- 助手回答：把 top profile 条目注入系统提示（可解释、可关）。

### 5.4 用户可见与隐私

- 设置页新增「画像」分区：查看 / 改权重 / 删除条目 / 一键清空 / 关闭自适应。
- 画像**只存本地**、可导出、随加密备份走；关闭自适应后停止更新但保留历史。

## 6. 风险与对策

| 风险 | 对策 |
|---|---|
| 向量可选/缺失 | 所有去重路径必须有 BM25 兜底；降级路径要有测试 |
| LLM 成本上升 | 候选只给 Top-K，不给全量 content；沿用现有按需读详情机制（最多 2 轮） |
| 画像过拟合（采集到的 ≠ 关心的） | 时间衰减 + 负反馈 + 用户可编辑；采集偏差用反馈校正 |
| 重要度被信号带偏 | 信号有上限与衰减；手动值锁定；重算只在夜间 |
| 缓存不一致（superseded 节点仍在搜索缓存） | 新写路径统一调 `InvalidateSearchCache` + `invalidateVectorCache` |
| schema 分叉 | 只在 Go 侧迁移，Python 不动 |

## 7. 验收标准

- **重复率**：构造 20 条同事实不同措辞的片段，合并后活跃节点数下降 ≥ 50%，且无内容丢失。
- **反馈生效**：连续 3 次「不记得」的节点重要度下降；连续「记得」的节点复习间隔按阶梯上升（现有行为不回退）。
- **画像可解释**：每个 profile 条目能列出证据节点；用户删除后不再自动恢复。
- **降级可用**：关闭 `SemanticSearch` 时，去重与画像更新仍能跑通。

## 8. 实施顺序

阶段一 → 阶段二 → 阶段三，每阶段独立可发布；每阶段先补测试再改行为。

## 9. 前置阻塞（已清理）

1. **`amc/internal/usage` 测试是时间炸弹**（已修复，提交 `b8c4d84`）：`TestRecordAndDaily` 写死 `2026-12-01`，
   而 `Daily(db, 7)` 用 `time.Now()` 算窗口（`amc/internal/usage/usage.go:99`）。已改为用 `time.Now()` 当天。
2. ~~**Wails 绑定过期**~~（误判，无需处理）：`amc/frontend/wailsjs/` 被 `.gitignore` 忽略、仓库里 0 个跟踪文件，
   `ci-wails.yml` 的 `git diff --exit-code -- frontend/wailsjs` 永远为空；`wails generate module` 只更新本地忽略文件。

本地已验证：`go vet ./...`、`go test ./...`、`npm run build`、pytest（151）、Playwright（24）、版本号一致性（0.3.0）全部通过。
未验证：`wails build` 与离线校验脚本。
