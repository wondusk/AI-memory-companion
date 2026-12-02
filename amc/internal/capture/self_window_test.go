package capture

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReaderSkipsOwnWindow(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Skipf("无法定位当前可执行文件: %v", err)
	}
	self := filepath.Base(exe)
	reader := &Reader{OwnProcess: self}
	info := WindowInfo{Title: "AI 记忆增强伙伴", Process: self, Width: 800, Height: 600}
	status, result := reader.captureInfo(info)
	if result != nil {
		t.Fatalf("命中自身窗口时不应产出结果")
	}
	if status != "self-window" {
		t.Fatalf("期望 self-window，得到 %q", status)
	}
}

func TestReaderOwnProcessDefaultsToCurrentExe(t *testing.T) {
	reader := &Reader{}
	got := reader.ownProcess()
	exe, err := os.Executable()
	if err != nil {
		t.Skipf("无法定位当前可执行文件: %v", err)
	}
	if got != filepath.Base(exe) {
		t.Fatalf("默认自身进程名应为 %q，得到 %q", filepath.Base(exe), got)
	}
}
