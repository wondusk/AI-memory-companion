package main

import (
	"strings"
	"testing"
)

func TestStatusResultStripsDetail(t *testing.T) {
	res := statusResult("ocr-failed: exit status 1")
	if res.Action != "ocr-failed" {
		t.Fatalf("动作码应为 ocr-failed，实际 %q", res.Action)
	}
	if !strings.Contains(res.Reason, "OCR 失败") {
		t.Fatalf("原因应可读，实际 %q", res.Reason)
	}
	if got := statusResult("no-window"); got.Action != "no-window" || got.Reason == "" {
		t.Fatalf("普通状态应保留动作码与原因，实际 %+v", got)
	}
}

func TestFinishCaptureIgnoresStaleLoop(t *testing.T) {
	a := NewApp()
	a.captureSeq = 2
	a.captureStatus.Running = true
	a.finishCapture(1)
	if !a.captureStatus.Running {
		t.Fatal("旧采集循环不能把新一轮采集标记为停止")
	}
	a.finishCapture(2)
	if a.captureStatus.Running {
		t.Fatal("当前采集循环结束后应更新为停止")
	}
}

// 便携版不捆绑 Rapid/Paddle：手动截图（界面按钮、Ctrl+Alt+E、托盘）必须回退系统 OCR，
// 而不是直接报“没有可用的本地 OCR 引擎”。
func TestManualScreenshotPortableFallback(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AMC_HOME", home)
	t.Setenv("AMC_NO_ENV_RESTORE", "1")

	a := &App{}
	res, err := a.ManualScreenshot()
	a.mu.Lock()
	if a.db != nil {
		_ = a.db.Close()
		a.db = nil
	}
	a.mu.Unlock()

	if err != nil {
		// 回退失败（仍拿本地引擎）就是要修的 bug；系统缺 OCR 语言包属于环境限制，跳过。
		if strings.Contains(err.Error(), "没有可用的本地 OCR 引擎") {
			t.Fatalf("便携版应回退系统 OCR，而不是要求本地引擎: %v", err)
		}
		t.Skipf("系统 OCR 不可用，跳过实跑: %v", err)
	}

	switch res.Action {
	case "written", "dry_run", "no-text", "unchanged", "self-window", "excluded":
	case "ocr-failed":
		t.Skipf("系统 OCR 不可用，跳过实跑: %s", res.Reason)
	case "skipped_short":
		t.Skipf("前台窗口文字过少，跳过实跑: %s", res.Reason)
	case "no-window":
		t.Skip("没有可读取的前台窗口，跳过实跑")
	case "minimized":
		t.Skip("前台窗口已最小化，跳过实跑")
	default:
		t.Fatalf("不应出现失败状态: %s / %s", res.Action, res.Reason)
	}
}
