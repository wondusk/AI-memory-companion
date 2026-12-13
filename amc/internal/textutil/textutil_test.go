package textutil

import (
	"strings"
	"testing"
)

func TestTruncate(t *testing.T) {
	if got := Truncate("  hello   world  ", 5, "…"); got != "hell…" {
		t.Fatalf("截断错误: %q", got)
	}
	if got := Truncate("短文本", 10, "…"); got != "短文本" {
		t.Fatalf("不应截断: %q", got)
	}
}

func TestSimilarity(t *testing.T) {
	if Similarity("线性代数矩阵的秩", "线性代数矩阵的秩") != 1 {
		t.Fatalf("相同文本相似度应为 1")
	}
	if Similarity("abc", "") != 0 {
		t.Fatalf("空文本相似度应为 0")
	}
}

func TestSplitText(t *testing.T) {
	var parts []string
	for i := 0; i < 10; i++ {
		parts = append(parts, "这是第"+string(rune('一'+i))+"段内容，包含一些中文句子。")
	}
	text := strings.Join(parts, "\n\n")
	chunks := SplitText(text, 40)
	if len(chunks) < 2 {
		t.Fatalf("过长的文本应被切块，实际 %d", len(chunks))
	}
	for _, chunk := range chunks {
		if len([]rune(chunk)) > 40 {
			t.Fatalf("块超长: %d", len([]rune(chunk)))
		}
	}
}

func TestNormalizeSpace(t *testing.T) {
	if got := NormalizeSpace("  a\t\n b  "); got != "a b" {
		t.Fatalf("空白规范化错误: %q", got)
	}
}

// TestParagraphSpansSplitsOnBlankLine 锁住段落切分。
//
// 回归背景：paragraphSpans 曾用 isBlankRune（含 '\n'）去跳空行，导致「第二个换行」
// 被一起吃掉、runes[j] != '\n' 恒真，append 与 start = k 全成死代码，整篇文档只返回
// 一个区间——段落切分被静默禁用。而 TestSplitText 测不出来：单区间硬切同样能产出
// ≥2 块且每块不超长。
func TestParagraphSpansSplitsOnBlankLine(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{"空行分段", "a\n\nb", []string{"a", "b"}},
		{"空行夹空格", "a\n \nb", []string{"a", "b"}},
		{"空行夹制表", "a\n\t\nb", []string{"a", "b"}},
		{"连续多空行", "a\n\n\nb", []string{"a", "b"}},
		{"单个换行不分段", "a\nb", []string{"a\nb"}},
		{"三段", "a\n\nb\n\nc", []string{"a", "b", "c"}},
		{"无换行", "abc", []string{"abc"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runes := []rune(tc.in)
			got := make([]string, 0, len(tc.want))
			for _, s := range paragraphSpans(runes) {
				got = append(got, strings.TrimSpace(string(runes[s.start:s.end])))
			}
			if strings.Join(got, "|") != strings.Join(tc.want, "|") {
				t.Fatalf("输入 %q 期望 %q，实际 %q", tc.in, tc.want, got)
			}
		})
	}
}

// TestSplitTextCutsAtParagraphBoundary 验证切点落在段落边界上，而不是窗口内硬切。
// 这是真正能抓住「段落切分被禁用」的断言：块数对不上只是表象，内容对不上才是证据。
func TestSplitTextCutsAtParagraphBoundary(t *testing.T) {
	p1 := "一二三四五六七八九十"
	p2 := "甲乙丙丁戊己庚辛壬癸"
	// 两段各 10 字，maxChars=15：合并需要 22 字超长，必须在段落边界切开。
	chunks := SplitText(p1+"\n\n"+p2, 15)
	if len(chunks) != 2 {
		t.Fatalf("应在段落边界切成 2 块，实际 %d 块: %q", len(chunks), chunks)
	}
	if chunks[0] != p1 || chunks[1] != p2 {
		t.Fatalf("块内容应正好是两段，实际 %q", chunks)
	}
}

// TestSplitTextKeepsSingleNewlineInParagraph 验证单个换行不会被误当成段落边界：
// 两行应留在同一块，且中间只保留一个 \n（段落合并会插入 \n\n）。
func TestSplitTextKeepsSingleNewlineInParagraph(t *testing.T) {
	chunks := SplitText("第一行\n第二行", 40)
	if len(chunks) != 1 {
		t.Fatalf("单换行不应分段，实际 %d 块: %q", len(chunks), chunks)
	}
	if chunks[0] != "第一行\n第二行" {
		t.Fatalf("单换行应原样保留，实际 %q", chunks[0])
	}
}