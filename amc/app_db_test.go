package main

import (
	"os"
	"path/filepath"
	"testing"

	"amc/internal/backup"
	"amc/internal/config"
	"amc/internal/demo"
)

func newTestApp(t *testing.T) *App {
	t.Helper()
	t.Setenv("AMC_HOME", t.TempDir())
	t.Setenv("AMC_NO_ENV_RESTORE", "1")
	a := NewApp()
	if err := a.init(); err != nil {
		t.Fatalf("init: %v", err)
	}
	t.Cleanup(func() {
		if a.db != nil {
			_ = a.db.Close()
		}
	})
	return a
}

func TestAutoBackupDailyCreatesOnePerDay(t *testing.T) {
	a := newTestApp(t)
	a.autoBackupDaily()
	a.autoBackupDaily()
	dir := filepath.Join(config.RootDir(), "data", "backups")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("备份目录不存在: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("同一天应只有 1 份备份，实际 %d", len(entries))
	}
}

func TestRestoreFromBackupKeepsNodes(t *testing.T) {
	a := newTestApp(t)
	if _, err := demo.Seed(a.db); err != nil {
		t.Fatalf("seed: %v", err)
	}
	res, err := backup.Create(a.db, config.RootDir(), config.DBPath())
	if err != nil {
		t.Fatalf("backup: %v", err)
	}
	out, err := a.restoreFromBackup(res.Path, "")
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if out.Nodes != 4 {
		t.Fatalf("恢复后节点数应为 4，实际 %d", out.Nodes)
	}
	var n int
	if err := a.db.QueryRow("SELECT COUNT(*) FROM node").Scan(&n); err != nil {
		t.Fatalf("查询节点: %v", err)
	}
	if n != 4 {
		t.Fatalf("数据库节点数应为 4，实际 %d", n)
	}
}
