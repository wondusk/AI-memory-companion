// Package legacy 保留旧的两步整合路径：抽取候选 -> 相似节点 -> 决策 -> 写图。
package legacy

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"amc/internal/config"
	"amc/internal/graph"
	"amc/internal/llm"
	"amc/internal/privacy"
	"amc/internal/retrieval"
	"amc/internal/textutil"
)

const similarLimit = 5

const extractSystem = `你是一个记忆整理助手。输入是用户当天脱敏后的语音转写文本。
请提炼出值得长期记住的记忆项。只输出 JSON，不要输出解释或 Markdown 代码块。

JSON 格式：
{
  "summary": "当天内容的一句话摘要",
  "topics": ["主题1", "主题2"],
  "candidates": [
    {
      "type": "fact | event | person | concept | todo",
      "title": "简短标题，不超过 20 字",
      "content": "完整、独立可读的描述",
      "importance": 0.0
    }
  ]
}

规则：
- 去掉闲聊、重复和无信息量的内容；没有值得记住的内容时 candidates 为空数组。
- importance 取 0 到 1；日常琐事低于 0.3。
- 文本中的 [人物1]、[手机1] 等是脱敏占位符，必须原样保留。
` + privacy.PlaceholderRule

const decisionSystem = `你是记忆图维护助手。给定今天提取出的候选项，以及图中已有的相似节点，
请为每个候选项决定如何更新记忆图。只输出 JSON，不要输出解释或 Markdown 代码块。

JSON 格式：
{
  "decisions": [
    {
      "candidate_index": 0,
      "action": "create | merge | link | ignore | supersede",
      "target_node_id": null,
      "relation": "related | part_of | causes | same_as",
      "merged_content": null,
      "importance": 0.5
    }
  ]
}

动作含义：
- create：全新信息，新建节点。若与某个旧节点相关，填 target_node_id 和 relation。
- merge：与 target_node_id 是同一事实，合并细节；merged_content 给合并后的完整内容。
- link：相关但不是同一件事，只在“当天日期节点”和 target_node_id 之间建立边。
- supersede：与 target_node_id 矛盾（时间、数字等变了），新建节点并把旧节点标为已被更新。
- ignore：闲聊或无信息量。

每个候选项都必须有一条 decision，candidate_index 对应输入的序号。
importance 取 0 到 1；关系不确定时用 related。
` + privacy.PlaceholderRule

// Candidate 旧路径的候选记忆项。
type Candidate struct {
	Index      int
	Type       string
	Title      string
	Content    string
	Importance float64
}

// SimilarNode 旧路径检索到的相似节点。
type SimilarNode struct {
	ID         int64   `json:"id"`
	Type       string  `json:"type"`
	Title      string  `json:"title"`
	Content    string  `json:"content"`
	Importance float64 `json:"importance"`
}

// Decision 一条决策。
type Decision struct {
	Action       string
	TargetID     int64
	Relation     string
	MergedContent string
	Importance   *float64
}

type segmentRow struct {
	id   int64
	text string
}

