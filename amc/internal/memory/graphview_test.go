package memory_test

import (
	"testing"

	"amc/internal/memory"
)

func TestGraphReturnsNodesAndEdges(t *testing.T) {
	db := recycleTestDB(t)
	a := insertRecycleNode(t, db, "洛必达法则", 0.8)
	b := insertRecycleNode(t, db, "矩阵的秩", 0.5)

	now := "2026-12-01T10:00:00"
	if _, err := db.Exec(`INSERT INTO edge(src,dst,relation,weight,created_at) VALUES(?,?,'related',1.0,?)`, a, b, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO edge(src,dst,relation,weight,created_at) VALUES(?,?,'part_of',1.0,?)`, b, a, now); err != nil {
		t.Fatal(err)
	}

	data, err := memory.Graph(db, 10)
	if err != nil {
		t.Fatalf("Graph: %v", err)
	}
	if len(data.Nodes) != 2 {
		t.Fatalf("应有 2 个节点，实际 %d", len(data.Nodes))
	}
	if len(data.Edges) != 2 {
		t.Fatalf("应有 2 条边（两端都在节点集内），实际 %d", len(data.Edges))
	}
	for _, n := range data.Nodes {
		if n.Degree != 2 {
			t.Fatalf("节点 %d 度数应为 2（两条关联边各算一次），实际 %d", n.ID, n.Degree)
		}
	}
	if data.Truncated {
		t.Fatal("节点数小于上限时不应标记截断")
	}

	// 边的一端不在节点集内时应被过滤
	small, err := memory.Graph(db, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(small.Nodes) != 1 || len(small.Edges) != 0 {
		t.Fatalf("limit=1 时应只有 1 个节点、0 条边，实际 %d/%d", len(small.Nodes), len(small.Edges))
	}
	if !small.Truncated {
		t.Fatal("节点被截断时应标记 Truncated")
	}
}

func TestSimilarEdgesSkipsExistingPairs(t *testing.T) {
	nodes := []memory.GraphNode{{ID: 1}, {ID: 2}, {ID: 3}}
	vectors := map[int64][]float32{
		1: {1, 0},
		2: {0.95, 0.31},
		3: {0.7, 0.7},
	}
	existing := []memory.GraphEdge{{Src: 1, Dst: 2, Relation: "related", Weight: 1}}
	edges := memory.SimilarEdges(nodes, existing, vectors)
	if len(edges) == 0 {
		t.Fatalf("应生成语义相似边")
	}
	for _, e := range edges {
		if e.Relation != "similar" {
			t.Fatalf("关系应为 similar: %+v", e)
		}
		a, b := e.Src, e.Dst
		if a > b {
			a, b = b, a
		}
		if a == 1 && b == 2 {
			t.Fatalf("已有关系的节点对不应重复连线")
		}
		if e.Weight < 0.62 || e.Weight > 1 {
			t.Fatalf("权重异常: %+v", e)
		}
	}
	if got := memory.SimilarEdges(nodes, existing, nil); got != nil {
		t.Fatalf("没有向量时不应生成相似边")
	}
}

func TestGraphHasNonNilEdgesWithoutRelations(t *testing.T) {
	db := recycleTestDB(t)
	insertRecycleNode(t, db, "孤立记忆甲", 0.6)
	insertRecycleNode(t, db, "孤立记忆乙", 0.4)
	data, err := memory.Graph(db, 50)
	if err != nil {
		t.Fatalf("Graph: %v", err)
	}
	if data.Edges == nil {
		t.Fatalf("没有边时也应返回空数组而不是 null")
	}
	if len(data.Edges) != 0 {
		t.Fatalf("不应凭空生成边: %+v", data.Edges)
	}
}
