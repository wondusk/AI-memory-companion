package llm

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"amc/internal/config"
)

func testClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return New(config.LLMConfig{
		APIKey: "test", BaseURL: srv.URL, Model: "test",
		MaxTokens: 4096, Timeout: 5 * time.Second,
	})
}

func TestCallToolsParsesToolUse(t *testing.T) {
	var gotTools bool
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		_, gotTools = req["tools"]
		_ = json.NewEncoder(w).Encode(map[string]any{
			"stop_reason": "tool_use",
			"content": []map[string]any{
				{"type": "text", "text": "先查一下记忆"},
				{"type": "tool_use", "id": "tu_1", "name": "read_node_details", "input": map[string]any{"node_ids": []int{3}}},
			},
		})
	})
	tools := []Tool{{
		Name: "read_node_details", Description: "读取节点",
		InputSchema: map[string]any{"type": "object"},
	}}
	resp, err := client.CallTools("system", []ToolMessage{{Role: "user", Content: "hi"}}, tools, 1024)
	if err != nil {
		t.Fatalf("CallTools: %v", err)
	}
	if !gotTools {
		t.Fatalf("请求里应带 tools")
	}
	if resp.Text != "先查一下记忆" || resp.StopReason != "tool_use" {
		t.Fatalf("resp = %+v", resp)
	}
	if len(resp.ToolUses) != 1 || resp.ToolUses[0].Name != "read_node_details" || resp.ToolUses[0].ID != "tu_1" {
		t.Fatalf("tool uses = %+v", resp.ToolUses)
	}
	if string(resp.ToolUses[0].Input) != `{"node_ids":[3]}` {
		t.Fatalf("input = %s", resp.ToolUses[0].Input)
	}
}

func TestCallToolsMarks400Unsupported(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"tools not supported"}}`))
	})
	_, err := client.CallTools("s", []ToolMessage{{Role: "user", Content: "hi"}},
		[]Tool{{Name: "x", InputSchema: map[string]any{"type": "object"}}}, 512)
	if !errors.Is(err, ErrToolsUnsupported) {
		t.Fatalf("err = %v, want ErrToolsUnsupported", err)
	}
}

func TestCallToolsTextOnly(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"stop_reason": "end_turn",
			"content":     []map[string]any{{"type": "text", "text": "直接回答"}},
		})
	})
	resp, err := client.CallTools("s", []ToolMessage{{Role: "user", Content: "hi"}},
		[]Tool{{Name: "x", InputSchema: map[string]any{"type": "object"}}}, 512)
	if err != nil {
		t.Fatalf("CallTools: %v", err)
	}
	if resp.Text != "直接回答" || len(resp.ToolUses) != 0 {
		t.Fatalf("resp = %+v", resp)
	}
}