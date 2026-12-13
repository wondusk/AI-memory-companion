package auditproof_test

// 回归门禁：长文本切块必须是线性复杂度（M-3）。

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"amc/internal/textutil"
)

func TestSplitTextLinear(t *testing.T) {
	sizes := []int{1 << 20, 2 << 20, 4 << 20, 8 << 20}
	var prev time.Duration
	for _, n := range sizes {
		text := strings.Repeat("字", n/3)
		start := time.Now()
		chunks := textutil.SplitText(text, 20000)
		el := time.Since(start)
		if prev > 0 && el > 0 {
			ratio := float64(el) / float64(prev)
			t.Logf("%5.1f MB → %4d 块，耗时 %6.3f s（比上一次 %.1f×）",
				float64(len(text))/(1<<20), len(chunks), el.Seconds(), ratio)
			// 线性应≈2×；二次会≈4×。留 3× 的噪声余量。
			if ratio > 3.0 {
				t.Errorf("切块复杂度疑似仍是二次：%.1f MB 用了上一档 %.1f 倍时间", float64(len(text))/(1<<20), ratio)
			}
		} else {
			t.Logf("%5.1f MB → %4d 块，耗时 %6.3f s",
				float64(len(text))/(1<<20), len(chunks), el.Seconds())
		}
		prev = el
		if el > 2*time.Second {
			t.Fatalf("%.1f MB 切块耗时 %.1fs，超出可接受范围", float64(len(text))/(1<<20), el.Seconds())
		}
	}
}

// TestSplitTextChunkBound 切块不得超长，且不丢内容。
func TestSplitTextChunkBound(t *testing.T) {
	var parts []string
	for i := 0; i < 200; i++ {
		parts = append(parts, fmt.Sprintf("第%d段：这是一段用于测试切块边界的中文内容。", i))
	}
	text := strings.Join(parts, "\n\n")
	for _, max := range []int{40, 100, 20000} {
		chunks := textutil.SplitText(text, max)
		var joined string
		for _, c := range chunks {
			if n := len([]rune(c)); n > max {
				t.Fatalf("max=%d 时出现 %d 字的块", max, n)
			}
			joined += c
		}
		for _, p := range parts {
			if !strings.Contains(joined, p) {
				t.Fatalf("max=%d 切块丢了段落：%s", max, p)
			}
		}
	}
}