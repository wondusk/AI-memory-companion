// Package pipeline 编排 agentic 记忆管线：摘要/文档阅读 -> 管理 -> 写图。
package pipeline

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"amc/internal/agent"
	"amc/internal/config"
	"amc/internal/document"
	"amc/internal/graph"
	"amc/internal/llm"
	"amc/internal/privacy"
	"amc/internal/textutil"
)

const (
	SummaryBatchSize    = 6
	SummaryContentChars = 2500
)

// maskTitle 用库里已有的占位符映射脱敏文档标题，保证与正文同一套占位符。
//
// 任何一步失败都退回通用名「文档」，绝不把文件名原样送出去：这里宁可让 LLM 少一个
// 提示，也不愿在出错路径上放行明文。库本地仍保留真实标题（doc.Title），UI 显示不受影响。
func maskTitle(db *sql.DB, title string) string {
	rows, err := db.Query("SELECT placeholder, real_value FROM placeholder_map")
	if err != nil {
		return "文档"
	}
	existing := map[string]string{}
	for rows.Next() {
		var ph, real string
		if err := rows.Scan(&ph, &real); err != nil {
			rows.Close()
			return "文档"
		}
		existing[ph] = real
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return "文档"
	}

	persons := make([]string, 0, len(existing))
	for ph, real := range existing {
		if privacy.KindOf(ph) == "person" {
			persons = append(persons, real)
		}
	}

	masked, newMap := privacy.Mask(title, persons, existing)
	if len(newMap) == 0 {
		return masked
	}
	tx, err := db.Begin()
	if err != nil {
		return "文档"
	}
	defer tx.Rollback()
	for ph, real := range newMap {
		if _, err := tx.Exec(
			"INSERT OR IGNORE INTO placeholder_map(placeholder, real_value, kind) VALUES (?, ?, ?)",
			ph, real, privacy.KindOf(ph)); err != nil {
			return "文档"
		}
	}
	if err := tx.Commit(); err != nil {
		return "文档"
	}
	return masked
}

const summarySystem = `你是记忆索引助手。为每个节点写一句不超过 160 字的
简略摘要，只保留未来检索和复习需要的主题、关键事实和区别。只输出 JSON：
{"summaries":[{"node_id":1,"summary":"..."}]}。
保留 [人物1]、[手机1] 等脱敏占位符；不要编造节点里没有的内容。
` + privacy.PlaceholderRule

// DaySegments 返回某天未处理、非文档来源的片段。
func DaySegments(db *sql.DB, dateStr string) ([]agent.SegmentPayload, []int64, error) {
	rows, err := db.Query(`
		SELECT id, ts_start, text_masked, COALESCE(chat_origin,'') FROM segment
		WHERE processed=0 AND document_id IS NULL AND substr(ts_start, 1, 10)=?
		ORDER BY ts_start`, dateStr)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var payloads []agent.SegmentPayload
	var ids []int64
	for rows.Next() {
		var id int64
		var ts, text, origin string
		if err := rows.Scan(&id, &ts, &text, &origin); err != nil {
			return nil, nil, err
		}
		payloads = append(payloads, agent.SegmentPayload{SegmentID: id, TS: ts, Text: text, Origin: origin})
		ids = append(ids, id)
	}
	return payloads, ids, rows.Err()
}

func emptyManager() agent.ManagerResult {
	return agent.ManagerResult{}
}

func applyManagerMeta(report *graph.ConsolidationReport, manager agent.ManagerResult, digestWarnings []string) {
	report.DetailRounds = manager.DetailRounds
	report.DetailRequests = len(manager.RequestedNodeIDs)
	report.Warnings = append(report.Warnings, digestWarnings...)
	report.Warnings = append(report.Warnings, manager.Warnings...)
}

