// Package transcript 对语音转写结果做成句纠错。
//
// 背景：离线 ASR（如 Vosk 小模型）对同音字、专业术语和标点的识别准确率有限。
// 直接用大模型改写容易「越改越错」，因此这里采用保守策略：
//   - 只发送最近若干句上下文，提示词要求仅修正明显的同音字/术语与标点；
//   - 不做增删句子，长度变化超阈值即拒绝采用；
//   - 数字、英文缩写、引号内内容必须保持原样；
//   - 调用失败或校验不通过时，原样返回输入。
package transcript

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"amc/internal/privacy"
)

// Completer 是纠错依赖的最小 LLM 接口，便于测试与替换。
type Completer interface {
	Complete(system, user string, maxTokens int, thinking map[string]any) (string, error)
}

// 送进来的文本已经过 redactForCloud：里面是 [人物1] 这类占位符，也可能带
// [L人物1] 这种字面量形态。校对器「只改错别字」的本能很容易把它们当成错字改掉，
// 所以必须拼上统一的占位符规则。
const systemPrompt = `你是语音转写校对器。输入是离线语音识别得到的课堂/会议文字，可能有同音字错误、错别字与缺失标点。

规则：
1. 只修正明显的同音字、错别字、专业术语写法与句读标点。
2. 禁止增删句子、改写语气、总结或扩写；保持原意与原顺序。
3. 数字、英文缩写、人名、引号内的内容必须原样保留。
4. 若无法确定，宁可不动。
5. 只输出校对后的文字本身，不要解释、不要加引号或 Markdown。` + privacy.PlaceholderRule

// Options 控制纠错行为。
type Options struct {
	ContextLines int     // 携带的上下文行数，默认 8
	MaxRuneDelta float64 // 允许的最大相对长度变化，默认 0.35
	MaxTokens    int     // 输出上限，默认 320
}

func (o Options) withDefaults() Options {
	if o.ContextLines <= 0 {
		o.ContextLines = 8
	}
	if o.MaxRuneDelta <= 0 {
		o.MaxRuneDelta = 0.35
	}
	if o.MaxTokens <= 0 {
		o.MaxTokens = 320
	}
	return o
}

var (
	reEnglishWord = regexp.MustCompile(`[A-Za-z][A-Za-z0-9_\-]+`)
	reNumber      = regexp.MustCompile(`\d+(\.\d+)?`)
	reQuote       = regexp.MustCompile(`[“"'「『][^”"'」』]{1,40}[”"'」』]`)
)

// Correct 对 current 句做纠错；history 是之前的若干句（旧→新）。
// 返回纠错后的文本与是否采纳；不采纳时返回原句。
func Correct(ctx context.Context, c Completer, history []string, current string, opt Options) (string, bool) {
	current = strings.TrimSpace(current)
	if c == nil || current == "" {
		return current, false
	}
	opt = opt.withDefaults()
	if err := ctx.Err(); err != nil {
		return current, false
	}

	hist := trimHistory(history, opt.ContextLines)
	var b strings.Builder
	if len(hist) > 0 {
		b.WriteString("前文：\n")
		for _, line := range hist {
			b.WriteString(line)
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}
	b.WriteString("待校对：\n")
	b.WriteString(current)

	out, err := c.Complete(systemPrompt, b.String(), opt.MaxTokens, nil)
	if err != nil {
		return current, false
	}
	candidate := cleanModelOutput(out)
	if candidate == "" || !acceptable(current, candidate, opt.MaxRuneDelta) {
		return current, false
	}
	return candidate, true
}

// trimHistory 取最近 n 句，并丢弃空行。
func trimHistory(history []string, n int) []string {
	var cleaned []string
	for _, h := range history {
		if h = strings.TrimSpace(h); h != "" {
			cleaned = append(cleaned, h)
		}
	}
	if len(cleaned) > n {
		cleaned = cleaned[len(cleaned)-n:]
	}
	return cleaned
}

// cleanModelOutput 去掉模型常见的包裹：首尾引号、代码块、解释前缀。
func cleanModelOutput(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		if idx := strings.Index(s, "\n"); idx >= 0 {
			s = s[idx+1:]
		}
		s = strings.TrimSuffix(strings.TrimSpace(s), "```")
	}
	// 模型偶尔会把整体加引号。
	for _, pair := range [][2]string{{"“", "”"}, {"\"", "\""}, {"「", "」"}, {"『", "』"}} {
		if strings.HasPrefix(s, pair[0]) && strings.HasSuffix(s, pair[1]) && len(s) > len(pair[0])+len(pair[1]) {
			if !strings.Contains(s[len(pair[0]):len(s)-len(pair[1])], pair[0]) {
				s = s[len(pair[0]) : len(s)-len(pair[1])]
			}
		}
	}
	if idx := strings.IndexAny(s, "\n"); idx >= 0 {
		// 只取第一段正文，避免把解释一起收进来。
		s = s[:idx]
	}
	return strings.TrimSpace(s)
}

// acceptable 校验纠错结果是否属于「保守修改」，防止模型改写或扩写。
func acceptable(orig, cand string, maxDelta float64) bool {
	or, cr := utf8.RuneCountInString(orig), utf8.RuneCountInString(cand)
	if cr == 0 {
		return false
	}
	delta := float64(absInt(cr-or)) / float64(or)
	if delta > maxDelta {
		return false
	}
	// 数字与英文缩写必须完整保留，模型乱改术语/公式多半在这里暴露。
	if !supersetMultiset(orig, cand, reNumber) {
		return false
	}
	if !supersetMultiset(orig, cand, reEnglishWord) {
		return false
	}
	return true
}

// supersetMultiset 检查 re 在 orig 中匹配到的每个词元，在 cand 中都至少出现一次。
func supersetMultiset(orig, cand string, re *regexp.Regexp) bool {
	want := map[string]bool{}
	for _, m := range re.FindAllString(orig, -1) {
		want[strings.ToLower(m)] = true
	}
	if len(want) == 0 {
		return true
	}
	have := map[string]bool{}
	for _, m := range re.FindAllString(cand, -1) {
		have[strings.ToLower(m)] = true
	}
	for k := range want {
		if !have[k] {
			return false
		}
	}
	return true
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// ErrDisabled 表示当前未配置可用的纠错模型。
var ErrDisabled = fmt.Errorf("未配置可用的转写纠错模型")

// Guard 是便捷包装：当 completer 为 nil 时直接原样返回。
func Guard(ctx context.Context, c Completer, history []string, current string, opt Options) string {
	out, _ := Correct(ctx, c, history, current, opt)
	return out
}
