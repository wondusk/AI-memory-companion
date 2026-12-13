// Package memory 提供节点编辑、列表、详情与只读记忆助手。
package memory

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"amc/internal/agent"
	"amc/internal/llm"
	"amc/internal/privacy"
	"amc/internal/retrieval"
	"amc/internal/textutil"
)

// EditableTypes 可编辑类型。
var EditableTypes = map[string]struct{}{
	"fact": {}, "event": {}, "person": {}, "concept": {}, "todo": {},
}

// Statuses 允许的状态。
var Statuses = map[string]struct{}{"active": {}, "archived": {}, "superseded": {}}

const editSystem = `你是记忆节点编辑助手。节点内容已经脱敏，可能包含
[人物1]、[手机1] 等占位符。

根据用户的修改要求，返回修改后的完整节点。只输出 JSON，不要解释：
{
  "title": "标题",
  "content": "完整内容",
  "type": "fact | event | person | concept | todo",
  "importance": 0.0,
  "note": "可选说明"
}

规则：
- 保留所有占位符，不要还原真实姓名、电话等信息。
- 只修改用户要求的部分，不要编造节点中没有的事实。
- content 要完整、简洁；importance 在 0 到 1 之间。
- 如果要求无法理解，保持原值，并在 note 里说明。
` + privacy.PlaceholderRule

// NodeEditResult 编辑结果。
type NodeEditResult struct {
	NodeID     int64   `json:"node_id"`
	Title      string  `json:"title"`
	Content    string  `json:"content"`
	NodeType   string  `json:"node_type"`
	Importance float64 `json:"importance"`
	Status     string  `json:"status"`
	DueAt      string  `json:"due_at"`
	Changed    bool    `json:"changed"`
	Note       string  `json:"note"`
	Summary    string  `json:"summary"`
}

// NodeView 列表项。
type NodeView struct {
	ID         int64   `json:"id"`
	Type       string  `json:"type"`
	Title      string  `json:"title"`
	Summary    string  `json:"summary"`
	Importance float64 `json:"importance"`
	Status     string  `json:"status"`
	DueAt      string  `json:"due_at"`
	UpdatedAt  string  `json:"updated_at"`
}

// EdgeRow 边信息。
type EdgeRow struct {
	Src      int64   `json:"src"`
	Dst      int64   `json:"dst"`
	Relation string  `json:"relation"`
	Weight   float64 `json:"weight"`
}

// NodeDetailView 节点详情。
type NodeDetailView struct {
	ID               int64     `json:"id"`
	Type             string    `json:"type"`
	Title            string    `json:"title"`
	Summary          string    `json:"summary"`
	Content          string    `json:"content"`
	Importance       float64   `json:"importance"`
	Status           string    `json:"status"`
	Step             int       `json:"step"`
	IntervalDays     int       `json:"interval_days"`
	DueAt            string    `json:"due_at"`
	LastReviewedAt   string    `json:"last_reviewed_at"`
	Reps             int       `json:"reps"`
	Lapses           int       `json:"lapses"`
	SourceSegmentIDs string    `json:"source_segment_ids"`
	Origins          []string  `json:"origins,omitempty"`
	EdgesOut         []EdgeRow `json:"edges_out"`
	EdgesIn          []EdgeRow `json:"edges_in"`
}

