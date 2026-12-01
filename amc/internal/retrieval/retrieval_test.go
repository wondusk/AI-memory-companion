package retrieval

import "testing"

func ids(docs []Doc) []int64 {
	out := make([]int64, len(docs))
	for i, d := range docs {
		out[i] = d.ID
	}
	return out
}

func TestRankFavorsRareTerm(t *testing.T) {
	docs := []Doc{
		{ID: 1, Title: "学习计划", Content: "学习 学习 学习 学习"},
		{ID: 2, Title: "量子计算", Content: "量子比特与叠加态"},
		{ID: 3, Title: "日常", Content: "今天去喝咖啡"},
	}
	got := Rank("量子计算", docs, 0)
	if len(got) == 0 || got[0].ID != 2 {
		t.Fatalf("应把命中罕见词的文档排在首位，实际 %v", ids(got))
	}
	if len(got) != 1 {
		t.Fatalf("无关文档不应出现在结果里，实际 %v", ids(got))
	}
}

func TestRankPrefersTitleHit(t *testing.T) {
	docs := []Doc{
		{ID: 1, Title: "高数笔记", Content: "洛必达法则 洛必达法则 洛必达法则"},
		{ID: 2, Title: "洛必达法则", Content: "求解 0/0 型极限的方法"},
	}
	got := Rank("洛必达法则", docs, 0)
	if len(got) < 2 || got[0].ID != 2 {
		t.Fatalf("标题完全命中的文档应排第一，实际 %v", ids(got))
	}
}

func TestRankNoMatchReturnsEmpty(t *testing.T) {
	docs := []Doc{{ID: 1, Title: "咖啡", Content: "今天喝手冲"}}
	if got := Rank("矩阵分解", docs, 0); len(got) != 0 {
		t.Fatalf("没有词项命中时应返回空，实际 %v", ids(got))
	}
}

func TestRankEmptyQuerySortsByRecent(t *testing.T) {
	docs := []Doc{
		{ID: 1, Title: "旧", UpdatedAt: "2026-11-01T10:00:00"},
		{ID: 2, Title: "新", UpdatedAt: "2026-11-30T10:00:00"},
		{ID: 3, Title: "中", UpdatedAt: "2026-11-20T10:00:00"},
	}
	got := ids(Rank("  ", docs, 2))
	if len(got) != 2 || got[0] != 2 || got[1] != 3 {
		t.Fatalf("空查询应按更新时间倒序并遵守 limit，实际 %v", got)
	}
}

func TestRankRespectsLimit(t *testing.T) {
	docs := []Doc{
		{ID: 1, Title: "学习计划", Content: "学习计划"},
		{ID: 2, Title: "学习笔记", Content: "学习笔记"},
		{ID: 3, Title: "学习总结", Content: "学习总结"},
	}
	if got := Rank("学习", docs, 2); len(got) != 2 {
		t.Fatalf("limit=2 时返回 %d 项", len(got))
	}
}
