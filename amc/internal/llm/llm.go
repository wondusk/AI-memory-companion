// Package llm 封装 DeepSeek（Anthropic 兼容接口）调用与 JSON 解析。
package llm

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"amc/internal/config"
	"amc/internal/logging"
)

// ErrEmpty 表示云端返回空内容。
var ErrEmpty = errors.New("云端 LLM 返回了空内容")

// maxResponseBytes 限制单次云端响应体积，防止错误网关返回超大页面耗尽内存。
const maxResponseBytes = 8 << 20

func readResponse(body io.Reader) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(body, maxResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxResponseBytes {
		return nil, fmt.Errorf("云端响应超过 %d MB，已中止读取", maxResponseBytes>>20)
	}
	return raw, nil
}

// LLMError 云端调用错误。
type LLMError struct {
	Message string
	Cause   error
}

func (e *LLMError) Error() string { return e.Message }
func (e *LLMError) Unwrap() error { return e.Cause }

type usageCounters struct {
	calls  atomic.Int64
	input  atomic.Int64
	output atomic.Int64
}

// UsageEvent 是一次成功调用的用量，用于落库记账。
type UsageEvent struct {
	Task   string
	Model  string
	Input  int
	Output int
	Calls  int
}

// Client 通过 HTTP 调用 Anthropic 兼容接口。
type Client struct {
	Config  config.LLMConfig
	HTTP    *http.Client
	Retries int
	Backoff time.Duration

	usage  *usageCounters
	task   string
	sink   func(UsageEvent)
	budget Budget
}

// Budget 是每日 token 上限检查器；usage.Budget 与 usage.BudgetFunc 都实现了它。
//
// 用接口而不是让 llm 直接依赖 usage 包：llm 只管「调用前问一句」，记账与限额查询
// 都在 usage 里，避免两个包互相 import。
type Budget interface {
	Check() error
}

// WithTask 返回共享计数与回调的副本，只改变记账任务名。
func (c *Client) WithTask(task string) *Client {
	if c == nil {
		return nil
	}
	cp := *c
	cp.task = task
	return &cp
}

// SetUsageSink 设置落库回调；应在客户端创建后、发起请求前调用。
func (c *Client) SetUsageSink(fn func(UsageEvent)) {
	if c != nil {
		c.sink = fn
	}
}

// SetBudget 设置每日用量上限检查器；nil 表示不限制。
func (c *Client) SetBudget(b Budget) {
	if c != nil {
		c.budget = b
	}
}

// checkBudget 在每次真正发请求之前调用：超限就直接失败，不发请求、不重试
// （重试只会继续烧钱）。
func (c *Client) checkBudget() error {
	if c == nil || c.budget == nil {
		return nil
	}
	if err := c.budget.Check(); err != nil {
		logging.Warn("云端 LLM 调用被每日上限拦截：%v", err)
		return &LLMError{Message: err.Error(), Cause: err}
	}
	return nil
}

