package ocr

import (
	"strings"
	"testing"
)

// Windows OCR 的 $result.Text 会把整屏拼成一行，导致按行敏感过滤误杀整屏。
// 脚本必须逐行输出 $result.Lines。
func TestWindowsScriptEmitsPerLine(t *testing.T) {
	if !strings.Contains(windowsScript, "$result.Lines") {
		t.Fatalf("windows_ocr.ps1 必须逐行输出 $result.Lines")
	}
	if strings.Contains(windowsScript, "$result.Text\n") || strings.HasSuffix(strings.TrimSpace(windowsScript), "$result.Text") {
		t.Fatalf("windows_ocr.ps1 不能再直接用 $result.Text 输出（会把整屏压成一行）")
	}
}