// ConsolidateDay 每日摘要 -> 记忆管理 -> 单事务写图。
func ConsolidateDay(db *sql.DB, client *llm.Client, dateStr string, maxDetailRounds int) (graph.ConsolidationReport, error) {
	segments, segmentIDs, err := DaySegments(db, dateStr)
	if err != nil {
		return graph.ConsolidationReport{}, err
	}
	if len(segments) == 0 {
		return graph.ConsolidationReport{Date: dateStr, Mode: "agentic"}, nil
	}
	digest, err := agent.DigestDay(client.WithTask("digest"), segments, dateStr)
	if err != nil {
		return graph.ConsolidationReport{}, err
	}
	parts := digest.Parts
	manager := emptyManager()
	if len(parts) > 0 {
		manager, err = agent.PlanUpdates(db, client.WithTask("manager"), parts, map[string]any{
			"date":    dateStr,
			"summary": digest.Summary,
			"topics":  digest.Topics,
			"source":  "daily",
		}, maxDetailRounds)
		if err != nil {
			return graph.ConsolidationReport{}, err
		}
	}
	today, err := time.Parse("2006-01-02", dateStr)
	if err != nil {
		return graph.ConsolidationReport{}, err
	}
	// N-19：当天片段若含非手动来源（屏幕/聊天/订阅/录音），禁止模型据此 supersede 既有记忆。
	var externalSegs int
	_ = db.QueryRow(`SELECT COUNT(*) FROM segment WHERE substr(ts_start,1,10)=? AND source<>'manual'`, dateStr).Scan(&externalSegs)
	report, err := graph.ApplyUpdates(db, graph.ApplyOptions{
		DateStr:       dateStr,
		Parts:         parts,
		Updates:       manager.Updates,
		AllSegmentIDs: segmentIDs,
		Summary:       digest.Summary,
		Topics:        digest.Topics,
		Today:         today,
		Mode:          "agentic",
		DisallowSupersede: externalSegs > 0,
	})
	if err != nil {
		return graph.ConsolidationReport{}, err
	}
	applyManagerMeta(&report, manager, digest.Warnings)
	return report, nil
}

// PartsJSON 序列化 parts。
func PartsJSON(parts []graph.MemoryPart) string {
	out := make([]map[string]any, 0, len(parts))
	for _, p := range parts {
		out = append(out, map[string]any{
			"index":              p.Index,
			"type":               p.Type,
			"title":              p.Title,
			"summary":            p.Summary,
			"content":            p.Content,
			"importance":         p.Importance,
			"source_segment_ids": p.SegmentIDs,
		})
	}
	b, _ := json.Marshal(out)
	return string(b)
}

// ProcessDocument 读取一个 pending/force 文档并写入记忆图。
func ProcessDocument(db *sql.DB, client *llm.Client, documentID int64, force bool, maxDetailRounds int) (graph.ConsolidationReport, error) {
	doc, err := document.GetDocument(db, documentID)
	if err != nil {
		return graph.ConsolidationReport{}, err
	}
	if doc == nil {
		return graph.ConsolidationReport{}, fmt.Errorf("文档 %d 不存在", documentID)
	}
	if doc.Status == "processed" && !force {
		report := graph.ConsolidationReport{Date: doc.Date, Mode: "document"}
		id := documentID
		report.DocumentID = &id
		report.Warnings = append(report.Warnings, "文档已经处理过；如需重跑请使用 --force")
		return report, nil
	}
	if force {
		if err := document.ResetDocumentForForce(db, documentID); err != nil {
			return graph.ConsolidationReport{}, err
		}
		doc, err = document.GetDocument(db, documentID)
		if err != nil {
			return graph.ConsolidationReport{}, err
		}
		if doc == nil {
			return graph.ConsolidationReport{}, fmt.Errorf("文档 %d 不存在", documentID)
		}
	}
	if err := document.BeginDocumentAttempt(db, documentID); err != nil {
		return graph.ConsolidationReport{}, err
	}

	report, err := processDocumentInner(db, client, doc, documentID, maxDetailRounds)
	if err != nil {
		_ = document.RecordDocumentError(db, documentID, err.Error())
		return graph.ConsolidationReport{}, err
	}
	return report, nil
}

func processDocumentInner(db *sql.DB, client *llm.Client, doc *document.Row, documentID int64, maxDetailRounds int) (graph.ConsolidationReport, error) {
	sections, err := document.LoadDocumentSections(db, doc)
	if err != nil {
		return graph.ConsolidationReport{}, err
	}
	if len(sections) == 0 {
		return graph.ConsolidationReport{}, fmt.Errorf("文档没有可用的脱敏片段")
	}
	// 标题是文件名原样（例如「张三_13812345678_身份证扫描件」），会跟着 prompt 上云。
	// 正文在 importdoc.maskSections 里已经脱敏，标题这条通道必须单独堵上，
	// 否则正文防得再严，文件名照样把身份信息送出去。
	//
	// 只做确定性脱敏（手机号/证件/卡号/邮箱/已知姓名）。文件名里的中文姓名若不在
	// placeholder_map 里，Mask 认不出来——真正闭合需要中文 NER，见 privacy.Mask 注释。
	title := doc.Title
	if title == "" {
		title = "文档"
	} else {
		title = maskTitle(db, title)
	}
	digest, err := agent.ReadDocument(client.WithTask("docreader"), sections, title)
	if err != nil {
		return graph.ConsolidationReport{}, err
	}
	parts := digest.Parts
	manager := emptyManager()
	if len(parts) > 0 {
		manager, err = agent.PlanUpdates(db, client.WithTask("manager"), parts, map[string]any{
			"date":        doc.Date,
			"title":       digest.Title,
			"overview":    digest.Overview,
			"topics":      digest.Topics,
			"source":      "document",
			"document_id": documentID,
		}, maxDetailRounds)
		if err != nil {
			return graph.ConsolidationReport{}, err
		}
	}
	segmentIDs, err := document.DocumentSegmentIDs(db, documentID)
	if err != nil {
		return graph.ConsolidationReport{}, err
	}
	report, err := graph.ApplyUpdates(db, graph.ApplyOptions{
		DateStr:       doc.Date,
		Parts:         parts,
		Updates:       manager.Updates,
		AllSegmentIDs: segmentIDs,
		Summary:       digest.Overview,
		Topics:        digest.Topics,
		Today:         time.Now(),
		Mode:          "document",
		DisallowSupersede: true,
		Document: &graph.DocumentApply{
			DocumentID: documentID,
			Title:      digest.Title,
			Overview:   digest.Overview,
			PartCount:  len(parts),
			PartsJSON:  PartsJSON(parts),
		},
	})
	if err != nil {
		return graph.ConsolidationReport{}, err
	}
	applyManagerMeta(&report, manager, digest.Warnings)
	return report, nil
}

