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
	idCardRe   = regexp.MustCompile(`\d{17}[\dXx]`)
	bankRe     = regexp.MustCompile(`\d{16,19}`)
	phoneRe    = regexp.MustCompile(`1[3-9]\d{9}`)
	emailRe    = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	bank19Re   = regexp.MustCompile(`\d{19}`)
	passportRe = regexp.MustCompile(`\b[EGD]\d{8}\b`)
	ipv4Re     = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
	orgAddrRe  = regexp.MustCompile(`\p{Han}{2,}(?:省|市|区|县|镇|乡|路|街|号|大道|小区|公司|集团|大学|学院|医院|银行|酒店|大厦)`)

	// IBAN：2 位国家 + 2 位校验 + 11~30 位字母数字，允许空格/横线分组。
	ibanRe = regexp.MustCompile(`\b[A-Z]{2}\d{2}(?:[ \-]?[A-Z0-9]){11,30}\b`)
	// 文本中自带的占位符形状：不可信字面量，必须与本次分配的占位符隔离。
	placeholderRe = regexp.MustCompile(`\[(人物|手机|邮箱|身份证|未知)\d+\]`)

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
//
// 与 Mask 共用同一套数字扫描逻辑，因此「138 1234 5678」「6222-0212-3456-7890」
// 这类分段写法同样会被处理；另外补上密钥/JWT 规则（原先只有采集行丢弃会拦）。
func ScrubPII(text string) string {
	if text == "" {
		return text
	}
	text = secretRe.ReplaceAllString(text, "[secret]")
	text = emailRe.ReplaceAllString(text, "[email]")
	text = ibanRe.ReplaceAllString(text, "[card]")
	text = scrubDigitRuns(text)
	text = passportRe.ReplaceAllString(text, "[id]")
	text = ipv4Re.ReplaceAllString(text, "[ip]")
	text = orgAddrRe.ReplaceAllString(text, "[地点]")
	return text
}

// scrubDigitRuns 按「数字连续段」识别手机号/身份证/银行卡并打标签。
func scrubDigitRuns(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	for i := 0; i < len(text); {
		if !isDigitByte(text[i]) {
			b.WriteByte(text[i])
			i++
			continue
		}
		end, digits := digitRun(text, i)
		kind, tail := classifyDigitRun(digits)
		if kind == "id_card" && tail {
			if end < len(text) && (text[end] == 'X' || text[end] == 'x') {
				end++
			} else {
				kind = "bank"
			}
		}
		switch kind {
		case "phone":
			b.WriteString("[phone]")
		case "id_card":
			b.WriteString("[id]")
		case "bank":
			b.WriteString("[card]")
		default:
			b.WriteString(text[i:end])
		}
		i = end
	}
	return b.String()
}

// digitRun 从 start 开始扫描「数字 + 分隔符」段，返回结束下标与纯数字字节。
func digitRun(text string, start int) (int, []byte) {
	digits := make([]byte, 0, 20)
	j := start
	for j < len(text) {
		c := text[j]
		if isDigitByte(c) {
			digits = append(digits, c)
			j++
			continue
		}
		if isDigitSeparator(c) && j+1 < len(text) && isDigitByte(text[j+1]) {
			j++
			continue
		}
		break
	}
	return j, digits
}

// classifyDigitRun 判断数字串的敏感类型；tail=true 表示需要再看后面是否跟 X/x
// 才能确定（17 位 + X = 18 位身份证，否则按银行卡处理）。
func classifyDigitRun(digits []byte) (kind string, tail bool) {
	n := len(digits)
	switch {
	case n == 11 && isCNMobile(digits):
		return "phone", false
	case n == 13 && digits[0] == '8' && digits[1] == '6' && isCNMobile(digits[2:]):
		// +86 前缀的手机号
		return "phone", false
	case n == 15 || n == 18:
		return "id_card", false
	case n == 17:
		return "id_card", true
	case n >= 13 && n <= 19:
		return "bank", false
	}
	return "", false
}

// isCNMobile 判断 11 位纯数字是否为大陆手机号。
func isCNMobile(d []byte) bool {
	return len(d) == 11 && d[0] == '1' && d[1] >= '3' && d[1] <= '9'
}

