package feed

import (
	"testing"
	"time"
)

func TestLocalScorerPrefersInterestOverlap(t *testing.T) {
	profile := InterestProfile{
		Titles: []string{"SQLite 并发写入与 WAL 模式"},
		Topics: []string{"数据库", "检索"},
	}
	s := NewLocalScorer(profile, nil)
	now := time.Now()
	recent := now.Format("2006-01-02T15:04:05")

	relevant := Item{Title: "WAL 模式下的并发写入", Body: "SQLite 在 WAL 模式下读写并发，写入串行。", PublishedAt: recent}
	irrelevant := Item{Title: "某明星婚礼现场", Body: "婚礼现场布置华丽，来宾众多。", PublishedAt: recent}

	rs, _ := s.Score(relevant, 1, now)
	is, _ := s.Score(irrelevant, 1, now)
	if rs <= is {
		t.Fatalf("相关条目应得分更高：相关=%.3f 无关=%.3f", rs, is)
	}
}

func TestLocalScorerKeywordBoost(t *testing.T) {
	s := NewLocalScorer(InterestProfile{}, []string{"Wails"})
	now := time.Now()
	hit := Item{Title: "Wails v2 发布", Body: "桌面框架更新", PublishedAt: now.Format("2006-01-02T15:04:05")}
	miss := Item{Title: "桌面框架更新", Body: "另一个项目", PublishedAt: now.Format("2006-01-02T15:04:05")}
	hs, reason := s.Score(hit, 1, now)
	ms, _ := s.Score(miss, 1, now)
	if hs <= ms {
		t.Fatalf("命中关键词应更高：命中=%.3f 未命中=%.3f", hs, ms)
	}
	if reason == "" || !contains(reason, "Wails") {
		t.Fatalf("理由应点出关键词，实际 %q", reason)
	}
}

func TestLocalScorerFreshness(t *testing.T) {
	s := NewLocalScorer(InterestProfile{}, nil)
	now := time.Now()
	fresh := Item{Title: "同样的标题", Body: "同样的正文内容", PublishedAt: now.Format("2006-01-02T15:04:05")}
	old := Item{Title: "同样的标题", Body: "同样的正文内容", PublishedAt: now.AddDate(0, 0, -30).Format("2006-01-02T15:04:05")}
	fs, _ := s.Score(fresh, 1, now)
	os, _ := s.Score(old, 1, now)
	if fs <= os {
		t.Fatalf("新内容应更高：新=%.3f 旧=%.3f", fs, os)
	}
}

func TestLocalScorerWeight(t *testing.T) {
	s := NewLocalScorer(InterestProfile{}, nil)
	now := time.Now()
	it := Item{Title: "标题", Body: "一段足够长的正文内容用于比较", PublishedAt: now.Format("2006-01-02T15:04:05")}
	low, _ := s.Score(it, 0.5, now)
	high, _ := s.Score(it, 1.5, now)
	if high <= low {
		t.Fatalf("高权重源应更高：高=%.3f 低=%.3f", high, low)
	}
	if high > 1 || low < 0 {
		t.Fatalf("分数必须夹在 0–1：%f %f", high, low)
	}
}

func TestLocalScorerShortContent(t *testing.T) {
	s := NewLocalScorer(InterestProfile{}, nil)
	score, reason := s.Score(Item{Title: "短", Body: ""}, 1, time.Now())
	if score <= 0 || score > 1 || reason == "" {
		t.Fatalf("短内容也要给出合理分与理由：%f %q", score, reason)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
}
