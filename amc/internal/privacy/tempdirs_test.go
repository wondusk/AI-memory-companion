package privacy

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestCleanStaleDumps(t *testing.T) {
	dir := t.TempDir()
	dead := filepath.Join(dir, fmt.Sprintf("amc-qqdump-%d-abc", 999999999))
	live := filepath.Join(dir, fmt.Sprintf("amc-wxdump-%d-abc", os.Getpid()))
	legacyNew := filepath.Join(dir, "amc-qqdump-123456789")
	legacyOld := filepath.Join(dir, "amc-wxdump-oldname")
	other := filepath.Join(dir, "unrelated-dir")
	for _, p := range []string{dead, live, legacyNew, legacyOld, other} {
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(legacyOld, old, old); err != nil {
		t.Fatal(err)
	}

	n := CleanStaleDumpsIn(dir, "amc-qqdump-", "amc-wxdump-")
	if n != 2 {
		t.Fatalf("removed=%d, want 2", n)
	}
	for _, p := range []string{dead, legacyOld} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("%s should be removed", p)
		}
	}
	for _, p := range []string{live, legacyNew, other} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("%s should be kept: %v", p, err)
		}
	}
}

// TestCleanStaleDumpsRemovesReusedPID 回归：PID 被复用时，残留的明文转储目录必须删掉。
//
// 旧实现只看「进程还在不在」，于是任何一个后来拿到这个 PID 的进程都会让
// amc-qqdump-<pid>-* 永久留在磁盘上——那里面是解密后的整份聊天数据库。
func TestCleanStaleDumpsRemovesReusedPID(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("依赖 Windows 进程时间")
	}
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(windows.CurrentProcess(), &creation, &exit, &kernel, &user); err != nil {
		t.Skipf("取不到当前进程时间: %v", err)
	}
	dir := t.TempDir()
	stale := filepath.Join(dir, fmt.Sprintf("amc-qqdump-%d-reused", os.Getpid()))
	if err := os.MkdirAll(stale, 0o700); err != nil {
		t.Fatal(err)
	}
	// 把目录时间设到「当前进程启动之前」：这份目录只可能属于早已退出的旧进程。
	before := time.Unix(0, creation.Nanoseconds()).Add(-time.Hour)
	if err := os.Chtimes(stale, before, before); err != nil {
		t.Fatal(err)
	}
	if n := CleanStaleDumpsIn(dir, "amc-qqdump-"); n != 1 {
		t.Fatalf("PID 被复用的残留目录应被删除，removed=%d", n)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("%s 应已被删除", stale)
	}
}

// TestCleanStaleDumpsKeepsOwnLiveDump 自己刚建的目录必须保留（不能误删正在用的）。
func TestCleanStaleDumpsKeepsOwnLiveDump(t *testing.T) {
	dir := t.TempDir()
	live := filepath.Join(dir, fmt.Sprintf("amc-wxdump-%d-live", os.Getpid()))
	if err := os.MkdirAll(live, 0o700); err != nil {
		t.Fatal(err)
	}
	if n := CleanStaleDumpsIn(dir, "amc-wxdump-"); n != 0 {
		t.Fatalf("自己进程刚建的目录不应被删，removed=%d", n)
	}
	if _, err := os.Stat(live); err != nil {
		t.Fatalf("%s 应保留: %v", live, err)
	}
}
