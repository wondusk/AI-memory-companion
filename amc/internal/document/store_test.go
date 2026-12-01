package document

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"

	"amc/internal/store"
)

func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := store.Connect(filepath.Join(t.TempDir(), "doc.db"))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.InitDB(db); err != nil {
		t.Fatalf("init db: %v", err)
	}
	return db
}

func TestSetArchivedSkipsPendingRetry(t *testing.T) {
	db := openTestDB(t)
	ts := "2026-12-01T10:00:00"
	res, err := db.Exec(`
		INSERT INTO document(sha256, title, status, created_at)
		VALUES ('sha-archive', '报告', 'pending', ?)`, ts)
	if err != nil {
		t.Fatalf("insert document: %v", err)
	}
	docID, _ := res.LastInsertId()

	ok, err := SetArchived(db, docID, true)
	if err != nil || !ok {
		t.Fatalf("SetArchived = %v, %v", ok, err)
	}
	var archived int
	if err := db.QueryRow("SELECT archived FROM document WHERE id=?", docID).Scan(&archived); err != nil {
		t.Fatalf("query archived: %v", err)
	}
	if archived != 1 {
		t.Fatalf("archived = %d, want 1", archived)
	}
	pending, err := PendingDocumentIDs(db, 3)
	if err != nil {
		t.Fatalf("PendingDocumentIDs: %v", err)
	}
	if len(pending) != 0 {
		t.Fatalf("归档文档不应进入夜间重试，实际 %v", pending)
	}
	if _, err := SetArchived(db, docID, false); err != nil {
		t.Fatalf("restore: %v", err)
	}
	pending, err = PendingDocumentIDs(db, 3)
	if err != nil || len(pending) != 1 || pending[0] != docID {
		t.Fatalf("恢复后应回到重试队列，pending=%v err=%v", pending, err)
	}
}

func TestResetDocumentForForceDropsOldParts(t *testing.T) {
	db := openTestDB(t)
	ts := "2026-12-01T10:00:00"
	res, err := db.Exec(`
		INSERT INTO document(sha256, title, status, archived, created_at)
		VALUES ('sha-force', '论文', 'processed', 1, ?)`, ts)
	if err != nil {
		t.Fatalf("insert document: %v", err)
	}
	docID, _ := res.LastInsertId()

	var dayID int64
	if err := db.QueryRow(`
		INSERT INTO node(type, title, content, status, created_at, updated_at)
		VALUES ('day', '2026-12-01', '', 'active', ?, ?) RETURNING id`, ts, ts).Scan(&dayID); err != nil {
		t.Fatalf("insert day node: %v", err)
	}
	var partID int64
	if err := db.QueryRow(`
		INSERT INTO node(type, title, content, status, document_id, part_index, created_at, updated_at)
		VALUES ('fact', '论文要点', '内容', 'active', ?, 0, ?, ?) RETURNING id`,
		docID, ts, ts).Scan(&partID); err != nil {
		t.Fatalf("insert part node: %v", err)
	}
	if _, err := db.Exec(`
		INSERT INTO edge(src, dst, relation, created_at) VALUES (?, ?, 'part_of', ?)`,
		partID, dayID, ts); err != nil {
		t.Fatalf("insert edge: %v", err)
	}
	if _, err := db.Exec(`
		INSERT INTO segment(ts_start, ts_end, text_masked, document_id, processed)
		VALUES (?, ?, '片段', ?, 1)`, ts, ts, docID); err != nil {
		t.Fatalf("insert segment: %v", err)
	}
	ids, _ := json.Marshal([]int64{partID, 999})
	if _, err := db.Exec(`
		INSERT INTO daily_summary(date, summary, topics, node_ids) VALUES ('2026-12-01', '摘要', '[]', ?)`,
		string(ids)); err != nil {
		t.Fatalf("insert summary: %v", err)
	}

	if err := ResetDocumentForForce(db, docID); err != nil {
		t.Fatalf("ResetDocumentForForce: %v", err)
	}

	var nodeCount, edgeCount, processed int
	var archived int
	var rawIDs string
	if err := db.QueryRow("SELECT COUNT(*) FROM node WHERE document_id=?", docID).Scan(&nodeCount); err != nil {
		t.Fatalf("count nodes: %v", err)
	}
	if err := db.QueryRow("SELECT COUNT(*) FROM edge WHERE src=? OR dst=?", partID, partID).Scan(&edgeCount); err != nil {
		t.Fatalf("count edges: %v", err)
	}
	if err := db.QueryRow("SELECT processed FROM segment WHERE document_id=?", docID).Scan(&processed); err != nil {
		t.Fatalf("query segment: %v", err)
	}
	if err := db.QueryRow("SELECT archived FROM document WHERE id=?", docID).Scan(&archived); err != nil {
		t.Fatalf("query document: %v", err)
	}
	if err := db.QueryRow("SELECT node_ids FROM daily_summary WHERE date='2026-12-01'").Scan(&rawIDs); err != nil {
		t.Fatalf("query summary: %v", err)
	}
	if nodeCount != 0 || edgeCount != 0 {
		t.Fatalf("旧 part 节点/边应被清理，nodes=%d edges=%d", nodeCount, edgeCount)
	}
	if processed != 0 {
		t.Fatalf("片段应重置为未处理，processed=%d", processed)
	}
	if archived != 0 {
		t.Fatalf("force 重跑应取消归档，archived=%d", archived)
	}
	var kept []int64
	if err := json.Unmarshal([]byte(rawIDs), &kept); err != nil {
		t.Fatalf("summary ids: %v", err)
	}
	if len(kept) != 1 || kept[0] != 999 {
		t.Fatalf("daily_summary 应只保留非文档节点，实际 %v", kept)
	}
}
