package signal

import (
	"database/sql"
	"path/filepath"
	"testing"

	"amc/internal/store"
)

func testNode(t *testing.T) (*sql.DB, int64) {
	t.Helper()
	db, err := store.Connect(filepath.Join(t.TempDir(), "signal.db"))
	if err != nil {
		t.Fatalf("连接失败: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	res, err := db.Exec(`INSERT INTO node(type, title, content, importance, status, created_at, updated_at)
		VALUES ('concept','洛必达法则','内容',0.5,'active','2026-12-01T00:00:00','2026-12-01T00:00:00')`)
	if err != nil {
		t.Fatalf("插入节点失败: %v", err)
	}
	id, _ := res.LastInsertId()
	return db, id
}

func TestRecordAndCount(t *testing.T) {
	db, nodeID := testNode(t)
	for _, kind := range []string{KindRepeat, KindRepeat, "review_remembered"} {
		if err := Record(db, nodeID, kind, RepeatStep, "agentic"); err != nil {
			t.Fatalf("Record(%s): %v", kind, err)
		}
	}
	repeats, err := Count(db, nodeID, KindRepeat)
	if err != nil {
		t.Fatalf("Count: %v", err)
	}
	if repeats != 2 {
		t.Fatalf("repeat 信号应为 2 条，实际 %d", repeats)
	}
	reviews, err := Count(db, nodeID, "review_remembered")
	if err != nil {
		t.Fatalf("Count: %v", err)
	}
	if reviews != 1 {
		t.Fatalf("review_remembered 信号应为 1 条，实际 %d", reviews)
	}
}

func TestRecordRejectsInvalidArgs(t *testing.T) {
	db, nodeID := testNode(t)
	if err := Record(db, 0, KindRepeat, RepeatStep, "agentic"); err == nil {
		t.Fatal("nodeID 为 0 应报错")
	}
	if err := Record(db, nodeID, "", RepeatStep, "agentic"); err == nil {
		t.Fatal("kind 为空应报错")
	}
	if err := Record(nil, nodeID, KindRepeat, RepeatStep, "agentic"); err == nil {
		t.Fatal("db 为 nil 应报错")
	}
}

func TestRepeatBonusCaps(t *testing.T) {
	if got := RepeatBonus(0); got != 0 {
		t.Fatalf("0 次重复应无加成，实际 %v", got)
	}
	if got := RepeatBonus(1); got != RepeatStep {
		t.Fatalf("1 次重复应为 %v，实际 %v", RepeatStep, got)
	}
	if got := RepeatBonus(3); got != RepeatCap {
		t.Fatalf("3 次重复应到上限 %v，实际 %v", RepeatCap, got)
	}
	if got := RepeatBonus(50); got != RepeatCap {
		t.Fatalf("加成不应超过上限 %v，实际 %v", RepeatCap, got)
	}
}
