package agent

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"amc/internal/config"
	"amc/internal/graph"
	"amc/internal/llm"
	"amc/internal/logging"
	"amc/internal/privacy"
)

// errToolProtocol 表示模型没有按 tools 协议提交决策，需要回退 JSON 路径。
var errToolProtocol = errors.New("模型未按 tools 协议返回决策")

// nativeToolsEnabled 允许用 AMC_NATIVE_TOOLS=0 强制走旧的 JSON 路径。
func nativeToolsEnabled() bool { return os.Getenv("AMC_NATIVE_TOOLS") != "0" }

const managerToolsSystem = `你是记忆库管理 agent。输入包含 context、parts 和已有节点的简略索引
node_index。node_index 只有 id/type/title/summary/importance/updated_at，
没有完整 content；不要假装看过完整内容。

输入还包含 part_candidates：每个 part 按相关度召回的已有节点，带 content 摘录。
判断 merge / supersede / link 时优先在 part_candidates 里找 target_node_id；
它们的 node_id 同样可以用于 read_node_details。

工作方式：使用工具，不要输出 JSON 文本。
1. 需要具体条件、步骤、数字或确认是否同一件事时，调用 read_node_details 读取完整内容与边。
   只有 node_index 或 part_candidates 里出现过的节点 id 才能作为 target_node_id。
2. 所有 part 都决定后，调用 submit_decisions 一次性提交最终决策。decisions 必须覆盖每个 part_index。

决策规则：
- create：新建节点；merge：合并进已有 target_node_id；link：只建立关联；
  ignore：不重要或重复；supersede：新内容取代旧节点。
- 标题简短，content 保留关键细节，保留 [人物1]、[手机1] 等脱敏占位符。
- 不要编造节点 id；没有把握的 part 用 ignore。` + privacy.PlaceholderRule

var actionEnum = []string{"create", "merge", "link", "ignore", "supersede"}

var relationEnum = []string{"related", "part_of", "causes", "same_as"}

func managerTools() []llm.Tool {
	return []llm.Tool{
		{
			Name:        "read_node_details",
			Description: "读取指定记忆节点的完整内容与边；可多轮调用。",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"node_ids": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "integer"},
						"description": "要读取的节点 id，最多 8 个",
					},
				},
				"required": []string{"node_ids"},
			},
		},
		{
			Name:        "submit_decisions",
			Description: "提交所有 part 的最终记忆决策，调用后本轮结束。",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"decisions": map[string]any{
						"type":        "array",
						"description": "每个 part 一条决策",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"part_index":     map[string]any{"type": "integer"},
								"action":         map[string]any{"type": "string", "enum": actionEnum},
								"target_node_id": map[string]any{"type": "integer"},
								"relation":       map[string]any{"type": "string", "enum": relationEnum},
								"title":          map[string]any{"type": "string"},
								"summary":        map[string]any{"type": "string"},
								"content":        map[string]any{"type": "string"},
								"importance":     map[string]any{"type": "number"},
								"note":           map[string]any{"type": "string"},
							},
							"required": []string{"part_index", "action"},
						},
					},
				},
				"required": []string{"decisions"},
			},
		},
	}
}

