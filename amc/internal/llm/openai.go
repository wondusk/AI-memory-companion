package llm

// OpenAI 兼容接口（/chat/completions）：用于 DashScope compatible-mode、
// vLLM、one-api 等只提供 OpenAI 协议的网关。
// Anthropic 原生协议仍走 llm.go，二者共用重试、超时与用量统计。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

type oaFunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type oaToolCall struct {
	ID       string         `json:"id"`
	Type     string         `json:"type"`
	Function oaFunctionCall `json:"function"`
}

type oaMessage struct {
	Role       string       `json:"role"`
	Content    any          `json:"content,omitempty"`
	ToolCalls  []oaToolCall `json:"tool_calls,omitempty"`
	ToolCallID string       `json:"tool_call_id,omitempty"`
}

type oaFunction struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Parameters  any    `json:"parameters,omitempty"`
}

type oaTool struct {
	Type     string     `json:"type"`
	Function oaFunction `json:"function"`
}

type oaRequest struct {
	Model       string      `json:"model"`
	MaxTokens   int         `json:"max_tokens,omitempty"`
	Temperature float64     `json:"temperature,omitempty"`
	Messages    []oaMessage `json:"messages"`
	Tools       []oaTool    `json:"tools,omitempty"`
	Stream      bool        `json:"stream"`
	// DashScope/千问系模型用这个字段关闭思考；其它网关不认识时会忽略。
	EnableThinking *bool `json:"enable_thinking,omitempty"`
}

func (c *Client) thinkingFlag() *bool {
	if !c.Config.DisableThinking {
		return nil
	}
	off := false
	return &off
}

type oaOutMessage struct {
	Content   string       `json:"content"`
	ToolCalls []oaToolCall `json:"tool_calls"`
}

type oaChoice struct {
	Message      oaOutMessage `json:"message"`
	FinishReason string       `json:"finish_reason"`
}

type oaError struct {
	Message string `json:"message"`
	Type    string `json:"type"`
}

type oaResponse struct {
	Choices []oaChoice `json:"choices"`
	Usage   struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
	Error *oaError `json:"error"`
}

