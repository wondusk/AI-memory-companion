package retrieval

import "testing"

func TestIndexMatchesRank(t *testing.T) {
	docs := []Doc{
		{ID: 1, Title: "洛必达法则", Summary: "极限", Content: "0/0 型极限可分别求导", Importance: 0.8, UpdatedAt: "2026-11-01"},
		{ID: 2, Title: "泰勒展开", Summary: "近似", Content: "用多项式近似函数", Importance: 0.6, UpdatedAt: "2026-11-02"},
		{ID: 3, Title: "线性代数", Summary: "矩阵", Content: "特征值与特征向量", Importance: 0.7, UpdatedAt: "2026-11-03"},
	}
	idx := BuildIndex(docs)
	got := idx.RankHybrid("洛必达 极限", nil, nil, 5)
	want := RankHybrid("洛必达 极限", docs, nil, nil, 5)
	if len(got) == 0 || len(got) != len(want) {
		t.Fatalf("结果数量不一致 got=%d want=%d", len(got), len(want))
	}
	for i := range got {
		if got[i].ID != want[i].ID {
			t.Fatalf("顺序不一致: got=%v want=%v", docIDs(got), docIDs(want))
		}
	}
}

func TestIndexEmptyQueryUsesRecent(t *testing.T) {
	docs := []Doc{{ID: 1, UpdatedAt: "2026-11-01"}, {ID: 2, UpdatedAt: "2026-11-03"}}
	idx := BuildIndex(docs)
	out := idx.Rank("", 1)
	if len(out) != 1 || out[0].ID != 2 {
		t.Fatalf("空查询应返回最新文档: %+v", out)
	}
}

func docIDs(docs []Doc) []int64 {
	out := make([]int64, len(docs))
	for i, d := range docs {
		out[i] = d.ID
	}
	return out
}