// sensitiveRes 是「整行丢弃」与「日志替换」共用的高敏特征。
var sensitiveRes = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(password|passwd|pwd|密码|口令)`),
	regexp.MustCompile(`\bsk-[A-Za-z0-9_\-]{16,}\b`),
	regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
	regexp.MustCompile(`\bghp_[A-Za-z0-9]{20,}\b`),
	regexp.MustCompile(`\beyJ[A-Za-z0-9_\-]{10,}(\.[A-Za-z0-9_\-]{10,}){2}\b`),
	regexp.MustCompile(`BEGIN [A-Z ]*PRIVATE KEY`),
}

// secretRe 是要素级替换用的密钥/令牌规则（比 sensitiveRes 少掉「password 关键词」，
// 关键词只用于整行判定，避免把正常句子里的 “密码” 二字也打码）。
var secretRe = regexp.MustCompile(`(?i)(\b(sk|rk|pk)-[A-Za-z0-9_\-]{16,}\b|\bAKIA[0-9A-Z]{16}\b|\bghp_[A-Za-z0-9]{20,}\b|\beyJ[A-Za-z0-9_\-]{10,}(?:\.[A-Za-z0-9_\-]{10,}){2}\b|-----BEGIN [A-Z ]*PRIVATE KEY-----)`)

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

	// 文本自带的占位符形状不可信：没有真实值支撑的（existing 里没有的）一律改成
	// [L人物1] 这样的字面量形态，避免被本次分配的同名占位符「借用」成真实身份。
	text = escapeLiteralPlaceholders(text, taken)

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

	text = emailRe.ReplaceAllStringFunc(text, func(m string) string {
		return placeholder("email", m)
	})
	// IBAN 先于数字段处理，否则分组后的数字会被误判成卡号。
	text = ibanRe.ReplaceAllStringFunc(text, func(m string) string {
		return placeholder("unknown", m)
	})
	// 数字段：身份证 / 银行卡 / 手机号（含空格、横线、不换行空格分组）。
	text = maskDigitRuns(text, placeholder)
	// 补充：护照号与 IPv4 也做占位符化（无中文 NER，姓名/地址仍需 knownNames 或后续模型）。
	text = replaceWithBoundary(text, passportRe, func(m string) string {
		return placeholder("id_card", m)
	})
	text = replaceWithBoundary(text, ipv4Re, func(m string) string {
		return placeholder("phone", m)
	})
	// 机构/地址启发式脱敏（orgAddrRe）只在 ScrubPII（日志）里做，这里刻意不做。
	//
	// 原因：它的前缀是 \p{Han}{2,}，任意两个汉字都能凑成匹配，误报率极高——
	// 「我的手机号」「订单号」「微信号」「车牌号」「招商银行」「超市」「马路」「思路」
	// 「地区」「节省」都会被换成 [未知N]。写进记忆正文就是永久损坏用户数据，
	// 而它真正想拦的地址/机构并不是身份标识符（姓名、手机号、证件号才是），
	// 保护收益远低于误报代价。日志里过度脱敏只是难看，不会丢数据，所以保留。
	//
	// 真正的地址/机构脱敏需要中文 NER，见上方 knownNames 说明。
	return text, found
}

// maskDigitRuns 按数字连续段识别证件/卡号/手机号：
//   - 11 位且以 1[3-9] 开头 → 手机号占位符
//   - 15 位 / 18 位 / 17 位+X → 身份证占位符
//   - 13~19 位其余 → 银行卡，整段丢弃（不留占位符）
//
// 分隔符（空格、横线、制表、不换行空格）在判定时被忽略，原始写法保留在 raw 里。
func maskDigitRuns(text string, placeholder func(kind, real string) string) string {
	var b strings.Builder
	b.Grow(len(text))
	for i := 0; i < len(text); {
		if !isDigitByte(text[i]) {
			b.WriteByte(text[i])
			i++
			continue
		}
		end, digits := digitRun(text, i)
		kind, tail := classifyDigitRun(digits)
		if kind == "id_card" && tail {
			if end < len(text) && (text[end] == 'X' || text[end] == 'x') {
				end++
			} else {
				kind = "bank"
			}
		}
		switch kind {
		case "phone", "id_card":
			b.WriteString(placeholder(kind, text[i:end]))
		case "bank":
			// 卡号：直接丢弃，不留占位符
		default:
			b.WriteString(text[i:end])
		}
		i = end
	}
	return b.String()
}

// escapeLiteralPlaceholders 把「没有真实值支撑」的占位符字面量改成 [L人物1]；
// existing 里存在的占位符保持原样（合法的二次编辑/回灌场景），但同样登记进 taken，
// 保证本次不会分配出同名占位符。
func escapeLiteralPlaceholders(text string, taken map[string]struct{}) string {
	if !strings.Contains(text, "[") {
		return text
	}
	return placeholderRe.ReplaceAllStringFunc(text, func(m string) string {
		if _, ok := taken[m]; ok {
			return m
		}
		return "[L" + m[1:]
	})
}

func isDigitByte(c byte) bool { return c >= '0' && c <= '9' }

func isDigitSeparator(c byte) bool {
	switch c {
	case ' ', '-', '\t':
		return true
	}
	return false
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