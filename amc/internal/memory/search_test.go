package memory

import (
	"path/filepath"
	"testing"

	"amc/internal/store"
)

func TestQueryNodesMatchesTitleContentSummary(t *testing.T) {
	db, err := store.Connect(filepath.Join(t.TempDir(), "search.db"))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer db.Close()
	if err := store.InitDB(db); err != nil {
		t.Fatalf("init db: %v", err)
	}
	ts := "2026-11-30T10:00:00"
	insert := func(title, content, summary string) {
		if _, err := db.Exec(
			`INSERT INTO node(type, title, content, summary, importance, status,
			 source_segment_ids, created_at, updated_at)
			 VALUES ('fact', ?, ?, ?, 0.5, 'active', '[]', ?, ?)`,
			title, content, summary, ts, ts); err != nil {
			t.Fatalf("insert: %v", err)
		}
	}
	insert("洛必达法则", "用于求 0/0 型极限", "摘要一")
	insert("线性代数", "矩阵与行列式", "摘要二")

	byContent, err := QueryNodes(db, "0/0", 10)
	if err != nil {
		t.Fatalf("QueryNodes: %v", err)
	}
	if len(byContent) != 1 || byContent[0].Title != "洛必达法则" {
		t.Fatalf("content search = %+v", byContent)
	}

	bySummary, err := QueryNodes(db, "摘要二", 10)
	if err != nil {
		t.Fatalf("QueryNodes: %v", err)
	}
	if len(bySummary) != 1 || bySummary[0].Title != "线性代数" {
		t.Fatalf("summary search = %+v", bySummary)
	}

	all, err := QueryNodes(db, "", 0)
	if err != nil {
		t.Fatalf("QueryNodes all: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("all nodes = %d, want 2", len(all))
	}

	limited, err := QueryNodes(db, "", 1)
	if err != nil {
		t.Fatalf("QueryNodes limit: %v", err)
	}
	if len(limited) != 1 {
		t.Fatalf("limit = %d, want 1", len(limited))
	}
}
