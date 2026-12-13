// Package privacy 负责本地脱敏与采集文本清洗。
// 原始值绝不离开本机；云端只接收脱敏后的文本。
package privacy

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
)

var (
	idCardRe = regexp.MustCompile(`\d{17}[\dXx]`)
	bankRe   = regexp.MustCompile(`\d{16,19}`)
	phoneRe  = regexp.MustCompile(`1[3-9]\d{9}`)
	emailRe  = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	bank19Re = regexp.MustCompile(`\d{19}`)
	passportRe = regexp.MustCompile(`\b[EGD]\d{8}\b`)
	ipv4Re     = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
	orgAddrRe  = regexp.MustCompile(`\p{Han}{2,}(?:省|市|区|县|镇|乡|路|街|号|大道|小区|公司|集团|大学|学院|医院|银行|酒店|大厦)`)

	// 采集文本规整用的两条正则提到包级，避免每次 OCR 结果都重复编译。
	collapseSpaceRe = regexp.MustCompile(`[ \t]+`)
	collapseBlankRe = regexp.MustCompile(`\n{3,}`)
)

var kindLabels = map[string]string{
	"person":  "人物",
	"phone":   "手机",
	"email":   "邮箱",
	"id_card": "身份证",
}

var labelKinds = map[string]string{
	"人物":  "person",
	"手机":  "phone",
	"邮箱":  "email",
	"身份证": "id_card",
}

// KindOf 根据占位符前缀推断类型。
func KindOf(placeholder string) string {
	trimmed := strings.TrimPrefix(placeholder, "[")
	for label, kind := range labelKinds {
		if strings.HasPrefix(trimmed, label) {
			return kind
		}
	}
	return "unknown"
}

