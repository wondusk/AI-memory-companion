package agent

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"amc/internal/config"
	"amc/internal/graph"
	"amc/internal/llm"
	"amc/internal/logging"
	"amc/internal/privacy"
	"amc/internal/retrieval"
	"amc/internal/textutil"
)

const (
	NodeIndexLimit      = 200
	MaxDetailRequests   = 8
	MaxDetailContent    = 4000
	MaxEdges            = 10
	MaxDetailRounds     = 2
	MaxPartCandidates   = 5
	MaxCandidateContent = 600
)

const managerFirstSystem = `你是记忆库管理 agent。你负责维护长期记忆图，不负责
压缩原始文本。输入包含本次 digest 的 parts，以及已有记忆节点的简略索引
node_index。node_index 只有 id/type/title/summary/importance/updated_at，
没有完整 content；不要假装看过完整内容。

输入还包含 part_candidates：每个 part 按相关度召回的已有节点，带 content 摘录。
判断 merge / supersede / link 时优先在 part_candidates 里找 target_node_id；
它们的 node_id 同样可以用于 detail_requests。

请为每个 part 决定如何更新记忆图。只输出 JSON，不要解释或 Markdown。

JSON 格式：
{
  "decisions": [
    {
      "part_index": 0,
      "action": "create | merge | link | ignore | supersede",
      "target_node_id": null,
      "relation": "related | part_of | causes | same_as",
      "title": null,
      "summary": null,
      "content": null,
      "importance": 0.5,
      "note": ""
    }
  ],
  "detail_requests": [
    {"node_id": 12, "for_part_index": 0, "reason": "需要确认具体条件"}
  ]
}

动作含义：
- create：新建节点；如果与某个旧节点相关，填 target_node_id 和 relation。
- merge：与 target_node_id 是同一事实，合并细节；content 给合并后的完整内容，
  summary 给新的简略摘要。
- link：相关但不是同一件事，只建立“当天/文档”到 target_node_id 的边。
- supersede：与 target_node_id 矛盾（时间、数字、条件变了），新建节点并把旧节点标为已更新。
- ignore：闲聊、重复或无信息量。

规则：
- 只在简略信息不足时请求详情；最多 8 个，且 node_id 必须来自 node_index 或 part_candidates。
- 有 detail_requests 的 part 可以先给临时 decision，最终轮会再确认。
- 每个 part 最终都要有一条 decision；不要输出 day 摘要。
- 保留 [人物1]、[手机1] 等脱敏占位符；不要编造节点里没有的事实。
` + privacy.PlaceholderRule

const managerFinalSystem = `你是记忆库管理 agent 的最终决策轮。输入包含 parts、
node_index、part_candidates、node_details（完整 content 和边）以及上一轮的临时 decisions。
node_details 是权威信息。只输出 JSON decisions，不要再返回 detail_requests。

JSON 格式与第一轮相同：{"decisions":[...]}。每个 part 必须有一条 decision。
动作语义：create 新建；merge 合并到 target 并给出 content/summary；
link 只建边；supersede 标旧建新；ignore 丢弃。保留脱敏占位符，不要编造。
` + privacy.PlaceholderRule

// NodeBrief 是管理 agent 初始看到的简略节点。
type NodeBrief struct {
	ID         int64   `json:"id"`
	Type       string  `json:"type"`
	Title      string  `json:"title"`
	Summary    string  `json:"summary"`
	Importance float64 `json:"importance"`
	UpdatedAt  string  `json:"updated_at"`
}

// EdgeView 是节点的一条边。
type EdgeView struct {
	Direction  string  `json:"direction"`
	OtherID    int64   `json:"other_id"`
	OtherTitle string  `json:"other_title"`
	OtherType  string  `json:"other_type"`
	Relation   string  `json:"relation"`
	Weight     float64 `json:"weight"`
}

