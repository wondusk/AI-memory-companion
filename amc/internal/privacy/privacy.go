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

// PlaceholderRule 是所有云端 prompt 里关于占位符的统一说明，各 prompt 末尾直接拼接。
//
// 为什么要有这一条：Mask 会把「文本自带的、没有真实值支撑的」占位符形状改写成
// [L人物1] 这种字面量形态（见 escapeLiteralPlaceholders），用来和本次真正分配的
// [人物1] 区分开。而各家 prompt 过去只写「保留 [人物1]、[手机1] 等占位符」，
// 模型看到 [L人物1] 时很可能「顺手纠正」回 [人物1]——于是同一段文本里两个不同实体
// 共用一个占位符，回灌到库里就是永久性的身份混淆。口径只在这里写一次，
// 免得 15 处 prompt 各改各的、再次对不上。
const PlaceholderRule = `
占位符规则（必须遵守）：
- [人物1]、[手机1]、[邮箱1]、[身份证1]、[未知1] 等脱敏占位符必须原样保留，
  不要还原成真实姓名、电话等信息，也不要改写编号。
- 形如 [L人物1] 的是文本自带的占位符字面量（背后没有真实值），同样原样保留：
  不要把它改回 [人物1]，不要与别的占位符合并，也不要删除。
- 如果需要指代某个人或某项信息，直接沿用原文里的占位符，不要新建编号。
`

// Placeholders 返回文本里出现的所有占位符（去重）。供删除节点时判断哪些
// placeholder_map 映射已无任何节点/片段引用，从而安全清理真实值。
func Placeholders(text string) []string {
	seen := make(map[string]struct{})
	var out []string
	for _, m := range placeholderRe.FindAllString(text, -1) {
		if _, ok := seen[m]; ok {
			continue
		}
		seen[m] = struct{}{}
		out = append(out, m)
	}
	return out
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
	text = ibanRe.ReplaceAllStringFunc(text, func(m string) string {
		if !ibanValid(m) {
			return m
		}
		return "[card]"
	})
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
		var next byte
		if end < len(text) {
			next = text[end]
		}
		kind, extra := resolveDigitRunInText(text, i, end, digits, next)
		if kind != "" && digitRunIsGlued(text, i, end+extra) {
			kind, extra = "", 0
		}
		end += extra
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
	case (n == 16 || n == 19) && luhnValid(digits):
		return "bank", false
	}
	return "", false
}

// luhnValid 校验 Luhn 校验位。银行卡号、支付卡号都满足它。
//
// 为什么必须加：旧规则把 13~19 位数字一律当卡号整段删除（maskDigitRuns 里 bank 分支
// 什么都不写，等于静默删除）。于是 Unix 毫秒时间戳（13 位，1733980800000）、
// 订单号、快递单号、流水号全被删掉——对记忆正文来说，静默删除是不可逆的数据损坏，
// 而它真正想拦的卡号绝大多数是 16 位且满足 Luhn。
//
// 刻意不放宽到 13/14 位：13 位是早已停发的旧 Visa，14 位 Diners 极少见，
// 而这两个长度在普通文本里是时间戳与单号的高发区，误删代价远大于漏拦代价。
// 15/18/17 位已被身份证规则接管，不走这里。
func luhnValid(digits []byte) bool {
	if len(digits) < 2 {
		return false
	}
	sum := 0
	double := false
	for i := len(digits) - 1; i >= 0; i-- {
		d := int(digits[i] - '0')
		if d < 0 || d > 9 {
			return false
		}
		if double {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
		double = !double
	}
	return sum%10 == 0
}

// resolveDigitRunKind 在 classifyDigitRun 之上收敛「17 位待定」分支，返回最终类别
// 以及需要额外并入的字节数（18 位身份证末位的 X/x）。
//
// 旧实现把「17 位但后面不是 X」直接降级成 bank 并整段删除，于是任意 17 位单号
// （快递单、流水号）都会消失。这里改成：带 X 才算身份证，满足 Luhn 才算卡号，
// 两者都不成立就原样保留。
//
// 抽成公共函数是因为 maskDigitRuns / scrubDigitRuns / hasCardLikeRun 三处都要判，
// 各写一遍必然各说各话。
func resolveDigitRunKind(digits []byte, next byte) (kind string, extra int) {
	kind, tail := classifyDigitRun(digits)
	if kind != "id_card" || !tail {
		return kind, 0
	}
	if next == 'X' || next == 'x' {
		return "id_card", 1
	}
	if luhnValid(digits) {
		return "bank", 0
	}
	return "", 0
}

// digitRunIsGlued 判断数字段是否被 ASCII 字母/下划线紧贴（前后任一侧）。
//
// 真实卡号与证件号在文本里总是独立成段（可带空格或横线分组），不会和字母粘在一起。
// 而 "SF1234567890123" 的 13 位、sha256 里的 15 位数字子串恰好会被 classifyDigitRun
// 判成卡号/身份证——它们是单号或哈希的一部分，不是敏感值，必须放行。
// 只认 ASCII 字母：中文前缀（"身份证110105..."）的末字节不是 ASCII，不会被误判成粘连。
func digitRunIsGlued(text string, start, end int) bool {
	if start > 0 && isWordByte(text[start-1]) {
		return true
	}
	if end < len(text) && isWordByte(text[end]) {
		return true
	}
	return false
}

func isWordByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
}