// planUpdatesWithTools 使用原生 tools 协议完成“索引 -> 按需详情 -> 决策”。
func planUpdatesWithTools(db *sql.DB, client *llm.Client, parts []graph.MemoryPart, context map[string]any, maxDetailRounds int) (ManagerResult, error) {
	index, err := BuildNodeIndex(db, parts, NodeIndexLimit, "")
	if err != nil {
		return ManagerResult{}, err
	}
	candidates, err := BuildPartCandidates(db, parts)
	if err != nil {
		return ManagerResult{}, err
	}
	allowed := make(map[int64]struct{}, len(index))
	for _, b := range index {
		allowed[b.ID] = struct{}{}
	}
	for _, c := range candidates {
		allowed[c.NodeID] = struct{}{}
	}
	payload := map[string]any{
		"context":           context,
		"parts":             mapParts(parts),
		"node_index":        index,
		"part_candidates":   candidates,
		"max_detail_rounds": maxDetailRounds,
	}
	body, _ := json.MarshalIndent(payload, "", "  ")
	messages := []llm.ToolMessage{{Role: "user", Content: string(body)}}

	limit := maxDetailRounds
	if limit < 0 {
		limit = 0
	}
	if limit > MaxDetailRounds {
		limit = MaxDetailRounds
	}
	details := map[int64]NodeDetail{}
	rounds := 0
	tools := managerTools()

	for step := 0; step < limit+2; step++ {
		resp, err := client.CallTools(managerToolsSystem, messages, tools, config.AgentMaxTokens)
		if err != nil {
			return ManagerResult{}, err
		}
		if len(resp.ToolUses) == 0 {
			// 少数模型会忽略工具直接回答 JSON，尽量兼容一次。
			if data, perr := llm.ParseJSON(resp.Text); perr == nil {
				if obj, ok := data.(map[string]any); ok {
					var warnings []string
					if decisions := parseDecisions(obj, len(parts), allowed, &warnings); len(decisions) > 0 {
						return finalizeManagerResult(parts, decisions, details, rounds, warnings)
					}
				}
			}
			return ManagerResult{}, fmt.Errorf("%w: 没有 tool_use", errToolProtocol)
		}

		var assistant []any
		if resp.Text != "" {
			assistant = append(assistant, map[string]any{"type": "text", "text": resp.Text})
		}
		var submit map[string]any
		var readIDs []int64
		for _, use := range resp.ToolUses {
			assistant = append(assistant, map[string]any{
				"type": "tool_use", "id": use.ID, "name": use.Name, "input": json.RawMessage(use.Input),
			})
			switch use.Name {
			case "read_node_details":
				var args struct {
					NodeIDs []int64 `json:"node_ids"`
				}
				if err := json.Unmarshal(use.Input, &args); err != nil {
					return ManagerResult{}, fmt.Errorf("%w: 参数解析失败: %v", errToolProtocol, err)
				}
				for _, id := range args.NodeIDs {
					if _, ok := allowed[id]; !ok {
						continue
					}
					if _, seen := details[id]; seen {
						continue
					}
					readIDs = append(readIDs, id)
				}
			case "submit_decisions":
				var data map[string]any
				if err := json.Unmarshal(use.Input, &data); err != nil {
					return ManagerResult{}, fmt.Errorf("%w: 决策解析失败: %v", errToolProtocol, err)
				}
				submit = data
			}
		}
		messages = append(messages, llm.ToolMessage{Role: "assistant", Content: assistant})

		if submit != nil {
			var warnings []string
			decisions := parseDecisions(submit, len(parts), allowed, &warnings)
			if len(decisions) == 0 {
				return ManagerResult{}, fmt.Errorf("%w: submit_decisions 没有有效决策", errToolProtocol)
			}
			logging.Info("记忆管理使用原生 tools：%d 个决策，详情 %d 轮", len(decisions), rounds)
			return finalizeManagerResult(parts, decisions, details, rounds, warnings)
		}

		loaded := map[int64]NodeDetail{}
		if len(readIDs) > 0 {
			loaded, err = LoadNodeDetails(db, readIDs, allowed)
			if err != nil {
				return ManagerResult{}, err
			}
			for id, detail := range loaded {
				details[id] = detail
				allowed[id] = struct{}{}
			}
			rounds++
		}
		results := make([]any, 0, len(resp.ToolUses))
		for _, use := range resp.ToolUses {
			if use.Name != "read_node_details" {
				results = append(results, map[string]any{
					"type": "tool_result", "tool_use_id": use.ID,
					"content": "未知工具，请改用 read_node_details 或 submit_decisions。", "is_error": true,
				})
				continue
			}
			if len(loaded) == 0 {
				results = append(results, map[string]any{
					"type": "tool_result", "tool_use_id": use.ID,
					"content": "没有可读取的节点；请调用 submit_decisions 提交决策。", "is_error": true,
				})
				continue
			}
			payload, _ := json.Marshal(loaded)
			results = append(results, map[string]any{
				"type": "tool_result", "tool_use_id": use.ID, "content": string(payload),
			})
		}
		if limit > 0 && rounds >= limit {
			results = append(results, map[string]any{
				"type": "text", "text": "已达到详情读取轮数上限，请立即调用 submit_decisions。",
			})
		}
		messages = append(messages, llm.ToolMessage{Role: "user", Content: results})
	}
	return ManagerResult{}, fmt.Errorf("%w: 超过工具调用轮数", errToolProtocol)
}