// UsageStats 是本次进程生命周期内的累计用量。
type UsageStats struct {
	Calls        int64  `json:"calls"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
	TotalTokens  int64  `json:"total_tokens"`
	Model        string `json:"model"`
}

// Usage 返回累计用量，供界面展示“今日/本次消耗”。
func (c *Client) Usage() UsageStats {
	if c == nil || c.usage == nil {
		return UsageStats{}
	}
	calls := c.usage.calls.Load()
	in := c.usage.input.Load()
	out := c.usage.output.Load()
	return UsageStats{Calls: calls, InputTokens: in, OutputTokens: out, TotalTokens: in + out, Model: c.Config.Model}
}

// New 创建客户端。
func New(cfg config.LLMConfig) *Client {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return &Client{
		Config: cfg,
		HTTP: &http.Client{
			Timeout:       timeout,
			CheckRedirect: sameOriginRedirect,
		},
		Retries: 2,
		Backoff: 1500 * time.Millisecond,
		usage:   &usageCounters{},
	}
}

// sameOriginRedirect 是 http.Client.CheckRedirect 的策略：只允许同源重定向。
// via[0] 是原始请求，req 是即将发出的重定向请求。
//
// 为什么需要：Go 默认只剥离 Authorization/Cookie，自定义的 x-api-key 头会被
// 原样转发到重定向目标。必须同时比较 scheme、主机、端口——
// 只比 Hostname() 会漏掉两条泄露路径：
//  1. https → http 降级：主机名相同就放行，API Key 明文上线；
//  2. 同主机换端口：Key 被转发到本机上的另一个服务。
//
// 抽成包级函数是为了能直接单测（httptest 无法构造"同主机同端口不同 scheme"）。
func sameOriginRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return fmt.Errorf("重定向次数过多")
	}
	if len(via) == 0 {
		return nil
	}
	from, to := via[0].URL, req.URL
	if !strings.EqualFold(to.Scheme, from.Scheme) {
		return fmt.Errorf("拒绝协议降级重定向（防止 API Key 明文传输）")
	}
	if !strings.EqualFold(to.Hostname(), from.Hostname()) || to.Port() != from.Port() {
		return fmt.Errorf("拒绝跨主机重定向（防止 API Key 被转发）")
	}
	return nil
}

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type requestBody struct {
	Model       string         `json:"model"`
	MaxTokens   int            `json:"max_tokens"`
	Temperature float64        `json:"temperature,omitempty"`
	System      string         `json:"system"`
	Messages    []message      `json:"messages"`
	Thinking    map[string]any `json:"thinking,omitempty"`
}

type responseBody struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	Usage struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
}

// Complete 发起一次文本补全。
func (c *Client) Complete(system, user string, maxTokens int, thinking map[string]any) (string, error) {
	if err := c.checkBudget(); err != nil {
		return "", err
	}
	if maxTokens <= 0 {
		maxTokens = c.Config.MaxTokens
	}
	if maxTokens <= 0 {
		maxTokens = 4096
	}
	if c.Config.Style == "openai" {
		return c.completeOpenAI(system, user, maxTokens)
	}
	body := requestBody{
		Model:       c.Config.Model,
		MaxTokens:   maxTokens,
		System:      system,
		Messages:    []message{{Role: "user", Content: user}},
		Temperature: 0.2,
		Thinking:    thinking,
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return "", err
	}
	endpoint := messagesEndpoint(c.Config.BaseURL)

	var lastErr error
	for attempt := 0; attempt <= c.Retries; attempt++ {
		if err := c.checkBudget(); err != nil {
			return "", err
		}
		req, err := http.NewRequest("POST", endpoint, bytes.NewReader(payload))
		if err != nil {
			return "", err
		}
		req.Header.Set("content-type", "application/json")
		req.Header.Set("x-api-key", c.Config.APIKey)
		req.Header.Set("anthropic-version", "2023-06-01")

		resp, err := c.HTTP.Do(req)
		if err != nil {
			lastErr = err
			if attempt < c.Retries {
				time.Sleep(c.Backoff * time.Duration(1<<attempt))
				continue
			}
			return "", &LLMError{Message: fmt.Sprintf("调用云端 LLM 失败（已重试 %d 次）", c.Retries), Cause: err}
		}
		raw, readErr := readResponse(resp.Body)
		resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			if attempt < c.Retries {
				time.Sleep(c.Backoff * time.Duration(1<<attempt))
				continue
			}
			return "", &LLMError{Message: "读取云端响应失败", Cause: readErr}
		}
		if resp.StatusCode == 429 || resp.StatusCode >= 500 {
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			if attempt < c.Retries {
				time.Sleep(c.Backoff * time.Duration(1<<attempt))
				continue
			}
			return "", &LLMError{Message: fmt.Sprintf("云端 LLM 返回 HTTP %d: %s", resp.StatusCode, snippet(raw, 500))}
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return "", &LLMError{Message: fmt.Sprintf("云端 LLM 返回 HTTP %d: %s", resp.StatusCode, snippet(raw, 500))}
		}
		var parsed responseBody
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return "", &LLMError{Message: "云端 LLM 返回内容不是 JSON", Cause: err}
		}
		var parts []string
		for _, block := range parsed.Content {
			if block.Type == "text" {
				parts = append(parts, block.Text)
			}
		}
		text := strings.TrimSpace(strings.Join(parts, ""))
		if text == "" {
			return "", &LLMError{Message: ErrEmpty.Error()}
		}
		c.recordUsage(parsed.Usage.InputTokens, parsed.Usage.OutputTokens)
		return text, nil
	}
	return "", &LLMError{Message: "调用云端 LLM 失败", Cause: lastErr}
}

// recordUsage 累计 token 用量，并写一行日志方便对账。
func (c *Client) recordUsage(in, out int) {
	if in > 0 || out > 0 {
		if c.usage != nil {
			c.usage.calls.Add(1)
			c.usage.input.Add(int64(in))
			c.usage.output.Add(int64(out))
		}
		if c.sink != nil {
			c.sink(UsageEvent{Task: c.task, Model: c.Config.Model, Input: in, Output: out, Calls: 1})
		}
	}
	logging.Info("[LLM] task=%s model=%s in=%d out=%d", c.task, c.Config.Model, in, out)
}

func snippet(b []byte, n int) string {
	s := strings.TrimSpace(string(b))
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "<!doctype") || strings.HasPrefix(lower, "<html") {
		title := ""
		if i := strings.Index(lower, "<title>"); i >= 0 {
			if j := strings.Index(lower[i:], "</title>"); j > 7 {
				title = strings.TrimSpace(s[i+7 : i+j])
			}
		}
		if title != "" {
			return fmt.Sprintf("<HTML 页面：%s（看起来不是 API 接口，请检查 Base URL）>", title)
		}
		return "<HTML 页面：请检查 API 地址 / Base URL 配置>"
	}
	runes := []rune(s)
	if len(runes) > n {
		return string(runes[:n]) + "…"
	}
	return s
}

// CompleteJSON 调用并解析 JSON；失败时追加重试提示再试一次。
func (c *Client) CompleteJSON(system, user string, maxTokens int, thinking map[string]any) (any, error) {
	text, err := c.Complete(system, user, maxTokens, thinking)
	if err != nil {
		return nil, err
	}
	v, err := ParseJSON(text)
	if err == nil {
		return v, nil
	}
	repair := user + "\n\n上一次输出不是合法 JSON。请只输出 JSON，不要解释，不要 Markdown 代码块。"
	text, err = c.Complete(system, repair, maxTokens, thinking)
	if err != nil {
		return nil, err
	}
	return ParseJSON(text)
}

var fenceRe = regexp.MustCompile("^```[A-Za-z]*\\s*")

// ParseJSON 从模型输出中取出 JSON，容忍代码块与前后文字。
func ParseJSON(text string) (any, error) {
	cleaned := strings.TrimSpace(text)
	if strings.HasPrefix(cleaned, "```") {
		cleaned = fenceRe.ReplaceAllString(cleaned, "")
		cleaned = strings.TrimSuffix(strings.TrimSpace(cleaned), "```")
		cleaned = strings.TrimSpace(cleaned)
	}
	var v any
	if err := json.Unmarshal([]byte(cleaned), &v); err == nil {
		return v, nil
	}
	snippet := extractBalanced(cleaned)
	if snippet == "" {
		return nil, fmt.Errorf("无法从 LLM 输出中解析 JSON: %s", snippetOf(text, 200))
	}
	if err := json.Unmarshal([]byte(snippet), &v); err != nil {
		return nil, err
	}
	return v, nil
}

func snippetOf(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

func extractBalanced(text string) string {
	start := -1
	for i, ch := range text {
		if ch == '{' || ch == '[' {
			start = i
			break
		}
	}
	if start < 0 {
		return ""
	}
	opening := text[start]
	closing := byte('}')
	if opening == '[' {
		closing = ']'
	}
	depth := 0
	inString, escaped := false, false
	for i := start; i < len(text); i++ {
		ch := text[i]
		if inString {
			if escaped {
				escaped = false
			} else if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				inString = false
			}
			continue
		}
		if ch == '"' {
			inString = true
		} else if ch == opening {
			depth++
		} else if ch == closing {
			depth--
			if depth == 0 {
				return text[start : i+1]
			}
		}
	}
	return ""
}

// messagesEndpoint 兼容两种 BaseURL 写法：
//   - https://api.anthropic.com          -> /v1/messages
//   - https://models.sjtu.edu.cn/api/v1  -> /messages（已含 /v1）
//   - .../v1/messages                    -> 原样使用
func messagesEndpoint(base string) string {
	b := strings.TrimRight(strings.TrimSpace(base), "/")
	if b == "" {
		b = "https://api.anthropic.com"
	}
	lower := strings.ToLower(b)
	switch {
	case strings.HasSuffix(lower, "/messages"):
		return b
	case strings.HasSuffix(lower, "/v1"):
		return b + "/messages"
	default:
		return b + "/v1/messages"
	}
}

// Tool 描述 Anthropic tools 协议中的一个工具。
type Tool struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	InputSchema any    `json:"input_schema"`
}

