package feed

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"amc/internal/config"
	"amc/internal/llm"
	"amc/internal/privacy"
	"amc/internal/textutil"
)

const scoreSystem = `你是信息筛选助手。用户给了「兴趣画像」和一批候选条目。
请判断每条对用户的价值，只输出 JSON，不要解释或 Markdown。

JSON 格式：
{"items":[{"id":12,"score":0.82,"reason":"与你在学的 XX 直接相关","tags":["XX"]}]}

评分口径：
- 0.9：直接关系用户的学习/工作/正在做的项目
- 0.6：同一领域，值得知道
- 0.3：泛泛而谈，可看可不看
- 0：广告、标题党、噪音

规则：
- reason 不超过 30 字，必须点出条目里的具体内容，禁止「值得一读」这类空话。
- tags 是 1-3 个短标签。
- 判断依据不足时给 0.2，不要瞎猜。
- 保留 [人物1]、[手机1] 等脱敏占位符，不要尝试还原。
- interest.care_topics 是用户明确关心的主题，命中要提高分数；interest.avoid_topics 是用户不关心的主题，命中要降到 0.1 以下。
` + privacy.PlaceholderRule

// BatchLimit 是单次打分请求的条目上限。
const BatchLimit = 40

// InterestProfile 从记忆库提炼出的兴趣画像。
type InterestProfile struct {
	Titles []string
	Topics []string
	// InterestWords / BlockedWords 是用户在设置里手写的关心/不关心词。
	InterestWords []string
	BlockedWords  []string
}

// LoadInterest 读取高重要度节点标题与近期主题。
func LoadInterest(db *sql.DB, nodeLimit int) (InterestProfile, error) {
	if nodeLimit <= 0 {
		nodeLimit = 12
	}
	var p InterestProfile
	rows, err := db.Query(`
		SELECT title, summary FROM node
		WHERE status='active' AND type!='day'
		ORDER BY importance DESC, updated_at DESC LIMIT ?`, nodeLimit)
	if err != nil {
		return p, err
	}
	for rows.Next() {
		var title, summary string
		if err := rows.Scan(&title, &summary); err != nil {
			rows.Close()
			return p, err
		}
		if s := strings.TrimSpace(summary); s != "" {
			p.Titles = append(p.Titles, textutil.Truncate(title+"："+s, 120, "…"))
		} else {
			p.Titles = append(p.Titles, textutil.Truncate(title, 80, "…"))
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return p, err
	}

	topicRows, err := db.Query(`SELECT topics FROM daily_summary ORDER BY date DESC LIMIT 10`)
	if err != nil {
		return p, nil
	}
	defer topicRows.Close()
	seen := map[string]struct{}{}
	for topicRows.Next() {
		var raw string
		if err := topicRows.Scan(&raw); err != nil {
			return p, nil
		}
		var topics []string
		if json.Unmarshal([]byte(raw), &topics) != nil {
			continue
		}
		for _, t := range topics {
			t = strings.TrimSpace(t)
			if t == "" {
				continue
			}
			if _, ok := seen[t]; ok {
				continue
			}
			seen[t] = struct{}{}
			p.Topics = append(p.Topics, t)
		}
	}
	if len(p.Topics) > 20 {
		p.Topics = p.Topics[:20]
	}
	return p, nil
}

type scoreItem struct {
	ItemID int64
	Score  float64
	Reason string
	Tags   []string
}

// ScoreBatch 为一批条目打分；client 为 nil 时返回空结果（调用方回退）。
func ScoreBatch(client *llm.Client, profile InterestProfile, items []Item) (map[int64]scoreItem, error) {
	out := map[int64]scoreItem{}
	if client == nil || len(items) == 0 {
		return out, nil
	}
	payloadItems := make([]map[string]any, 0, len(items))
	for _, it := range items {
		payloadItems = append(payloadItems, map[string]any{
			"id":      it.ID,
			"source":  it.FeedName,
			"title":   it.Title,
			"excerpt": textutil.Truncate(it.Body, 600, "…"),
		})
	}
	body, err := json.MarshalIndent(map[string]any{
		"interest": map[string]any{
			"recent_memories": []string{}, // N-3 隐私：不再把记忆标题/摘要发送到云端，仅用主题词
			"recent_topics":   profile.Topics,
			"care_topics":     profile.InterestWords,
			"avoid_topics":    profile.BlockedWords,
		},
		"items": payloadItems,
	}, "", "  ")
	if err != nil {
		return out, err
	}
	raw, err := client.CompleteJSON(scoreSystem, string(body), config.AgentMaxTokens, nil)
	if err != nil {
		return out, err
	}
	data, ok := raw.(map[string]any)
	if !ok {
		return out, fmt.Errorf("打分类结果不是 JSON 对象")
	}
	list, ok := data["items"].([]any)
	if !ok {
		return out, fmt.Errorf("打分类结果缺少 items")
	}
	valid := make(map[int64]struct{}, len(items))
	for _, it := range items {
		valid[it.ID] = struct{}{}
	}
	for _, entry := range list {
		obj, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		id, ok := asInt64(obj["id"])
		if !ok {
			continue
		}
		if _, ok := valid[id]; !ok {
			continue
		}
		score, ok := asFloat(obj["score"])
		if !ok {
			continue
		}
		if score < 0 {
			score = 0
		}
		if score > 1 {
			score = 1
		}
		out[id] = scoreItem{
			ItemID: id,
			Score:  score,
			Reason: textutil.CleanString(obj["reason"]),
			Tags:   toStrings(obj["tags"]),
		}
	}
	return out, nil
}

func asInt64(v any) (int64, bool) {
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
		var f float64
		if _, err := fmt.Sscan(x, &f); err == nil {
			return f, true
		}
	}
	return 0, false
}

func toStrings(v any) []string {
	raw, ok := v.([]any)
	if !ok {
		return []string{}
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		s := strings.TrimSpace(textutil.CleanString(item))
		if s != "" {
			out = append(out, textutil.Truncate(s, 20, "…"))
		}
	}
	return out
}

// SortByScore 按分数降序，稳定排序。
func SortByScore(items []Item) {
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Score != items[j].Score {
			return items[i].Score > items[j].Score
		}
		return items[i].PublishedAt > items[j].PublishedAt
	})
}
