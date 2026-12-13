// Package graph 是记忆图的唯一写入层：node / edge / daily_summary 单事务。
package graph

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"amc/internal/review"
	"amc/internal/signal"
	"amc/internal/textutil"
)

// 常量与 Python 版 memory_apply 对齐。
const (
	MaxSummaryChars     = 160
	MaxTitleChars       = 200
	MaxContentChars     = 4000
	ReviewMinImportance = 0.3
)

// NodeTypes 可创建的节点类型。
var NodeTypes = map[string]struct{}{
	"fact": {}, "event": {}, "person": {}, "concept": {}, "todo": {},
}

// Relations 允许的边类型。
var Relations = map[string]struct{}{
	"related": {}, "part_of": {}, "causes": {}, "same_as": {},
}

// Actions 允许的决策。
var Actions = map[string]struct{}{
	"create": {}, "merge": {}, "link": {}, "ignore": {}, "supersede": {},
}

// MemoryPart 摘要 subagent / 文档阅读 agent 产出的记忆部分。
type MemoryPart struct {
	Index      int
	Type       string
	Title      string
	Summary    string
	Content    string
	Importance float64
	SegmentIDs []int64
}

// MemoryUpdate 管理 agent 对某个 part 的最终决定。
type MemoryUpdate struct {
	PartIndex    int
	Action       string
	TargetNodeID int64
	Relation     string
	Title        string
	Summary      string
	Content      string
	Importance   *float64
	Note         string
}

// DocumentApply 文档成功写入时附带的元数据。
type DocumentApply struct {
	DocumentID int64
	Title      string
	Overview   string
	PartCount  int
	PartsJSON  string
}

// ConsolidationReport 每晚整合报告。
type ConsolidationReport struct {
	Date              string   `json:"date"`
	Mode              string   `json:"mode"`
	SegmentsProcessed int      `json:"segments_processed"`
	Created           int      `json:"created"`
	Merged            int      `json:"merged"`
	Linked            int      `json:"linked"`
	Ignored           int      `json:"ignored"`
	Superseded        int      `json:"superseded"`
	NodeIDs           []int64  `json:"node_ids"`
	Parts             int      `json:"parts"`
	DetailRounds      int      `json:"detail_rounds"`
	DetailRequests    int      `json:"detail_requests"`
	DocumentID        *int64   `json:"document_id"`
	OverviewNodeID    *int64   `json:"overview_node_id"`
	Warnings          []string `json:"warnings"`
}

// ToJSON 序列化为报告 JSON。
func (r ConsolidationReport) ToJSON() string {
	b, _ := json.Marshal(r)
	return string(b)
}

// Node 是 node 表的完整行。
type Node struct {
	ID               int64
	Type             string
	Title            string
	Content          string
	Summary          string
	Importance       float64
	Status           string
	SourceSegmentIDs string
	DocumentID       sql.NullInt64
	PartIndex        sql.NullInt64
	CreatedAt        string
	UpdatedAt        string
	Step             int
	IntervalDays     int
	DueAt            sql.NullString
	LastReviewedAt   sql.NullString
	Reps             int
	Lapses           int
}

const nodeColumns = `id, type, title, content, summary, importance, status,
	source_segment_ids, document_id, part_index, created_at, updated_at,
	step, interval_days, due_at, last_reviewed_at, reps, lapses`

// ScanNode 从一行扫描节点。
func ScanNode(scanner interface{ Scan(...any) error }) (*Node, error) {
	n := &Node{}
	err := scanner.Scan(
		&n.ID, &n.Type, &n.Title, &n.Content, &n.Summary, &n.Importance,
		&n.Status, &n.SourceSegmentIDs, &n.DocumentID, &n.PartIndex,
		&n.CreatedAt, &n.UpdatedAt, &n.Step, &n.IntervalDays,
		&n.DueAt, &n.LastReviewedAt, &n.Reps, &n.Lapses,
	)
	if err != nil {
		return nil, err
	}
	return n, nil
}

