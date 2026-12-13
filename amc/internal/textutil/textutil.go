// Package textutil 提供空白规范化、截断、相似度与长文切块。
package textutil

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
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
//
// 复杂度：单次 []rune 转换 + 索引切片，整体 O(n)。旧实现在循环里反复
// len([]rune(paragraph)) / []rune(paragraph)[maxChars:]，对单段落长文是 O(n²)，
// 一个几十 KB 的 DOCX 就能把 UI 卡住几分钟（导入路径的真实瓶颈）。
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
	runes := []rune(text)
	var chunks []string
	current := make([]rune, 0, maxChars+1)
	flush := func() {
		if len(current) > 0 {
			chunks = append(chunks, string(current))
			current = current[:0]
		}
	}
	for _, span := range paragraphSpans(runes) {
		para := trimRunes(runes[span.start:span.end])
		for len(para) > maxChars {
			cut := lastSentenceCutRunes(para, maxChars)
			var piece []rune
			if cut < maxChars/3 {
				piece = trimRunes(para[:maxChars])
				para = para[maxChars:]
			} else {
				piece = trimRunes(para[:cut+1])
				para = para[cut+1:]
			}
			flush()
			if len(piece) > 0 {
				chunks = append(chunks, string(piece))
			}
		}
		para = trimRunes(para)
		if len(para) == 0 {
			continue
		}
		if len(current) == 0 {
			current = append(current, para...)
		} else if len(current)+2+len(para) <= maxChars {
			current = append(current, '\n', '\n')
			current = append(current, para...)
		} else {
			flush()
			current = append(current, para...)
		}
	}
	flush()
	return chunks
}

// span 是 rune 切片上的半开区间。
type span struct{ start, end int }

// paragraphSpans 找出以空行分隔的段落区间。
//
// 判定规则等价于旧实现里的 \n\s*\n：换行之后只允许夹水平空白，再出现一个换行才算段落边界。
//
// 这里必须用 isSpaceRune 而不是 isBlankRune：后者把 '\n' 也算空白，会让下面的 j 循环
// 把第二个换行一起吃掉，于是 runes[j] != '\n' 恒真、continue 永远执行，
// append 与 start = k 全部变成死代码，整篇文档只返回一个区间（段落切分被静默禁用）。
func paragraphSpans(runes []rune) []span {
	out := make([]span, 0, 8)
	start := 0
	for i := 0; i < len(runes); i++ {
		if runes[i] != '\n' {
			continue
		}
		j := i + 1
		// 只跳水平空白：遇到 '\n' 必须停下，那是段落边界的第二个换行。
		for j < len(runes) && isSpaceRune(runes[j]) {
			j++
		}
		if j >= len(runes) || runes[j] != '\n' {
			continue
		}
		out = append(out, span{start, i})
		// 边界之后把整段空白（含连续换行）都吃掉，让下一段从正文开始。
		k := j + 1
		for k < len(runes) && isBlankRune(runes[k]) {
			k++
		}
		start = k
		i = k - 1
	}
	if start < len(runes) {
		out = append(out, span{start, len(runes)})
	}
	return out
}

// isSpaceRune 判断水平空白（不含换行）。段落边界判定专用。
//
// 用 unicode.IsSpace 而不是手写 ASCII 集合：全角空格（U+3000）、不换行空格（U+00A0）
// 在中文文本里很常见，漏掉它们会让 trimRunes 留下看不见的首尾空白——
// 之后做相似度、去重、占位符匹配时，会把「看起来一模一样」的两段判成不一样。
// 判定口径与 paraRe（\n\s*\n）一致。
func isSpaceRune(r rune) bool {
	return r != '\n' && unicode.IsSpace(r)
}

// isBlankRune 判断任意空白（含换行）。首尾修剪与边界后跳空专用。
func isBlankRune(r rune) bool {
	return unicode.IsSpace(r)
}

// trimRunes 去掉首尾空白（返回原切片的子切片，不复制）。
func trimRunes(runes []rune) []rune {
	start, end := 0, len(runes)
	for start < end && isBlankRune(runes[start]) {
		start++
	}
	for end > start && isBlankRune(runes[end-1]) {
		end--
	}
	return runes[start:end]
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

func lastSentenceCutRunes(runes []rune, limit int) int {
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