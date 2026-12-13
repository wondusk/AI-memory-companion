package ocr

import (
	"bytes"
	"context"
	_ "embed"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"amc/internal/procenv"
)

//go:embed windows_ocr.ps1
var windowsScript string

// WindowsEngine 使用 Windows.Media.Ocr（需要系统安装中文 OCR 语言包）。
// 截图会短暂写入临时文件，识别后立即删除。
type WindowsEngine struct {
	Timeout time.Duration
}

// NewWindows 创建系统 OCR 引擎。
func NewWindows() *WindowsEngine {
	return &WindowsEngine{Timeout: 30 * time.Second}
}

// Info 返回引擎信息。
func (e *WindowsEngine) Info() Info {
	return Info{Engine: "windows", EngineDir: "Windows.Media.Ocr", CPUThreads: 1}
}

// RecognizePNG 识别 PNG 字节。
func (e *WindowsEngine) RecognizePNG(png []byte) (string, error) {
	img, err := os.CreateTemp("", "amc-ocr-*.png")
	if err != nil {
		return "", err
	}
	imgPath := img.Name()
	defer os.Remove(imgPath)
	if _, err := img.Write(png); err != nil {
		img.Close()
		return "", err
	}
	if err := img.Close(); err != nil {
		return "", err
	}

	script, err := os.CreateTemp("", "amc-ocr-*.ps1")
	if err != nil {
		return "", err
	}
	scriptPath := script.Name()
	defer os.Remove(scriptPath)
	// Windows PowerShell 5.1 默认按系统 ANSI 码页解码 .ps1，无 BOM 的 UTF-8 在非中文区域会解析出错；
	// 写入 UTF-8 BOM 让它在任何区域设置下都能正确识别脚本。
	if _, err := script.Write(append([]byte{0xEF, 0xBB, 0xBF}, windowsScript...)); err != nil {
		script.Close()
		return "", err
	}
	if err := script.Close(); err != nil {
		return "", err
	}

	timeout := e.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile",
		"-ExecutionPolicy", "Bypass", "-File", scriptPath, "-ImagePath", imgPath)
	// 识别命令与上面的可用性探测一样要净化环境：脚本落在 %TEMP% 下，
	// 而父进程环境里带着 API Key。
	cmd.Env = procenv.From(os.Environ())
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = err.Error()
		}
		return "", &Error{"Windows OCR 失败: " + translateWindowsOCRError(message)}
	}
	return strings.TrimSpace(stdout.String()), nil
}

// 脚本里只写 ASCII，避免 Windows PowerShell 在非中文区域按 ANSI 解码多字节字符出错。
const errNoWindowsOCRLanguage = "AMC_ERR_NO_WINDOWS_OCR_LANGUAGE"

// translateWindowsOCRError 把脚本标记码翻译成可读原因，其余原样返回。
func translateWindowsOCRError(message string) string {
	if strings.Contains(message, errNoWindowsOCRLanguage) {
		return "没有可用的 Windows OCR 语言包，请在系统设置中安装中文 OCR 语言"
	}
	return message
}

// WindowsAvailable 检查系统 OCR 是否可用。
func WindowsAvailable() bool {
	script, err := os.CreateTemp("", "amc-ocr-check-*.ps1")
	if err != nil {
		return false
	}
	path := script.Name()
	defer os.Remove(path)
	_, _ = script.WriteString(`Add-Type -AssemblyName System.Runtime.WindowsRuntime
[Windows.Media.Ocr.OcrEngine, Windows.Media.Ocr, ContentType = WindowsRuntime] | Out-Null
$e = [Windows.Media.Ocr.OcrEngine]::TryCreateFromUserProfileLanguages()
if ($null -eq $e) { exit 1 } else { "ok" }`)
	script.Close()
	cmd := exec.Command("powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", path)
	cmd.Env = procenv.From(os.Environ())
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	out, err := cmd.Output()
	return err == nil && strings.Contains(string(out), "ok")
}