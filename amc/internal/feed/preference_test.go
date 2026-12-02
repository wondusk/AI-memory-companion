package feed

import (
	"testing"
	"time"
)

func TestLocalScorerInterestAndBlockedWords(t *testing.T) {
	s := NewLocalScorer(InterestProfile{}, nil).
		WithPreference([]string{"大模型"}, []string{"明星"}, nil)
	now := time.Now()
	recent := now.Format("2006-01-02T15:04:05")

	care := Item{Title: "大模型推理加速实践", Body: "讲大模型推理的工程优化。", PublishedAt: recent}
	avoid := Item{Title: "某明星恋情曝光", Body: "明星恋情引发热议。", PublishedAt: recent}
	neutral := Item{Title: "天气预报", Body: "明日多云转晴。", PublishedAt: recent}

	cs, creason := s.Score(care, 1, now)
	as, areason := s.Score(avoid, 1, now)
	ns, _ := s.Score(neutral, 1, now)
	if cs <= ns {
		t.Fatalf("命中关心词应更高：关心=%.3f 中性=%.3f", cs, ns)
	}
	if as >= ns {
		t.Fatalf("命中不关心词应更低：不关心=%.3f 中性=%.3f", as, ns)
	}
	if !contains(creason, "关心") && !contains(creason, "大模型") {
		t.Fatalf("关心理由应点出关心词，实际 %q", creason)
	}
	if !contains(areason, "不关心") {
		t.Fatalf("不关心理由应点出不关心词，实际 %q", areason)
	}
}

func TestLocalScorerLearnedWeights(t *testing.T) {
	now := time.Now()
	recent := now.Format("2006-01-02T15:04:05")
	item := Item{Title: "量子计算新进展", Body: "量子计算取得突破。", PublishedAt: recent}

	base := NewLocalScorer(InterestProfile{}, nil)
	pos := NewLocalScorer(InterestProfile{}, nil).WithPreference(nil, nil, map[string]float64{"量子": 0.25})
	neg := NewLocalScorer(InterestProfile{}, nil).WithPreference(nil, nil, map[string]float64{"量子": -0.25})

	bs, _ := base.Score(item, 1, now)
	ps, _ := pos.Score(item, 1, now)
	ns, _ := neg.Score(item, 1, now)
	if ps <= bs {
		t.Fatalf("正面主题应加分：正=%.3f 基线=%.3f", ps, bs)
	}
	if ns >= bs {
		t.Fatalf("负面主题应减分：负=%.3f 基线=%.3f", ns, bs)
	}
}

func TestScoreHotLocalUsesPreference(t *testing.T) {
	items := []HotScoreItem{
		{Platform: "bing", ID: "a", Title: "大模型发布新版本", Rank: 20},
		{Platform: "bing", ID: "b", Title: "明星绯闻", Rank: 1},
	}
	in := HotScoreInput{InterestWords: []string{"大模型"}, BlockedWords: []string{"绯闻"}}
	out, err := ScoreHot(nil, in, items)
	if err != nil {
		t.Fatal(err)
	}
	a := out["bing|a"].Score
	b := out["bing|b"].Score
	if a <= b {
		t.Fatalf("关心主题的热榜应排在前面，即使名次更低：a=%.3f b=%.3f", a, b)
	}
}

func TestTopTokensSkipsStopwords(t *testing.T) {
	toks := TopTokens("我们的明星的恋情", 5)
	for _, tk := range toks {
		if tk == "我们" || tk == "的了" {
			t.Fatalf("不应包含虚词 bigram: %v", toks)
		}
	}
	if len(toks) == 0 {
		t.Fatalf("应提取出主题词")
	}
}