// InvalidateBriefCache 在节点写入后清空简略索引缓存。
func InvalidateBriefCache() {
	briefCache.mu.Lock()
	briefCache.briefs = nil
	briefCache.contents = nil
	briefCache.at = time.Time{}
	briefCache.mu.Unlock()
}

// NodeDetail 是完整节点详情。
type NodeDetail struct {
	ID         int64      `json:"id"`
	Type       string     `json:"type"`
	Title      string     `json:"title"`
	Summary    string     `json:"summary"`
	Content    string     `json:"content"`
	Importance float64    `json:"importance"`
	UpdatedAt  string     `json:"updated_at"`
	Edges      []EdgeView `json:"edges"`
}

// ManagerResult 管理 agent 的最终结果。
type ManagerResult struct {
	Updates          []graph.MemoryUpdate
	DetailRounds     int
	RequestedNodeIDs []int64
	Warnings         []string
}

// briefCache 缓存活跃节点简略索引，减少列表页与对话的重复全表扫描。
var briefCache struct {
	mu       sync.Mutex
	at       time.Time
	briefs   []NodeBrief
	contents map[int64]string
}

func loadActiveBriefs(db *sql.DB) ([]NodeBrief, error) {
	briefs, _, err := loadActiveBriefsWithContent(db)
	return briefs, err
}

