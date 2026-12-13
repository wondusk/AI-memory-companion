package main

// 恢复流程的三条回归：恢复前备份失败必须中止、替换失败必须回滚、
// 新库打不开必须回滚。三条都在验证同一件事——恢复失败时用户原来的数据必须还在。

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"amc/internal/backup"
	"amc/internal/config"
	"amc/internal/demo"
)

// restoreLeftovers 返回 data 目录里遗留的 .restore-old- 副本。
func restoreLeftovers(t *testing.T) []string {
	t.Helper()
	dir := filepath.Dir(config.DBPath())
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("读取 %s 失败: %v", dir, err)
	}
	var out []string
	for _, e := range entries {
		if strings.Contains(e.Name(), ".restore-old-") {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}

func nodeCount(t *testing.T, a *App) int {
	t.Helper()
	if a.db == nil {
		t.Fatal("数据库未打开")
	}
	var n int
	if err := a.db.QueryRow("SELECT COUNT(*) FROM node").Scan(&n); err != nil {
		t.Fatalf("查询节点数: %v", err)
	}
	return n
}

// seededApp 建一个带 4 个演示节点的应用，并返回一份可用备份的路径。
func seededApp(t *testing.T) (*App, string) {
	t.Helper()
	a := newTestApp(t)
	if _, err := demo.Seed(a.db); err != nil {
		t.Fatalf("seed: %v", err)
	}
	res, err := backup.Create(a.db, config.RootDir(), config.DBPath())
	if err != nil {
		t.Fatalf("backup: %v", err)
	}
	return a, res.Path
}

// TestRestoreAbortsWhenPreBackupFails 恢复前备份失败必须中止，而不是「带着警告继续」。
//
// 旧实现只把错误塞进 RestoreResult.Warning，然后照样替换数据库；界面是在替换
// 完成之后才显示那句警告的——用户看到提示时原库已经没了。
func TestRestoreAbortsWhenPreBackupFails(t *testing.T) {
	a, backupPath := seededApp(t)
	before := nodeCount(t, a)

	a.createBackup = func(*sql.DB, string, string) (backup.Result, error) {
		return backup.Result{}, errors.New("磁盘已满")
	}
	if _, err := a.restoreFromBackup(backupPath, ""); err == nil {
		t.Fatal("恢复前备份失败时应当中止恢复")
	} else if !strings.Contains(err.Error(), "已中止") {
		t.Fatalf("错误信息应说明已中止，实际: %v", err)
	}

	if a.db == nil {
		t.Fatal("中止后数据库应仍然打开")
	}
	if got := nodeCount(t, a); got != before {
		t.Fatalf("中止后节点数应仍为 %d，实际 %d", before, got)
	}
	if left := restoreLeftovers(t); len(left) != 0 {
		t.Fatalf("中止后不应留下旧库副本，实际 %v", left)
	}
}

// TestRestoreRollsBackWhenReplaceFails 替换数据库失败时必须把旧库原样放回。
//
// 旧实现先 os.Remove(-wal)/os.Remove(-shm) 再 os.Rename(tmp, dbPath)：
// 重命名一旦失败，旧库就只剩下主文件，未 checkpoint 的事务全部丢失。
func TestRestoreRollsBackWhenReplaceFails(t *testing.T) {
	a, backupPath := seededApp(t)
	before := nodeCount(t, a)
	dbPath := config.DBPath()
	// 确认替换前 -wal 确实存在（否则这条回归测不到「删掉 -wal」这个动作）。
	if _, err := os.Stat(dbPath + "-wal"); err != nil {
		t.Fatalf("前置条件不成立：%s 应存在（%v）", dbPath+"-wal", err)
	}

	a.replaceDB = func(string, string) error { return errors.New("目标被占用") }
	if _, err := a.restoreFromBackup(backupPath, ""); err == nil {
		t.Fatal("替换失败时应当返回错误")
	}

	if a.db == nil {
		t.Fatal("回滚后数据库应重新打开")
	}
	if got := nodeCount(t, a); got != before {
		t.Fatalf("回滚后节点数应仍为 %d，实际 %d", before, got)
	}
	if _, err := os.Stat(dbPath + "-wal"); err != nil {
		t.Errorf("回滚后 -wal 应被放回：%v", err)
	}
	if left := restoreLeftovers(t); len(left) != 0 {
		t.Fatalf("回滚后不应留下旧库副本，实际 %v", left)
	}
}

// TestRestoreRollsBackWhenReopenFails 恢复后的新库打不开时，必须回到原库。
//
// 旧实现在 initLocked 失败时直接返回错误——此时磁盘上已经是那份打不开的库，
// 应用既没有可用数据库，原库也已被覆盖（只剩一份需要用户自己去找的备份）。
func TestRestoreRollsBackWhenReopenFails(t *testing.T) {
	a, backupPath := seededApp(t)
	before := nodeCount(t, a)

	connect := a.connectDB
	failNext := true
	a.connectDB = func(p string) (*sql.DB, error) {
		if failNext {
			failNext = false
			return nil, errors.New("备份文件已损坏")
		}
		return connect(p)
	}
	if _, err := a.restoreFromBackup(backupPath, ""); err == nil {
		t.Fatal("恢复后打开数据库失败时应当返回错误")
	}

	if a.db == nil {
		t.Fatal("回滚后数据库应重新打开")
	}
	if got := nodeCount(t, a); got != before {
		t.Fatalf("回滚后节点数应仍为 %d，实际 %d", before, got)
	}
	if left := restoreLeftovers(t); len(left) != 0 {
		t.Fatalf("回滚后不应留下旧库副本，实际 %v", left)
	}
}

// TestRestoreSucceedsAndCleansUp 正常路径：恢复成功、旧库副本被清理、节点数正确。
func TestRestoreSucceedsAndCleansUp(t *testing.T) {
	a, backupPath := seededApp(t)
	out, err := a.restoreFromBackup(backupPath, "")
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if out.Nodes != 4 {
		t.Fatalf("恢复后节点数应为 4，实际 %d", out.Nodes)
	}
	if out.BackupPath == "" {
		t.Error("恢复前备份路径应回填")
	}
	if got := nodeCount(t, a); got != 4 {
		t.Fatalf("数据库节点数应为 4，实际 %d", got)
	}
	if left := restoreLeftovers(t); len(left) != 0 {
		t.Fatalf("成功后应清理旧库副本，实际残留 %v", left)
	}
}
