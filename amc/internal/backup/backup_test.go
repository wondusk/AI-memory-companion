package backup_test

import (
	"archive/zip"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"amc/internal/backup"
	"amc/internal/secret"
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

	res, err := backup.Create(db, root, dbPath)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if !res.IncludedEnv || !res.PlaintextKey {
		t.Fatalf("未加密 key 应包含 .env 并提示明文: %+v", res)
	}
	path := res.Path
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

func TestExtractDatabaseAndPrune(t *testing.T) {
	db, dbPath := testDB(t)
	root := t.TempDir()
	res, err := backup.Create(db, root, dbPath)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	dest := filepath.Join(t.TempDir(), "restored.db")
	if err := backup.ExtractDatabase(res.Path, dest); err != nil {
		t.Fatalf("ExtractDatabase: %v", err)
	}
	if _, err := os.Stat(dest); err != nil {
		t.Fatalf("解压后的数据库不存在: %v", err)
	}

	pruneDir := filepath.Join(t.TempDir(), "backups")
	if err := os.MkdirAll(pruneDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		name := fmt.Sprintf("amc-auto-backup-202601%02d-000000.zip", i+1)
		if err := os.WriteFile(filepath.Join(pruneDir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	removed, err := backup.Prune(pruneDir, "amc-auto-backup-", 3)
	if err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if removed != 7 {
		t.Fatalf("应删除 7 份，实际 %d", removed)
	}
	left, _ := os.ReadDir(pruneDir)
	if len(left) != 3 {
		t.Fatalf("应保留 3 份，实际 %d", len(left))
	}
}

func TestCreateSkipsEnvWhenKeyEncrypted(t *testing.T) {
	db, dbPath := testDB(t)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := secret.Save(filepath.Join(root, "data", "secret.bin"), "sk-encrypted"); err != nil {
		t.Fatalf("secret.Save: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("ANTHROPIC_AUTH_TOKEN=sk-plain\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := backup.Create(db, root, dbPath)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if res.IncludedEnv || res.PlaintextKey {
		t.Fatalf("已加密时不应包含 .env: %+v", res)
	}
	zr, err := zip.OpenReader(res.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	for _, f := range zr.File {
		if f.Name == ".env" {
			t.Fatal("备份里不应出现 .env")
		}
	}
}

func TestCreateEncryptedAndExtract(t *testing.T) {
	db, dbPath := testDB(t)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO node(type,title,content,summary,importance,status,source_segment_ids,
		created_at,updated_at,step,interval_days,due_at,reps,lapses)
		VALUES('fact','加密备份测试','正文','摘要',0.5,'active','[]','2026-12-03T10:00:00','2026-12-03T10:00:00',0,1,NULL,0,0)`); err != nil {
		t.Fatal(err)
	}
	res, err := backup.CreateEncrypted(db, root, dbPath, "口令-123")
	if err != nil {
		t.Fatalf("CreateEncrypted: %v", err)
	}
	if !res.Encrypted || !strings.HasSuffix(res.Path, backup.EncryptedExt) {
		t.Fatalf("结果不对：%+v", res)
	}
	// 明文 zip 不应残留。
	if _, err := os.Stat(strings.TrimSuffix(res.Path, backup.EncryptedExt) + ".zip"); !os.IsNotExist(err) {
		t.Fatal("明文中间产物应被删除")
	}
	dest := filepath.Join(t.TempDir(), "restored.db")
	if err := backup.ExtractBackup(res.Path, dest, ""); err != backup.ErrNeedPassword {
		t.Fatalf("空口令应返回 ErrNeedPassword，实际 %v", err)
	}
	if err := backup.ExtractBackup(res.Path, dest, "wrong"); err == nil {
		t.Fatal("错误口令不应成功")
	}
	if err := backup.ExtractBackup(res.Path, dest, "口令-123"); err != nil {
		t.Fatalf("正确口令恢复失败: %v", err)
	}
	if err := store.CheckFile(dest); err != nil {
		t.Fatalf("恢复出的库校验失败: %v", err)
	}
}