// loadActiveBriefsWithContent 同时返回节点正文，供候选召回做含正文的排序与摘录。
func loadActiveBriefsWithContent(db *sql.DB) ([]NodeBrief, map[int64]string, error) {
	briefCache.mu.Lock()
	defer briefCache.mu.Unlock()
	if briefCache.briefs != nil && time.Since(briefCache.at) < 60*time.Second {
		return append([]NodeBrief(nil), briefCache.briefs...), copyContents(briefCache.contents), nil
	}
	rows, err := db.Query(
		"SELECT id, type, title, summary, content, importance, updated_at " +
			"FROM node WHERE status='active' AND type!='day'")
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	briefs := make([]NodeBrief, 0)
	contents := make(map[int64]string)
	for rows.Next() {
		var id int64
		var nodeType, title, summary, content, updatedAt string
		var importance float64
		if err := rows.Scan(&id, &nodeType, &title, &summary, &content, &importance, &updatedAt); err != nil {
			return nil, nil, err
		}
		if strings.TrimSpace(summary) == "" {
			summary = textutil.SummarizeText(content, 160)
		}
		briefs = append(briefs, NodeBrief{
			ID: id, Type: nodeType, Title: title, Summary: summary,
			Importance: importance, UpdatedAt: updatedAt,
		})
		contents[id] = content
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	briefCache.briefs = briefs
	briefCache.contents = contents
	briefCache.at = time.Now()
	return append([]NodeBrief(nil), briefs...), copyContents(contents), nil
}

func copyContents(src map[int64]string) map[int64]string {
	out := make(map[int64]string, len(src))
	for id, content := range src {
		out[id] = content
	}
	return out
}

// PartCandidate 是某个 part 按相关度召回的已有节点，带正文摘录。
type PartCandidate struct {
	PartIndex  int     `json:"part_index"`
	NodeID     int64   `json:"node_id"`
	Type       string  `json:"type"`
	Title      string  `json:"title"`
	Summary    string  `json:"summary"`
	Content    string  `json:"content"`
	Importance float64 `json:"importance"`
	UpdatedAt  string  `json:"updated_at"`
}

// BuildPartCandidates 为每个 part 召回最相关的已有节点并附正文摘录，
// 让管理 agent 判断 merge / supersede 时不必只凭标题猜。
func BuildPartCandidates(db *sql.DB, parts []graph.MemoryPart) ([]PartCandidate, error) {
	if len(parts) == 0 {
		return nil, nil
	}
	briefs, contents, err := loadActiveBriefsWithContent(db)
	if err != nil {
		return nil, err
	}
	if len(briefs) == 0 {
		return nil, nil
	}
	byID := make(map[int64]NodeBrief, len(briefs))
	docs := make([]retrieval.Doc, 0, len(briefs))
	for _, b := range briefs {
		byID[b.ID] = b
		docs = append(docs, retrieval.Doc{
			ID:         b.ID,
			Title:      b.Title,
			Summary:    b.Summary,
			Content:    contents[b.ID],
			Importance: b.Importance,
			UpdatedAt:  b.UpdatedAt,
		})
	}
	out := make([]PartCandidate, 0, len(parts)*MaxPartCandidates)
	for _, p := range parts {
		query := strings.TrimSpace(p.Title + " " + p.Summary)
		if query == "" {
			query = strings.TrimSpace(p.Content)
		}
		if query == "" {
			continue
		}
		for _, d := range retrieval.Rank(query, docs, MaxPartCandidates) {
			b := byID[d.ID]
			out = append(out, PartCandidate{
				PartIndex:  p.Index,
				NodeID:     d.ID,
				Type:       b.Type,
				Title:      b.Title,
				Summary:    b.Summary,
				Content:    textutil.Truncate(d.Content, MaxCandidateContent, "…"),
				Importance: b.Importance,
				UpdatedAt:  b.UpdatedAt,
			})
		}
	}
	return out, nil
}

// BuildNodeIndex 只返回 active、非 day 节点的简略信息。
func BuildNodeIndex(db *sql.DB, parts []graph.MemoryPart, limit int, queryText string) ([]NodeBrief, error) {
	if limit <= 0 {
		return nil, nil
	}
	briefs, err := loadActiveBriefs(db)
	if err != nil {
		return nil, err
	}
	if len(briefs) <= limit {
		sort.Slice(briefs, func(i, j int) bool { return briefs[i].ID < briefs[j].ID })
		return briefs, nil
	}

	query := queryText
	if query == "" {
		var pieces []string
		for _, p := range parts {
			pieces = append(pieces, p.Title+" "+p.Summary)
		}
		query = strings.Join(pieces, " ")
	}
	byID := make(map[int64]NodeBrief, len(briefs))
	docs := make([]retrieval.Doc, 0, len(briefs))
	for _, b := range briefs {
		byID[b.ID] = b
		docs = append(docs, retrieval.Doc{
			ID:         b.ID,
			Title:      b.Title,
			Summary:    b.Summary,
			Importance: b.Importance,
			UpdatedAt:  b.UpdatedAt,
		})
	}
	ranked := retrieval.Rank(query, docs, limit)
	out := make([]NodeBrief, 0, len(ranked))
	for _, d := range ranked {
		out = append(out, byID[d.ID])
	}
	return out, nil
}

// LoadNodeDetails 读取被请求节点的完整 content 和有限条边。
func LoadNodeDetails(db *sql.DB, nodeIDs []int64, allowed map[int64]struct{}) (map[int64]NodeDetail, error) {
	details := map[int64]NodeDetail{}
	for i, id := range nodeIDs {
		if i >= MaxDetailRequests {
			break
		}
		if allowed != nil {
			if _, ok := allowed[id]; !ok {
				continue
			}
		}
		var nodeType, title, summary, content, updatedAt string
		var importance float64
		err := db.QueryRow(
			"SELECT type, title, summary, content, importance, updated_at FROM node WHERE id=?",
			id).Scan(&nodeType, &title, &summary, &content, &importance, &updatedAt)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return nil, err
		}
		edges, err := loadEdges(db, id)
		if err != nil {
			return nil, err
		}
		details[id] = NodeDetail{
			ID: id, Type: nodeType, Title: title, Summary: summary,
			Content:    textutil.Truncate(content, MaxDetailContent, "…"),
			Importance: importance, UpdatedAt: updatedAt, Edges: edges,
		}
	}
	return details, nil
}

