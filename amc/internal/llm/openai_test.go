package llm

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"amc/internal/config"
)

func openAIClient(url string) *Client {
	return New(config.LLMConfig{
		APIKey: "sk-test", BaseURL: url + "/compatible-mode/v1",
		Model: "dsv4.1flash1017", Style: "openai", MaxTokens: 128,
	})
}

func TestOpenAIComplete(t *testing.T) {
	var gotPath, gotAuth string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"可用"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":2}}`))
	}))
	defer srv.Close()

	c := openAIClient(srv.URL)
	text, err := c.Complete("system", "只回答两个字", 32, nil)
	if err != nil {
		t.Fatal(err)
	}
	if text != "可用" {
		t.Fatalf("text=%q", text)
	}
	if gotPath != "/compatible-mode/v1/chat/completions" {
		t.Fatalf("path=%q", gotPath)
	}
	if gotAuth != "Bearer sk-test" {
		t.Fatalf("auth=%q", gotAuth)
	}
	if gotBody["model"] != "dsv4.1flash1017" {
		t.Fatalf("model=%v", gotBody["model"])
	}
	msgs, _ := gotBody["messages"].([]any)
	if len(msgs) != 2 {
		t.Fatalf("messages=%v", gotBody["messages"])
	}
}

func TestOpenAIToolsRoundTrip(t *testing.T) {
	var reqBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&reqBody)
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"","tool_calls":[{"id":"call_1","type":"function","function":{"name":"read_node_details","arguments":"{\"node_ids\":[2]}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":9,"completion_tokens":4}}`))
	}))
	defer srv.Close()

	c := openAIClient(srv.URL)
	tools := []Tool{{Name: "read_node_details", Description: "读详情", InputSchema: map[string]any{"type": "object"}}}
	resp, err := c.CallTools("system", []ToolMessage{{Role: "user", Content: "hi"}}, tools, 128)
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.ToolUses) != 1 || resp.ToolUses[0].Name != "read_node_details" {
		t.Fatalf("tool uses=%+v", resp.ToolUses)
	}
	if string(resp.ToolUses[0].Input) != `{"node_ids":[2]}` {
		t.Fatalf("input=%s", resp.ToolUses[0].Input)
	}
	if resp.StopReason != "tool_use" {
		t.Fatalf("stop=%q", resp.StopReason)
	}
	toolsReq, _ := reqBody["tools"].([]any)
	if len(toolsReq) != 1 {
		t.Fatalf("tools=%v", reqBody["tools"])
	}
	first, _ := toolsReq[0].(map[string]any)
	if first["type"] != "function" {
		t.Fatalf("tool type=%v", first["type"])
	}
}

func TestToOpenAIMessagesConversion(t *testing.T) {
	msgs := []ToolMessage{
		{Role: "assistant", Content: []any{
			map[string]any{"type": "text", "text": "先查节点"},
			map[string]any{"type": "tool_use", "id": "t1", "name": "read_node_details", "input": map[string]any{"node_ids": []int{3}}},
		}},
		{Role: "user", Content: []any{
			map[string]any{"type": "tool_result", "tool_use_id": "t1", "content": `{"3":{"title":"x"}}`},
			map[string]any{"type": "text", "text": "继续"},
		}},
	}
	out := toOpenAIMessages("sys", msgs)
	if len(out) != 4 {
		t.Fatalf("messages=%+v", out)
	}
	a := out[1]
	if a.Role != "assistant" || len(a.ToolCalls) != 1 || a.ToolCalls[0].Function.Arguments != `{"node_ids":[3]}` {
		t.Fatalf("assistant=%+v", a)
	}
	if out[2].Role != "tool" || out[2].ToolCallID != "t1" {
		t.Fatalf("tool msg=%+v", out[2])
	}
	if out[3].Role != "user" || out[3].Content != "继续" {
		t.Fatalf("user msg=%+v", out[3])
	}
}

func TestOpenAISSEFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"答\"}}]}\n\n"))
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"案\"},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":2,\"completion_tokens\":2}}\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer srv.Close()
	c := openAIClient(srv.URL)
	text, err := c.Complete("s", "q", 16, nil)
	if err != nil {
		t.Fatal(err)
	}
	if text != "答案" {
		t.Fatalf("text=%q", text)
	}
}

func TestOpenAIThinkingFlag(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}]}`))
	}))
	defer srv.Close()
	c := openAIClient(srv.URL)
	c.Config.DisableThinking = true
	if _, err := c.Complete("s", "u", 16, nil); err != nil {
		t.Fatal(err)
	}
	if v, ok := body["enable_thinking"].(bool); !ok || v {
		t.Fatalf("enable_thinking=%v", body["enable_thinking"])
	}
}