func loadSegments(db *sql.DB, dateStr string, segmentIDs []int64) ([]segmentRow, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if len(segmentIDs) > 0 {
		marks := strings.TrimSuffix(strings.Repeat("?,", len(segmentIDs)), ",")
		args := make([]any, len(segmentIDs))
		for i, id := range segmentIDs {
			args[i] = id
		}
		rows, err = db.Query(
			"SELECT id, text_masked FROM segment WHERE processed=0 AND document_id IS NULL "+
				"AND id IN ("+marks+") ORDER BY ts_start", args...)
	} else {
		rows, err = db.Query(
			"SELECT id, text_masked FROM segment WHERE processed=0 AND document_id IS NULL "+
				"AND substr(ts_start,1,10)=? ORDER BY ts_start", dateStr)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []segmentRow
	for rows.Next() {
		var s segmentRow
		if err := rows.Scan(&s.id, &s.text); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func extract(client *llm.Client, segments []segmentRow) (string, []string, []Candidate, error) {
	var body strings.Builder
	for _, s := range segments {
		body.WriteString("- " + s.text + "\n")
	}
	raw, err := client.CompleteJSON(extractSystem, "当天脱敏文本：\n"+body.String(), 0, nil)
	if err != nil {
		return "", nil, nil, err
	}
	data, ok := raw.(map[string]any)
	if !ok {
		return "", nil, nil, fmt.Errorf("提取结果不是 JSON 对象")
	}
	summary := textutil.CleanString(data["summary"])
	var topics []string
	if rawTopics, ok := data["topics"].([]any); ok {
		for _, t := range rawTopics {
			if v := textutil.CleanString(t); v != "" {
				topics = append(topics, v)
			}
		}
	}
	if len(topics) > 20 {
		topics = topics[:20]
	}

	var candidates []Candidate
	if rawCandidates, ok := data["candidates"].([]any); ok {
		for _, item := range rawCandidates {
			obj, ok := item.(map[string]any)
			if !ok {
				continue
			}
			nodeType := strings.ToLower(textutil.CleanString(obj["type"]))
			title := textutil.CleanString(obj["title"])
			content := textutil.CleanString(obj["content"])
			if _, valid := graph.NodeTypes[nodeType]; !valid || title == "" || content == "" {
				continue
			}
			importance := 0.5
			if f, ok := obj["importance"].(float64); ok {
				importance = f
			}
			candidates = append(candidates, Candidate{
				Index: len(candidates), Type: nodeType, Title: title,
				Content: content, Importance: graph.Clamp01(importance),
			})
		}
	}
	return summary, topics, candidates, nil
}

func similarNodes(db *sql.DB, text string) ([]SimilarNode, error) {
	rows, err := db.Query(
		"SELECT id, type, title, content, importance FROM node WHERE status='active' AND type!='day'")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byID := make(map[int64]SimilarNode)
	var docs []retrieval.Doc
	for rows.Next() {
		var n SimilarNode
		if err := rows.Scan(&n.ID, &n.Type, &n.Title, &n.Content, &n.Importance); err != nil {
			return nil, err
		}
		byID[n.ID] = n
		docs = append(docs, retrieval.Doc{
			ID:         n.ID,
			Title:      n.Title,
			Content:    n.Content,
			Importance: n.Importance,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	ranked := retrieval.Rank(text, docs, similarLimit)
	out := make([]SimilarNode, 0, len(ranked))
	for _, d := range ranked {
		out = append(out, byID[d.ID])
	}
	return out, nil
}

func decide(client *llm.Client, dateStr string, candidates []Candidate, similar map[int][]SimilarNode) (map[int]Decision, error) {
	candidatePayload := make([]map[string]any, 0, len(candidates))
	for _, c := range candidates {
		candidatePayload = append(candidatePayload, map[string]any{
			"candidate_index": c.Index, "type": c.Type, "title": c.Title,
			"content": c.Content, "importance": c.Importance,
		})
	}
	similarPayload := map[string][]SimilarNode{}
	for index, nodes := range similar {
		similarPayload[fmt.Sprint(index)] = nodes
	}
	body, _ := json.MarshalIndent(map[string]any{
		"date": dateStr, "candidates": candidatePayload, "similar_nodes": similarPayload,
	}, "", "  ")
	raw, err := client.CompleteJSON(decisionSystem, string(body), 0, nil)
	if err != nil {
		return nil, err
	}
	data, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("决策结果不是 JSON 对象")
	}
	items, ok := data["decisions"].([]any)
	if !ok {
		return nil, fmt.Errorf("决策结果缺少 decisions 数组")
	}
	out := map[int]Decision{}
	for _, item := range items {
		obj, ok := item.(map[string]any)
		if !ok {
			continue
		}
		idx, ok := toInt(obj["candidate_index"])
		if !ok {
			continue
		}
		action := strings.ToLower(textutil.CleanString(obj["action"]))
		if action == "" {
			action = "ignore"
		}
		if _, valid := graph.Actions[action]; !valid {
			action = "ignore"
		}
		var target int64
		if obj["target_node_id"] != nil {
			if id, ok := toInt(obj["target_node_id"]); ok {
				target = id
			}
		}
		relation := strings.ToLower(textutil.CleanString(obj["relation"]))
		if relation == "" {
			relation = "related"
		}
		if _, valid := graph.Relations[relation]; !valid {
			relation = "related"
		}
		decision := Decision{
			Action: action, TargetID: target, Relation: relation,
			MergedContent: textutil.CleanString(obj["merged_content"]),
		}
		if obj["importance"] != nil {
			if f, ok := obj["importance"].(float64); ok {
				v := graph.Clamp01(f)
				decision.Importance = &v
			}
		}
		out[int(idx)] = decision
	}
	return out, nil
}

// Consolidate 处理某天未整合的片段，重复运行不会产生重复节点。
func Consolidate(db *sql.DB, client *llm.Client, dateStr string, segmentIDs []int64, today time.Time) (graph.ConsolidationReport, error) {
	if today.IsZero() {
		parsed, err := time.Parse("2006-01-02", dateStr)
		if err != nil {
			return graph.ConsolidationReport{}, err
		}
		today = parsed
	}
	segments, err := loadSegments(db, dateStr, segmentIDs)
	if err != nil {
		return graph.ConsolidationReport{}, err
	}
	if len(segments) == 0 {
		return graph.ConsolidationReport{Date: dateStr, Mode: "legacy"}, nil
	}
	ids := make([]int64, 0, len(segments))
	for _, s := range segments {
		ids = append(ids, s.id)
	}
	summary, topics, candidates, err := extract(client, segments)
	if err != nil {
		return graph.ConsolidationReport{}, err
	}
	decisions := map[int]Decision{}
	if len(candidates) > 0 {
		similar := map[int][]SimilarNode{}
		for _, c := range candidates {
			nodes, err := similarNodes(db, c.Title+" "+c.Content)
			if err != nil {
				return graph.ConsolidationReport{}, err
			}
			similar[c.Index] = nodes
		}
		decisions, err = decide(client, dateStr, candidates, similar)
		if err != nil {
			return graph.ConsolidationReport{}, err
		}
	}
	parts := make([]graph.MemoryPart, 0, len(candidates))
	for _, c := range candidates {
		parts = append(parts, graph.MemoryPart{
			Index: c.Index, Type: c.Type, Title: c.Title,
			Summary: textutil.SummarizeText(c.Content, graph.MaxSummaryChars),
			Content: c.Content, Importance: c.Importance, SegmentIDs: ids,
		})
	}
	updates := make([]graph.MemoryUpdate, 0, len(decisions))
	for index, d := range decisions {
		updates = append(updates, graph.MemoryUpdate{
			PartIndex: index, Action: d.Action, TargetNodeID: d.TargetID,
			Relation: d.Relation, Content: d.MergedContent, Importance: d.Importance,
		})
	}
	return graph.ApplyUpdates(db, graph.ApplyOptions{
		DateStr: dateStr, Parts: parts, Updates: updates,
		AllSegmentIDs: ids, Summary: summary, Topics: topics,
		Today: today, Mode: "legacy",
	})
}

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
	case string:
		var n int64
		if _, err := fmt.Sscan(x, &n); err == nil {
			return n, true
		}
	}
	return 0, false
}

var _ = config.AgentMaxTokens