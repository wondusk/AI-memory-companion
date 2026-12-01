package backup_test

import (
	"archive/zip"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"amc/internal/backup"
	"amc/internal/store"
)

func testDB(t *testing.T) (*sql.DB, string) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "memory.db")
	db, err := store.Connect(dbPath)
	if err != nil {
		t.Fatalf("连接失败: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db, dbPath
}

func TestExportMarkdownIncludesActiveNodes(t *testing.T) {
	db, _ := testDB(t)
	_, err := db.Exec(`INSERT INTO node(type,title,content,summary,importance,status,source_segment_ids,
		created_at,updated_at,step,interval_days,due_at,reps,lapses)
		VALUES('concept','洛必达法则','0/0 型可分别求导','摘要',0.8,'active','[]','2026-11-30T10:00:00','2026-11-30T10:00:00',0,1,NULL,0,0)`)
	if err != nil {
		t.Fatal(err)
	}
	md, err := backup.ExportMarkdown(db, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"AI 记忆库导出", "共 1 条", "[#1] 洛必达法则", "0/0 型可分别求导", "重要度：0.80"} {
		if !strings.Contains(md, want) {
			t.Fatalf("导出内容缺少 %q:\n%s", want, md)
		}
	}
}

func TestCreateWritesZipWithDatabaseAndEnv(t *testing.T) {
	db, dbPath := testDB(t)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("ANTHROPIC_AUTH_TOKEN=sk-test-12345678\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "data", "settings.json"), []byte(`{"nightly_enabled":true}`), 0o644); err != nil {
		t.Fatal(err)
	}

	path, err := backup.Create(db, root, dbPath)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("备份文件不存在: %v", err)
	}
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatalf("不是合法 zip: %v", err)
	}
	defer zr.Close()
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	for _, want := range []string{"memory.db", ".env", "settings.json"} {
		if !names[want] {
			t.Fatalf("zip 缺少 %s，实际: %v", want, names)
		}
	}
}
