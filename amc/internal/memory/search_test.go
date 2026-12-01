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

func TestSearchNodesRanksRelevantAndSkipsInactive(t *testing.T) {
	db, err := store.Connect(filepath.Join(t.TempDir(), "search-bm25.db"))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer db.Close()
	if err := store.InitDB(db); err != nil {
		t.Fatalf("init db: %v", err)
	}
	insert := func(nodeType, title, content, status, updatedAt string) {
		if _, err := db.Exec(
			`INSERT INTO node(type, title, content, summary, importance, status,
			 source_segment_ids, created_at, updated_at)
			 VALUES (?, ?, ?, '', 0.5, ?, '[]', ?, ?)`,
			nodeType, title, content, status, updatedAt, updatedAt); err != nil {
			t.Fatalf("insert: %v", err)
		}
	}
	insert("fact", "矩阵的秩", "秩等于行阶梯形非零行数", "active", "2026-11-01T10:00:00")
	insert("fact", "咖啡笔记", "今天试了手冲和冷萃", "active", "2026-11-30T10:00:00")
	insert("fact", "矩阵已归档", "矩阵的秩 旧的笔记", "archived", "2026-11-29T10:00:00")
	insert("day", "2026-11-30", "日程锚点", "active", "2026-11-30T10:00:00")

	hits, err := SearchNodes(db, "矩阵的秩", 10)
	if err != nil {
		t.Fatalf("SearchNodes: %v", err)
	}
	if len(hits) != 1 || hits[0].Title != "矩阵的秩" {
		t.Fatalf("只应命中活跃的矩阵节点，实际 %+v", hits)
	}

	recent, err := SearchNodes(db, "", 10)
	if err != nil {
		t.Fatalf("SearchNodes empty: %v", err)
	}
	if len(recent) != 2 || recent[0].Title != "咖啡笔记" {
		t.Fatalf("空查询应按更新时间倒序并排除 day/archived，实际 %+v", recent)
	}
}
