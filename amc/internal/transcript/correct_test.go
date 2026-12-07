package transcript

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type fakeCompleter struct {
	out string
	err error
	got []string
}

func (f *fakeCompleter) Complete(system, user string, maxTokens int, thinking map[string]any) (string, error) {
	f.got = append(f.got, user)
	if f.err != nil {
		return "", f.err
	}
	return f.out, nil
}

func TestCorrectFixesTypoWithinLimit(t *testing.T) {
	f := &fakeCompleter{out: "矩阵的秩等于行阶梯形的非零行数。"}
	got, ok := Correct(context.Background(), f, []string{"上一句："}, "矩阵的秩等于行阶梯形的非零行书。", Options{})
	if !ok {
		t.Fatal("合理的同音字修正应被采纳")
	}
	if got != "矩阵的秩等于行阶梯形的非零行数。" {
		t.Fatalf("得到 %q", got)
	}
}

func TestCorrectRejectsExpansion(t *testing.T) {
	// 模型大幅扩写，应拒绝并保留原文。
	f := &fakeCompleter{out: "矩阵的秩是一个非常重要的概念，它在很多领域都有广泛应用，比如线性方程组、特征值和奇异值分解等等，因此我们必须认真掌握它的全部性质与计算技巧。"}
	orig := "矩阵的秩等于行阶梯形的非零行数。"
	got, ok := Correct(context.Background(), f, nil, orig, Options{})
	if ok {
		t.Fatal("大幅扩写不应被采纳")
	}
	if got != orig {
		t.Fatalf("应原样返回，得到 %q", got)
	}
}

func TestCorrectRejectsDroppedNumber(t *testing.T) {
	// 原文有数字 0.6，模型改写成没有该数字，应拒绝。
	f := &fakeCompleter{out: "阈值大约设为零点六秒。"}
	orig := "阈值大约设为 0.6 秒。"
	got, ok := Correct(context.Background(), f, nil, orig, Options{})
	if ok {
		t.Fatal("丢失数字的改写不应被采纳")
	}
	if got != orig {
		t.Fatalf("应原样返回，得到 %q", got)
	}
}

func TestCorrectRejectsDroppedEnglish(t *testing.T) {
	f := &fakeCompleter{out: "用希尔帕做流式识别。"}
	orig := "用 sherpa-onnx 做流式识别。"
	if _, ok := Correct(context.Background(), f, nil, orig, Options{}); ok {
		t.Fatal("丢失英文术语的改写不应被采纳")
	}
}

func TestCorrectKeepsOriginalText(t *testing.T) {
	orig := "洛必达法则适用于零比零型极限。"
	f := &fakeCompleter{out: orig}
	got, ok := Correct(context.Background(), f, nil, orig, Options{})
	if !ok || got != orig {
		t.Fatalf("原样输出应被采纳，得到 %q ok=%v", got, ok)
	}
}

func TestCorrectReturnsOriginalOnError(t *testing.T) {
	f := &fakeCompleter{err: errors.New("network")}
	orig := "今天的课讲了数据结构。"
	got, ok := Correct(context.Background(), f, nil, orig, Options{})
	if ok || got != orig {
		t.Fatalf("出错时应原样返回，得到 %q ok=%v", got, ok)
	}
}

func TestCorrectNilCompleter(t *testing.T) {
	orig := "只读、不注入、不联网。"
	if got := Guard(context.Background(), nil, nil, orig, Options{}); got != orig {
		t.Fatalf("无模型时应原样返回，得到 %q", got)
	}
}

func TestCorrectSendsContext(t *testing.T) {
	f := &fakeCompleter{out: "它一共包括五个阶段。"}
	hist := []string{"软件生命周期包括需求分析、设计、编码、测试和维护五个阶段。"}
	if _, ok := Correct(context.Background(), f, hist, "它一共包括几个阶段？", Options{}); !ok {
		t.Fatal("应采纳")
	}
	if len(f.got) != 1 || !strings.Contains(f.got[0], "需求分析") {
		t.Fatalf("应把上下文发给模型，实际 %q", f.got)
	}
}

func TestCleanModelOutput(t *testing.T) {
	cases := map[string]string{
		"```\n改正后的句子。\n```": "改正后的句子。",
		"“改正后的句子。”":     "改正后的句子。",
		"改正后的句子。\n解释：……": "改正后的句子。",
	}
	for in, want := range cases {
		if got := cleanModelOutput(in); got != want {
			t.Fatalf("clean(%q)=%q, want %q", in, got, want)
		}
	}
}

func TestTrimHistory(t *testing.T) {
	h := trimHistory([]string{"a", " ", "b", "c"}, 2)
	if len(h) != 2 || h[0] != "b" || h[1] != "c" {
		t.Fatalf("应保留最近 2 句并去空，得到 %v", h)
	}
}
