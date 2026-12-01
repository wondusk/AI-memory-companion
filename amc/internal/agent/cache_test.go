package agent

import "testing"

func TestBuildNodeIndexDoesNotMutateCache(t *testing.T) {
	db := testDB(t)
	resetBriefCache()
	insertNode(t, db, "摘要一", "内容一")
	insertNode(t, db, "摘要二", "内容二")

	first, err := BuildNodeIndex(db, nil, 1, "")
	if err != nil {
		t.Fatalf("BuildNodeIndex: %v", err)
	}
	if len(first) != 1 {
		t.Fatalf("期望 1 条，得到 %d", len(first))
	}
	first[0].Title = "被调用方改坏"

	second, err := BuildNodeIndex(db, nil, 1, "")
	if err != nil {
		t.Fatalf("BuildNodeIndex: %v", err)
	}
	if len(second) != 1 {
		t.Fatalf("期望 1 条，得到 %d", len(second))
	}
	if second[0].Title == "被调用方改坏" {
		t.Fatal("BuildNodeIndex 返回了缓存内部切片，调用方修改污染了缓存")
	}
}
