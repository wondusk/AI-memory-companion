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
	masked, _ := Mask("卡号 6222021234567890123 请勿外传", nil, nil)
	if strings.Contains(masked, "6222021234567890123") {
		t.Fatalf("银行卡号未丢弃: %s", masked)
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
	in := "手机 13812345678，邮箱 alice@example.com，身份证 11010519491231002X，卡号 6222020202020202020"
	got := ScrubPII(in)
	for _, want := range []string{"[phone]", "[email]", "[id]", "[card]"} {
		if !strings.Contains(got, want) {
			t.Fatalf("缺少 %s: %s", want, got)
		}
	}
	for _, leak := range []string{"13812345678", "alice@example.com", "11010519491231002X", "6222020202020202020"} {
		if strings.Contains(got, leak) {
			t.Fatalf("仍包含敏感值 %s: %s", leak, got)
		}
	}
}
