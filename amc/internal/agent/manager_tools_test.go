package agent

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"amc/internal/config"
	"amc/internal/graph"
	"amc/internal/llm"
)

func toolsTestClient(t *testing.T, handler http.HandlerFunc) *llm.Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return llm.New(config.LLMConfig{
		APIKey: "test", BaseURL: srv.URL, Model: "test",
		MaxTokens: 4096, Timeout: 5 * time.Second,
	})
}

func TestPlanUpdatesUsesNativeTools(t *testing.T) {
	t.Setenv("AMC_NATIVE_TOOLS", "1")
	db := testDB(t)
	resetBriefCache()
	nodeID := insertNode(t, db, "旧摘要", "旧节点完整内容")

	step := 0
	client := toolsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tools    []map[string]any `json:"tools"`
			Messages []struct {
				Role    string `json:"role"`
				Content any    `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if len(req.Tools) != 2 {
			t.Fatalf("应携带 2 个工具，实际 %d", len(req.Tools))
		}
		step++
		switch step {
		case 1:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"stop_reason": "tool_use",
				"content": []map[string]any{{
					"type": "tool_use", "id": "tu_read", "name": "read_node_details",
					"input": map[string]any{"node_ids": []int64{nodeID}},
				}},
			})
		case 2:
			if len(req.Messages) != 3 {
				t.Fatalf("第二轮应包含 assistant/tool_result，实际 %d 条", len(req.Messages))
			}
			raw, _ := json.Marshal(req.Messages[2].Content)
			if !strings.Contains(string(raw), "旧节点完整内容") || !strings.Contains(string(raw), "tu_read") {
				t.Fatalf("tool_result 缺少详情或 id: %s", raw)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"stop_reason": "tool_use",
				"content": []map[string]any{{
					"type": "tool_use", "id": "tu_submit", "name": "submit_decisions",
					"input": map[string]any{"decisions": []map[string]any{{
						"part_index": 0, "action": "merge", "target_node_id": nodeID,
						"content": "合并后的内容", "importance": 0.7,
					}}},
				}},
			})
		default:
			t.Fatalf("不应有第三次调用")
		}
	})

	parts := []graph.MemoryPart{{Index: 0, Type: "fact", Title: "新记忆", Summary: "摘要", Content: "内容"}}
	result, err := PlanUpdates(db, client, parts, map[string]any{"date": "2026-12-01"}, 1)
	if err != nil {
		t.Fatalf("PlanUpdates: %v", err)
	}
	if len(result.Updates) != 1 {
		t.Fatalf("updates = %+v", result.Updates)
	}
	update := result.Updates[0]
	if update.Action != "merge" || update.TargetNodeID != nodeID || update.Content != "合并后的内容" {
		t.Fatalf("update = %+v", update)
	}
	if result.DetailRounds != 1 || len(result.RequestedNodeIDs) != 1 || result.RequestedNodeIDs[0] != nodeID {
		t.Fatalf("详情轮次/节点 = %+v", result)
	}
}

func TestPlanUpdatesFallsBackWhenToolsUnsupported(t *testing.T) {
	t.Setenv("AMC_NATIVE_TOOLS", "1")
	db := testDB(t)
	resetBriefCache()

	calls := 0
	client := toolsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		calls++
		if _, hasTools := req["tools"]; hasTools {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"tools not supported"}}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"content": []map[string]any{{"type": "text", "text": `{"decisions":[{"part_index":0,"action":"create","title":"新记忆","content":"内容","importance":0.5}]}`}},
		})
	})

	parts := []graph.MemoryPart{{Index: 0, Type: "fact", Title: "新记忆", Summary: "摘要", Content: "内容"}}
	result, err := PlanUpdates(db, client, parts, nil, 1)
	if err != nil {
		t.Fatalf("PlanUpdates: %v", err)
	}
	if len(result.Updates) != 1 || result.Updates[0].Action != "create" {
		t.Fatalf("updates = %+v", result.Updates)
	}
	if calls != 2 {
		t.Fatalf("应先尝试 tools（400）再回退 JSON，calls=%d", calls)
	}
}
