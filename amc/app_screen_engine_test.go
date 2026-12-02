package main

import (
	"strings"
	"testing"

	"amc/internal/ocr"
)

func TestResolveScreenEngineExplicitWindowsDoesNotNeedLocalEngines(t *testing.T) {
	engine, dir, err := resolveScreenEngine("windows")
	if err != nil {
		t.Fatalf("显式选择 Windows OCR 不应失败: %v", err)
	}
	if engine != "windows" || dir != "" {
		t.Fatalf("期望 windows/空目录，得到 %q/%q", engine, dir)
	}
}

func TestResolveScreenEngineAutoFallsBackToWindows(t *testing.T) {
	engine, _, err := resolveScreenEngine("auto")
	if ocr.WindowsAvailable() {
		if err != nil {
			t.Fatalf("本地引擎缺失但系统 OCR 可用时必须回退: %v", err)
		}
		if engine != "windows" {
			t.Fatalf("期望回退到 windows，得到 %q", engine)
		}
		return
	}
	if err == nil {
		t.Fatalf("本地引擎与系统 OCR 都不可用时应报错，得到 %q", engine)
	}
	if !strings.Contains(err.Error(), "Windows") && !strings.Contains(err.Error(), "OCR") {
		t.Fatalf("错误信息应说明可用的替代方案: %v", err)
	}
}

func TestResolveScreenEngineExplicitLocalEngineMustExist(t *testing.T) {
	engine, _, err := resolveScreenEngine("paddle")
	if err == nil {
		t.Skipf("本机已安装 %s 引擎，跳过", engine)
	}
	if !strings.Contains(err.Error(), "paddle") {
		t.Fatalf("错误信息应明确指出缺少哪个引擎: %v", err)
	}
}
