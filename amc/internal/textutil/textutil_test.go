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

func TestScore(t *testing.T) {
	query := "矩阵的秩"
	relevant := Score(query, "矩阵的秩", "秩等于行阶梯形非零行数")
	irrelevant := Score(query, "Vosk 中文模型", "离线语音识别模型")
	if relevant <= irrelevant {
		t.Fatalf("相关节点评分应更高: relevant=%.3f irrelevant=%.3f", relevant, irrelevant)
	}
	if Score("", "标题", "摘要") != 0 {
		t.Fatalf("空查询应为 0")
	}
	if Score("矩阵", "矩阵的秩", "秩") <= 0 {
		t.Fatalf("命中查询应大于 0")
	}
}

func TestNormalizeSpace(t *testing.T) {
	if got := NormalizeSpace("  a\t\n b  "); got != "a b" {
		t.Fatalf("空白规范化错误: %q", got)
	}
}