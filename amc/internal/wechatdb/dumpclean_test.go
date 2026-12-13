package wechatdb

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDumpCleanupDelegatesToPrivacy 回归：明文转储目录的清理只能交给
// privacy.CleanStaleDumpsIn（按「PID 存活 + 进程创建时间不晚于目录 mtime」判定），
// 本包自己只允许在 Close 里删自己那一个目录（r.dir）。
//
// 此前这里有一份独立的 `cleanupStaleDumps`：删除所有超过 1 小时的 amc-wxdump-*。
// 目录 mtime 只在目录内增删文件时变化，一个打开超过 1 小时、期间没有再写新库的会话
// 会被它当成「上次异常退出的残留」删掉；而且它完全不看 PID，另一个正在运行的实例
// 的转储目录同样会被删。
func TestDumpCleanupDelegatesToPrivacy(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	delegates := false
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(".", name))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "privacy.CleanStaleDumps(") {
			delegates = true
		}
		for i, line := range strings.Split(string(data), "\n") {
			if !strings.Contains(line, "RemoveAll(") {
				continue
			}
			if !strings.Contains(line, "r.dir") {
				t.Fatalf("%s:%d 出现 Close 之外的 RemoveAll：%s（转储目录只能由 privacy 统一清理）",
					name, i+1, strings.TrimSpace(line))
			}
		}
	}
	if !delegates {
		t.Fatal("wechatdb 不再调用 privacy.CleanStaleDumps：转储清理必须走按 PID + 创建时间判定的统一实现")
	}
}
