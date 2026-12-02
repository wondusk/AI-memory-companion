package feed

import (
	"strings"

	"amc/internal/textutil"
)

// FilterConfig 是粗筛规则，纯数据，方便在设置里暴露。
type FilterConfig struct {
	Keywords []string // 命中任一关键词才保留；为空表示不过滤
	Blocked  []string // 命中任一即丢弃
	MinChars int      // 正文最短长度，默认 40
}

const defaultMinChars = 40

// Pass 报告一条条目是否应进入打分。
func (c FilterConfig) Pass(f Fetched) bool {
	body := strings.TrimSpace(f.Body)
	if len([]rune(body)) < c.effectiveMinChars() {
		return false
	}
	haystack := strings.ToLower(f.Title + "\n" + body)
	for _, b := range c.Blocked {
		b = strings.ToLower(strings.TrimSpace(b))
		if b != "" && strings.Contains(haystack, b) {
			return false
		}
	}
	if len(c.Keywords) == 0 {
		return true
	}
	for _, k := range c.Keywords {
		k = strings.ToLower(strings.TrimSpace(k))
		if k != "" && strings.Contains(haystack, k) {
			return true
		}
	}
	return false
}

func (c FilterConfig) effectiveMinChars() int {
	if c.MinChars > 0 {
		return c.MinChars
	}
	return defaultMinChars
}

// DedupByID 只按 external_id 去重。内容哈希去重会把「同一句微语 + 不同要闻」
// 或同一天多条历史事件误合并，因此只用于 RSS 类同源转载（见 Dedup）。
func DedupByID(items []Fetched) []Fetched {
	seen := make(map[string]struct{}, len(items))
	out := make([]Fetched, 0, len(items))
	for _, it := range items {
		key := it.ExternalID
		if key == "" {
			key = ContentHash(it.Title + "\n" + it.Body)
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, it)
	}
	return out
}

// Dedup 去掉同批内的重复（external_id 或内容哈希），保留先出现的。
func Dedup(items []Fetched) []Fetched {
	seenID := make(map[string]struct{}, len(items))
	seenHash := make(map[string]struct{}, len(items))
	out := make([]Fetched, 0, len(items))
	for _, it := range items {
		if it.ExternalID != "" {
			if _, ok := seenID[it.ExternalID]; ok {
				continue
			}
			seenID[it.ExternalID] = struct{}{}
		}
		hash := ContentHash(it.Title + "\n" + it.Body)
		if _, ok := seenHash[hash]; ok {
			continue
		}
		seenHash[hash] = struct{}{}
		out = append(out, it)
	}
	return out
}

// NearDuplicate 判断新条目是否与已有条目近似（同源转载）。
func NearDuplicate(a, b string) bool {
	return textutil.Similarity(a, b) >= 0.92
}
