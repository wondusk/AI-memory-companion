package privacy

import (
	"strings"
	"testing"
)

func TestMaskStablePlaceholders(t *testing.T) {
	existing := map[string]string{}
	masked, found := Mask("联系张三，手机 13812345678，邮箱 zhang@example.com", []string{"张三"}, existing)
	if strings.Contains(masked, "张三") || strings.Contains(masked, "13812345678") {
		t.Fatalf("未脱敏: %s", masked)
	}
	if found["[人物1]"] != "张三" {
		t.Fatalf("人物占位符错误: %v", found)
	}
	// 同一实体再次出现应复用占位符
	again, _ := Mask("张三又来电话", []string{"张三"}, map[string]string{"[人物1]": "张三"})
	if !strings.Contains(again, "[人物1]") {
		t.Fatalf("占位符不稳定: %s", again)
	}
}

func TestMaskDropsBankCard(t *testing.T) {
	// 19 位且满足 Luhn（校验位已算好），走银行卡分支整段丢弃。
	masked, _ := Mask("卡号 6222021234567890102 请勿外传", nil, nil)
	if strings.Contains(masked, "6222021234567890102") {
		t.Fatalf("银行卡号未丢弃: %s", masked)
	}
}

func TestLuhnValid(t *testing.T) {
	cases := []struct {
		digits string
		want   bool
	}{
		{"6222021234567001", true},    // 16 位
		{"6222021234567019", true},    // 16 位
		{"6222021234567890102", true}, // 19 位
		{"6222021234567890123", false},
		{"1733980800000", false}, // Unix 毫秒时间戳
		{"1", false},             // 太短
	}
	for _, c := range cases {
		if got := luhnValid([]byte(c.digits)); got != c.want {
			t.Errorf("luhnValid(%s) = %v, want %v", c.digits, got, c.want)
		}
	}
}

// 旧规则把 13~19 位数字一律当卡号整段删除，于是时间戳、订单号、快递单号全被静默删掉。
// 这些用例锁住「非卡号的数字段必须原样保留」，防止有人为了多拦一点又回到只看长度。
func TestMaskKeepsNonCardDigitRuns(t *testing.T) {
	kept := []string{
		"时间戳 1733980800000 记录了采集时刻",
		"订单号 20241213123456 已发货",
		"快递单号 2024121312345678 派送中",
		"流水号 1234567890123 已归档",
		// 16 位但校验位不对：不是卡号
		"编号 6222021234567890123 仅供参考",
	}
	for _, in := range kept {
		masked, _ := Mask(in, nil, nil)
		if masked != in {
			t.Errorf("非卡号数字段被改写\n 输入: %s\n 输出: %s", in, masked)
		}
	}
}

// 17 位不带 X 且不满足 Luhn：既不是身份证也不是卡号，必须保留。
func TestMaskKeeps17DigitNonID(t *testing.T) {
	in := "运单 11010519491231002 已签收"
	masked, _ := Mask(in, nil, nil)
	if masked != in {
		t.Fatalf("17 位非证件数字被误删\n 输入: %s\n 输出: %s", in, masked)
	}
}

// 数字段与 ASCII 字母粘连时是标识符/哈希的一部分，不是卡号。
func TestMaskKeepsGluedDigitRuns(t *testing.T) {
	kept := []string{
		"快递 SF1234567890123 已发出",
		"sha1 da39a3ee5e6b4b0d3255bfef95601890afd80709",
		"prefix6222021234567001suffix",
	}
	for _, in := range kept {
		masked, found := Mask(in, nil, nil)
		if masked != in || len(found) != 0 {
			t.Errorf("粘连数字段被误脱敏\n 输入: %s\n 输出: %s\n found=%v", in, masked, found)
		}
	}
	// 空格分隔的同一串卡号仍然必须丢弃，证明边界规则没有把真卡号一起放走。
	masked, _ := Mask("卡号 6222021234567001 请勿外传", nil, nil)
	if strings.Contains(masked, "6222021234567001") {
		t.Fatalf("独立成段的 Luhn 卡号未丢弃: %s", masked)
	}
	// 中文前缀不构成粘连。
	masked, _ = Mask("身份证11010519491231002X", nil, nil)
	if strings.Contains(masked, "11010519491231002X") {
		t.Fatalf("中文前缀的身份证未脱敏: %s", masked)
	}
}

