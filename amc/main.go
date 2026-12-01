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

	"amc/internal/cli"
	"amc/internal/version"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	handleMetaArgs()

	// 同一 exe 兼顾 CLI：amc list / import / nightly …
	if len(os.Args) > 1 && cli.IsCommand(os.Args[1]) {
		attachConsole()
		os.Exit(cli.Run(os.Args[1:]))
	}

	app := NewApp()

	err := wails.Run(&options.App{
		Title:             "AI 记忆增强伙伴",
		Width:             1100,
		Height:            760,
		MinWidth:          420,
		MinHeight:         480,
		Frameless:         true,
		StartHidden:       hasBackgroundFlag(os.Args[1:]),
		HideWindowOnClose: true,
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId:               "ai-memory-companion-6f2d3c1a",
			OnSecondInstanceLaunch: func(options.SecondInstanceData) { app.ShowFromSecondInstance() },
		},
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		BackgroundColour: &options.RGBA{R: 246, G: 241, B: 232, A: 255},
		OnStartup:        app.startup,
		Bind: []interface{}{
			app,
		},
		Windows: &windows.Options{
			WebviewIsTransparent: false,
			WindowIsTranslucent:  false,
			DisableWindowIcon:    false,
		},
	})
	if err != nil {
		println("Error:", err.Error())
	}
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
	if r, _, _ := kernel32.NewProc("AttachConsole").Call(uintptr(0xFFFFFFFF)); r != 0 {
		// 已附加到父控制台：保留原有句柄，管道与重定向才能正常工作。
		return
	}
	if r, _, _ := kernel32.NewProc("AllocConsole").Call(); r == 0 {
		return
	}
	if out, err := os.OpenFile("CONOUT$", os.O_RDWR, 0); err == nil {
		os.Stdout = out
		os.Stderr = out
	}
}