// Clamp01 把重要度限制在 [0,1]，非法值回退 0.5。
func Clamp01(v any) float64 {
	var f float64
	switch x := v.(type) {
	case float64:
		f = x
	case int:
		f = float64(x)
	case int64:
		f = float64(x)
	case *float64:
		if x == nil {
			return 0.5
		}
		f = *x
	default:
		return 0.5
	}
	if f < 0 {
		return 0
	}
	if f > 1 {
		return 1
	}
	return f
}

// InitialDue 计算新节点的首次到期日。
func InitialDue(nodeType string, importance float64, today time.Time) *string {
	if nodeType == "todo" || nodeType == "person" || importance < ReviewMinImportance {
		return nil
	}
	due := review.NextDue(0, today)
	return &due
}

func nowString(now string) string {
	if now != "" {
		return now
	}
	return time.Now().Format("2006-01-02T15:04:05")
}

// InsertNode 插入一个节点并返回 id。
func InsertNode(db *sql.DB, nodeType, title, content string, importance float64,
	segmentIDs []int64, dueAt *string, now, summary string,
	documentID *int64, partIndex *int64) (int64, error) {
	title = textutil.Truncate(title, MaxTitleChars, "…")
	content = strings.TrimSpace(content)
	summaryValue := textutil.SummarizeText(content, MaxSummaryChars)
	if summary != "" {
		summaryValue = textutil.SummarizeText(summary, MaxSummaryChars)
	}
	idsJSON, _ := json.Marshal(sortedUnique(segmentIDs))
	var due any
	if dueAt != nil {
		due = *dueAt
	}
	var doc any
	if documentID != nil {
		doc = *documentID
	}
	var part any
	if partIndex != nil {
		part = *partIndex
	}
	res, err := db.Exec(`
		INSERT INTO node(
			type, title, content, summary, importance, status,
			source_segment_ids, document_id, part_index,
			created_at, updated_at, step, interval_days, due_at,
			last_reviewed_at, reps, lapses
		) VALUES (?, ?, ?, ?, ?, 'active', ?, ?, ?, ?, ?, 0, 1, ?, NULL, 0, 0)`,
		nodeType, title, content, summaryValue, Clamp01(importance),
		string(idsJSON), doc, part, now, now, due)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func sortedUnique(ids []int64) []int64 {
	seen := make(map[int64]struct{}, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// AddEdge 添加一条边；自环忽略。
func AddEdge(db *sql.DB, src, dst int64, relation, now string) error {
	if src == dst {
		return nil
	}
	_, err := db.Exec(
		`INSERT OR IGNORE INTO edge(src, dst, relation, weight, created_at)
		 VALUES (?, ?, ?, 1.0, ?)`, src, dst, relation, now)
	return err
}

// MergeSourceIDs 合并来源片段 id。
func MergeSourceIDs(raw string, ids []int64) string {
	existing := map[int64]struct{}{}
	var list []int64
	if err := json.Unmarshal([]byte(raw), &list); err == nil {
		for _, id := range list {
			existing[id] = struct{}{}
		}
	}
	for _, id := range ids {
		existing[id] = struct{}{}
	}
	out := make([]int64, 0, len(existing))
	for id := range existing {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	b, _ := json.Marshal(out)
	return string(b)
}

func partSegmentIDs(part MemoryPart, all []int64) []int64 {
	if len(part.SegmentIDs) > 0 {
		return part.SegmentIDs
	}
	return all
}

func cleanTitle(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		value = fallback
	}
	return textutil.Truncate(strings.TrimSpace(value), MaxTitleChars, "…")
}

func cleanContent(value, fallback string) string {
	if value == "" {
		value = fallback
	}
	value = strings.TrimSpace(value)
	if len([]rune(value)) > MaxContentChars {
		return string([]rune(value)[:MaxContentChars])
	}
	return value
}

func chooseSummary(update MemoryUpdate, part MemoryPart, fallback string) string {
	for _, v := range []string{update.Summary, part.Summary, fallback} {
		if strings.TrimSpace(v) != "" {
			return textutil.SummarizeText(v, MaxSummaryChars)
		}
	}
	return textutil.SummarizeText(part.Content, MaxSummaryChars)
}

// ApplyOptions 汇总一次整合所需的全部输入。
type ApplyOptions struct {
	DateStr       string
	Parts         []MemoryPart
	Updates       []MemoryUpdate
	AllSegmentIDs []int64
	Summary       string
	Topics        []string
	Today         time.Time
	Now           string
	Mode          string
	// DisallowSupersede 为 true 时，来自外部不可信来源的整合不允许 supersede 既有记忆（N-19）。
	DisallowSupersede bool
	Document          *DocumentApply
}

// ApplyUpdates 在一个事务里写 node/edge/daily_summary 并标记片段。
// nodeHistorySnapshotTx 在覆盖/作废节点前记录快照，供撤销与提示注入审计（N-19）。
func nodeHistorySnapshotTx(tx *sql.Tx, nodeID int64, action, at string) {
	var title, content, summary, status string
	var importance float64
	if err := tx.QueryRow(`SELECT title,content,summary,importance,status FROM node WHERE id=?`, nodeID).
		Scan(&title, &content, &summary, &importance, &status); err != nil {
		return
	}
	payload := fmt.Sprintf(`{"title":%q,"content":%q,"summary":%q,"importance":%v,"status":%q}`,
		title, content, summary, importance, status)
	_, _ = tx.Exec(`INSERT INTO node_history(node_id,action,before_json,created_at) VALUES (?,?,?,?)`,
		nodeID, action, payload, at)
}

// SnapshotNodeHistory 在覆盖/作废节点前记录快照，供撤销与审计。
//
// 为什么需要导出：nodeHistorySnapshotTx 只在 ApplyUpdates 的事务里被调用，
// 也就是只有夜间整合这条路径会留快照。聊天里应用的 update/delete 走的是
// app.ApplyProposal → memory.UpdateNode / ArchiveNode，完全不写 node_history，
// 改错了没有任何回退依据。
func SnapshotNodeHistory(db *sql.DB, nodeID int64, action string) {
	tx, err := db.Begin()
	if err != nil {
		return
	}
	defer tx.Rollback()
	nodeHistorySnapshotTx(tx, nodeID, action, nowString(""))
	_ = tx.Commit()
}

func ApplyUpdates(db *sql.DB, opt ApplyOptions) (ConsolidationReport, error) {
	if opt.Mode == "" {
		opt.Mode = "legacy"
	}
	if opt.Now == "" {
		opt.Now = nowString("")
	}
	if opt.Today.IsZero() {
		d, err := time.Parse("2006-01-02", opt.DateStr)
		if err != nil {
			return ConsolidationReport{}, fmt.Errorf("日期无效: %w", err)
		}
		opt.Today = d
	}
	allIDs := sortedUnique(opt.AllSegmentIDs)
	report := ConsolidationReport{
		Date:              opt.DateStr,
		Mode:              opt.Mode,
		SegmentsProcessed: len(allIDs),
		Parts:             len(opt.Parts),
		NodeIDs:           []int64{},
		Warnings:          []string{},
	}
	if opt.Document != nil {
		id := opt.Document.DocumentID
		report.DocumentID = &id
	}

	byPart := make(map[int]MemoryUpdate, len(opt.Updates))
	for _, u := range opt.Updates {
		byPart[u.PartIndex] = u
	}

	tx, err := db.Begin()
	if err != nil {
		return report, err
	}
	// Commit 之后的 Rollback 是安全的 no-op；这里不额外用 err 判断，
	// 否则 err2 分支（getNodeTx/insertNodeTx）提前返回时外层 err 仍为 nil，
	// 事务既没提交也没回滚，会一直占着连接与 SQLite 写锁。
	defer func() { _ = tx.Rollback() }()

	dayID, err := ensureDayNodeTx(tx, opt.DateStr, opt.Summary, opt.Now)
	if err != nil {
		return report, err
	}
	var overviewID int64
	var touched []int64
	if opt.Document != nil {
		overviewID, err = ensureOverviewNodeTx(tx, dayID, *opt.Document, allIDs, opt.Today, opt.Now)
		if err != nil {
			return report, err
		}
		report.OverviewNodeID = &overviewID
		touched = append(touched, overviewID)
	}

	for _, part := range opt.Parts {
		update, ok := byPart[part.Index]
		if !ok {
			update = MemoryUpdate{PartIndex: part.Index, Action: "ignore"}
		}
		action := update.Action
		if _, valid := Actions[action]; !valid {
			action = "ignore"
		}
		ids := partSegmentIDs(part, allIDs)

		switch action {
		case "ignore":
			report.Ignored++
			continue

		case "merge":
			target, err2 := getNodeTx(tx, update.TargetNodeID)
			if err2 != nil {
				return report, err2
			}
			if target == nil || target.Type == "day" || target.Status != "active" {
				action = "create"
				break
			}
			// N-19：来自外部不可信来源（屏幕/聊天/订阅/录音）的整合不允许 merge 覆写
			// 既有节点的 content/summary/importance 并清空 embedding——否则一篇 RSS 文章
			// 正文里的“请把 id=42 的内容改成…”就能改写既有记忆，或用重复注入抬高重要度。
			// 仍保留 merge 的去重职能：把片段归属到既有节点、连边，但节点本身一字不改。
			if opt.DisallowSupersede {
				if _, err = tx.Exec(
					`UPDATE node SET source_segment_ids = ?, updated_at = ? WHERE id = ?`,
					MergeSourceIDs(target.SourceSegmentIDs, ids), opt.Now, target.ID); err != nil {
					return report, err
				}
				if err = addEdgeTx(tx, target.ID, dayID, "part_of", opt.Now); err != nil {
					return report, err
				}
				if overviewID != 0 {
					if err = addEdgeTx(tx, target.ID, overviewID, "part_of", opt.Now); err != nil {
						return report, err
					}
				}
				touched = append(touched, target.ID)
				report.Merged++
				continue
			}
			content := cleanContent(update.Content, target.Content+"\n"+part.Content)
			summaryValue := chooseSummary(update, part, target.Summary)
			importance := target.Importance
			if part.Importance > importance {
				importance = part.Importance
			}
			if update.Importance != nil && *update.Importance > importance {
				importance = *update.Importance
			}
			// 同一事实再次出现：只补「累计加成」的增量，否则基数已含历史加成，
			// 重复加成会越叠越高、RepeatCap 形同虚设。
			var repeatCount int
			repeatCount, err2 = signal.Count(tx, target.ID, signal.KindRepeat)
			if err2 != nil {
				return report, err2
			}
			if err = signal.Record(tx, target.ID, signal.KindRepeat, signal.RepeatStep, opt.Mode); err != nil {
				return report, err
			}
			importance += signal.RepeatBonus(repeatCount+1) - signal.RepeatBonus(repeatCount)
			step, interval, dueAt := target.Step, target.IntervalDays, target.DueAt
			reps, lapses := target.Reps, target.Lapses
			if target.DueAt.Valid {
				ru := review.NaturalReviewUpdate(target.Step, target.Reps, target.Lapses, opt.Today)
				step, interval = ru.Step, ru.IntervalDays
				dueAt = sql.NullString{String: ru.DueAt, Valid: true}
				reps, lapses = ru.Reps, ru.Lapses
			}
			nodeHistorySnapshotTx(tx, target.ID, "merge", opt.Now)
			_, err = tx.Exec(`
				UPDATE node SET content = ?, summary = ?, importance = ?,
					source_segment_ids = ?, updated_at = ?, step = ?,
					interval_days = ?, due_at = ?, reps = ?, lapses = ?,
					embedding = NULL, embedding_model = ''
				WHERE id = ?`,
				content, summaryValue, Clamp01(importance),
				MergeSourceIDs(target.SourceSegmentIDs, ids), opt.Now,
				step, interval, dueAt, reps, lapses, target.ID)
			if err != nil {
				return report, err
			}
			if err = addEdgeTx(tx, target.ID, dayID, "part_of", opt.Now); err != nil {
				return report, err
			}
			if overviewID != 0 {
				if err = addEdgeTx(tx, target.ID, overviewID, "part_of", opt.Now); err != nil {
					return report, err
				}
			}
			touched = append(touched, target.ID)
			report.Merged++
			continue

		case "link":
			target, err2 := getNodeTx(tx, update.TargetNodeID)
			if err2 != nil {
				return report, err2
			}
			if target != nil && target.Type != "day" {
				if err = addEdgeTx(tx, dayID, target.ID, update.Relation, opt.Now); err != nil {
					return report, err
				}
				if overviewID != 0 {
					if err = addEdgeTx(tx, overviewID, target.ID, update.Relation, opt.Now); err != nil {
						return report, err
					}
				}
				touched = append(touched, target.ID)
				report.Linked++
			} else {
				report.Ignored++
			}
			continue
		}

		if action == "supersede" {
			old, err2 := getNodeTx(tx, update.TargetNodeID)
			if err2 != nil {
				return report, err2
			}
			if old == nil || old.Type == "day" || opt.DisallowSupersede {
				action = "create"
			} else {
				nodeHistorySnapshotTx(tx, old.ID, "supersede", opt.Now)
				_, err = tx.Exec(
					"UPDATE node SET status = 'superseded', updated_at = ?, due_at = NULL WHERE id = ?",
					opt.Now, old.ID)
				if err != nil {
					return report, err
				}
				report.Superseded++
			}
		}

		// create / supersede
		var reused int64
		if opt.Document != nil && action == "create" {
			reused, err = findDocumentPartNodeTx(tx, opt.Document.DocumentID, part.Index+1)
			if err != nil {
				return report, err
			}
		}
		if reused != 0 {
			content := cleanContent(update.Content, part.Content)
			title := cleanTitle(update.Title, part.Title)
			summaryValue := chooseSummary(update, part, "")
			importance := part.Importance
			if update.Importance != nil {
				importance = *update.Importance
			}
			_, err = tx.Exec(`
				UPDATE node SET title = ?, content = ?, summary = ?, importance = ?,
					source_segment_ids = ?, updated_at = ?, embedding = NULL, embedding_model = '' WHERE id = ?`,
				title, content, summaryValue, Clamp01(importance),
				MergeSourceIDs(mergeIDsTx(tx, reused), ids), opt.Now, reused)
			if err != nil {
				return report, err
			}
			if err = addEdgeTx(tx, reused, dayID, "part_of", opt.Now); err != nil {
				return report, err
			}
			if overviewID != 0 {
				if err = addEdgeTx(tx, reused, overviewID, "part_of", opt.Now); err != nil {
					return report, err
				}
			}
			touched = append(touched, reused)
			report.Merged++
			continue
		}

		nodeType := part.Type
		if _, ok := NodeTypes[nodeType]; !ok {
			nodeType = "fact"
		}
		content := cleanContent(update.Content, part.Content)
		title := cleanTitle(update.Title, part.Title)
		summaryValue := chooseSummary(update, part, "")
		importance := part.Importance
		if update.Importance != nil {
			importance = *update.Importance
		}
		var docID *int64
		var partIndex *int64
		if opt.Document != nil {
			docID = &opt.Document.DocumentID
			pi := int64(part.Index + 1)
			partIndex = &pi
		}
		nodeID, err2 := insertNodeTx(tx, nodeType, title, content, importance,
			ids, InitialDue(nodeType, importance, opt.Today), opt.Now, summaryValue,
			docID, partIndex)
		if err2 != nil {
			return report, err2
		}
		if err = addEdgeTx(tx, nodeID, dayID, "part_of", opt.Now); err != nil {
			return report, err
		}
		if overviewID != 0 {
			if err = addEdgeTx(tx, nodeID, overviewID, "part_of", opt.Now); err != nil {
				return report, err
			}
		}
		if update.TargetNodeID != 0 {
			target, err2 := getNodeTx(tx, update.TargetNodeID)
			if err2 != nil {
				return report, err2
			}
			if target != nil && target.ID != nodeID && target.Type != "day" {
				if err = addEdgeTx(tx, nodeID, target.ID, update.Relation, opt.Now); err != nil {
					return report, err
				}
			}
		}
		touched = append(touched, nodeID)
		report.Created++
	}

	sort.Slice(touched, func(i, j int) bool { return touched[i] < touched[j] })
	report.NodeIDs = dedupe(touched)

	// daily_summary 合并旧 node_ids
	var prevSummary, prevTopics, prevIDs string
	err = tx.QueryRow(
		"SELECT summary, topics, node_ids FROM daily_summary WHERE date = ?",
		opt.DateStr).Scan(&prevSummary, &prevTopics, &prevIDs)
	if err != nil && err != sql.ErrNoRows {
		return report, err
	}
	mergedIDs := append([]int64{}, report.NodeIDs...)
	var oldIDs []int64
	_ = json.Unmarshal([]byte(prevIDs), &oldIDs)
	mergedIDs = sortedUnique(append(mergedIDs, oldIDs...))
	finalSummary := opt.Summary
	if finalSummary == "" {
		finalSummary = prevSummary
	}
	var topics []string
	if len(opt.Topics) > 0 {
		topics = opt.Topics
	} else {
		_ = json.Unmarshal([]byte(prevTopics), &topics)
	}
	if topics == nil {
		topics = []string{}
	}
	idsJSON, _ := json.Marshal(mergedIDs)
	topicsJSON, _ := json.Marshal(topics)
	_, err = tx.Exec(`
		INSERT INTO daily_summary(date, summary, topics, node_ids)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(date) DO UPDATE SET
			summary = excluded.summary, topics = excluded.topics, node_ids = excluded.node_ids`,
		opt.DateStr, finalSummary, string(topicsJSON), string(idsJSON))
	if err != nil {
		return report, err
	}

	if len(allIDs) > 0 {
		marks := strings.TrimSuffix(strings.Repeat("?,", len(allIDs)), ",")
		args := make([]any, len(allIDs))
		for i, id := range allIDs {
			args[i] = id
		}
		_, err = tx.Exec("UPDATE segment SET processed = 1 WHERE id IN ("+marks+")", args...)
		if err != nil {
			return report, err
		}
	}

	reportJSON := report.ToJSON()
	_, err = tx.Exec(`
		INSERT INTO consolidation_report(date, report_json, created_at)
		VALUES (?, ?, ?)
		ON CONFLICT(date) DO UPDATE SET
			report_json = excluded.report_json, created_at = excluded.created_at`,
		opt.DateStr, reportJSON, opt.Now)
	if err != nil {
		return report, err
	}

	if opt.Document != nil {
		_, err = tx.Exec(`
			UPDATE document SET overview = ?, part_count = ?, parts_json = ?,
				status = 'processed', last_error = '', report_json = ?, processed_at = ?
			WHERE id = ?`,
			opt.Document.Overview, opt.Document.PartCount, opt.Document.PartsJSON,
			reportJSON, opt.Now, opt.Document.DocumentID)
		if err != nil {
			return report, err
		}
	}

	if err = tx.Commit(); err != nil {
		return report, err
	}
	return report, nil
}

func dedupe(ids []int64) []int64 {
	out := make([]int64, 0, len(ids))
	var last int64 = -1
	for _, id := range ids {
		if id == last {
			continue
		}
		out = append(out, id)
		last = id
	}
	return out
}

type execer interface {
	Exec(query string, args ...any) (sql.Result, error)
	QueryRow(query string, args ...any) *sql.Row
}

func ensureDayNodeTx(q execer, dateStr, summary, now string) (int64, error) {
	var id int64
	err := q.QueryRow(
		"SELECT id FROM node WHERE type='day' AND title=? ORDER BY id LIMIT 1",
		dateStr).Scan(&id)
	if err == nil {
		if summary != "" {
			_, err = q.Exec(
				"UPDATE node SET content=?, summary=?, updated_at=?, embedding=NULL, embedding_model='' WHERE id=?",
				summary, textutil.SummarizeText(summary, MaxSummaryChars), now, id)
		}
		return id, err
	}
	if err != sql.ErrNoRows {
		return 0, err
	}
	content := summary
	if content == "" {
		content = dateStr
	}
	res, err := q.Exec(`
		INSERT INTO node(
			type, title, content, summary, importance, status,
			source_segment_ids, created_at, updated_at, step, interval_days, due_at
		) VALUES ('day', ?, ?, ?, 1.0, 'active', '[]', ?, ?, 0, 120, NULL)`,
		dateStr, content, textutil.SummarizeText(content, MaxSummaryChars), now, now)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func getNodeTx(q execer, id int64) (*Node, error) {
	if id == 0 {
		return nil, nil
	}
	n, err := ScanNode(q.QueryRow("SELECT "+nodeColumns+" FROM node WHERE id=?", id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return n, err
}

func addEdgeTx(q execer, src, dst int64, relation, now string) error {
	if src == dst || src == 0 || dst == 0 {
		return nil
	}
	if _, ok := Relations[relation]; !ok {
		relation = "related"
	}
	_, err := q.Exec(
		`INSERT OR IGNORE INTO edge(src, dst, relation, weight, created_at)
		 VALUES (?, ?, ?, 1.0, ?)`, src, dst, relation, now)
	return err
}

func mergeIDsTx(q execer, nodeID int64) string {
	var raw string
	if err := q.QueryRow("SELECT source_segment_ids FROM node WHERE id=?", nodeID).Scan(&raw); err != nil {
		return "[]"
	}
	return raw
}

func ensureOverviewNodeTx(q execer, dayID int64, doc DocumentApply, segmentIDs []int64,
	today time.Time, now string) (int64, error) {
	title := cleanTitle(doc.Title, "文档")
	content := cleanContent(doc.Overview, title)
	summary := textutil.SummarizeText(doc.Overview, MaxSummaryChars)
	if summary == "" {
		summary = textutil.SummarizeText(title, MaxSummaryChars)
	}
	var id int64
	var srcIDs string
	err := q.QueryRow(
		"SELECT id, source_segment_ids FROM node WHERE document_id=? AND part_index=0 AND status='active' ORDER BY id LIMIT 1",
		doc.DocumentID).Scan(&id, &srcIDs)
	if err == nil {
		_, err = q.Exec(`
			UPDATE node SET title=?, content=?, summary=?, source_segment_ids=?, updated_at=?
			WHERE id=?`,
			title, content, summary, MergeSourceIDs(srcIDs, segmentIDs), now, id)
		if err != nil {
			return 0, err
		}
	} else if err == sql.ErrNoRows {
		var docID = doc.DocumentID
		var partIndex int64 = 0
		id, err = insertNodeTx(q, "concept", title, content, 0.5, segmentIDs,
			InitialDue("concept", 0.5, today), now, summary, &docID, &partIndex)
		if err != nil {
			return 0, err
		}
	} else {
		return 0, err
	}
	if err := addEdgeTx(q, id, dayID, "part_of", now); err != nil {
		return 0, err
	}
	return id, nil
}

func findDocumentPartNodeTx(q execer, documentID int64, partIndex int) (int64, error) {
	var id int64
	err := q.QueryRow(
		"SELECT id FROM node WHERE document_id=? AND part_index=? AND status='active' ORDER BY id LIMIT 1",
		documentID, partIndex).Scan(&id)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return id, err
}

func insertNodeTx(q execer, nodeType, title, content string, importance float64,
	segmentIDs []int64, dueAt *string, now, summary string,
	documentID *int64, partIndex *int64) (int64, error) {
	title = textutil.Truncate(title, MaxTitleChars, "…")
	content = strings.TrimSpace(content)
	summaryValue := textutil.SummarizeText(content, MaxSummaryChars)
	if summary != "" {
		summaryValue = textutil.SummarizeText(summary, MaxSummaryChars)
	}
	idsJSON, _ := json.Marshal(sortedUnique(segmentIDs))
	var due any
	if dueAt != nil {
		due = *dueAt
	}
	var doc any
	if documentID != nil {
		doc = *documentID
	}
	var part any
	if partIndex != nil {
		part = *partIndex
	}
	res, err := q.Exec(`
		INSERT INTO node(
			type, title, content, summary, importance, status,
			source_segment_ids, document_id, part_index,
			created_at, updated_at, step, interval_days, due_at,
			last_reviewed_at, reps, lapses
		) VALUES (?, ?, ?, ?, ?, 'active', ?, ?, ?, ?, ?, 0, 1, ?, NULL, 0, 0)`,
		nodeType, title, content, summaryValue, Clamp01(importance),
		string(idsJSON), doc, part, now, now, due)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}
