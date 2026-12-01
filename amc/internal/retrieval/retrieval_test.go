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

func TestCosine(t *testing.T) {
	if got := Cosine([]float32{1, 0}, []float32{1, 0}); got < 0.999 {
		t.Fatalf("同向量余弦应接近 1，得到 %f", got)
	}
	if got := Cosine([]float32{1, 0}, []float32{0, 1}); got > 0.001 {
		t.Fatalf("正交向量余弦应为 0，得到 %f", got)
	}
	if Cosine(nil, []float32{1}) != 0 || Cosine([]float32{0, 0}, []float32{1, 1}) != 0 {
		t.Fatalf("零向量或维度不一致应返回 0")
	}
}

func TestRankHybridUsesSemanticMatch(t *testing.T) {
	docs := []Doc{
		{ID: 1, Title: "咖啡笔记", Content: "今天试了冷萃", UpdatedAt: "2026-11-01T10:00:00"},
		{ID: 2, Title: "矩阵与行列式", Content: "矩阵的秩", UpdatedAt: "2026-11-02T10:00:00"},
	}
	vectors := map[int64][]float32{
		1: {1, 0, 0},
		2: {0, 1, 0},
	}
	got := RankHybrid("如何冲一杯咖啡", docs, []float32{1, 0, 0}, vectors, 10)
	if len(got) == 0 || got[0].ID != 1 {
		t.Fatalf("语义命中应排第一，实际 %v", ids(got))
	}
	found := false
	for _, d := range got {
		if d.ID == 2 {
			found = true
		}
	}
	if found {
		t.Fatalf("既不语义相关也无词项命中的文档不应出现，实际 %v", ids(got))
	}
}

func TestRankHybridKeepsLexicalHits(t *testing.T) {
	docs := []Doc{
		{ID: 1, Title: "手冲心得", Content: "水温九十二度", UpdatedAt: "2026-11-01T10:00:00"},
		{ID: 2, Title: "矩阵", Content: "秩等于非零行数", UpdatedAt: "2026-11-02T10:00:00"},
	}
	vectors := map[int64][]float32{
		1: {1, 0},
		2: {0, 1},
	}
	got := RankHybrid("矩阵", docs, []float32{1, 0}, vectors, 10)
	if len(got) != 2 || got[1].ID != 2 {
		t.Fatalf("词项命中的文档应保留在结果里，实际 %v", ids(got))
	}
}

func TestRankHybridFallsBackWithoutVectors(t *testing.T) {
	docs := []Doc{
		{ID: 1, Title: "洛必达法则", Content: "求极限", UpdatedAt: "2026-11-01T10:00:00"},
		{ID: 2, Title: "咖啡", Content: "手冲", UpdatedAt: "2026-11-02T10:00:00"},
	}
	want := ids(Rank("洛必达", docs, 10))
	got := ids(RankHybrid("洛必达", docs, nil, nil, 10))
	if len(got) != len(want) || len(got) == 0 || got[0] != want[0] {
		t.Fatalf("无向量时应退回 BM25，got=%v want=%v", got, want)
	}
}
