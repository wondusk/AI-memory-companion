package ocr

import (
	"strings"
	"testing"
	"unicode"
)

// Windows PowerShell 5.1 在非中文区域按系统 ANSI 解码 .ps1；脚本里只要出现中文，
// 在英文/其它区域设置下就会解析失败，系统 OCR 在所有非中文机器上直接不可用。
func TestWindowsScriptIsASCII(t *testing.T) {
	for i, r := range windowsScript {
		if r > unicode.MaxASCII {
			line := strings.Count(windowsScript[:i], "\n") + 1
			t.Fatalf("windows_ocr.ps1 第 %d 行含非 ASCII 字符 %q；脚本必须保持纯 ASCII，错误码在 Go 侧翻译", line, r)
		}
	}
}

func TestTranslateNoLanguageError(t *testing.T) {
	got := translateWindowsOCRError("AMC_ERR_NO_WINDOWS_OCR_LANGUAGE")
	if !strings.Contains(got, "没有可用的 Windows OCR 语言包") {
		t.Fatalf("应翻译成中文可读原因，得到 %q", got)
	}
	other := translateWindowsOCRError("some other failure")
	if other != "some other failure" {
		t.Fatalf("其它错误应原样返回，得到 %q", other)
	}
}