type oaStreamChunk struct {
	Choices []struct {
		Delta struct {
			Content   string `json:"content"`
			ToolCalls []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// decodeOA 解析普通 JSON 或（网关强制）SSE 流式响应。
func decodeOA(raw []byte) (*oaResponse, error) {
	trimmed := bytes.TrimSpace(raw)
	if !bytes.HasPrefix(trimmed, []byte("data:")) {
		var out oaResponse
		if err := json.Unmarshal(trimmed, &out); err != nil {
			return nil, err
		}
		return &out, nil
	}
	out := &oaResponse{}
	type callAcc struct {
		id, name string
		args     strings.Builder
		index    int
	}
	var text strings.Builder
	calls := map[int]*callAcc{}
	for _, line := range strings.Split(string(trimmed), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var chunk oaStreamChunk
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			continue
		}
		if chunk.Error != nil && chunk.Error.Message != "" {
			out.Error = &oaError{Message: chunk.Error.Message}
		}
		if chunk.Usage.PromptTokens > 0 {
			out.Usage.PromptTokens = chunk.Usage.PromptTokens
			out.Usage.CompletionTokens = chunk.Usage.CompletionTokens
		}
		for _, c := range chunk.Choices {
			if c.Delta.Content != "" {
				text.WriteString(c.Delta.Content)
			}
			for _, tc := range c.Delta.ToolCalls {
				acc := calls[tc.Index]
				if acc == nil {
					acc = &callAcc{index: tc.Index}
					calls[tc.Index] = acc
				}
				if tc.ID != "" {
					acc.id = tc.ID
				}
				if tc.Function.Name != "" {
					acc.name += tc.Function.Name
				}
				acc.args.WriteString(tc.Function.Arguments)
			}
			if c.FinishReason != "" {
				choice := oaChoice{FinishReason: c.FinishReason}
				choice.Message.Content = text.String()
				for i := 0; i < len(calls); i++ {
					if acc := calls[i]; acc != nil {
						choice.Message.ToolCalls = append(choice.Message.ToolCalls,
							oaToolCall{ID: acc.id, Type: "function", Function: oaFunctionCall{Name: acc.name, Arguments: acc.args.String()}})
					}
				}
				out.Choices = append(out.Choices, choice)
			}
		}
	}
	if len(out.Choices) == 0 {
		// 没有 finish_reason 的流：用累计内容补一条。
		if text.Len() > 0 || len(calls) > 0 {
			var msg oaOutMessage
			msg.Content = text.String()
			for i := 0; i < len(calls); i++ {
				if acc := calls[i]; acc != nil {
					msg.ToolCalls = append(msg.ToolCalls, oaToolCall{ID: acc.id, Type: "function", Function: oaFunctionCall{Name: acc.name, Arguments: acc.args.String()}})
				}
			}
			out.Choices = append(out.Choices, oaChoice{Message: msg, FinishReason: "stop"})
		}
	}
	return out, nil
}

func openAIEndpoint(base string) string {
	b := strings.TrimRight(strings.TrimSpace(base), "/")
	if strings.HasSuffix(strings.ToLower(b), "/chat/completions") {
		return b
	}
	return b + "/chat/completions"
}

func oaToolSet(tools []Tool) []oaTool {
	out := make([]oaTool, 0, len(tools))
	for _, t := range tools {
		out = append(out, oaTool{
			Type: "function",
			Function: oaFunction{
				Name: t.Name, Description: t.Description, Parameters: t.InputSchema,
			},
		})
	}
	return out
}

// toOpenAIMessages 把 Anthropic 风格的内容块转换成 OpenAI 消息序列。
// assistant 的 tool_use 变成 tool_calls；user 的 tool_result 变成独立的 tool 消息。
func toOpenAIMessages(system string, msgs []ToolMessage) []oaMessage {
	out := make([]oaMessage, 0, len(msgs)+1)
	if strings.TrimSpace(system) != "" {
		out = append(out, oaMessage{Role: "system", Content: system})
	}
	for _, m := range msgs {
		switch content := m.Content.(type) {
		case nil:
			out = append(out, oaMessage{Role: m.Role})
		case string:
			out = append(out, oaMessage{Role: m.Role, Content: content})
		case []any:
			if m.Role == "assistant" {
				var text strings.Builder
				var calls []oaToolCall
				for _, raw := range content {
					block, ok := raw.(map[string]any)
					if !ok {
						continue
					}
					switch block["type"] {
					case "text":
						if s, _ := block["text"].(string); s != "" {
							text.WriteString(s)
						}
					case "tool_use":
						id, _ := block["id"].(string)
						name, _ := block["name"].(string)
						args := "{}"
						if in := block["input"]; in != nil {
							if b, err := json.Marshal(in); err == nil {
								args = string(b)
							}
						}
						calls = append(calls, oaToolCall{
							ID: id, Type: "function",
							Function: oaFunctionCall{Name: name, Arguments: args},
						})
					}
				}
				msg := oaMessage{Role: "assistant", ToolCalls: calls}
				if text.Len() > 0 {
					msg.Content = text.String()
				}
				out = append(out, msg)
				continue
			}
			var texts []string
			for _, raw := range content {
				block, ok := raw.(map[string]any)
				if !ok {
					continue
				}
				switch block["type"] {
				case "tool_result":
					id, _ := block["tool_use_id"].(string)
					body := ""
					switch v := block["content"].(type) {
					case string:
						body = v
					default:
						if b, err := json.Marshal(v); err == nil {
							body = string(b)
						}
					}
					out = append(out, oaMessage{Role: "tool", ToolCallID: id, Content: body})
				case "text":
					if s, _ := block["text"].(string); s != "" {
						texts = append(texts, s)
					}
				}
			}
			if len(texts) > 0 {
				out = append(out, oaMessage{Role: m.Role, Content: strings.Join(texts, "\n")})
			}
		default:
			if b, err := json.Marshal(content); err == nil {
				out = append(out, oaMessage{Role: m.Role, Content: string(b)})
			}
		}
	}
	return out
}

func (c *Client) oaPost(payload []byte, endpoint string) ([]byte, int, error) {
	if err := c.checkBudget(); err != nil {
		return nil, 0, err
	}
	var lastErr error
	for attempt := 0; attempt <= c.Retries; attempt++ {
		if err := c.checkBudget(); err != nil {
			return nil, 0, err
		}
		req, err := http.NewRequest("POST", endpoint, bytes.NewReader(payload))
		if err != nil {
			return nil, 0, err
		}
		req.Header.Set("content-type", "application/json")
		req.Header.Set("authorization", "Bearer "+c.Config.APIKey)
		resp, err := c.HTTP.Do(req)
		if err != nil {
			lastErr = err
			if attempt < c.Retries {
				time.Sleep(c.Backoff * time.Duration(1<<attempt))
				continue
			}
			return nil, 0, &LLMError{Message: fmt.Sprintf("调用云端 LLM 失败（已重试 %d 次）", c.Retries), Cause: err}
		}
		raw, readErr := readResponse(resp.Body)
		resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			if attempt < c.Retries {
				time.Sleep(c.Backoff * time.Duration(1<<attempt))
				continue
			}
			return nil, 0, &LLMError{Message: "读取云端响应失败", Cause: readErr}
		}
		if resp.StatusCode == 429 || resp.StatusCode >= 500 {
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			if attempt < c.Retries {
				time.Sleep(c.Backoff * time.Duration(1<<attempt))
				continue
			}
			return raw, resp.StatusCode, &LLMError{Message: fmt.Sprintf("云端 LLM 返回 HTTP %d: %s", resp.StatusCode, snippet(raw, 500))}
		}
		return raw, resp.StatusCode, nil
	}
	return nil, 0, &LLMError{Message: "调用云端 LLM 失败", Cause: lastErr}
}

func (c *Client) completeOpenAI(system, user string, maxTokens int) (string, error) {
	req := oaRequest{
		Model:       c.Config.Model,
		MaxTokens:   maxTokens,
		Temperature: 0.2,
		Messages: []oaMessage{
			{Role: "system", Content: system},
			{Role: "user", Content: user},
		},
		EnableThinking: c.thinkingFlag(),
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return "", err
	}
	raw, status, err := c.oaPost(payload, openAIEndpoint(c.Config.BaseURL))
	if err != nil {
		return "", err
	}
	if status < 200 || status >= 300 {
		return "", &LLMError{Message: fmt.Sprintf("云端 LLM 返回 HTTP %d: %s", status, snippet(raw, 500))}
	}
	parsed, err := decodeOA(raw)
	if err != nil {
		return "", &LLMError{Message: "云端 LLM 返回内容不是 JSON", Cause: err}
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return "", &LLMError{Message: "云端 LLM 错误：" + parsed.Error.Message}
	}
	if len(parsed.Choices) == 0 {
		return "", &LLMError{Message: ErrEmpty.Error()}
	}
	text := strings.TrimSpace(parsed.Choices[0].Message.Content)
	if text == "" {
		return "", &LLMError{Message: ErrEmpty.Error()}
	}
	c.recordUsage(parsed.Usage.PromptTokens, parsed.Usage.CompletionTokens)
	return text, nil
}

func (c *Client) callToolsOpenAI(system string, messages []ToolMessage, tools []Tool, maxTokens int) (*ToolResponse, error) {
	req := oaRequest{
		Model:          c.Config.Model,
		MaxTokens:      maxTokens,
		Temperature:    0.2,
		Messages:       toOpenAIMessages(system, messages),
		Tools:          oaToolSet(tools),
		EnableThinking: c.thinkingFlag(),
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	raw, status, err := c.oaPost(payload, openAIEndpoint(c.Config.BaseURL))
	if err != nil {
		return nil, err
	}
	if status == http.StatusBadRequest {
		return nil, fmt.Errorf("%w: %s", ErrToolsUnsupported, snippet(raw, 300))
	}
	if status < 200 || status >= 300 {
		return nil, &LLMError{Message: fmt.Sprintf("云端 LLM 返回 HTTP %d: %s", status, snippet(raw, 500))}
	}
	parsed, err := decodeOA(raw)
	if err != nil {
		return nil, &LLMError{Message: "云端 LLM tools 返回内容不是 JSON", Cause: err}
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return nil, &LLMError{Message: "云端 LLM 错误：" + parsed.Error.Message}
	}
	if len(parsed.Choices) == 0 {
		return nil, &LLMError{Message: ErrEmpty.Error()}
	}
	choice := parsed.Choices[0]
	out := &ToolResponse{Text: strings.TrimSpace(choice.Message.Content)}
	for _, call := range choice.Message.ToolCalls {
		args := strings.TrimSpace(call.Function.Arguments)
		if args == "" {
			args = "{}"
		}
		out.ToolUses = append(out.ToolUses, ToolUse{
			ID: call.ID, Name: call.Function.Name, Input: json.RawMessage(args),
		})
	}
	switch choice.FinishReason {
	case "tool_calls", "function_call":
		out.StopReason = "tool_use"
	case "length":
		out.StopReason = "max_tokens"
	default:
		out.StopReason = "end_turn"
	}
	if out.Text == "" && len(out.ToolUses) == 0 {
		return nil, &LLMError{Message: ErrEmpty.Error()}
	}
	c.recordUsage(parsed.Usage.PromptTokens, parsed.Usage.CompletionTokens)
	return out, nil
}
