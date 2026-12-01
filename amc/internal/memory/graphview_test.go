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
