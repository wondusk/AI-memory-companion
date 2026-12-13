// Package scheduler 负责到期选择、卡片生成与缓存、反馈写回。
package scheduler

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"amc/internal/graph"
	"amc/internal/llm"
	"amc/internal/logging"
	"amc/internal/privacy"
	"amc/internal/review"
)

// DefaultDailyLimit 每日最多卡片数。
const DefaultDailyLimit = 8

// CardTypes 允许的题型。
var CardTypes = map[string]struct{}{
	"clue": {}, "cloze": {}, "scenario": {}, "relation": {},
}

const cardSystem = `你是主动回忆教练。用户复习的是自己过去记录的真实内容，
不是单词卡。给定今天到期的记忆节点（内容已脱敏），为每个节点设计一道
具体、有情境的回忆题。只输出 JSON，不要输出解释或 Markdown。

JSON 格式：
{
  "cards": [
    {
      "node_id": 1,
      "card_type": "clue | cloze | scenario | relation",
      "question": "题目",
      "answer": "答案"
    }
  ]
}

规则：
- 问题必须落到节点里的具体细节：谁、什么时候、在哪里、做了什么、
  具体数字/步骤/顺序、适用条件、原因或结果。
- 禁止“关于X，你能想起哪些要点”“请简述X”这类抽象问题。
- 先给线索或情境，不要把答案直接写进问题；答案必须来自节点内容，不要编造。
- 按节点类型设计问题：
  - concept：问适用条件、具体例子、和相近概念的区别；
  - event：问参与者、经过、结果或当时的场景；
  - fact：问具体结论、数字、原因或影响；
  - person：问关系、联系方式或一起做过的事（保留占位符）；
  - todo：问截止时间、下一步或负责人。
- 问题自然、口语化，一到两句话，像朋友追问；用户应该能直接回答，
  而不是泛泛地“谈谈理解”。
- 可以参考 title 定位主题，但问题要引用 content 里的具体信息。
- 尽量使用节点给出的 suggested_card_type。
- 保留 [人物1]、[手机1] 等脱敏占位符。
` + privacy.PlaceholderRule

var fallbackQuestions = map[string]string{
	"clue":     "回忆「{title}」：你当时记下的内容以“{snippet}”开头，接下来具体说了什么？",
	"cloze":    "补全你记下的「{title}」：{snippet}…… 缺失的关键细节是什么？",
	"scenario": "回到记录「{title}」的场景：你写下了“{snippet}”。当时具体发生了什么？",
	"relation": "「{title}」让你想到之前记过的哪件事？线索：{snippet}",
}

// DueNode 是一个到期节点。
type DueNode struct {
	NodeID       int64
	Type         string
	Title        string
	Content      string
	Importance   float64
	Step         int
	IntervalDays int
	DueAt        string
	Lapses       int
	Score        float64
}

// Card 是一张复习卡片。
type Card struct {
	NodeID     int64   `json:"node_id"`
	Type       string  `json:"type"`
	Title      string  `json:"title"`
	CardType   string  `json:"card_type"`
	Question   string  `json:"question"`
	Answer     string  `json:"answer"`
	Step       int     `json:"step"`
	DueAt      string  `json:"due_at"`
	Importance float64 `json:"importance"`
	Source     string  `json:"source"`
}

// PreparationReport 出题结果。
type PreparationReport struct {
	ReviewDate string `json:"review_date"`
	Total      int    `json:"total"`
	LLMCards   int    `json:"llm_cards"`
	LocalCards int    `json:"local_cards"`
	Warning    string `json:"warning"`
}

// ImportanceResult 重要度更新结果。
type ImportanceResult struct {
	NodeID     int64   `json:"node_id"`
	Importance float64 `json:"importance"`
	DueAt      string  `json:"due_at"`
	Reviewable bool    `json:"reviewable"`
}

// ReviewResult 反馈写回结果。
type ReviewResult struct {
	NodeID       int64  `json:"node_id"`
	Feedback     string `json:"feedback"`
	StepBefore   int    `json:"step_before"`
	StepAfter    int    `json:"step_after"`
	IntervalDays int    `json:"interval_days"`
	DueAt        string `json:"due_at"`
	Reps         int    `json:"reps"`
	Lapses       int    `json:"lapses"`
}

// CardTypeFor 按 step 选择题型。
func CardTypeFor(step int) string {
	if step <= 2 {
		return "clue"
	}
	if step == 3 {
		return "cloze"
	}
	if step <= 5 {
		return "scenario"
	}
	return "relation"
}

