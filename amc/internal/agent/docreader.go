package agent

import (
	"encoding/json"
	"fmt"

	"amc/internal/config"
	"amc/internal/graph"
	"amc/internal/llm"
	"amc/internal/privacy"
	"amc/internal/textutil"
)

const (
	DocSinglePassChars = 24000
	DocSectionChars    = 20000
	MaxDocParts        = 64
	MaxOverviewChars   = 400
	MaxDocTitleChars   = 100
)

const docSingleSystem = `你是文档阅读 agent。输入是一份文档的已脱敏文本，
可能带有 [[p.1-5]] 之类的页码/段落标签。请把整份文档读成一个整体，
提炼出值得长期记忆的 parts。只输出 JSON，不要解释或 Markdown。

JSON 格式：
{
  "title": "文档标题，不超过 100 字",
  "overview": "2-5 句总览，不超过 400 字",
  "topics": ["主题1", "主题2"],
  "parts": [
    {
      "type": "fact | event | person | concept | todo",
      "title": "不超过 20 字",
      "summary": "不超过 160 字，供记忆索引快速浏览",
      "content": "完整、独立可读，不超过 600 字",
      "importance": 0.0,
      "source_segment_ids": [201]
    }
  ]
}

规则：
- 按知识主题组织，不要按页或按章节复制摘要。
- 合并重复、重叠的内容；忽略页眉页脚、页码、参考文献和封面套话。
- content 必须自足：读者不看原文档也能理解；保留公式、数字、条件、步骤和例子。
- 不要编造文档中没有的内容；不确定时宁可不写。
- source_segment_ids 只能来自输入；type 只能是五种之一；保留脱敏占位符。
- parts 最多 64 个。
` + privacy.PlaceholderRule

const docSectionSystem = `你是文档阅读 agent 的分段阅读步骤。只阅读输入的这一段，
提炼这段里值得长期记忆的 parts；不要写整份文档的总览。只输出 JSON。

JSON 格式：
{
  "section_title": "这一段的小标题",
  "section_summary": "这一段的一句话摘要",
  "topics": ["主题"],
  "parts": [
    {
      "type": "fact | event | person | concept | todo",
      "title": "不超过 20 字",
      "summary": "不超过 160 字",
      "content": "完整、独立可读，不超过 600 字",
      "importance": 0.0,
      "source_segment_ids": [201]
    }
  ]
}

规则：只写这一段的内容；合并重复；保留公式、数字、条件、步骤；不编造；
source_segment_ids 只能来自这一段；每段最多 10 个 parts；保留占位符。
` + privacy.PlaceholderRule

const docSynthesisSystem = `你是文档阅读 agent 的综合步骤。输入是同一份文档
各分段的阅读结果。请合并成整份文档的最终 digest：去重、合并同一主题，
保留页码/来源信息，不要编造。只输出 JSON：
{"title":"...","overview":"...","topics":[...],"parts":[...]}。
parts 的格式与分段结果一致，最多 64 个；overview 不超过 400 字。
` + privacy.PlaceholderRule

// DocumentSection 是文档的一个可读段。
type DocumentSection struct {
	Index      int
	Label      string
	Text       string
	SegmentIDs []int64
}

type sectionPayload struct {
	Label      string  `json:"label"`
	Text       string  `json:"text"`
	SegmentIDs []int64 `json:"segment_ids"`
}

// DocumentDigest 整份文档的阅读结果。
type DocumentDigest struct {
	Title        string
	Overview     string
	Topics       []string
	Parts        []graph.MemoryPart
	Hierarchical bool
	SectionCount int
	Warnings     []string
}