func TestIbanValid(t *testing.T) {
	cases := []struct {
		iban string
		want bool
	}{
		{"DE89370400440532013000", true},
		{"GB82WEST12345698765432", true},
		{"NO9386011117947", true},
		{"FR1420041010050500013M02606", true},
		{"DE89 3704 0044 0532 0130 00", true}, // 空格分组写法
		{"SF1234567890123", false},            // 快递单号形状
		{"AB12345678901234", false},           // 校验位不对
		{"DE89", false},                       // 太短
	}
	for _, c := range cases {
		if got := ibanValid(c.iban); got != c.want {
			t.Errorf("ibanValid(%s) = %v, want %v", c.iban, got, c.want)
		}
	}
}

// 形状像 IBAN 但校验位不对的字符串（快递单号、流水号）必须原样保留。
func TestMaskKeepsNonIBAN(t *testing.T) {
	in := "快递 SF1234567890123 已发出"
	masked, found := Mask(in, nil, nil)
	if masked != in || len(found) != 0 {
		t.Fatalf("非 IBAN 被误脱敏\n 输入: %s\n 输出: %s\n found=%v", in, masked, found)
	}
	// 真实 IBAN 仍然必须脱敏。
	real := "IBAN DE89370400440532013000 收款"
	masked, _ = Mask(real, nil, nil)
	if strings.Contains(masked, "DE89370400440532013000") {
		t.Fatalf("真实 IBAN 未脱敏: %s", masked)
	}
	if !strings.Contains(ScrubPII(real), "[card]") {
		t.Fatalf("ScrubPII 未打标真实 IBAN: %s", ScrubPII(real))
	}
	if strings.Contains(ScrubPII(in), "SF1234567890123") == false {
		t.Fatalf("ScrubPII 不应改动非 IBAN 单号: %s", ScrubPII(in))
	}
}

func TestMaskDropsLuhnCard16(t *testing.T) {
	in := "卡号 6222021234567001"
	masked, found := Mask(in, nil, nil)
	if strings.Contains(masked, "6222021234567001") {
		t.Fatalf("Luhn 合法的 16 位卡号未丢弃: %s", masked)
	}
	if len(found) != 0 {
		t.Fatalf("卡号应整段丢弃且不登记占位符: %v", found)
	}
}

func TestMaskIDCard(t *testing.T) {
	masked, found := Mask("身份证 11010519491231002X", nil, nil)
	if strings.Contains(masked, "11010519491231002X") {
		t.Fatalf("身份证未脱敏: %s", masked)
	}
	if found["[身份证1]"] == "" {
		t.Fatalf("缺少身份证占位符: %v", found)
	}
}

// 裸关键词整行丢弃的代价太高：「今天讲了密码学」在屏幕 OCR 与聊天文本里非常常见。
func TestDropSensitiveLinesKeepsBareKeyword(t *testing.T) {
	kept := []string{
		"今天讲了密码学里的 RSA",
		"密码怎么设置比较安全",
		"pwd 命令用来查看当前目录",
		"密码是多少",
		"密码: 见文档",
	}
	for _, line := range kept {
		out, dropped := DropSensitiveLines(line)
		if dropped != 0 || out != line {
			t.Errorf("正常句子被误删: %q (dropped=%d)", line, dropped)
		}
	}
}

func TestDropSensitiveLinesDropsKeywordWithValue(t *testing.T) {
	drop := []string{
		"password: abc123",
		"password=hunter2",
		"密码：123456",
		"密码=abc",
		"密码是123456",
		"passwd : x9!k2",
	}
	for _, line := range drop {
		out, dropped := DropSensitiveLines(line)
		if dropped != 1 || strings.TrimSpace(out) != "" {
			t.Errorf("口令行未丢弃: %q (dropped=%d, out=%q)", line, dropped, out)
		}
	}
}