func getRow(db *sql.DB, id int64) (*struct {
	title, content, summary, nodeType, status string
	importance                                float64
	dueAt                                     sql.NullString
}, error) {
	var row struct {
		title, content, summary, nodeType, status string
		importance                                float64
		dueAt                                     sql.NullString
	}
	err := db.QueryRow(
		"SELECT title, content, summary, type, status, importance, due_at FROM node WHERE id=?",
		id).Scan(&row.title, &row.content, &row.summary, &row.nodeType, &row.status, &row.importance, &row.dueAt)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("节点 %d 不存在", id)
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func loadEntityMap(db *sql.DB) (map[string]string, []string, error) {
	rows, err := db.Query("SELECT placeholder, real_value, kind FROM placeholder_map")
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	existing := map[string]string{}
	var persons []string
	for rows.Next() {
		var ph, real, kind string
		if err := rows.Scan(&ph, &real, &kind); err != nil {
			return nil, nil, err
		}
		existing[ph] = real
		if kind == "person" {
			persons = append(persons, real)
		}
	}
	return existing, persons, rows.Err()
}

// SaveEntityMap 写入占位符映射。
func SaveEntityMap(db *sql.DB, mapping map[string]string) error {
	if len(mapping) == 0 {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for ph, real := range mapping {
		if _, err := tx.Exec(
			"INSERT OR IGNORE INTO placeholder_map(placeholder, real_value, kind) VALUES (?, ?, ?)",
			ph, real, privacy.KindOf(ph)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func maskText(db *sql.DB, text string, knownNames []string) (string, error) {
	existing, persons, err := loadEntityMap(db)
	if err != nil {
		return "", err
	}
	known := append([]string{}, knownNames...)
	known = append(known, persons...)
	masked, newMap := privacy.Mask(text, known, existing)
	if err := SaveEntityMap(db, newMap); err != nil {
		return "", err
	}
	return masked, nil
}

// UpdateOptions 直接修改字段；nil 表示不修改。
type UpdateOptions struct {
	Title      *string
	Content    *string
	NodeType   *string
	Importance *float64
	Status     *string
	Summary    *string
	DueAt      *string
	KnownNames []string
	Today      time.Time
	Note       string
}

func dueAfterEdit(nodeType string, importance float64, status string, current sql.NullString, today time.Time) sql.NullString {
	if nodeType == "todo" || nodeType == "person" || nodeType == "day" ||
		importance < 0.3 || status != "active" {
		return sql.NullString{}
	}
	if !current.Valid {
		return sql.NullString{String: today.Format("2006-01-02"), Valid: true}
	}
	return current
}

// UpdateNode 直接修改节点字段；文本先本地脱敏。
func UpdateNode(db *sql.DB, nodeID int64, opt UpdateOptions) (NodeEditResult, error) {
	defer InvalidateSearchCache()
	row, err := getRow(db, nodeID)
	if err != nil {
		return NodeEditResult{}, err
	}
	if row.nodeType == "day" {
		return NodeEditResult{}, fmt.Errorf("day 节点是时间锚点，不支持这样编辑")
	}
	if opt.Today.IsZero() {
		opt.Today = time.Now()
	}
	newTitle := row.title
	if opt.Title != nil {
		newTitle = strings.TrimSpace(*opt.Title)
	}
	newContent := row.content
	if opt.Content != nil {
		newContent = strings.TrimSpace(*opt.Content)
	}
	if newTitle == "" {
		return NodeEditResult{}, fmt.Errorf("标题不能为空")
	}
	if newContent == "" {
		return NodeEditResult{}, fmt.Errorf("内容不能为空")
	}
	if opt.Title != nil {
		newTitle, err = maskText(db, newTitle, opt.KnownNames)
		if err != nil {
			return NodeEditResult{}, err
		}
	}
	if opt.Content != nil {
		newContent, err = maskText(db, newContent, opt.KnownNames)
		if err != nil {
			return NodeEditResult{}, err
		}
	}

	newType := row.nodeType
	if opt.NodeType != nil {
		newType = *opt.NodeType
	}
	if _, ok := EditableTypes[newType]; !ok {
		return NodeEditResult{}, fmt.Errorf("不支持的节点类型：%s", newType)
	}
	contentChanged := newTitle != row.title || newContent != row.content || newType != row.nodeType

	newSummary := row.summary
	if contentChanged {
		newSummary = ""
	}
	if opt.Summary != nil {
		masked, err := maskText(db, strings.TrimSpace(*opt.Summary), opt.KnownNames)
		if err != nil {
			return NodeEditResult{}, err
		}
		newSummary = masked
	}
	newImportance := row.importance
	if opt.Importance != nil {
		newImportance = *opt.Importance
		if newImportance < 0 {
			newImportance = 0
		}
		if newImportance > 1 {
			newImportance = 1
		}
	}
	newStatus := row.status
	if opt.Status != nil {
		newStatus = *opt.Status
	}
	if _, ok := Statuses[newStatus]; !ok {
		return NodeEditResult{}, fmt.Errorf("不支持的状态：%s", newStatus)
	}
	due := dueAfterEdit(newType, newImportance, newStatus, row.dueAt, opt.Today)
	if opt.DueAt != nil {
		if strings.TrimSpace(*opt.DueAt) == "" {
			due = sql.NullString{}
		} else {
			if _, err := time.Parse("2006-01-02", strings.TrimSpace(*opt.DueAt)); err != nil {
				return NodeEditResult{}, fmt.Errorf("截止日期格式应为 YYYY-MM-DD")
			}
			due = sql.NullString{String: strings.TrimSpace(*opt.DueAt), Valid: true}
		}
	}
	changed := newTitle != row.title || newContent != row.content || newType != row.nodeType ||
		newImportance != row.importance || newStatus != row.status ||
		due.String != row.dueAt.String || newSummary != row.summary

	now := time.Now().Format("2006-01-02T15:04:05")
	tx, err := db.Begin()
	if err != nil {
		return NodeEditResult{}, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`
		UPDATE node SET title=?, content=?, summary=?, type=?, importance=?,
			status=?, due_at=?, updated_at=?, embedding=NULL, embedding_model='' WHERE id=?`,
		newTitle, newContent, newSummary, newType, newImportance,
		newStatus, due, now, nodeID); err != nil {
		return NodeEditResult{}, err
	}
	if contentChanged {
		if _, err := tx.Exec("DELETE FROM daily_card WHERE node_id=?", nodeID); err != nil {
			return NodeEditResult{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return NodeEditResult{}, err
	}
	return NodeEditResult{
		NodeID: nodeID, Title: newTitle, Content: newContent, NodeType: newType,
		Importance: newImportance, Status: newStatus, DueAt: due.String,
		Changed: changed, Note: opt.Note, Summary: newSummary,
	}, nil
}

// EditWithLLM 让 LLM 按自然语言要求改写节点。
func EditWithLLM(db *sql.DB, client *llm.Client, nodeID int64, instruction string, knownNames []string, today time.Time) (NodeEditResult, error) {
	instruction = strings.TrimSpace(instruction)
	if instruction == "" {
		return NodeEditResult{}, fmt.Errorf("修改要求不能为空")
	}
	var nodeType, title, content string
	var importance float64
	err := db.QueryRow("SELECT type, title, content, importance FROM node WHERE id=?", nodeID).
		Scan(&nodeType, &title, &content, &importance)
	if err == sql.ErrNoRows {
		return NodeEditResult{}, fmt.Errorf("节点 %d 不存在", nodeID)
	}
	if err != nil {
		return NodeEditResult{}, err
	}
	if nodeType == "day" {
		return NodeEditResult{}, fmt.Errorf("day 节点是时间锚点，不支持这样编辑")
	}
	maskedInstruction, err := maskText(db, instruction, knownNames)
	if err != nil {
		return NodeEditResult{}, err
	}
	payload, _ := json.MarshalIndent(map[string]any{
		"node": map[string]any{
			"id": nodeID, "type": nodeType, "title": title,
			"content": content, "importance": importance,
		},
		"instruction": maskedInstruction,
	}, "", "  ")
	raw, err := client.CompleteJSON(editSystem, string(payload), 0, nil)
	if err != nil {
		return NodeEditResult{}, err
	}
	data, ok := raw.(map[string]any)
	if !ok {
		return NodeEditResult{}, fmt.Errorf("LLM 没有返回节点 JSON")
	}
	newTitle := textutil.CleanString(data["title"])
	if newTitle == "" {
		newTitle = title
	}
	newContent := textutil.CleanString(data["content"])
	if newContent == "" {
		newContent = content
	}
	newType := textutil.CleanString(data["type"])
	if _, ok := EditableTypes[newType]; !ok {
		newType = nodeType
	}
	newImportance := importance
	if v, ok := data["importance"].(float64); ok {
		newImportance = v
	}
	note := textutil.CleanString(data["note"])

	return UpdateNode(db, nodeID, UpdateOptions{
		Title: &newTitle, Content: &newContent, NodeType: &newType,
		Importance: &newImportance, KnownNames: knownNames, Today: today, Note: note,
	})
}

// ListNodes 列出节点。
func ListNodes(db *sql.DB) ([]NodeView, error) {
	return QueryNodes(db, "", 0)
}

// RecentNodes 返回最近更新的活跃节点，供概览页轻量展示。
func RecentNodes(db *sql.DB, limit int) ([]NodeView, error) {
	if limit <= 0 {
		limit = 6
	}
	rows, err := db.Query(`
		SELECT id, type, title, summary, importance, status, due_at, updated_at
		FROM node WHERE status='active' AND type <> 'day'
		ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]NodeView, 0, limit)
	for rows.Next() {
		var n NodeView
		var due sql.NullString
		if err := rows.Scan(&n.ID, &n.Type, &n.Title, &n.Summary,
			&n.Importance, &n.Status, &due, &n.UpdatedAt); err != nil {
			return nil, err
		}
		n.DueAt = due.String
		out = append(out, n)
	}
	return out, rows.Err()
}

// QueryNodes 按关键词过滤节点（标题 / 正文 / 摘要），query 为空时返回全部。
func QueryNodes(db *sql.DB, query string, limit int) ([]NodeView, error) {
	statement := `SELECT id, type, title, summary, importance, status, due_at, updated_at FROM node`
	args := make([]any, 0, 4)
	if query != "" {
		like := "%" + query + "%"
		statement += " WHERE (title LIKE ? OR content LIKE ? OR summary LIKE ?)"
		args = append(args, like, like, like)
	}
	statement += " ORDER BY id"
	if limit > 0 {
		statement += " LIMIT ?"
		args = append(args, limit)
	}
	rows, err := db.Query(statement, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out = make([]NodeView, 0)
	for rows.Next() {
		var n NodeView
		var due sql.NullString
		if err := rows.Scan(&n.ID, &n.Type, &n.Title, &n.Summary,
			&n.Importance, &n.Status, &due, &n.UpdatedAt); err != nil {
			return nil, err
		}
		n.DueAt = due.String
		out = append(out, n)
	}
	return out, rows.Err()
}

// SearchNodes 用 BM25 检索活跃记忆；query 为空时按更新时间倒序。
func SearchNodes(db *sql.DB, query string, limit int) ([]NodeView, error) {
	return SearchNodesWithVectors(db, query, limit, nil, nil)
}

// SearchNodesWithVectors 在 BM25 之上加入语义向量混合排序。
func SearchNodesWithVectors(db *sql.DB, query string, limit int, vectors map[int64][]float32, queryVector []float32) ([]NodeView, error) {
	index, docs, byID, err := loadSearchData(db)
	if err != nil {
		return nil, err
	}
	var ranked []retrieval.Doc
	if index != nil {
		ranked = index.RankHybrid(query, queryVector, vectors, limit)
	} else {
		ranked = retrieval.RankHybrid(query, docs, queryVector, vectors, limit)
	}
	out := make([]NodeView, 0, len(ranked))
	for _, d := range ranked {
		out = append(out, byID[d.ID])
	}
	return out, nil
}

// Detail 返回节点详情与出入边。
func Detail(db *sql.DB, nodeID int64) (*NodeDetailView, error) {
	var n NodeDetailView
	var due, lastReviewed sql.NullString
	err := db.QueryRow(`
		SELECT id, type, title, summary, content, importance, status, step,
			interval_days, due_at, last_reviewed_at, reps, lapses, source_segment_ids
		FROM node WHERE id=?`, nodeID).Scan(
		&n.ID, &n.Type, &n.Title, &n.Summary, &n.Content, &n.Importance,
		&n.Status, &n.Step, &n.IntervalDays, &due, &lastReviewed,
		&n.Reps, &n.Lapses, &n.SourceSegmentIDs)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("节点 %d 不存在", nodeID)
	}
	if err != nil {
		return nil, err
	}
	n.DueAt, n.LastReviewedAt = due.String, lastReviewed.String
	n.Origins = segmentOrigins(db, n.SourceSegmentIDs)
	n.EdgesOut = make([]EdgeRow, 0)
	n.EdgesIn = make([]EdgeRow, 0)

	rows, err := db.Query("SELECT dst, relation, weight FROM edge WHERE src=?", nodeID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var e EdgeRow
		if err := rows.Scan(&e.Dst, &e.Relation, &e.Weight); err != nil {
			rows.Close()
			return nil, err
		}
		e.Src = nodeID
		n.EdgesOut = append(n.EdgesOut, e)
	}
	rows.Close()
	rows, err = db.Query("SELECT src, relation, weight FROM edge WHERE dst=?", nodeID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var e EdgeRow
		if err := rows.Scan(&e.Src, &e.Relation, &e.Weight); err != nil {
			rows.Close()
			return nil, err
		}
		e.Dst = nodeID
		n.EdgesIn = append(n.EdgesIn, e)
	}
	rows.Close()
	return &n, nil
}

// segmentOrigins 解析节点的 source_segment_ids，返回去重后的聊天来源会话（已脱敏）。
func segmentOrigins(db *sql.DB, raw string) []string {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, "[") {
		return nil
	}
	var ids []int64
	if err := json.Unmarshal([]byte(raw), &ids); err != nil || len(ids) == 0 {
		return nil
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, 0, len(ids))
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := db.Query(
		"SELECT DISTINCT chat_origin FROM segment WHERE id IN ("+marks+") AND chat_origin<>''", args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var o string
		if err := rows.Scan(&o); err == nil && o != "" {
			out = append(out, o)
		}
	}
	return out
}

// TodoReminders 返回已到期或指定日期前到期的 todo。
func TodoReminders(db *sql.DB, until string) ([]NodeView, error) {
	rows, err := db.Query(`
		SELECT id, type, title, summary, importance, status, due_at, updated_at
		FROM node WHERE type='todo' AND status='active'
		  AND due_at IS NOT NULL AND due_at <= ? ORDER BY due_at`, until)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]NodeView, 0)
	for rows.Next() {
		var n NodeView
		var due sql.NullString
		if err := rows.Scan(&n.ID, &n.Type, &n.Title, &n.Summary,
			&n.Importance, &n.Status, &due, &n.UpdatedAt); err != nil {
			return nil, err
		}
		n.DueAt = due.String
		out = append(out, n)
	}
	return out, rows.Err()
}

var _ = agent.NodeBrief{}

// reviewMinImportance 与 graph.ReviewMinImportance 保持一致（0.3）。
const reviewMinImportance = 0.3

// ===== 回收站 =====

// ArchiveNode 把节点移入回收站：status=archived 并移出复习队列。
func ArchiveNode(db *sql.DB, nodeID int64, now time.Time) (bool, error) {
	defer InvalidateSearchCache()
	res, err := db.Exec(`UPDATE node SET status='archived', due_at=NULL, updated_at=?
		WHERE id=? AND type!='day' AND status!='archived'`,
		now.Format("2006-01-02T15:04:05"), nodeID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// RestoreNode 从回收站恢复节点；可复习的节点次日重新到期。
func RestoreNode(db *sql.DB, nodeID int64, today time.Time) (bool, error) {
	defer InvalidateSearchCache()
	var typ string
	var importance float64
	err := db.QueryRow("SELECT type, importance FROM node WHERE id=?", nodeID).Scan(&typ, &importance)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var due sql.NullString
	if typ != "day" && typ != "todo" && typ != "person" && importance >= reviewMinImportance {
		due = sql.NullString{String: today.AddDate(0, 0, 1).Format("2006-01-02"), Valid: true}
	}
	res, err := db.Exec(`UPDATE node SET status='active', due_at=?, updated_at=?
		WHERE id=? AND status='archived'`,
		due, time.Now().Format("2006-01-02T15:04:05"), nodeID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ListArchived 列出回收站里的节点。
func ListArchived(db *sql.DB, limit int) ([]NodeView, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := db.Query(`SELECT id, type, title, summary, importance, status,
		COALESCE(due_at,''), updated_at FROM node WHERE status='archived'
		ORDER BY updated_at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NodeView
	for rows.Next() {
		var v NodeView
		if err := rows.Scan(&v.ID, &v.Type, &v.Title, &v.Summary, &v.Importance, &v.Status, &v.DueAt, &v.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