// ReadDocument 读取整份文档；超过预算时分段阅读再综合。
func ReadDocument(client *llm.Client, sections []DocumentSection, title string) (DocumentDigest, error) {
	if len(sections) == 0 {
		return DocumentDigest{}, fmt.Errorf("文档没有可读文本")
	}
	totalChars := 0
	allowed := map[int64]struct{}{}
	for _, s := range sections {
		totalChars += len([]rune(s.Text))
		for _, id := range s.SegmentIDs {
			allowed[id] = struct{}{}
		}
	}
	var warnings []string

	if totalChars <= DocSinglePassChars {
		payloads := make([]sectionPayload, 0, len(sections))
		for _, s := range sections {
			payloads = append(payloads, sectionPayload{s.Label, s.Text, s.SegmentIDs})
		}
		body, _ := json.MarshalIndent(map[string]any{
			"title":    title,
			"sections": payloads,
		}, "", "  ")
		raw, err := client.CompleteJSON(docSingleSystem, string(body), config.AgentMaxTokens, DisableThinking)
		if err != nil {
			return DocumentDigest{}, err
		}
		data, ok := raw.(map[string]any)
		if !ok {
			return DocumentDigest{}, fmt.Errorf("文档阅读结果不是 JSON 对象")
		}
		parsed, err := parseDocumentDigest(data, title, allowed, &warnings)
		if err != nil {
			return DocumentDigest{}, err
		}
		parsed.Hierarchical = false
		parsed.SectionCount = len(sections)
		parsed.Warnings = warnings
		return parsed, nil
	}

	groups := GroupByChars(sections, DocSectionChars, func(s DocumentSection) string { return s.Text })
	sectionResults := make([]map[string]any, 0, len(groups))
	for _, group := range groups {
		groupAllowed := map[int64]struct{}{}
		for _, s := range group {
			for _, id := range s.SegmentIDs {
				groupAllowed[id] = struct{}{}
			}
		}
		payloads := make([]sectionPayload, 0, len(group))
		for _, s := range group {
			payloads = append(payloads, sectionPayload{s.Label, s.Text, s.SegmentIDs})
		}
		body, _ := json.MarshalIndent(map[string]any{
			"title":    title,
			"sections": payloads,
		}, "", "  ")
		raw, err := client.CompleteJSON(docSectionSystem, string(body), config.AgentMaxTokens, DisableThinking)
		if err != nil {
			return DocumentDigest{}, err
		}
		data, ok := raw.(map[string]any)
		if !ok {
			return DocumentDigest{}, fmt.Errorf("文档分段阅读结果不是 JSON 对象")
		}
		fallback := title
		if group[0].Label != "" {
			fallback = group[0].Label
		}
		result, err := parseSectionResult(data, fallback, groupAllowed, &warnings)
		if err != nil {
			return DocumentDigest{}, err
		}
		sectionResults = append(sectionResults, result)
	}

	body, _ := json.MarshalIndent(map[string]any{
		"title":    title,
		"sections": sectionResults,
	}, "", "  ")
	raw, err := client.CompleteJSON(docSynthesisSystem, string(body), config.AgentMaxTokens, DisableThinking)
	if err != nil {
		return DocumentDigest{}, err
	}
	merged, ok := raw.(map[string]any)
	if !ok {
		return DocumentDigest{}, fmt.Errorf("文档综合结果不是 JSON 对象")
	}
	parsed, err := parseDocumentDigest(merged, title, allowed, &warnings)
	if err != nil {
		return DocumentDigest{}, err
	}
	if parsed.Overview == "" {
		var pieces []string
		for _, item := range sectionResults {
			if s := CleanText(item["section_summary"]); s != "" {
				pieces = append(pieces, s)
			}
		}
		parsed.Overview = join(pieces, "；")
	}
	parsed.Hierarchical = true
	parsed.SectionCount = len(sections)
	parsed.Warnings = warnings
	return parsed, nil
}

func parseDocumentDigest(data map[string]any, fallbackTitle string, allowed map[int64]struct{}, warnings *[]string) (DocumentDigest, error) {
	title := CleanText(data["title"])
	if title == "" {
		title = fallbackTitle
	}
	title = textutil.Truncate(title, MaxDocTitleChars, "…")
	overview := textutil.Truncate(CleanText(data["overview"]), MaxOverviewChars, "…")
	topics := ParseTopics(data, warnings)
	parts, err := ParseParts(data, allowed, MaxDocParts, warnings)
	if err != nil {
		return DocumentDigest{}, err
	}
	if overview == "" && len(parts) > 0 {
		overview = parts[0].Summary
	}
	return DocumentDigest{Title: title, Overview: overview, Topics: topics, Parts: parts}, nil
}

func parseSectionResult(data map[string]any, fallbackTitle string, allowed map[int64]struct{}, warnings *[]string) (map[string]any, error) {
	sectionTitle := CleanText(data["section_title"])
	if sectionTitle == "" {
		sectionTitle = fallbackTitle
	}
	sectionTitle = textutil.Truncate(sectionTitle, MaxDocTitleChars, "…")
	parts, err := ParseParts(data, allowed, 10, warnings)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"section_title":   sectionTitle,
		"section_summary": CleanText(data["section_summary"]),
		"topics":          ParseTopics(data, warnings),
		"parts":           partsPayload(parts),
	}, nil
}