// cardContextRe 是「用户明确在写卡号」的语境词。
var cardContextRe = regexp.MustCompile(`(?i)(卡号|银行卡|信用卡|借记卡|账号|帐号|\bcard\b|\baccount\b)`)

// cardContextHint 判断数字段所在行是否出现卡号/账号类提示词。
//
// 为什么要它：Luhn 只能拦住校验位正确的卡号。用户手抄卡号时抄错一位（两位对调是
// 最常见的错法）校验位就不成立了，但那段文本依然是敏感信息、依然不该上云。
// 手写卡号几乎总会带上「卡号/银行卡/card」这类标签，所以用同一行是否出现提示词来兜底。
//
// 只看一行：卡号不会被换行拆开，行级范围足够，也不会因为别处出现过一次「card」就全行误判。
func cardContextHint(text string, start, end int) bool {
	lineStart := strings.LastIndexByte(text[:start], '\n') + 1
	lineEnd := strings.IndexByte(text[end:], '\n')
	if lineEnd < 0 {
		lineEnd = len(text)
	} else {
		lineEnd += end
	}
	return cardContextRe.MatchString(text[lineStart:lineEnd])
}

// resolveDigitRunInText 在 resolveDigitRunKind 之上补「显式卡号语境」兜底：
// 15~19 位数字若本身没被判定为敏感，但同一行有卡号/账号提示词，仍按卡号处理。
func resolveDigitRunInText(text string, start, end int, digits []byte, next byte) (kind string, extra int) {
	kind, extra = resolveDigitRunKind(digits, next)
	if kind == "" && len(digits) >= 15 && len(digits) <= 19 && cardContextHint(text, start, end) {
		return "bank", 0
	}
	return kind, extra
}

// ibanValid 校验 IBAN 的 mod-97 校验位（ISO 7064）。
//
// 为什么必须加：ibanRe 只卡形状（2 位国家 + 2 位校验 + 11~30 位字母数字），
// 于是任何「两个大写字母 + 一串数字」都会中招——"SF1234567890123" 这种快递单号、
// 流水号会被换成 [未知N]。真实 IBAN 一定满足 mod-97，随机串只有约 1% 的概率通过。
// 与 luhnValid 是同一个道理：只看形状不看校验位，就是拿误报换漏报。
func ibanValid(raw string) bool {
	compact := make([]byte, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		if raw[i] != ' ' && raw[i] != '-' {
			compact = append(compact, raw[i])
		}
	}
	// IBAN 长度 15~34（ISO 13616）。短于 15 的是单号而不是账号。
	if len(compact) < 15 || len(compact) > 34 {
		return false
	}
	// mod-97 的算法要求把前 4 位（国家码 + 校验位）挪到末尾，字母换成两位数字（A=10 … Z=35）。
	digits := make([]byte, 0, len(compact)*2)
	for _, c := range append(append([]byte{}, compact[4:]...), compact[:4]...) {
		switch {
		case c >= '0' && c <= '9':
			digits = append(digits, c)
		case c >= 'A' && c <= 'Z':
			v := int(c-'A') + 10
			digits = append(digits, byte('0'+v/10), byte('0'+v%10))
		default:
			return false
		}
	}
	rem := 0
	for _, d := range digits {
		rem = (rem*10 + int(d-'0')) % 97
	}
	return rem == 1
}

// isCNMobile 判断 11 位纯数字是否为大陆手机号。
func isCNMobile(d []byte) bool {
	return len(d) == 11 && d[0] == '1' && d[1] >= '3' && d[1] <= '9'
}

// sensitiveRes 是「整行丢弃」专用的已知格式密钥特征。
//
// 注意：这里已经没有 password/密码 关键词——裸关键词整行丢弃的代价太高，
// 改由 keywordSecretRe 要求「关键词 + 分隔符 + 值」。ScrubPII 用的是 secretRe，
// 与本表不是同一套，早先注释里「两者共用」的写法是错的。
var sensitiveRes = []*regexp.Regexp{
	regexp.MustCompile(`\bsk-[A-Za-z0-9_\-]{16,}\b`),
	regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
	regexp.MustCompile(`\bghp_[A-Za-z0-9]{20,}\b`),
	regexp.MustCompile(`\beyJ[A-Za-z0-9_\-]{10,}(\.[A-Za-z0-9_\-]{10,}){2}\b`),
	regexp.MustCompile(`BEGIN [A-Z ]*PRIVATE KEY`),
}