func loadEdges(db *sql.DB, nodeID int64) ([]EdgeView, error) {
	rows, err := db.Query(`
		SELECT e.src, e.dst, e.relation, e.weight,
		       n.id AS other_id, n.title AS other_title, n.type AS other_type
		FROM edge e
		JOIN node n ON n.id = CASE WHEN e.src = ? THEN e.dst ELSE e.src END
		WHERE e.src = ? OR e.dst = ?
		LIMIT ?`, nodeID, nodeID, nodeID, MaxEdges)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EdgeView
	for rows.Next() {
		var src, dst, otherID int64
		var relation, otherTitle, otherType string
		var weight float64
		if err := rows.Scan(&src, &dst, &relation, &weight, &otherID, &otherTitle, &otherType); err != nil {
			return nil, err
		}
		direction := "in"
		if src == nodeID {
			direction = "out"
		}
		out = append(out, EdgeView{
			Direction: direction, OtherID: otherID, OtherTitle: otherTitle,
			OtherType: otherType, Relation: relation, Weight: weight,
		})
	}
	return out, rows.Err()
}

func partPayload(part graph.MemoryPart) map[string]any {
	return map[string]any{
		"part_index":         part.Index,
		"type":               part.Type,
		"title":              part.Title,
		"summary":            part.Summary,
		"content":            part.Content,
		"importance":         part.Importance,
		"source_segment_ids": part.SegmentIDs,
	}
}

func decisionPayload(update graph.MemoryUpdate) map[string]any {
	var target any
	if update.TargetNodeID != 0 {
		target = update.TargetNodeID
	}
	var importance any
	if update.Importance != nil {
		importance = *update.Importance
	}
	return map[string]any{
		"part_index":     update.PartIndex,
		"action":         update.Action,
		"target_node_id": target,
		"relation":       update.Relation,
		"title":          nullableString(update.Title),
		"summary":        nullableString(update.Summary),
		"content":        nullableString(update.Content),
		"importance":     importance,
		"note":           update.Note,
	}
}

func nullableString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func parseDecisions(data map[string]any, partCount int, allowedTargets map[int64]struct{}, warnings *[]string) map[int]graph.MemoryUpdate {
	out := map[int]graph.MemoryUpdate{}
	raw, ok := data["decisions"].([]any)
	if !ok {
		*warnings = append(*warnings, "记忆管理结果缺少 decisions 数组")
		return out
	}
	for _, item := range raw {
		obj, ok := item.(map[string]any)
		if !ok {
			continue
		}
		partIndex64, ok := asInt(firstNonNil(obj["part_index"], obj["candidate_index"]))
		if !ok {
			continue
		}
		partIndex := int(partIndex64)
		if partIndex < 0 || partIndex >= partCount {
			continue
		}
		action := strings.ToLower(CleanText(obj["action"]))
		if action == "" {
			action = "ignore"
		}
		if _, valid := graph.Actions[action]; !valid {
			action = "ignore"
		}
		var targetID int64
		if obj["target_node_id"] != nil {
			if id, ok := asInt(obj["target_node_id"]); ok {
				targetID = id
			}
		}
		if targetID != 0 {
			if _, ok := allowedTargets[targetID]; !ok {
				*warnings = append(*warnings, fmt.Sprintf(
					"part %d 的 target_node_id %d 不在索引中，已忽略", partIndex, targetID))
				targetID = 0
			}
		}
		relation := strings.ToLower(CleanText(obj["relation"]))
		if relation == "" {
			relation = "related"
		}
		if _, valid := graph.Relations[relation]; !valid {
			relation = "related"
		}
		update := graph.MemoryUpdate{
			PartIndex:    partIndex,
			Action:       action,
			TargetNodeID: targetID,
			Relation:     relation,
			Title:        textutil.Truncate(CleanText(obj["title"]), graph.MaxTitleChars, "…"),
			Summary:      textutil.Truncate(CleanText(obj["summary"]), MaxPartSummary, "…"),
			Content:      textutil.Truncate(CleanText(obj["content"]), MaxPartContent, "…"),
			Note:         CleanText(obj["note"]),
		}
		if obj["importance"] != nil {
			if f, ok := asFloat(obj["importance"]); ok {
				v := graph.Clamp01(f)
				update.Importance = &v
			}
		}
		out[partIndex] = update
	}
	return out
}