// 旧规则只卡长度，UUID / md5 / sha1 / sha256 / git hash 都会让整行被丢。
func TestDropSensitiveLinesKeepsHashAndUUID(t *testing.T) {
	kept := []string{
		"commit 550e8400e29b41d4a716446655440000abcdef12 已合并",
		"uuid 550e8400-e29b-41d4-a716-446655440000",
		"sha256 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
		"md5 d41d8cd98f00b204e9800998ecf8427e",
		"sha1 da39a3ee5e6b4b0d3255bfef95601890afd80709",
	}
	for _, line := range kept {
		out, dropped := DropSensitiveLines(line)
		if dropped != 0 || out != line {
			t.Errorf("哈希/UUID 行被误删: %q (dropped=%d)", line, dropped)
		}
	}
}

func TestDropSensitiveLinesDropsMixedToken(t *testing.T) {
	// 含下划线与大小写混合的 40 位串：不是十六进制形状，按未知格式密钥处理。
	line := "token Zm9vYmFyYmF6cXV4X2Zvb19iYXJfYmF6cXV1eA_abc123"
	out, dropped := DropSensitiveLines(line)
	if dropped != 1 || strings.TrimSpace(out) != "" {
		t.Fatalf("未知格式长令牌未丢弃: %q (dropped=%d, out=%q)", line, dropped, out)
	}
}

func TestDropSensitiveLinesDropsCardLine(t *testing.T) {
	drop := []string{
		"银行卡 6222021234567001 已绑定",
		"身份证 11010519491231002X 复印件",
	}
	for _, line := range drop {
		out, dropped := DropSensitiveLines(line)
		if dropped != 1 {
			t.Errorf("证件/卡号行未丢弃: %q (dropped=%d, out=%q)", line, dropped, out)
		}
	}
	// 13 位时间戳不该让整行被丢
	keep := "采集于 1733980800000 的屏幕内容"
	out, dropped := DropSensitiveLines(keep)
	if dropped != 0 || out != keep {
		t.Errorf("时间戳行被误删: %q (dropped=%d)", keep, dropped)
	}
}

func TestDropSensitiveLines(t *testing.T) {
	input := "正常学习笔记\npassword: abc123\nkey sk-abcdefghijklmnopqrstuvwxyz\n另一条笔记"
	kept, dropped := DropSensitiveLines(input)
	if dropped != 2 {
		t.Fatalf("应丢弃 2 行，实际 %d", dropped)
	}
	if strings.Contains(kept, "password") || strings.Contains(kept, "sk-") {
		t.Fatalf("敏感内容残留: %s", kept)
	}
	if !strings.Contains(kept, "正常学习笔记") || !strings.Contains(kept, "另一条笔记") {
		t.Fatalf("正常行被误删: %s", kept)
	}
}

func TestNormalizeCapturedText(t *testing.T) {
	got := NormalizeCapturedText("线 性 代 数 课 讲 了 矩 阵 的 秩")
	if got != "线性代数课讲了矩阵的秩" {
		t.Fatalf("归一化错误: %q", got)
	}
}

func TestNormalizeCapturedTextCRLF(t *testing.T) {
	got := NormalizeCapturedText("第一 行\r\n第二 行\r\n")
	if strings.Contains(got, "\r") {
		t.Fatalf("归一化后不应残留 \\r: %q", got)
	}
	if !strings.Contains(got, "第一行\n第二行") {
		t.Fatalf("CRLF 应转成 LF 且保留行结构: %q", got)
	}
}

func TestTextSimilarity(t *testing.T) {
	if TextSimilarity("矩阵的秩", "矩阵的秩") != 1 {
		t.Fatalf("相同文本相似度应为 1")
	}
	if TextSimilarity("矩阵的秩", "完全不同的内容") >= 0.5 {
		t.Fatalf("不同文本相似度过高")
	}
}
func TestScrubPII(t *testing.T) {
	in := "手机 13812345678，邮箱 alice@example.com，身份证 11010519491231002X，卡号 6222020202020202000"
	got := ScrubPII(in)
	for _, want := range []string{"[phone]", "[email]", "[id]", "[card]"} {
		if !strings.Contains(got, want) {
			t.Fatalf("缺少 %s: %s", want, got)
		}
	}
	for _, leak := range []string{"13812345678", "alice@example.com", "11010519491231002X", "6222020202020202000"} {
		if strings.Contains(got, leak) {
			t.Fatalf("仍包含敏感值 %s: %s", leak, got)
		}
	}
}
