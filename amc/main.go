package main

import (
	"embed"
	"fmt"
	"os"
	"strings"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	syswin "golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"amc/internal/capture"
	"amc/internal/cli"
	"amc/internal/version"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	handleMetaArgs()

	// 截图/采集按物理像素工作，必须先声明 DPI 感知（否则缩放显示器上截取矩形错位）。
	capture.EnsureDPIAware()

	// 同一 exe 兼顾 CLI：amc list / import / nightly …
	if len(os.Args) > 1 && cli.IsCommand(os.Args[1]) {
		attachConsole()
		os.Exit(cli.Run(os.Args[1:]))
	}

	app := NewApp()
	disableGPU := app.loadSettings().DisableGPU
	instanceID := "ai-memory-companion-6f2d3c1a"
	if v := strings.TrimSpace(os.Getenv("AMC_INSTANCE_ID")); v != "" {
		instanceID = v
	}

	err := wails.Run(&options.App{
		Title:             "AI 记忆增强伙伴",
		Width:             1100,
		Height:            760,
		MinWidth:          420,
		MinHeight:         480,
		Frameless:         true,
		WindowStartState:  options.Maximised,
		StartHidden:       hasBackgroundFlag(os.Args[1:]),
		HideWindowOnClose: true,
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId:               instanceID,
			OnSecondInstanceLaunch: func(options.SecondInstanceData) { app.ShowFromSecondInstance() },
		},
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		BackgroundColour: initialBackgroundColour(app),
		OnStartup:        app.startup,
		Bind: []interface{}{
			app,
		},
		Windows: &windows.Options{
			WebviewIsTransparent: false,
			WindowIsTranslucent:  false,
			DisableWindowIcon:    false,
			WebviewGpuIsDisabled: disableGPU,
		},
	})
	if err != nil {
		println("Error:", err.Error())
	}
}

// initialBackgroundColour 让窗口在 WebView 绘制前就使用当前主题底色，避免深色模式闪白。
func initialBackgroundColour(a *App) *options.RGBA {
	theme := a.loadSettings().Theme
	if theme == "system" {
		theme = systemTheme()
	}
	if theme == "dark" {
		return &options.RGBA{R: 27, G: 32, B: 28, A: 255}
	}
	return &options.RGBA{R: 246, G: 248, B: 245, A: 255}
}

func systemTheme() string {
	k, err := registry.OpenKey(registry.CURRENT_USER,
		`Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return "light"
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue("AppsUseLightTheme")
	if err == nil && v == 0 {
		return "dark"
	}
	return "light"
}

// hasBackgroundFlag 判断是否由开机自启拉起，需要静默启动到托盘。
func hasBackgroundFlag(args []string) bool {
	for _, arg := range args {
		if arg == "--background" {
			return true
		}
	}
	return false
}

// handleMetaArgs 处理 --help / --version，避免落到 GUI 分支。
func handleMetaArgs() {
	if len(os.Args) < 2 {
		return
	}
	switch strings.ToLower(strings.TrimSpace(os.Args[1])) {
	case "help", "-h", "--help", "/?", "?":
		attachConsole()
		cli.Usage()
		os.Exit(0)
	case "version", "-v", "--version":
		attachConsole()
		fmt.Println("AI 记忆增强伙伴 amc " + version.Version)
		os.Exit(0)
	}
}

// attachConsole 让 GUI 子系统进程也能看到 CLI 输出。
func attachConsole() {
	kernel32 := syswin.NewLazySystemDLL("kernel32.dll")
	attached, _, _ := kernel32.NewProc("AttachConsole").Call(uintptr(0xFFFFFFFF))
	if attached == 0 {
		if r, _, _ := kernel32.NewProc("AllocConsole").Call(); r == 0 {
			return
		}
	}
	// GUI 子系统进程启动时没有有效的标准输出/错误句柄，必须按句柄重建，
	// 否则 mc list、--version 在发布版里什么也打印不出来。
	getStdHandle := kernel32.NewProc("GetStdHandle")
	for _, spec := range []struct {
		id   uintptr
		file **os.File
	}{
		{0xFFFFFFF5, &os.Stdout}, // STD_OUTPUT_HANDLE
		{0xFFFFFFF4, &os.Stderr}, // STD_ERROR_HANDLE
	} {
		h, _, _ := getStdHandle.Call(spec.id)
		if h == 0 || h == 0xFFFFFFFFFFFFFFFF {
			continue
		}
		if f := os.NewFile(h, "console"); f != nil {
			*spec.file = f
		}
	}
	if os.Stdout == nil || os.Stdout.Fd() == 0 {
		if out, err := os.OpenFile("CONOUT$", os.O_RDWR, 0); err == nil {
			os.Stdout = out
			os.Stderr = out
		}
	}
}