func firstNonNil(values ...any) any {
	for _, v := range values {
		if v != nil {
			return v
		}
	}
	return nil
}

func parseDetailRequests(data map[string]any, allowed map[int64]struct{}, warnings *[]string) []int64 {
	raw, ok := data["detail_requests"].([]any)
	if !ok {
		return nil
	}
	var requested []int64
	for _, item := range raw {
		var value any = item
		if obj, ok := item.(map[string]any); ok {
			value = obj["node_id"]
		}
		id, ok := asInt(value)
		if !ok {
			continue
		}
		if _, valid := allowed[id]; !valid {
			*warnings = append(*warnings, fmt.Sprintf("详情请求 %d 不在索引中，已忽略", id))
			continue
		}
		dup := false
		for _, existing := range requested {
			if existing == id {
				dup = true
				break
			}
		}
		if !dup {
			requested = append(requested, id)
		}
	}
	if len(requested) > MaxDetailRequests {
		*warnings = append(*warnings, fmt.Sprintf("详情请求超过 %d 个，已截断", MaxDetailRequests))
		requested = requested[:MaxDetailRequests]
	}
	return requested
}

// PlanUpdates 两阶段管理：简略索引 -> 按需详情 -> 最终 decisions。
func PlanUpdates(db *sql.DB, client *llm.Client, parts []graph.MemoryPart, context map[string]any, maxDetailRounds int) (ManagerResult, error) {
	if len(parts) == 0 {
		return ManagerResult{}, nil
	}
	if nativeToolsEnabled() {
		result, toolErr := planUpdatesWithTools(db, client, parts, context, maxDetailRounds)
		if toolErr == nil {
			return result, nil
		}
		if !errors.Is(toolErr, llm.ErrToolsUnsupported) && !errors.Is(toolErr, errToolProtocol) {
			return ManagerResult{}, toolErr
		}
		// 网关不支持 tools 或模型没按协议调用：回退到 JSON 两步路径。
		logging.Warn("原生 tools 不可用，回退 JSON 路径：%v", toolErr)
	}
	index, err := BuildNodeIndex(db, parts, NodeIndexLimit, "")
	if err != nil {
		return ManagerResult{}, err
	}
	candidates, err := BuildPartCandidates(db, parts)
	if err != nil {
		return ManagerResult{}, err
	}
	indexIDs := map[int64]struct{}{}
	for _, b := range index {
		indexIDs[b.ID] = struct{}{}
	}
	for _, c := range candidates {
		indexIDs[c.NodeID] = struct{}{}
	}
	var warnings []string
	basePayload := map[string]any{
		"context":         context,
		"parts":           mapParts(parts),
		"node_index":      index,
		"part_candidates": candidates,
	}

	firstPayload := cloneMap(basePayload)
	firstPayload["detail_round"] = 0
	firstPayload["max_detail_rounds"] = maxDetailRounds
	body, _ := json.MarshalIndent(firstPayload, "", "  ")
	raw, err := client.CompleteJSON(managerFirstSystem, string(body), config.AgentMaxTokens, DisableThinking)
	if err != nil {
		return ManagerResult{}, err
	}
	data, ok := raw.(map[string]any)
	if !ok {
		return ManagerResult{}, fmt.Errorf("记忆管理结果不是 JSON 对象")
	}
	decisions := parseDecisions(data, len(parts), indexIDs, &warnings)
	requested := parseDetailRequests(data, indexIDs, &warnings)

	maxRounds := maxDetailRounds
	if maxRounds < 0 {
		maxRounds = 0
	}
	if maxRounds > MaxDetailRounds {
		maxRounds = MaxDetailRounds
	}
	details := map[int64]NodeDetail{}
	rounds := 0
	for len(requested) > 0 && rounds < maxRounds {
		var newIDs []int64
		for _, id := range requested {
			if _, seen := details[id]; !seen {
				newIDs = append(newIDs, id)
			}
		}
		if len(newIDs) == 0 {
			break
		}
		loaded, err := LoadNodeDetails(db, newIDs, indexIDs)
		if err != nil {
			return ManagerResult{}, err
		}
		for id, d := range loaded {
			details[id] = d
		}
		rounds++

		finalPayload := cloneMap(basePayload)
		finalPayload["node_details"] = details
		prev := make([]map[string]any, 0, len(decisions))
		for _, u := range decisions {
			prev = append(prev, decisionPayload(u))
		}
		finalPayload["previous_decisions"] = prev
		finalPayload["detail_round"] = rounds
		finalPayload["max_detail_rounds"] = maxDetailRounds
		finalPayload["final"] = true
		body, _ := json.MarshalIndent(finalPayload, "", "  ")
		raw, err = client.CompleteJSON(managerFinalSystem, string(body), config.AgentMaxTokens, DisableThinking)
		if err != nil {
			return ManagerResult{}, err
		}
		finalData, ok := raw.(map[string]any)
		if !ok {
			return ManagerResult{}, fmt.Errorf("记忆管理最终结果不是 JSON 对象")
		}
		allowedTargets := map[int64]struct{}{}
		for id := range indexIDs {
			allowedTargets[id] = struct{}{}
		}
		for id := range details {
			allowedTargets[id] = struct{}{}
		}
		finalDecisions := parseDecisions(finalData, len(parts), allowedTargets, &warnings)
		if len(finalDecisions) > 0 {
			for k, v := range finalDecisions {
				decisions[k] = v
			}
		} else if len(decisions) > 0 {
			warnings = append(warnings, "最终轮没有 decisions，沿用上一轮决定")
		}
		requested = parseDetailRequests(finalData, indexIDs, &warnings)
		if len(requested) > 0 && rounds >= maxRounds {
			warnings = append(warnings, "已达到详情轮数上限，忽略剩余 detail_requests")
			requested = nil
		}
	}

	return finalizeManagerResult(parts, decisions, details, rounds, warnings)
}