// ToolMessage 是带内容块的消息；Content 可以是字符串或内容块数组。
type ToolMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

// ToolUse 是模型发起的一次工具调用。
type ToolUse struct {
	ID    string
	Name  string
	Input json.RawMessage
}

// ToolResponse 是一轮工具对话的结果。
type ToolResponse struct {
	Text       string
	ToolUses   []ToolUse
	StopReason string
}

// ErrToolsUnsupported 表示当前网关或模型不接受 tools 参数。
var ErrToolsUnsupported = errors.New("当前模型或网关不支持 tools 协议")

type toolRequestBody struct {
	Model       string         `json:"model"`
	MaxTokens   int            `json:"max_tokens"`
	System      string         `json:"system"`
	Messages    []ToolMessage  `json:"messages"`
	Tools       []Tool         `json:"tools"`
	ToolChoice  map[string]any `json:"tool_choice,omitempty"`
	Temperature float64        `json:"temperature,omitempty"`
}

type toolResponseBody struct {
	Content []struct {
		Type  string          `json:"type"`
		Text  string          `json:"text"`
		ID    string          `json:"id"`
		Name  string          `json:"name"`
		Input json.RawMessage `json:"input"`
	} `json:"content"`
	StopReason string `json:"stop_reason"`
	Usage      struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

// CallTools 发起一轮原生 tools 对话。
// HTTP 400 视为网关不支持 tools，返回 ErrToolsUnsupported 供调用方回退。
func (c *Client) CallTools(system string, messages []ToolMessage, tools []Tool, maxTokens int) (*ToolResponse, error) {
	if err := c.checkBudget(); err != nil {
		return nil, err
	}
	if maxTokens <= 0 {
		maxTokens = c.Config.MaxTokens
	}
	if maxTokens <= 0 {
		maxTokens = 16384
	}
	if c.Config.Style == "openai" {
		return c.callToolsOpenAI(system, messages, tools, maxTokens)
	}
	body := toolRequestBody{
		Model:       c.Config.Model,
		MaxTokens:   maxTokens,
		System:      system,
		Messages:    messages,
		Tools:       tools,
		Temperature: 0.2,
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	endpoint := messagesEndpoint(c.Config.BaseURL)
	var lastErr error
	for attempt := 0; attempt <= c.Retries; attempt++ {
		if err := c.checkBudget(); err != nil {
			return nil, err
		}
		req, err := http.NewRequest("POST", endpoint, bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		req.Header.Set("content-type", "application/json")
		req.Header.Set("x-api-key", c.Config.APIKey)
		req.Header.Set("anthropic-version", "2023-06-01")
		resp, err := c.HTTP.Do(req)
		if err != nil {
			lastErr = err
			if attempt < c.Retries {
				time.Sleep(c.Backoff * time.Duration(1<<attempt))
				continue
			}
			return nil, &LLMError{Message: "调用云端 LLM tools 失败", Cause: err}
		}
		raw, readErr := readResponse(resp.Body)
		resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			if attempt < c.Retries {
				time.Sleep(c.Backoff * time.Duration(1<<attempt))
				continue
			}
			return nil, &LLMError{Message: "读取云端响应失败", Cause: readErr}
		}
		if resp.StatusCode == http.StatusBadRequest {
			return nil, fmt.Errorf("%w: %s", ErrToolsUnsupported, snippet(raw, 300))
		}
		if resp.StatusCode == 429 || resp.StatusCode >= 500 {
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			if attempt < c.Retries {
				time.Sleep(c.Backoff * time.Duration(1<<attempt))
				continue
			}
			return nil, &LLMError{Message: fmt.Sprintf("云端 LLM 返回 HTTP %d: %s", resp.StatusCode, snippet(raw, 500))}
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, &LLMError{Message: fmt.Sprintf("云端 LLM 返回 HTTP %d: %s", resp.StatusCode, snippet(raw, 500))}
		}
		var parsed toolResponseBody
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return nil, &LLMError{Message: "云端 LLM tools 返回内容不是 JSON", Cause: err}
		}
		out := &ToolResponse{StopReason: parsed.StopReason}
		var texts []string
		for _, block := range parsed.Content {
			switch block.Type {
			case "text":
				if block.Text != "" {
					texts = append(texts, block.Text)
				}
			case "tool_use":
				out.ToolUses = append(out.ToolUses, ToolUse{ID: block.ID, Name: block.Name, Input: block.Input})
			}
		}
		out.Text = strings.TrimSpace(strings.Join(texts, ""))
		if out.Text == "" && len(out.ToolUses) == 0 {
			return nil, &LLMError{Message: ErrEmpty.Error()}
		}
		c.recordUsage(parsed.Usage.InputTokens, parsed.Usage.OutputTokens)
		return out, nil
	}
	return nil, &LLMError{Message: "调用云端 LLM tools 失败", Cause: lastErr}
}
