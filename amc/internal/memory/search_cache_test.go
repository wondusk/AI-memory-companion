package memory

import (
	"path/filepath"
	"testing"

	"amc/internal/store"
)

func TestInvalidateSearchCacheSeesNewNode(t *testing.T) {
	InvalidateSearchCache()
	defer InvalidateSearchCache()
	db, err := store.Connect(filepath.Join(t.TempDir(), "cache.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO node(type, title, content, summary, importance, status,
		source_segment_ids, created_at, updated_at)
		VALUES ('concept','苹果','苹果是一种水果','水果',0.5,'active','[]','2026-11-01','2026-11-01')`); err != nil {
		t.Fatal(err)
	}
	first, err := SearchNodesWithVectors(db, "苹果", 10, nil, nil)
	if err != nil || len(first) != 1 {
		t.Fatalf("首次搜索: %v, %d", err, len(first))
	}
	if _, err := db.Exec(`INSERT INTO node(type, title, content, summary, importance, status,
		source_segment_ids, created_at, updated_at)
		VALUES ('concept','苹果派','苹果做的甜点','甜点',0.5,'active','[]','2026-11-02','2026-11-02')`); err != nil {
		t.Fatal(err)
	}
	cached, _ := SearchNodesWithVectors(db, "苹果", 10, nil, nil)
	if len(cached) != 1 {
		t.Fatalf("缓存期内应仍是 1 条，实际 %d", len(cached))
	}
	InvalidateSearchCache()
	fresh, _ := SearchNodesWithVectors(db, "苹果", 10, nil, nil)
	if len(fresh) != 2 {
		t.Fatalf("失效后应看到 2 条，实际 %d", len(fresh))
	}
}