// BackfillResult 摘要回填结果。
type BackfillResult struct {
	Selected int      `json:"selected"`
	Updated  int      `json:"updated"`
	Errors   []string `json:"errors"`
}

// BackfillSummaries 为旧节点生成 LLM 摘要。
func BackfillSummaries(db *sql.DB, client *llm.Client, limit int, force bool, batchSize int) (BackfillResult, error) {
	if batchSize <= 0 {
		batchSize = SummaryBatchSize
	}
	query := "SELECT id, type, title, content FROM node WHERE type!='day'"
	var args []any
	if !force {
		query += " AND (summary IS NULL OR summary='')"
	}
	query += " ORDER BY id"
	if limit > 0 {
		query += " LIMIT ?"
		args = append(args, limit)
	}
	rows, err := db.Query(query, args...)
	if err != nil {
		return BackfillResult{}, err
	}
	type nodeRow struct {
		id              int64
		nodeType, title string
		content         string
	}
	var nodes []nodeRow
	for rows.Next() {
		var n nodeRow
		if err := rows.Scan(&n.id, &n.nodeType, &n.title, &n.content); err != nil {
			rows.Close()
			return BackfillResult{}, err
		}
		nodes = append(nodes, n)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return BackfillResult{}, err
	}

	result := BackfillResult{Selected: len(nodes), Errors: []string{}}
	for start := 0; start < len(nodes); start += batchSize {
		end := start + batchSize
		if end > len(nodes) {
			end = len(nodes)
		}
		batch := nodes[start:end]
		items := make([]map[string]any, 0, len(batch))
		allowed := map[int64]struct{}{}
		for _, n := range batch {
			items = append(items, map[string]any{
				"node_id": n.id,
				"type":    n.nodeType,
				"title":   n.title,
				"content": textutil.Truncate(n.content, SummaryContentChars, "…"),
			})
			allowed[n.id] = struct{}{}
		}
		body, _ := json.MarshalIndent(map[string]any{"nodes": items}, "", "  ")
		raw, err := client.CompleteJSON(summarySystem, string(body), config.AgentMaxTokens, agent.DisableThinking)
		if err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("节点 %d 开始的批次失败：%v", batch[0].id, err))
			continue
		}
		data, ok := raw.(map[string]any)
		if !ok {
			result.Errors = append(result.Errors, fmt.Sprintf("节点 %d 开始的批次缺少 summaries", batch[0].id))
			continue
		}
		summaries, ok := data["summaries"].([]any)
		if !ok {
			result.Errors = append(result.Errors, fmt.Sprintf("节点 %d 开始的批次缺少 summaries", batch[0].id))
			continue
		}
		for _, item := range summaries {
			obj, ok := item.(map[string]any)
			if !ok {
				continue
			}
			id, ok := asInt(obj["node_id"])
			if !ok {
				continue
			}
			summary := textutil.CleanString(obj["summary"])
			if _, valid := allowed[id]; !valid || summary == "" {
				continue
			}
			if _, err := db.Exec(
				"UPDATE node SET summary=? WHERE id=?",
				textutil.Truncate(summary, 160, "…"), id); err != nil {
				result.Errors = append(result.Errors, err.Error())
				continue
			}
			result.Updated++
		}
	}
	return result, nil
}

func asInt(v any) (int64, bool) {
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
	case string:
		var n int64
		if _, err := fmt.Sscan(x, &n); err == nil {
			return n, true
		}
	}
	return 0, false
}