// SelectDue 选出今天到期的节点。
func SelectDue(db *sql.DB, today time.Time, limit int) ([]DueNode, error) {
	if limit <= 0 {
		limit = DefaultDailyLimit
	}
	rows, err := db.Query(`
		SELECT id, type, title, content, importance, step, interval_days, due_at, lapses
		FROM node
		WHERE status='active' AND due_at IS NOT NULL AND due_at <= ?
		  AND type NOT IN ('day','todo')
		ORDER BY due_at`, today.Format("2006-01-02"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var nodes []DueNode
	for rows.Next() {
		var n DueNode
		if err := rows.Scan(&n.NodeID, &n.Type, &n.Title, &n.Content,
			&n.Importance, &n.Step, &n.IntervalDays, &n.DueAt, &n.Lapses); err != nil {
			return nil, err
		}
		n.Score = priority(n, today)
		nodes = append(nodes, n)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(nodes, func(i, j int) bool {
		if nodes[i].Score != nodes[j].Score {
			return nodes[i].Score > nodes[j].Score
		}
		return nodes[i].Importance > nodes[j].Importance
	})
	if len(nodes) > limit {
		nodes = nodes[:limit]
	}
	return nodes, nil
}

func priority(node DueNode, today time.Time) float64 {
	due, err := time.Parse("2006-01-02", node.DueAt)
	overdue := 0
	if err == nil {
		overdue = int(today.Sub(due).Hours() / 24)
		if overdue < 0 {
			overdue = 0
		}
	}
	interval := node.IntervalDays
	if interval < 1 {
		interval = 1
	}
	base := (float64(overdue) / float64(interval)) * (0.5 + node.Importance)
	return base * (1 + 0.2*float64(node.Lapses))
}

var whitespaceRe = regexp.MustCompile(`\s+`)

func fallbackCard(node DueNode) (string, string, string) {
	cardType := CardTypeFor(node.Step)
	snippet := strings.TrimSpace(whitespaceRe.ReplaceAllString(node.Content, " "))
	if r := []rune(snippet); len(r) > 48 {
		snippet = string(r[:48]) + "…"
	}
	question := strings.NewReplacer(
		"{title}", node.Title, "{snippet}", snippet,
	).Replace(fallbackQuestions[cardType])
	return cardType, question, node.Content
}

type generatedCard struct {
	cardType string
	question string
	answer   string
}

func generateWithLLM(client *llm.Client, nodes []DueNode) (map[int64]generatedCard, error) {
	cards := make([]map[string]any, 0, len(nodes))
	for _, n := range nodes {
		cards = append(cards, map[string]any{
			"node_id":             n.NodeID,
			"node_type":           n.Type,
			"suggested_card_type": CardTypeFor(n.Step),
			"title":               n.Title,
			"content":             n.Content,
			"step":                n.Step,
		})
	}
	body, _ := json.MarshalIndent(map[string]any{"cards": cards}, "", "  ")
	raw, err := client.CompleteJSON(cardSystem, string(body), 0, nil)
	if err != nil {
		return nil, err
	}
	generated := map[int64]generatedCard{}
	data, ok := raw.(map[string]any)
	if !ok {
		return generated, nil
	}
	items, ok := data["cards"].([]any)
	if !ok {
		return generated, nil
	}
	valid := map[int64]struct{}{}
	for _, n := range nodes {
		valid[n.NodeID] = struct{}{}
	}
	for _, item := range items {
		obj, ok := item.(map[string]any)
		if !ok {
			continue
		}
		id, ok := toInt(obj["node_id"])
		if !ok {
			continue
		}
		if _, ok := valid[id]; !ok {
			continue
		}
		cardType := strings.ToLower(strings.TrimSpace(toString(obj["card_type"])))
		if _, ok := CardTypes[cardType]; !ok {
			continue
		}
		question := strings.TrimSpace(toString(obj["question"]))
		answer := strings.TrimSpace(toString(obj["answer"]))
		if question == "" || answer == "" {
			continue
		}
		generated[id] = generatedCard{cardType, question, answer}
	}
	return generated, nil
}

func contentHash(node DueNode) string {
	sum := sha256.Sum256([]byte(node.Title + "\n" + node.Content))
	return hex.EncodeToString(sum[:])
}

func loadCachedCards(db *sql.DB, reviewDate time.Time, due []DueNode) (map[int64]Card, error) {
	cached := map[int64]Card{}
	if len(due) == 0 {
		return cached, nil
	}
	ids := make([]any, 0, len(due)+1)
	ids = append(ids, reviewDate.Format("2006-01-02"))
	placeholders := make([]string, 0, len(due))
	for _, n := range due {
		ids = append(ids, n.NodeID)
		placeholders = append(placeholders, "?")
	}
	rows, err := db.Query(
		"SELECT node_id, card_type, question, answer, step, content_hash "+
			"FROM daily_card WHERE review_date=? AND node_id IN ("+
			strings.Join(placeholders, ",")+")", ids...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type rowData struct {
		cardType, question, answer, hash string
		step                             int
	}
	byID := map[int64]rowData{}
	for rows.Next() {
		var id int64
		var d rowData
		if err := rows.Scan(&id, &d.cardType, &d.question, &d.answer, &d.step, &d.hash); err != nil {
			return nil, err
		}
		byID[id] = d
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, node := range due {
		d, ok := byID[node.NodeID]
		if !ok {
			continue
		}
		if d.step != node.Step || d.hash != contentHash(node) {
			continue
		}
		cached[node.NodeID] = Card{
			NodeID: node.NodeID, Type: node.Type, Title: node.Title,
			CardType: d.cardType, Question: d.question, Answer: d.answer,
			Step: node.Step, DueAt: node.DueAt, Importance: node.Importance,
			Source: "cache",
		}
	}
	return cached, nil
}

// PrepareDailyCards 生成指定日期的卡片并写入缓存；重复运行会覆盖。
func PrepareDailyCards(db *sql.DB, client *llm.Client, reviewDate time.Time, limit int) (PreparationReport, error) {
	due, err := SelectDue(db, reviewDate, limit)
	if err != nil {
		return PreparationReport{}, err
	}
	generated := map[int64]generatedCard{}
	warning := ""
	if len(due) > 0 && client != nil {
		generated, err = generateWithLLM(client, due)
		if err != nil {
			generated = map[int64]generatedCard{}
			warning = fmt.Sprintf("云端出题失败，已使用本地模板：%v", err)
		}
	}
	dateStr := reviewDate.Format("2006-01-02")
	now := time.Now().Format("2006-01-02T15:04:05")

	tx, err := db.Begin()
	if err != nil {
		return PreparationReport{}, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("DELETE FROM daily_card WHERE review_date=?", dateStr); err != nil {
		return PreparationReport{}, err
	}
	for _, node := range due {
		gen, ok := generated[node.NodeID]
		var cardType, question, answer, source string
		if ok {
			cardType, question, answer, source = gen.cardType, gen.question, gen.answer, "llm"
		} else {
			cardType, question, answer = fallbackCard(node)
			source = "local"
		}
		if _, err := tx.Exec(`
			INSERT INTO daily_card(review_date, node_id, card_type, question, answer,
				step, content_hash, source, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			dateStr, node.NodeID, cardType, question, answer,
			node.Step, contentHash(node), source, now); err != nil {
			return PreparationReport{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return PreparationReport{}, err
	}
	return PreparationReport{
		ReviewDate: dateStr,
		Total:      len(due),
		LLMCards:   len(generated),
		LocalCards: len(due) - len(generated),
		Warning:    warning,
	}, nil
}

// GetTodayQueue 返回今日卡片；优先读缓存，缺失时才调用 LLM。
func GetTodayQueue(db *sql.DB, client *llm.Client, today time.Time, limit int, useCache bool) ([]Card, error) {
	due, err := SelectDue(db, today, limit)
	if err != nil {
		return nil, err
	}
	if len(due) == 0 {
		return []Card{}, nil
	}
	cached := map[int64]Card{}
	if useCache {
		cached, err = loadCachedCards(db, today, due)
		if err != nil {
			return nil, err
		}
	}
	var missing []DueNode
	for _, node := range due {
		if _, ok := cached[node.NodeID]; !ok {
			missing = append(missing, node)
		}
	}
	generated := map[int64]generatedCard{}
	if client != nil && len(missing) > 0 {
		var genErr error
		generated, genErr = generateWithLLM(client, missing)
		if genErr != nil {
			// N-17：过去这里是 `generated, _ = …`，云端失败被完全吞掉——用户只会看到
			// 一张本地模板卡，既不知道出题失败过，也无从排查（API key 失效、欠费、
			// 超时都长这样）。
			logging.Warn("桌宠补卡：云端出题失败，改用本地模板：%v", genErr)
			generated = map[int64]generatedCard{}
		}
		// N-17：把本次新生成的卡片写回 daily_card，避免每次进桌宠都重跑一轮出题。
		//
		// 写入必须是一个事务：原来逐条 `DELETE` + `INSERT` 且两个错误都丢掉，
		// 失败时会留下「删了没插」的空档——那张卡下次进桌宠又要重新出题，
		// 而 content_hash 已经对不上，缓存等于半永久失效。
		dateStr := today.Format("2006-01-02")
		nowStr := time.Now().Format(time.RFC3339)
		tx, txErr := db.Begin()
		if txErr != nil {
			logging.Warn("桌宠补卡：写入缓存失败（%v），本次仍从内存返回卡片", txErr)
		} else {
			writeErr := func() error {
				for _, node := range missing {
					gen, ok := generated[node.NodeID]
					var cardType, question, answer, source string
					if ok {
						cardType, question, answer, source = gen.cardType, gen.question, gen.answer, "llm"
					} else {
						cardType, question, answer = fallbackCard(node)
						source = "local"
					}
					if _, err := tx.Exec("DELETE FROM daily_card WHERE review_date=? AND node_id=?", dateStr, node.NodeID); err != nil {
						return fmt.Errorf("删除旧卡（node %d）: %w", node.NodeID, err)
					}
					if _, err := tx.Exec(`INSERT INTO daily_card(review_date, node_id, card_type, question, answer, step, content_hash, source, created_at)
						VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
						dateStr, node.NodeID, cardType, question, answer, node.Step, contentHash(node), source, nowStr); err != nil {
						return fmt.Errorf("写入新卡（node %d）: %w", node.NodeID, err)
					}
				}
				return tx.Commit()
			}()
			if writeErr != nil {
				_ = tx.Rollback()
				// 缓存写不进去不影响本次展示：卡片已经算出来了，照常返回给用户。
				logging.Warn("桌宠补卡：写入缓存失败，已回滚（%v）；本次仍从内存返回卡片", writeErr)
			}
		}
	}
	cards := make([]Card, 0, len(due))
	for _, node := range due {
		if card, ok := cached[node.NodeID]; ok {
			cards = append(cards, card)
			continue
		}
		gen, ok := generated[node.NodeID]
		var cardType, question, answer, source string
		if ok {
			cardType, question, answer, source = gen.cardType, gen.question, gen.answer, "llm"
		} else {
			cardType, question, answer = fallbackCard(node)
			source = "local"
		}
		cards = append(cards, Card{
			NodeID: node.NodeID, Type: node.Type, Title: node.Title,
			CardType: cardType, Question: question, Answer: answer,
			Step: node.Step, DueAt: node.DueAt, Importance: node.Importance,
			Source: source,
		})
	}
	return cards, nil
}

// SubmitFeedback 写回复习反馈。
func SubmitFeedback(db *sql.DB, nodeID int64, cardType, feedback string, today time.Time) (ReviewResult, error) {
	var step, reps, lapses int
	err := db.QueryRow("SELECT step, reps, lapses FROM node WHERE id=?", nodeID).
		Scan(&step, &reps, &lapses)
	if err == sql.ErrNoRows {
		return ReviewResult{}, fmt.Errorf("节点 %d 不存在", nodeID)
	}
	if err != nil {
		return ReviewResult{}, err
	}
	update, err := review.ApplyFeedback(step, reps, lapses, feedback, today)
	if err != nil {
		return ReviewResult{}, err
	}
	now := time.Now().Format("2006-01-02T15:04:05")
	tx, err := db.Begin()
	if err != nil {
		return ReviewResult{}, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`
		UPDATE node SET step=?, interval_days=?, due_at=?, last_reviewed_at=?,
			reps=?, lapses=? WHERE id=?`,
		update.Step, update.IntervalDays, update.DueAt, now,
		update.Reps, update.Lapses, nodeID); err != nil {
		return ReviewResult{}, err
	}
	if _, err := tx.Exec(`
		INSERT INTO review_log(node_id, ts, card_type, feedback, step_before, step_after)
		VALUES (?, ?, ?, ?, ?, ?)`,
		nodeID, now, cardType, feedback, step, update.Step); err != nil {
		return ReviewResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return ReviewResult{}, err
	}
	return ReviewResult{
		NodeID: nodeID, Feedback: feedback, StepBefore: step, StepAfter: update.Step,
		IntervalDays: update.IntervalDays, DueAt: update.DueAt,
		Reps: update.Reps, Lapses: update.Lapses,
	}, nil
}

// SetNodeImportance 设置重要度；低于 0.3 时移出复习队列。
func SetNodeImportance(db *sql.DB, nodeID int64, importance float64, today time.Time) (ImportanceResult, error) {
	if importance < 0 {
		importance = 0
	}
	if importance > 1 {
		importance = 1
	}
	var nodeType string
	var dueAt sql.NullString
	err := db.QueryRow("SELECT type, due_at FROM node WHERE id=?", nodeID).
		Scan(&nodeType, &dueAt)
	if err == sql.ErrNoRows {
		return ImportanceResult{}, fmt.Errorf("节点 %d 不存在", nodeID)
	}
	if err != nil {
		return ImportanceResult{}, err
	}
	var newDue sql.NullString
	if importance < graph.ReviewMinImportance {
		newDue = sql.NullString{}
	} else if !dueAt.Valid && nodeType != "day" && nodeType != "person" && nodeType != "todo" {
		newDue = sql.NullString{String: today.Format("2006-01-02"), Valid: true}
	} else {
		newDue = dueAt
	}
	now := time.Now().Format("2006-01-02T15:04:05")
	if _, err := db.Exec(
		"UPDATE node SET importance=?, due_at=?, updated_at=? WHERE id=?",
		importance, newDue, now, nodeID); err != nil {
		return ImportanceResult{}, err
	}
	return ImportanceResult{
		NodeID: nodeID, Importance: importance,
		DueAt: newDue.String, Reviewable: newDue.Valid,
	}, nil
}

// DeleteNode 删除节点；边、复习记录和卡片由外键级联删除。
func DeleteNode(db *sql.DB, nodeID int64) (bool, error) {
	var nodeType, title, content, summary string
	err := db.QueryRow("SELECT type, title, content, summary FROM node WHERE id=?", nodeID).
		Scan(&nodeType, &title, &content, &summary)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if nodeType == "day" {
		return false, fmt.Errorf("不能删除 day 节点")
	}
	tx, err := db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("DELETE FROM node WHERE id=?", nodeID); err != nil {
		return false, err
	}
	rows, err := tx.Query("SELECT date, node_ids FROM daily_summary")
	if err != nil {
		return false, err
	}
	type summaryRow struct{ date, ids string }
	var summaries []summaryRow
	for rows.Next() {
		var s summaryRow
		if err := rows.Scan(&s.date, &s.ids); err != nil {
			rows.Close()
			return false, err
		}
		summaries = append(summaries, s)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return false, err
	}
	for _, s := range summaries {
		var ids []int64
		if err := json.Unmarshal([]byte(s.ids), &ids); err != nil {
			continue
		}
		found := false
		cleaned := make([]int64, 0, len(ids))
		for _, id := range ids {
			if id == nodeID {
				found = true
				continue
			}
			cleaned = append(cleaned, id)
		}
		if !found {
			continue
		}
		payload, _ := json.Marshal(cleaned)
		if _, err := tx.Exec("UPDATE daily_summary SET node_ids=? WHERE date=?", string(payload), s.date); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	pruneUnusedPlaceholders(db, privacy.Placeholders(title+"\n"+content+"\n"+summary))
	return true, nil
}

// pruneUnusedPlaceholders 删除节点后清理不再被任何 node/segment/daily_summary
// 引用的 placeholder_map 映射，避免真实姓名/手机/邮箱以明文永久残留（N-13/§3.4）。
//
// 只在占位符文本全库都不再出现时才删：同一真实值可能仍被其它记忆引用，
// 那类映射必须保留，否则后续脱敏会把它重新分配成别的占位符，破坏回溯一致性。
func pruneUnusedPlaceholders(db *sql.DB, candidates []string) {
	if len(candidates) == 0 {
		return
	}
	for _, ph := range candidates {
		var refs int
		if err := db.QueryRow(
			`SELECT
			   (SELECT COUNT(*) FROM node         WHERE title LIKE ? OR content LIKE ? OR summary LIKE ?) +
			   (SELECT COUNT(*) FROM segment      WHERE text_masked LIKE ?) +
			   (SELECT COUNT(*) FROM daily_summary WHERE summary LIKE ? OR topics LIKE ?)`,
			likeArg(ph), likeArg(ph), likeArg(ph), likeArg(ph), likeArg(ph), likeArg(ph),
		).Scan(&refs); err != nil {
			continue
		}
		if refs > 0 {
			continue
		}
		_, _ = db.Exec("DELETE FROM placeholder_map WHERE placeholder=?", ph)
	}
}

// likeArg 把占位符转成 LIKE 的通配模式；占位符只含 [ ] 与汉字/数字，无 % _ 需转义。
func likeArg(ph string) string { return "%" + ph + "%" }

func toInt(v any) (int64, bool) {
	switch x := v.(type) {
	case float64:
		return int64(x), true
	case int64:
		return x, true
	case int:
		return int64(x), true
	case json.Number:
		n, err := x.Int64()
		return n, err == nil
	}
	return 0, false
}

func toString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}
