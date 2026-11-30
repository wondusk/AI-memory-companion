// Package textutil 提供空白规范化、截断、相似度与长文切块。
package textutil

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	spaceRe     = regexp.MustCompile(`\s+`)
	paraRe      = regexp.MustCompile(`\n\s*\n`)
	wordRe      = regexp.MustCompile(`[a-z0-9]+`)
	sentenceSet = "。！？.!?"
)

// NormalizeSpace 把任意空白折叠成单个空格并去掉首尾空白。
func NormalizeSpace(text string) string {
	return strings.TrimSpace(spaceRe.ReplaceAllString(text, " "))
}

// Truncate 按字符（rune）数截断；超长时保留 suffix。
func Truncate(text string, limit int, suffix string) string {
	text = NormalizeSpace(text)
	if limit <= 0 {
		return ""
	}
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	suf := []rune(suffix)
	if len(suf) >= limit {
		return string(runes[:limit])
	}
	return string(runes[:limit-len(suf)]) + suffix
}

// SummarizeText 生成节点索引用的本地摘要。
func SummarizeText(text string, limit int) string {
	return Truncate(text, limit, "…")
}

// Tokens 生成字符 bigram + 英文/数字词集合。
func Tokens(text string) map[string]struct{} {
	compact := strings.ToLower(strings.Join(strings.Fields(text), ""))
	runes := []rune(compact)
	out := make(map[string]struct{})
	for i := 0; i+1 < len(runes); i++ {
		out[string(runes[i:i+2])] = struct{}{}
	}
	for _, w := range wordRe.FindAllString(compact, -1) {
		out[w] = struct{}{}
	}
	return out
}

// Similarity 计算字符 bigram 的 Jaccard 相似度。
func Similarity(a, b string) float64 {
	ta, tb := Tokens(a), Tokens(b)
	if len(ta) == 0 || len(tb) == 0 {
		return 0
	}
	inter := 0
	for k := range ta {
		if _, ok := tb[k]; ok {
			inter++
		}
	}
	union := len(ta) + len(tb) - inter
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

// SplitText 按段落把长文切成不超过 maxChars 的块，尽量在句末断开。
func SplitText(text string, maxChars int) []string {
	if maxChars <= 0 {
		return nil
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	var chunks []string
	var current string
	flush := func() {
		if current != "" {
			chunks = append(chunks, current)
			current = ""
		}
	}
	parts := paraRe.Split(text, -1)
	for _, raw := range parts {
		paragraph := strings.TrimSpace(raw)
		for runeLen(paragraph) > maxChars {
			cut := lastSentenceCut(paragraph, maxChars)
			var piece string
			if cut < maxChars/3 {
				piece = strings.TrimSpace(string([]rune(paragraph)[:maxChars]))
				paragraph = strings.TrimSpace(string([]rune(paragraph)[maxChars:]))
			} else {
				runes := []rune(paragraph)
				piece = strings.TrimSpace(string(runes[:cut+1]))
				paragraph = strings.TrimSpace(string(runes[cut+1:]))
			}
			flush()
			if piece != "" {
				chunks = append(chunks, piece)
			}
		}
		if paragraph == "" {
			continue
		}
		if current == "" {
			current = paragraph
		} else if runeLen(current)+2+runeLen(paragraph) <= maxChars {
			current += "\n\n" + paragraph
		} else {
			flush()
			current = paragraph
		}
	}
	flush()
	return chunks
}

// Score 混合检索评分：字符 bigram + 词项覆盖 + 标题命中加成。
// 比裸 bigram Jaccard 更重语义关键词，适合短查询检索长记忆。
func Score(query, title, summary string) float64 {
	q := strings.TrimSpace(strings.ToLower(query))
	if q == "" {
		return 0
	}
	hay := strings.ToLower(title + " " + summary)
	base := Similarity(query, title+" "+summary)

	terms := termList(q)
	if len(terms) > 0 {
		hit := 0
		for _, t := range terms {
			if strings.Contains(hay, t) {
				hit++
			}
		}
		base = 0.65*base + 0.25*(float64(hit)/float64(len(terms)))
	}
	if strings.Contains(strings.ToLower(title), q) {
		base += 0.1
	}
	if base > 1 {
		base = 1
	}
	return base
}

// termList 把查询拆成中文二元组与英文/数字词。
func termList(text string) []string {
	var out []string
	seen := map[string]struct{}{}
	var han []rune
	flushHan := func() {
		for i := 0; i+1 < len(han); i++ {
			t := string(han[i : i+2])
			if _, ok := seen[t]; !ok {
				seen[t] = struct{}{}
				out = append(out, t)
			}
		}
		han = han[:0]
	}
	for _, r := range []rune(text) {
		if r >= 0x3400 && r <= 0x9FFF || (r >= 0xF900 && r <= 0xFAFF) {
			han = append(han, r)
			continue
		}
		flushHan()
	}
	flushHan()
	for _, w := range wordRe.FindAllString(text, -1) {
		if len(w) < 2 {
			continue
		}
		if _, ok := seen[w]; ok {
			continue
		}
		seen[w] = struct{}{}
		out = append(out, w)
	}
	return out
}

func runeLen(s string) int { return len([]rune(s)) }

// CleanString 把任意 JSON 值转为去空白字符串。
func CleanString(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

func lastSentenceCut(s string, limit int) int {
	runes := []rune(s)
	end := limit
	if end > len(runes) {
		end = len(runes)
	}
	best := -1
	for i := 0; i < end; i++ {
		for _, mark := range sentenceSet {
			if runes[i] == mark {
				best = i
			}
		}
	}
	return best
}