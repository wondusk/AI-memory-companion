package agent

import (
	"encoding/json"
	"fmt"

	"amc/internal/config"
	"amc/internal/graph"
	"amc/internal/llm"
)

const digestSystem = `你是每日记忆压缩 subagent。输入是用户当天脱敏后的片段，
按时间排列。请把它们压缩成少量、独立、可长期复习的记忆部分（parts）。
你不管理记忆库，只负责压缩和提炼。只输出 JSON，不要解释或 Markdown。

JSON 格式：
{
  "summary": "当天一句话摘要",
  "topics": ["主题1", "主题2"],
  "parts": [
    {
      "type": "fact | event | person | concept | todo",
      "title": "不超过 20 字",
      "summary": "不超过 160 字，供记忆索引快速浏览",
      "content": "完整、独立可读，不超过 600 字",
      "importance": 0.0,
      "source_segment_ids": [101, 102]
    }
  ]
}

规则：
- 合并同一主题、同一件事的多个片段，不要一个片段产出一个 part。
- 丢掉闲聊、重复、无信息量的内容；没有值得记住的内容时 parts 为空数组。
- content 要包含具体细节：谁、何时、何地、数字、步骤、条件、原因或结果。
- importance 取 0 到 1；日常琐事低于 0.3。
- type 只能是 fact/event/person/concept/todo 之一。
- source_segment_ids 只能来自输入的 segment_id。
- parts 最多 16 个；宁可合并，也不要一段一个。
- [人物1]、[手机1] 等脱敏占位符必须原样保留。
`

const digestMergeSystem = `你是每日记忆压缩 subagent 的合并步骤。输入是同一
天多批片段的摘要和 parts。请合并成最终 digest：去重、合并同一主题，
保留具体细节和来源 segment_id。只输出 JSON，格式与输入摘要一致：
{"summary":"...","topics":[...],"parts":[...]}。
parts 最多 16 个；不要编造输入中没有的事实；保留占位符。
`

// DayDigest 一天的摘要结果。
type DayDigest struct {
	Date       string
	Summary    string
	Topics     []string
	Parts      []graph.MemoryPart
	BatchCount int
	Warnings   []string
}

// DigestDay 把当天片段分批压缩；多批时再合并一次。
func DigestDay(client *llm.Client, segments []SegmentPayload, dateStr string) (DayDigest, error) {
	if len(segments) == 0 {
		return DayDigest{Date: dateStr}, nil
	}
	allowed := make(map[int64]struct{}, len(segments))
	for _, s := range segments {
		allowed[s.SegmentID] = struct{}{}
	}
	batches := GroupByChars(segments, DigestBatchChars, func(s SegmentPayload) string { return s.Text })

	var warnings []string
	type batchDigest struct {
		summary string
		topics  []string
		parts   []graph.MemoryPart
	}
	batchResults := make([]batchDigest, 0, len(batches))
	for _, batch := range batches {
		payload, _ := json.MarshalIndent(map[string]any{
			"date":     dateStr,
			"segments": batch,
		}, "", "  ")
		raw, err := client.CompleteJSON(digestSystem, string(payload), config.AgentMaxTokens, DisableThinking)
		if err != nil {
			return DayDigest{}, err
		}
		data, ok := raw.(map[string]any)
		if !ok {
			return DayDigest{}, fmt.Errorf("每日摘要结果不是 JSON 对象")
		}
		batchAllowed := make(map[int64]struct{}, len(batch))
		for _, s := range batch {
			batchAllowed[s.SegmentID] = struct{}{}
		}
		parts, err := ParseParts(data, batchAllowed, MaxDayParts, &warnings)
		if err != nil {
			// 兼容部分模型偶发省略 parts：用强约束再请求一次。
			repair := string(payload) + "\n\n上一次输出缺少 parts 数组。请重新输出完整 JSON：" +
				"必须包含 summary、topics、parts 三个字段；没有可记内容时 parts 输出 []。"
			if raw2, err2 := client.CompleteJSON(digestSystem, repair, config.AgentMaxTokens, DisableThinking); err2 == nil {
				if data2, ok2 := raw2.(map[string]any); ok2 {
					data = data2
					parts, err = ParseParts(data, batchAllowed, MaxDayParts, &warnings)
				}
			}
			if err != nil {
				return DayDigest{}, err
			}
		}
		summary := CleanText(data["summary"])
		topics := ParseTopics(data, &warnings)
		batchResults = append(batchResults, batchDigest{summary: summary, topics: topics, parts: parts})
	}

	if len(batchResults) == 1 {
		result := batchResults[0]
		return DayDigest{
			Date:       dateStr,
			Summary:    result.summary,
			Topics:     result.topics,
			Parts:      result.parts,
			BatchCount: 1,
			Warnings:   warnings,
		}, nil
	}

	mergeInput := make([]map[string]any, 0, len(batchResults))
	for _, result := range batchResults {
		mergeInput = append(mergeInput, map[string]any{
			"summary": result.summary,
			"topics":  result.topics,
			"parts":   partsPayload(result.parts),
		})
	}
	payload, _ := json.MarshalIndent(map[string]any{
		"date":    dateStr,
		"batches": mergeInput,
	}, "", "  ")
	raw, err := client.CompleteJSON(digestMergeSystem, string(payload), config.AgentMaxTokens, DisableThinking)
	if err != nil {
		return DayDigest{}, err
	}
	merged, ok := raw.(map[string]any)
	if !ok {
		return DayDigest{}, fmt.Errorf("每日摘要合并结果不是 JSON 对象")
	}
	parts, err := ParseParts(merged, allowed, MaxDayParts, &warnings)
	if err != nil {
		repair := string(payload) + "\n\n上一次输出缺少 parts 数组。请重新输出完整 JSON：" +
			"必须包含 summary、topics、parts 三个字段；没有可记内容时 parts 输出 []。"
		if raw2, err2 := client.CompleteJSON(digestMergeSystem, repair, config.AgentMaxTokens, DisableThinking); err2 == nil {
			if merged2, ok2 := raw2.(map[string]any); ok2 {
				merged = merged2
				parts, err = ParseParts(merged, allowed, MaxDayParts, &warnings)
			}
		}
		if err != nil {
			return DayDigest{}, err
		}
	}
	summary := CleanText(merged["summary"])
	topics := ParseTopics(merged, &warnings)
	if summary == "" {
		var pieces []string
		for _, item := range batchResults {
			if s := CleanText(item.summary); s != "" {
				pieces = append(pieces, s)
			}
		}
		summary = join(pieces, "；")
	}
	return DayDigest{
		Date:       dateStr,
		Summary:    summary,
		Topics:     topics,
		Parts:      parts,
		BatchCount: len(batchResults),
		Warnings:   warnings,
	}, nil
}

func partsPayload(parts []graph.MemoryPart) []map[string]any {
	out := make([]map[string]any, 0, len(parts))
	for _, p := range parts {
		out = append(out, map[string]any{
			"type":               p.Type,
			"title":              p.Title,
			"summary":            p.Summary,
			"content":            p.Content,
			"importance":         p.Importance,
			"source_segment_ids": p.SegmentIDs,
		})
	}
	return out
}

func toStrings(v any) []string {
	raw, ok := v.([]any)
	if !ok {
		if list, ok := v.([]string); ok {
			return list
		}
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		out = append(out, CleanText(item))
	}
	return out
}

func join(items []string, sep string) string {
	out := ""
	for i, item := range items {
		if i > 0 {
			out += sep
		}
		out += item
	}
	return out
}