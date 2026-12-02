package main

import (
	"testing"
)

// 便携版不捆绑 Rapid/Paddle：手动截图（界面按钮、Ctrl+Alt+E、托盘）必须回退系统 OCR，
// 而不是直接报“没有可用的本地 OCR 引擎”。
func TestManualScreenshotPortableFallback(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AMC_HOME", home)
	t.Setenv("AMC_NO_ENV_RESTORE", "1")

	a := &App{}
	res, err := a.ManualScreenshot()
	if err != nil {
		t.Fatalf("便携条件下手动截图不应报错: %v", err)
	}
	a.mu.Lock()
	if a.db != nil {
		_ = a.db.Close()
		a.db = nil
	}
	a.mu.Unlock()

	switch res.Action {
	case "written", "dry_run", "no-text", "unchanged", "self-window", "excluded":
	default:
		t.Fatalf("不应出现失败状态: %s / %s", res.Action, res.Reason)
	}
}
