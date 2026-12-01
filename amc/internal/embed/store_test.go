package embed

import (
	"database/sql"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"amc/internal/store"
)

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := store.Connect(filepath.Join(t.TempDir(), "embed.db"))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.InitDB(db); err != nil {
		t.Fatalf("init db: %v", err)
	}
	return db
}

func TestVectorRoundTrip(t *testing.T) {
	vec := make([]float32, Dim)
	for i := range vec {
		vec[i] = float32(i) / 100
	}
	decoded, err := DecodeVector(EncodeVector(vec))
	if err != nil || len(decoded) != Dim || decoded[7] != vec[7] {
		t.Fatalf("roundtrip = %v, %v", decoded, err)
	}
	if _, err := DecodeVector([]byte{1, 2, 3}); err == nil {
		t.Fatalf("长度异常应报错")
	}
}

func TestPendingSaveLoadCounts(t *testing.T) {
	db := openDB(t)
	ts := "2026-12-01T10:00:00"
	insert := func(title, content, status, model string) int64 {
		var id int64
		if err := db.QueryRow(`
			INSERT INTO node(type,title,content,summary,importance,status,source_segment_ids,
				created_at,updated_at,embedding,embedding_model)
			VALUES ('fact',?,?,'',0.5,?,'[]',?,?,NULL,?)
			RETURNING id`, title, content, status, ts, ts, model).Scan(&id); err != nil {
			t.Fatalf("insert: %v", err)
		}
		return id
	}
	idActive := insert("矩阵的秩", "秩等于非零行数", "active", "")
	insert("已归档", "旧内容", "archived", "")

	pending, err := Pending(db, ModelName, 10)
	if err != nil {
		t.Fatalf("Pending: %v", err)
	}
	if len(pending) != 1 || pending[0].ID != idActive {
		t.Fatalf("pending = %+v", pending)
	}

	vec := make([]float32, Dim)
	vec[0] = 1
	if err := SaveVectors(db, ModelName, map[int64][]float32{idActive: vec}); err != nil {
		t.Fatalf("SaveVectors: %v", err)
	}
	embedded, pendingCount, err := Counts(db, ModelName)
	if err != nil || embedded != 1 || pendingCount != 0 {
		t.Fatalf("counts = %d/%d err=%v", embedded, pendingCount, err)
	}
	vectors, err := LoadVectors(db, ModelName)
	if err != nil || len(vectors) != 1 || len(vectors[idActive]) != Dim {
		t.Fatalf("vectors = %+v err=%v", vectors, err)
	}
}

func TestDocumentTextIncludesFields(t *testing.T) {
	text := DocumentText(NodeText{Title: "标题", Summary: "摘要", Content: "正文"})
	if text != "标题\n摘要\n正文" {
		t.Fatalf("DocumentText = %q", text)
	}
}

func TestLoadVectorsForSubset(t *testing.T) {
	db := openDB(t)
	ts := "2026-12-01T10:00:00"
	insert := func(title string) int64 {
		var id int64
		if err := db.QueryRow(`INSERT INTO node(type,title,content,summary,importance,status,
			source_segment_ids,created_at,updated_at,embedding,embedding_model)
			VALUES ('fact',?,'内容','',0.5,'active','[]',?,?,NULL,'') RETURNING id`,
			title, ts, ts).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	a, b, c := insert("A"), insert("B"), insert("C")
	vec := make([]float32, Dim)
	vec[0] = 1
	if err := SaveVectors(db, ModelName, map[int64][]float32{a: vec, b: vec, c: vec}); err != nil {
		t.Fatal(err)
	}
	got, err := LoadVectorsFor(db, ModelName, []int64{a, c})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || len(got[a]) != Dim || len(got[c]) != Dim {
		t.Fatalf("subset = %+v", got)
	}
	if _, ok := got[b]; ok {
		t.Fatal("不应加载未请求的节点")
	}
}

func TestIdleWatcherStopsServer(t *testing.T) {
	m := &Manager{http: nil, idle: 30 * time.Millisecond, idleEvery: 10 * time.Millisecond}
	m.cmd = exec.Command("cmd", "/c", "ping -n 30 127.0.0.1")
	if err := m.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	m.lastUsed = time.Now()
	go m.idleWatcher()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if m.Status().Running == false {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("空闲后 llama-server 未被停止")
}
