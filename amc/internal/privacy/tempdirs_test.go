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

// TestStillOwnedByLiveProcess 覆盖判定的纯函数分支。
//
// 真实进程的创建时间在测试里造不出来，所以这里直接喂时间戳；重点是
// 「长会话的旧目录必须保留」——wechatdb 曾有一份自己的「超过 1 小时就删」实现，
// 会把开了很久、期间没再往目录里写文件的会话的明文库删掉。
func TestStillOwnedByLiveProcess(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name     string
		alive    bool
		creation time.Time
		dirMod   time.Time
		want     bool
	}{
		{"进程已退出", false, now.Add(-2 * time.Hour), now.Add(-time.Hour), false},
		{"长会话：进程创建早于目录（目录已存在 2 小时）", true, now.Add(-3 * time.Hour), now.Add(-2 * time.Hour), true},
		{"PID 被复用：进程创建晚于目录", true, now.Add(-time.Minute), now.Add(-2 * time.Hour), false},
		{"进程创建与目录同一时刻", true, now, now, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := stillOwnedByLiveProcess(c.alive, c.creation.UnixNano(), c.dirMod)
			if got != c.want {
				t.Fatalf("stillOwnedByLiveProcess(alive=%v, creation=%v, dirMod=%v) = %v, want %v",
					c.alive, c.creation, c.dirMod, got, c.want)
			}
		})
	}
}
