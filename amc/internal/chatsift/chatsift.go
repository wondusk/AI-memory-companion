// Package chatsift 对聊天消息做纯本地的重要性打分（无网络、无 LLM），
// 用于「读取聊天窗口」时决定哪些消息值得写入记忆库。
//
// 规则移植自 Python 版 backend/highpriority_filter.py：
//   - 基础分来自长度与内容密度；
//   - 加分来自链接 / 数字 / 动作词 / 时间词、重点群、关注人、高优先级词；
//   - 明显闲聊（短招呼、表情、打卡）直接判 0。
package chatsift

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// 明显闲聊 / 打卡 / 表情，命中则判 0。
var lowValuePatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)^(收到|好的|ok|好嘞|嗯嗯?|谢谢?|感谢|赞|cool|nice|加一|\+1|顶)$`),
	regexp.MustCompile(`^\d*\s*(收|打卡|签到|已读|已看)$`),
	regexp.MustCompile(`^(早上好|晚上好|中午好|晚安|早安|午安)$`),
	regexp.MustCompile(`(今日打卡|每日打卡)`),
}

// 高价值特征：出现就加分。
var highValuePatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)https?://\S+`),
	regexp.MustCompile(`\b\d{1,3}(?:,\d{3})+\b`),
	regexp.MustCompile(`(?i)\b\d+(?:\.\d+)?\s*(%|万|亿|元|人|天|版本|GB|TB|M|K)\b`),
	regexp.MustCompile(`(更新|升级|发布|上线|开售|降价|涨价|融资|收购|合并|裁员|召回|漏洞|修复)`),
	regexp.MustCompile(`(?i)(今天|明天|本周|下周|截止|截点|deadline|ddl)`),
}

// DefaultPriorityWords 是默认高优先级主题词。
var DefaultPriorityWords = []string{
	"AI", "人工智能", "大模型", "模型", "算法", "初创", "融资", "招聘",
	"会议", "报告", "论文", "教程", "源码", "开源", "github",
	"重要", "紧急", "注意", "提醒", "别忘了", "务必",
}

// singleStop 是用于算密度时扣除的单字停用词（多字词不会命中单字）。
var singleStop = map[rune]bool{
	'的': true, '了': true, '吗': true, '吧': true, '呢': true, '啊': true,
	'哦': true, '嗯': true, '是': true, '在': true, '有': true, '也': true,
	'就': true, '都': true, '和': true, '与': true, '而': true, '或': true,
	'及': true, '被': true, '把': true, '让': true, '对': true, '从': true, '到': true,
}

// Rules 是一次打分使用的配置。
type Rules struct {
	Groups        []string
	Contacts      []string
	PriorityWords []string
	LowValue      bool
}

// DefaultRules 返回默认规则（带默认高优先级词，开启闲聊丢弃）。
func DefaultRules() Rules {
	return Rules{
		PriorityWords: append([]string(nil), DefaultPriorityWords...),
		LowValue:      true,
	}
}

// Scored 是一条通过筛选的消息。
type Scored struct {
	Text        string  `json:"text"`
	Importance  float64 `json:"importance"`
	Fingerprint string  `json:"fingerprint"`
}

// spaceBetweenCJK 匹配两个中/日/韩字符之间的空白（Windows 系统 OCR 常逐字插空格）。
var spaceBetweenCJK = regexp.MustCompile(`([\x{3400}-\x{4DBF}\x{4E00}-\x{9FFF}\x{3040}-\x{30FF}\x{AC00}-\x{D7AF}])\s+([\x{3400}-\x{4DBF}\x{4E00}-\x{9FFF}\x{3040}-\x{30FF}\x{AC00}-\x{D7AF}])`)

// dupPunct 折叠 OCR 重复标点：`， ，`→`，`、`： ：`→`：`、`。。`→`。` 等。
var dupPunct = regexp.MustCompile(`([，。！？：；、,\.!\?:;])(?:\s*[，。！？：；、,\.!\?:;])+`)

// punctCJKSpace 去掉全角标点前后的多余空格（如「升级 ，」→「升级，」、「： 据」→「：据」）。
var punctCJKSpace = regexp.MustCompile(`\s*([，。！？：；、])\s*`)

func normalizeSpace(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	// 反复折叠「汉字 空格 汉字」，处理 OCR 逐字插空格（每次只合一对，故循环到稳定）。
	for i := 0; i < 8; i++ {
		next := spaceBetweenCJK.ReplaceAllString(s, "$1$2")
		if next == s {
			break
		}
		s = next
	}
	// 折叠重复标点（OCR 常把「，」识别成「， ，」）。
	s = dupPunct.ReplaceAllString(s, "$1")
	// 中文全角标点后不应留空格（OCR 逐字空格在标点处残留）。
	s = punctCJKSpace.ReplaceAllString(s, "$1")
	return s
}

func densityFactor(text string) float64 {
	kept := 0
	for _, r := range text {
		if unicode.IsSpace(r) {
			continue
		}
		if singleStop[r] {
			continue
		}
		kept++
	}
	v := float64(kept) / 40.0
	if v > 1.0 {
		v = 1.0
	}
	return v
}

func anyMatch(patterns []*regexp.Regexp, text string) bool {
	for _, p := range patterns {
		if p.MatchString(text) {
			return true
		}
	}
	return false
}