// keywordSecretRe 匹配「关键词 + 分隔符 + 值」形式的密码行。
//
// 旧规则只卡关键词本身（password|passwd|pwd|密码|口令），于是「今天讲了密码学」
// 「密码怎么设置」「pwd 命令怎么用」这些正常句子整行被丢。屏幕 OCR 与聊天文本里
// 这类句子非常常见，误杀正常内容的代价远大于漏掉一条口令的代价。
//
// 分隔符接受半角/全角冒号、等号与中文「是」；值必须以 ASCII 可见字符（!-~）开头，
// 这样「密码是123456」会被拦下，而「密码是多少」「密码: 见文档」这种纯中文句子不会。
var keywordSecretRe = regexp.MustCompile(`(?i)(password|passwd|pwd|密码|口令)\s*[:：=是]\s*[!-~]`)

// secretRe 是要素级替换用的密钥/令牌规则（比 sensitiveRes 少掉「password 关键词」，
// 关键词只用于整行判定，避免把正常句子里的 “密码” 二字也打码）。
var secretRe = regexp.MustCompile(`(?i)(\b(sk|rk|pk)-[A-Za-z0-9_\-]{16,}\b|\bAKIA[0-9A-Z]{16}\b|\bghp_[A-Za-z0-9]{20,}\b|\beyJ[A-Za-z0-9_\-]{10,}(?:\.[A-Za-z0-9_\-]{10,}){2}\b|-----BEGIN [A-Z ]*PRIVATE KEY-----)`)

var (
	longTokenRe = regexp.MustCompile(`[A-Za-z0-9_\-]{32,}`)
	uuidRe      = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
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
	if keywordSecretRe.MatchString(line) {
		return true
	}
	for _, re := range sensitiveRes {
		if re.MatchString(line) {
			return true
		}
	}
	if hasCardLikeRun(line) {
		return true
	}
	for _, m := range longTokenRe.FindAllString(line, -1) {
		if looksLikeSecretToken(m) {
			return true
		}
	}
	return false
}

// hasCardLikeRun 扫描行内数字段，找出身份证/银行卡号。
//
// 旧实现用的是正则 (?:\d[ \-]?){13,19}，只看长度不看校验位，与 Mask 的判定口径也不一致。
// 现在改走同一套 digitRun + resolveDigitRunKind，13 位时间戳这类误杀随之消失。
func hasCardLikeRun(text string) bool {
	for i := 0; i < len(text); i++ {
		if !isDigitByte(text[i]) {
			continue
		}
		end, digits := digitRun(text, i)
		var next byte
		if end < len(text) {
			next = text[end]
		}
		kind, extra := resolveDigitRunInText(text, i, end, digits, next)
		if (kind == "bank" || kind == "id_card") && !digitRunIsGlued(text, i, end+extra) {
			return true
		}
		i = end - 1
	}
	return false
}

// looksLikeSecretToken 判断一段 32+ 的 [A-Za-z0-9_-] 是否值得整行丢弃。
//
// 旧规则只卡长度，于是 UUID（36 字符）、md5/sha1/sha256（32/40/64 位十六进制）、
// git commit hash（40 位）都会让整行被丢——这些在开发者的屏幕上极其常见，却不是密钥。
// 已知格式的密钥（sk-/AKIA/ghp_/eyJ/PRIVATE KEY）已有专门规则覆盖，所以这里宁可放过
// 「纯十六进制」与「UUID 形状」的未知串，也不误杀正常内容。
func looksLikeSecretToken(s string) bool {
	if len(s) < 32 || isHexOnly(s) || uuidRe.MatchString(s) {
		return false
	}
	return true
}

func isHexOnly(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') {
			continue
		}
		return false
	}
	return true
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
		if !ibanValid(m) {
			return m
		}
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
//   - 16 / 19 位且满足 Luhn → 银行卡，整段丢弃（不留占位符）
//   - 其余长度（含 13/14 位时间戳、订单号、快递单号）→ 原样保留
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
		var next byte
		if end < len(text) {
			next = text[end]
		}
		kind, extra := resolveDigitRunInText(text, i, end, digits, next)
		if kind != "" && digitRunIsGlued(text, i, end+extra) {
			kind, extra = "", 0
		}
		end += extra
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