func nextPlaceholder(kind string, taken map[string]struct{}) string {
	label := kindLabels[kind]
	if label == "" {
		label = "未知"
	}
	for n := 1; ; n++ {
		ph := "[" + label + itoa(n) + "]"
		if _, ok := taken[ph]; !ok {
			return ph
		}
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

// ScrubPII 把日志/错误文本里的手机号、邮箱、证件号与卡号替换为标签。
func ScrubPII(text string) string {
	if text == "" {
		return text
	}
	text = emailRe.ReplaceAllString(text, "[email]")
	text = passportRe.ReplaceAllString(text, "[id]")
	text = ipv4Re.ReplaceAllString(text, "[ip]")
	text = orgAddrRe.ReplaceAllString(text, "[地点]")
	text = bank19Re.ReplaceAllString(text, "[card]")
	text = idCardRe.ReplaceAllString(text, "[id]")
	text = bankRe.ReplaceAllString(text, "[card]")
	text = phoneRe.ReplaceAllString(text, "[phone]")
	return text
}

// Mask 返回 (脱敏文本, 本次新增的 占位符→真实值)。
// existing 保证同一实体始终映射到同一占位符。
func Mask(text string, knownNames []string, existing map[string]string) (string, map[string]string) {
	if existing == nil {
		existing = map[string]string{}
	}
	realToPlaceholder := make(map[string]string, len(existing))
	taken := make(map[string]struct{}, len(existing))
	for ph, real := range existing {
		realToPlaceholder[real] = ph
		taken[ph] = struct{}{}
	}
	found := map[string]string{}

	placeholder := func(kind, real string) string {
		if ph, ok := realToPlaceholder[real]; ok {
			return ph
		}
		ph := nextPlaceholder(kind, taken)
		realToPlaceholder[real] = ph
		taken[ph] = struct{}{}
		found[ph] = real
		return ph
	}

	names := make([]string, 0, len(knownNames))
	seen := map[string]struct{}{}
	for _, n := range knownNames {
		if n == "" {
			continue
		}
		if _, ok := seen[n]; ok {
			continue
		}
		seen[n] = struct{}{}
		names = append(names, n)
	}
	sort.SliceStable(names, func(i, j int) bool {
		return len([]rune(names[i])) > len([]rune(names[j]))
	})
	for _, name := range names {
		text = strings.ReplaceAll(text, name, placeholder("person", name))
	}

	text = replaceWithBoundary(text, idCardRe, func(m string) string {
		return placeholder("id_card", m)
	})
	text = emailRe.ReplaceAllStringFunc(text, func(m string) string {
		return placeholder("email", m)
	})
	// 账号类高敏感内容直接丢弃，不留占位符
	text = replaceWithBoundary(text, bankRe, func(string) string { return "" })
	text = replaceWithBoundary(text, phoneRe, func(m string) string {
		return placeholder("phone", m)
	})
	// 补充：护照号与 IPv4 也做占位符化（无中文 NER，姓名/地址仍需 knownNames 或后续模型）。
	text = replaceWithBoundary(text, passportRe, func(m string) string {
		return placeholder("id_card", m)
	})
	text = replaceWithBoundary(text, ipv4Re, func(m string) string {
		return placeholder("phone", m)
	})
	// 机构/地址启发式脱敏（非 NER，仅前后缀规则，可能有误报/漏报）。
	text = orgAddrRe.ReplaceAllStringFunc(text, func(m string) string {
		return placeholder("unknown", m)
	})
	return text, found
}

// replaceWithBoundary 模拟 Python 的 (?<!\d)...(?!\d)：仅替换前后不紧邻数字的匹配。
func replaceWithBoundary(text string, re *regexp.Regexp, fn func(string) string) string {
	matches := re.FindAllStringIndex(text, -1)
	if len(matches) == 0 {
		return text
	}
	var b strings.Builder
	last := 0
	for _, loc := range matches {
		start, end := loc[0], loc[1]
		if start > 0 && isDigitByte(text[start-1]) {
			continue
		}
		if end < len(text) && isDigitByte(text[end]) {
			continue
		}
		if start < last {
			continue
		}
		b.WriteString(text[last:start])
		b.WriteString(fn(text[start:end]))
		last = end
	}
	b.WriteString(text[last:])
	return b.String()
}

func isDigitByte(c byte) bool { return c >= '0' && c <= '9' }

var sensitiveRes = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(password|passwd|pwd|密码|口令)`),
	regexp.MustCompile(`\bsk-[A-Za-z0-9_\-]{16,}\b`),
	regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
	regexp.MustCompile(`\bghp_[A-Za-z0-9]{20,}\b`),
	regexp.MustCompile(`\beyJ[A-Za-z0-9_\-]{10,}(\.[A-Za-z0-9_\-]{10,}){2}\b`),
	regexp.MustCompile(`BEGIN [A-Z ]*PRIVATE KEY`),
}

var (
	cardLikeRe  = regexp.MustCompile(`(?:\d[ \-]?){13,19}`)
	longTokenRe = regexp.MustCompile(`[A-Za-z0-9_\-]{32,}`)
)

// DropSensitiveLines 整行丢弃疑似密码、密钥、令牌、卡号的内容。
func DropSensitiveLines(text string) (string, int) {
	lines := strings.Split(text, "\n")
	kept := make([]string, 0, len(lines))
	dropped := 0
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			kept = append(kept, "")
			continue
		}
		if lineSensitive(line) {
			dropped++
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n"), dropped
}

func lineSensitive(line string) bool {
	for _, re := range sensitiveRes {
		if re.MatchString(line) {
			return true
		}
	}
	if hasBoundedMatch(line, cardLikeRe, func(c byte) bool {
		return c == '-' || (c >= '0' && c <= '9')
	}) {
		return true
	}
	if hasBoundedMatch(line, longTokenRe, func(c byte) bool {
		return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
	}) {
		return true
	}
	return false
}

func hasBoundedMatch(text string, re *regexp.Regexp, boundary func(byte) bool) bool {
	for _, loc := range re.FindAllStringIndex(text, -1) {
		start, end := loc[0], loc[1]
		if start > 0 && boundary(text[start-1]) {
			continue
		}
		if end < len(text) && boundary(text[end]) {
			continue
		}
		return true
	}
	return false
}

// NormalizeCapturedText 去掉中文识别结果里字符之间多余的空格。
func NormalizeCapturedText(text string) string {
	// Windows OCR 经 PowerShell 输出时是 CRLF；统一成 LF，避免 \r 混进片段与提示词。
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	runes := []rune(text)
	var out []rune
	for i, r := range runes {
		if r == ' ' || r == '\t' {
			var prev, next rune
			if len(out) > 0 {
				prev = out[len(out)-1]
			}
			if i+1 < len(runes) {
				next = runes[i+1]
			}
			if isCJK(prev) && (isCJK(next) || isCJKPunct(next)) {
				continue
			}
			if isCJKPunct(prev) && isCJK(next) {
				continue
			}
			if isOpenPunct(prev) && isCJK(next) {
				continue
			}
		}
		out = append(out, r)
	}
	s := string(out)
	s = collapseSpaceRe.ReplaceAllString(s, " ")
	s = collapseBlankRe.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}

func isCJK(r rune) bool {
	if r == 0 {
		return false
	}
	return unicode.Is(unicode.Han, r) || (r >= 0x3400 && r <= 0x4DBF) || (r >= 0xF900 && r <= 0xFAFF)
}

func isCJKPunct(r rune) bool {
	return strings.ContainsRune("，。！？；：、）】》〉」』】", r)
}

func isOpenPunct(r rune) bool {
	return strings.ContainsRune("（【《〈「『【", r)
}

// TextSimilarity 用于采集去重：去空白后的字符 bigram Jaccard。
func TextSimilarity(a, b string) float64 {
	a = strings.Join(strings.Fields(a), "")
	b = strings.Join(strings.Fields(b), "")
	if a == "" || b == "" {
		return 0
	}
	if a == b {
		return 1
	}
	ra, rb := []rune(a), []rune(b)
	if len(ra) < 2 || len(rb) < 2 {
		return 0
	}
	ga := make(map[string]struct{}, len(ra)-1)
	for i := 0; i+1 < len(ra); i++ {
		ga[string(ra[i:i+2])] = struct{}{}
	}
	gb := make(map[string]struct{}, len(rb)-1)
	for i := 0; i+1 < len(rb); i++ {
		gb[string(rb[i:i+2])] = struct{}{}
	}
	inter := 0
	for k := range ga {
		if _, ok := gb[k]; ok {
			inter++
		}
	}
	union := len(ga) + len(gb) - inter
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}
