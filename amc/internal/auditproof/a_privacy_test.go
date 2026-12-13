package auditproof_test

// 回归门禁：脱敏边界（H-1 / H-2 / L-3）。
// 这些用例在修复前是「故意失败」的；现在要求全部通过。

import (
	"strings"
	"testing"

	"amc/internal/privacy"
)

// piiTokens 是所有必须被处理掉的敏感写法。
var piiTokens = []string{
	"13812345678", "138 1234 5678", "138-1234-5678",
	"11010119900307451X", "110101900307451",
	"6222021234567890", "6222 0212 3456 7890", "6222-0212-3456-7890",
	"DE89370400440532013000",
	"alice.zhang@example.com", "E12345678", "10.0.0.12",
}

func TestMaskBypassMatrix(t *testing.T) {
	inputs := []string{
		"联系我 13812345678 就行",
		"手机 138 1234 5678 别外传",
		"tel: 138-1234-5678",
		"+86 13812345678 是我的号",
		"身份证 11010119900307451X 已核验",
		"旧证件 110101900307451 留档",
		"卡号 6222021234567890 已绑定",
		"卡号 6222 0212 3456 7890 已绑定",
		"card 6222-0212-3456-7890 expired 2029",
		"IBAN DE89370400440532013000 收款",
		"邮件发 alice.zhang@example.com",
		"护照 E12345678",
		"服务器 10.0.0.12 无法登录",
	}
	for _, in := range inputs {
		got, _ := privacy.Mask(in, nil, nil)
		for _, tok := range piiTokens {
			if strings.Contains(in, tok) && strings.Contains(got, tok) {
				t.Errorf("[LEAK] 输入 %q → 输出 %q 仍包含 %q", in, got, tok)
			}
		}
	}
}

// TestMaskSeparatorForms 固定住「分隔符写法」这一族（旧实现全漏）。
func TestMaskSeparatorForms(t *testing.T) {
	cases := []struct{ in, wantKind string }{
		{"手机 138 1234 5678", "phone"},
		{"手机 138-1234-5678", "phone"},
		{"手机 13812345678", "phone"},
		{"手机 +86 138 1234 5678", "phone"},
		{"旧证件 110101900307451", "id_card"},
		{"证件 11010119900307451X", "id_card"},
		{"邮箱 alice@example.com", "email"},
	}
	for _, c := range cases {
		got, found := privacy.Mask(c.in, nil, nil)
		if len(found) == 0 {
			t.Fatalf("%q 未产生任何占位符：%q", c.in, got)
		}
		kind := ""
		for ph := range found {
			kind = privacy.KindOf(ph)
		}
		if kind != c.wantKind {
			t.Errorf("%q 占位符类型 = %q，期望 %q（输出 %q）", c.in, kind, c.wantKind, got)
		}
	}
	// 卡号：整段丢弃，不留占位符
	for _, in := range []string{"6222 0212 3456 7890", "6222-0212-3456-7890", "6222021234567890"} {
		got, found := privacy.Mask("卡号 "+in+" 已绑定", nil, nil)
		if strings.Contains(got, "6222") || strings.Contains(got, "0212") {
			t.Errorf("卡号未丢弃：%q → %q", in, got)
		}
		if len(found) != 0 {
			t.Errorf("卡号不应留占位符：%v", found)
		}
	}
}

func TestMaskPlaceholderCollision(t *testing.T) {
	input := "备注：上周和 [人物1] 吃饭；真名是张三，手机 13812345678"
	got, found := privacy.Mask(input, []string{"张三"}, nil)
	t.Logf("输入=%q", input)
	t.Logf("输出=%q", got)
	t.Logf("映射=%v", found)

	if strings.Count(got, "[人物1]") >= 2 {
		t.Errorf("占位符别名冲突：同一段文本里 [人物1] 同时指代两个实体：%q", got)
	}
	if !strings.Contains(got, "[L人物1]") {
		t.Errorf("文本自带的占位符应被消歧为 [L人物1]：%q", got)
	}
	if found["[人物1]"] != "张三" {
		t.Errorf("真实姓名应分配到 [人物1]：%v", found)
	}
}