// Score 返回一条消息的 0~1 重要度分。
func (r Rules) Score(text, group, sender string) float64 {
	t := normalizeSpace(text)
	low := strings.ToLower(t)

	if r.LowValue && anyMatch(lowValuePatterns, t) {
		return 0
	}

	score := 0.35 * densityFactor(t)

	highHits := 0
	for _, p := range highValuePatterns {
		if p.MatchString(t) {
			highHits++
		}
	}
	score += 0.3 * minf(1.0, float64(highHits)/2.0)

	if group != "" && containsAnyFold(group, r.Groups) {
		score += 0.2
	}
	if sender != "" && containsAnyFold(sender, r.Contacts) {
		score += 0.2
	}
	if hits := countPriority(low, r.PriorityWords); hits > 0 {
		score += 0.15 * minf(1.0, float64(hits))
	}

	switch n := len([]rune(t)); {
	case n <= 2:
		score *= 0.3
	case n < 10:
		score *= 0.7
	}

	return clamp01(score)
}

// 界面/系统噪声：时间分隔、星期、系统提示、入群/撤回、纯符号等，直接丢弃。
var noisePatterns = []*regexp.Regexp{
	regexp.MustCompile(`^\d{4}[-/年]\d{1,2}[-/月]\d{1,2}日?$`),
	regexp.MustCompile(`^\d{1,2}[:：]\d{2}(?::\d{2})?$`),
	regexp.MustCompile(`^(昨天|前天|今天|星期[一二三四五六日天]|周[一二三四五六日天])$`),
	regexp.MustCompile(`^(\d{4}[-/年]\d{1,2}[-/月]\d{1,2}日?\s+)?(上午|下午|中午|晚上)?\s*\d{1,2}[:：]\d{2}$`),
	regexp.MustCompile(`^(你|你们|我|.*)撤回了一条消息`),
	regexp.MustCompile(`^.*加入了群聊`),
	regexp.MustCompile(`^.*邀请.*加入了?群聊`),
	regexp.MustCompile(`^.*(拍了拍|拍了拍你)`),
	regexp.MustCompile(`^(该消息已过期|对方正在输入\.*|消息已发出.*)$`),
	regexp.MustCompile(`^[=\-_*·•.。…、\s]{3,}$`),
}

// ParseCaptures 把多页 OCR 文本解析成干净消息：去空行、跳过界面噪声、去掉重复的相邻短碎片。
// 返回去重（按内容）后的消息文本，保持首次出现顺序。
func ParseCaptures(captures []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(captures)*6)
	for _, page := range captures {
		for _, line := range strings.Split(page, "\n") {
			// 先归一化：折叠 OCR 逐字空格，让展示文本、打分、指纹一致。
			line = normalizeSpace(line)
			if len([]rune(line)) < 3 {
				continue
			}
			if isNoise(line) {
				continue
			}
			key := strings.Join(strings.Fields(line), "")
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, line)
		}
	}
	return out
}

func isNoise(line string) bool {
	for _, p := range noisePatterns {
		if p.MatchString(line) {
			return true
		}
	}
	return false
}

// CandidatesFromCaptures 把多页 OCR 文本解析成消息，逐条打分、去重、按分数降序返回 >= min 的候选。
func CandidatesFromCaptures(captures []string, min float64, r Rules) []Scored {
	lines := foldFragments(ParseCaptures(captures))
	out := make([]Scored, 0, len(lines))
	for _, line := range lines {
		score := r.Score(line, "", "")
		if score < min {
			continue
		}
		out = append(out, Scored{Text: line, Importance: score, Fingerprint: Fingerprint(line, "", "")})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Importance > out[j].Importance })
	return out
}

// foldFragments 折叠被重复 OCR 出来的短碎片：若某行是另一更长行的连续子串（去空白后），
// 且自身较短，则认为它是同一条消息被换行/多页切出的片段，丢弃短的那行，保留完整行。
// 仅做「包含」折叠、不做相邻硬拼，避免把不同消息错误粘连。
func foldFragments(lines []string) []string {
	keys := make([]string, len(lines))
	for i, l := range lines {
		keys[i] = strings.Join(strings.Fields(l), "")
	}
	drop := make([]bool, len(lines))
	for i := range lines {
		if len([]rune(keys[i])) < 4 {
			continue
		}
		for j := range lines {
			if i == j || drop[i] {
				continue
			}
			// i 比 j 短，且是 j 的子串 → 丢弃 i
			if len([]rune(keys[i])) < len([]rune(keys[j])) && strings.Contains(keys[j], keys[i]) {
				drop[i] = true
				break
			}
		}
	}
	out := make([]string, 0, len(lines))
	for i, l := range lines {
		if !drop[i] {
			out = append(out, l)
		}
	}
	return out
}

// fingerprintReplacer 归一化易混淆的全角/半角符号（OCR 常把 : / . 识别成全角），
// 包级只创建一次，避免每条消息重复构造 Replacer。
var fingerprintReplacer = strings.NewReplacer("：", ":", "／", "/", "．", ".")

// Fingerprint 生成稳定指纹：同一消息无论何时 OCR 到都对应同一指纹。
func Fingerprint(text, group, sender string) string {
	compact := strings.Join(strings.Fields(normalizeSpace(text)), "")
	// 指纹阶段归一化易混淆的全角/半角符号，避免同一消息产生多份指纹。
	compact = fingerprintReplacer.Replace(compact)
	compact = strings.ToLower(compact)
	raw := group + "|" + sender + "|" + compact
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func containsAnyFold(hay string, needles []string) bool {
	h := strings.ToLower(hay)
	for _, n := range needles {
		if n == "" {
			continue
		}
		if strings.Contains(h, strings.ToLower(n)) {
			return true
		}
	}
	return false
}

func countPriority(lowText string, words []string) int {
	n := 0
	for _, w := range words {
		if w == "" {
			continue
		}
		if strings.Contains(lowText, strings.ToLower(w)) {
			n++
		}
	}
	return n
}

func minf(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
