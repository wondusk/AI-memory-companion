package main

import (
	"database/sql"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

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

func TestEnsureDBConcurrentInitializesOnce(t *testing.T) {
	t.Setenv("AMC_HOME", t.TempDir())
	t.Setenv("AMC_NO_ENV_RESTORE", "1")
	a := NewApp()
	var calls atomic.Int32
	connect := a.connectDB
	a.connectDB = func(path string) (*sql.DB, error) {
		calls.Add(1)
		// 放大旧实现中“都看到 nil、都打开数据库”的竞态窗口。
		time.Sleep(25 * time.Millisecond)
		return connect(path)
	}
	t.Cleanup(func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.db != nil {
			_ = a.db.Close()
		}
	})

	const workers = 12
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			if err := a.ensureDB(); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("ensureDB: %v", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("并发首次请求只应打开一次数据库，实际 %d 次", got)
	}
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