// TestMaskKeepsMappedLiteral 已有映射的占位符在二次编辑时应保持原样（合法回灌）。
func TestMaskKeepsMappedLiteral(t *testing.T) {
	got, found := privacy.Mask("把 [人物1] 的电话补上", nil, map[string]string{"[人物1]": "张三"})
	if !strings.Contains(got, "[人物1]") || strings.Contains(got, "[L人物1]") {
		t.Fatalf("已映射占位符不应被改写：%q", got)
	}
	if len(found) != 0 {
		t.Fatalf("不应新增映射：%v", found)
	}
}

func TestScrubPIIBypass(t *testing.T) {
	inputs := map[string]string{
		"user card 6222 0212 3456 7890 declined":                                      "[card]",
		"phone=+8613812345678 timeout":                                                "[phone]",
		"token sk-live-abcdefghijklmnopqrstuvwxyz012345":                              "[secret]",
		"jwt eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.abcdefghijklmnopqrstuv": "[secret]",
		"aws AKIAIOSFODNN7EXAMPLE leaked":                                             "[secret]",
	}
	for in, want := range inputs {
		got := privacy.ScrubPII(in)
		if !strings.Contains(got, want) {
			t.Errorf("日志脱敏缺少 %s：%q → %q", want, in, got)
		}
		for _, tok := range []string{"6222 0212", "13812345678", "sk-live-", "eyJhbGci"} {
			if strings.Contains(in, tok) && strings.Contains(got, tok) {
				t.Errorf("[LEAK] %q → %q 仍包含 %q", in, got, tok)
			}
		}
	}
}

// TestDropSensitiveLinesGate 确认 redactForCloud 采用的两道防线都能拦住这些行。
func TestDropSensitiveLinesGate(t *testing.T) {
	lines := []string{
		// 裸卡号没有语境词，必须靠 Luhn 校验位判定；这一条是合法的 16 位卡号。
		"6222 0212 3456 7001",
		"password: hunter2",
		"README token ghp_abcdefghijklmnopqrstuvwxyz0123456789",
	}
	for _, l := range lines {
		kept, dropped := privacy.DropSensitiveLines(l)
		if dropped == 0 {
			t.Errorf("应整行丢弃：%q（kept=%q）", l, kept)
		}
	}
}

// TestCardContextFallback 抄错一位的卡号（校验位不再成立）在带「卡号/card」语境时仍须拦下。
func TestCardContextFallback(t *testing.T) {
	// 6222021234567890 是常见测试用假卡号，不过 Luhn；带语境时仍须按卡号处理。
	for _, in := range []string{
		"卡号 6222021234567890 已绑定",
		"银行卡：6222021234567890",
		"card 6222-0212-3456-7890 expired 2029",
		"账号 6222021234567890",
	} {
		got, found := privacy.Mask(in, nil, nil)
		if strings.Contains(got, "6222") || strings.Contains(got, "0212") {
			t.Errorf("带语境的抄错卡号未丢弃：%q → %q", in, got)
		}
		if len(found) != 0 {
			t.Errorf("卡号不应留占位符：%v", found)
		}
		if _, dropped := privacy.DropSensitiveLines(in); dropped == 0 {
			t.Errorf("带语境的抄错卡号未整行丢弃：%q", in)
		}
	}
}

// TestNonCardDigitRunsKept 锁住「非卡号的数字段不得被静默删除」这一条，
// 防止有人为了多拦一点又把长度当唯一判据。
func TestNonCardDigitRunsKept(t *testing.T) {
	kept := []string{
		"采集时间戳 1733980800000",
		"订单号 20241213123456",
		"流水号 1234567890123",
		"快递 SF1234567890123 已发出",
		"编号 6222021234567890123", // 19 位但校验位不对，且没有语境词
	}
	for _, in := range kept {
		got, found := privacy.Mask(in, nil, nil)
		if got != in || len(found) != 0 {
			t.Errorf("非卡号数字段被改写：%q → %q（found=%v）", in, got, found)
		}
		if out, dropped := privacy.DropSensitiveLines(in); dropped != 0 || out != in {
			t.Errorf("非卡号行被整行丢弃：%q（dropped=%d）", in, dropped)
		}
	}
}