// finalizeManagerResult 补齐缺失 decision 并汇总详情轮次。
func finalizeManagerResult(parts []graph.MemoryPart, decisions map[int]graph.MemoryUpdate, details map[int64]NodeDetail, rounds int, warnings []string) (ManagerResult, error) {
	if len(decisions) == 0 {
		return ManagerResult{}, fmt.Errorf("记忆管理 agent 没有返回有效 decisions")
	}
	finalUpdates := make([]graph.MemoryUpdate, 0, len(parts))
	for _, part := range parts {
		update, ok := decisions[part.Index]
		if !ok {
			warnings = append(warnings, fmt.Sprintf("part %d 没有 decision，已按 ignore 处理", part.Index))
			update = graph.MemoryUpdate{PartIndex: part.Index, Action: "ignore"}
		}
		finalUpdates = append(finalUpdates, update)
	}
	requestedIDs := make([]int64, 0, len(details))
	for id := range details {
		requestedIDs = append(requestedIDs, id)
	}
	sort.Slice(requestedIDs, func(i, j int) bool { return requestedIDs[i] < requestedIDs[j] })
	return ManagerResult{
		Updates:          finalUpdates,
		DetailRounds:     rounds,
		RequestedNodeIDs: requestedIDs,
		Warnings:         warnings,
	}, nil
}

func mapParts(parts []graph.MemoryPart) []map[string]any {
	out := make([]map[string]any, 0, len(parts))
	for _, p := range parts {
		out = append(out, partPayload(p))
	}
	return out
}

func cloneMap(src map[string]any) map[string]any {
	out := make(map[string]any, len(src)+4)
	for k, v := range src {
		out[k] = v
	}
	return out
}
