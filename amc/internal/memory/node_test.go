package memory_test

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"amc/internal/memory"
	"amc/internal/store"
)

func recycleTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := store.Connect(filepath.Join(t.TempDir(), "memory.db"))
	if err != nil {
		t.Fatalf("连接失败: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func insertRecycleNode(t *testing.T, db *sql.DB, title string, importance float64) int64 {
	t.Helper()
	res, err := db.Exec(`INSERT INTO node(type,title,content,summary,importance,status,source_segment_ids,
		created_at,updated_at,step,interval_days,due_at,reps,lapses)
		VALUES('concept',?,'内容','摘要',?,'active','[]','2026-11-30T10:00:00','2026-11-30T10:00:00',1,3,'2026-12-01',0,0)`,
		title, importance)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

func TestArchiveAndRestoreNode(t *testing.T) {
	db := recycleTestDB(t)
	id := insertRecycleNode(t, db, "洛必达法则", 0.8)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)

	ok, err := memory.ArchiveNode(db, id, now)
	if err != nil || !ok {
		t.Fatalf("ArchiveNode: ok=%v err=%v", ok, err)
	}
	var status string
	var due sql.NullString
	if err := db.QueryRow("SELECT status, due_at FROM node WHERE id=?", id).Scan(&status, &due); err != nil {
		t.Fatal(err)
	}
	if status != "archived" || due.Valid {
		t.Fatalf("归档后应为 archived 且 due_at 为空，实际 status=%s due=%v", status, due)
	}

	archived, err := memory.ListArchived(db, 10)
	if err != nil || len(archived) != 1 || archived[0].ID != id {
		t.Fatalf("ListArchived: %v %v", archived, err)
	}

	ok, err = memory.RestoreNode(db, id, now)
	if err != nil || !ok {
		t.Fatalf("RestoreNode: ok=%v err=%v", ok, err)
	}
	if err := db.QueryRow("SELECT status, due_at FROM node WHERE id=?", id).Scan(&status, &due); err != nil {
		t.Fatal(err)
	}
	if status != "active" || !due.Valid || due.String != "2026-12-02" {
		t.Fatalf("恢复后应 active 且次日到期，实际 status=%s due=%v", status, due)
	}
}

func TestRestoreSkipsReviewForTodo(t *testing.T) {
	db := recycleTestDB(t)
	res, err := db.Exec(`INSERT INTO node(type,title,content,summary,importance,status,source_segment_ids,
		created_at,updated_at,step,interval_days,due_at,reps,lapses)
		VALUES('todo','交作业','',  '',0.5,'archived','[]','2026-11-30T10:00:00','2026-11-30T10:00:00',0,1,NULL,0,0)`)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	if _, err := memory.RestoreNode(db, id, time.Now()); err != nil {
		t.Fatal(err)
	}
	var due sql.NullString
	if err := db.QueryRow("SELECT due_at FROM node WHERE id=?", id).Scan(&due); err != nil {
		t.Fatal(err)
	}
	if due.Valid {
		t.Fatalf("todo 恢复后不应进入复习队列，due_at=%v", due)
	}
}
