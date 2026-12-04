// Package agent 实现每日摘要、文档阅读与记忆库管理三个角色。
package agent

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"amc/internal/graph"
	"amc/internal/textutil"
)

// Agent 调用参数：关闭 thinking，给足输出预算。
var DisableThinking = map[string]any{"type": "disabled"}

// 上限常量。
const (
	MaxPartTitle   = 60
	MaxPartSummary = 160
	MaxPartContent = 600
	MaxTopics      = 20
	MaxDayParts    = 16
	DigestBatchChars = 20000
)

// CleanText 去除首尾空白。
func CleanText(v any) string {
	if v == nil {
		return ""
	}
	return strings.TrimSpace(asString(v))
}

func asString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		if x {
			return "true"
		}
		return "false"
	default:
		return fmt.Sprint(x)
	}
}

func asInt(v any) (int64, bool) {
	switch x := v.(type) {
	case float64:
		return int64(x), true
	case int:
		return int64(x), true
	case int64:
		return x, true
	case json.Number:
		n, err := x.Int64()
		return n, err == nil
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n, err == nil
	}
	return 0, false
}

func asFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil
	}
	return 0, false
}

// ParseTopics 规范化 topics 数组。
func ParseTopics(data map[string]any, warnings *[]string) []string {
	raw, ok := data["topics"].([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		text := CleanText(item)
		if text == "" {
			continue
		}
		dup := false
		for _, existing := range out {
			if existing == text {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		out = append(out, textutil.Truncate(text, 80, "…"))
		if len(out) >= MaxTopics {
			break
		}
	}
	return out
}

// ParseParts 把 LLM 返回的 parts 规范化；无效项丢弃、超长截断。
func ParseParts(data map[string]any, allowed map[int64]struct{}, maxParts int, warnings *[]string) ([]graph.MemoryPart, error) {
	rawParts, ok := data["parts"].([]any)
	if !ok {
		// 兼容模型常见变体：单对象、其他键名、根数组。
		if single, exists := data["parts"].(map[string]any); exists {
			rawParts, ok = []any{single}, true
		}
		for _, key := range []string{"sections", "items", "memories", "memory_parts", "parts_list"} {
			if ok {
				break
			}
			value, exists := data[key]
			if !exists {
				continue
			}
			switch v := value.(type) {
			case []any:
				rawParts, ok = v, true
			case map[string]any:
				rawParts, ok = []any{v}, true
			}
		}
		if !ok {
			return nil, fmt.Errorf("摘要结果缺少 parts 数组（实际键：%s）", mapKeys(data))
		}
	}
	parts := make([]graph.MemoryPart, 0, len(rawParts))
	for _, item := range rawParts {
		obj, ok := item.(map[string]any)
		if !ok {
			continue
		}
		nodeType := strings.ToLower(CleanText(obj["type"]))
		if _, valid := graph.NodeTypes[nodeType]; !valid {
			continue
		}
		title := textutil.Truncate(CleanText(obj["title"]), MaxPartTitle, "…")
		content := textutil.Truncate(CleanText(obj["content"]), MaxPartContent, "…")
		if title == "" || content == "" {
			continue
		}
		summary := textutil.Truncate(CleanText(obj["summary"]), MaxPartSummary, "…")
		if summary == "" {
			summary = textutil.Truncate(content, MaxPartSummary, "…")
		}
		var segmentIDs []int64
		if rawIDs, ok := obj["source_segment_ids"].([]any); ok {
			seen := map[int64]struct{}{}
			for _, value := range rawIDs {
				id, ok := asInt(value)
				if !ok {
					continue
				}
				if _, allowedID := allowed[id]; !allowedID {
					continue
				}
				if _, dup := seen[id]; dup {
					continue
				}
				seen[id] = struct{}{}
				segmentIDs = append(segmentIDs, id)
			}
			sortInt64(segmentIDs)
		}
		importance := 0.5
		if v, ok := asFloat(obj["importance"]); ok {
			importance = v
		}
		parts = append(parts, graph.MemoryPart{
			Index:      len(parts),
			Type:       nodeType,
			Title:      title,
			Summary:    summary,
			Content:    content,
			Importance: graph.Clamp01(importance),
			SegmentIDs: segmentIDs,
		})
		if len(parts) >= maxParts {
			if len(rawParts) > maxParts {
				*warnings = append(*warnings, fmt.Sprintf("parts 超过上限 %d，已截断", maxParts))
			}
			break
		}
	}
	if len(rawParts) > 0 && len(parts) == 0 {
		return nil, fmt.Errorf("摘要结果没有有效的 parts")
	}
	return parts, nil
}

func sortInt64(v []int64) {
	for i := 1; i < len(v); i++ {
		for j := i; j > 0 && v[j] < v[j-1]; j-- {
			v[j], v[j-1] = v[j-1], v[j]
		}
	}
}

// GroupByChars 按字符预算把条目分组，保持原顺序。
func GroupByChars[T any](items []T, maxChars int, textOf func(T) string) [][]T {
	if maxChars <= 0 {
		return nil
	}
	var groups [][]T
	var current []T
	size := 0
	for _, item := range items {
		length := len([]rune(textOf(item)))
		if len(current) > 0 && size+length > maxChars {
			groups = append(groups, current)
			current = nil
			size = 0
		}
		current = append(current, item)
		size += length
		if length > maxChars {
			groups = append(groups, current)
			current = nil
			size = 0
		}
	}
	if len(current) > 0 {
		groups = append(groups, current)
	}
	return groups
}

// SegmentPayload 是发送给 digest agent 的片段。
type SegmentPayload struct {
	SegmentID int64  `json:"segment_id"`
	TS        string `json:"ts"`
	Text      string `json:"text"`
	// Origin 是可选的来源说明（如聊天会话/群名，已脱敏）；为空表示没有来源信息。
	Origin string `json:"origin,omitempty"`
}

// mapKeys 返回 map 的键，用于错误诊断。
func mapKeys(data map[string]any) string {
	keys := make([]string, 0, len(data))
	for k := range data {
		keys = append(keys, k)
	}
	sortStrings(keys)
	if len(keys) == 0 {
		return "空对象"
	}
	return strings.Join(keys, ",")
}

func sortStrings(v []string) {
	for i := 1; i < len(v); i++ {
		for j := i; j > 0 && v[j] < v[j-1]; j-- {
			v[j], v[j-1] = v[j-1], v[j]
		}
	}
}