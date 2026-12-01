// Package tray 提供系统托盘图标与菜单。
package tray

import "fyne.io/systray"

// Handlers 托盘菜单回调。
type Handlers struct {
	Show          func()
	Pet           func()
	Screenshot    func()
	Nightly       func()
	ToggleCapture func()
	OpenLog       func()
	Quit          func()
}

// Start 启动托盘（在独立 goroutine 中运行消息循环）。
func Start(icon []byte, h Handlers) {
	go systray.Run(func() {
		if len(icon) > 0 {
			systray.SetIcon(icon)
		}
		systray.SetTitle("AI 记忆增强伙伴")
		systray.SetTooltip("AI 记忆增强伙伴 · 双击打开控制中心")

		mShow := systray.AddMenuItem("打开控制中心", "显示主窗口")
		mPet := systray.AddMenuItem("桌宠模式", "切换到复习卡片")
		mShot := systray.AddMenuItem("手动截图  Ctrl+Alt+E", "读取当前前台窗口")
		mCapture := systray.AddMenuItem("暂停 / 继续采集", "在屏幕读取与停止之间切换")
		mNightly := systray.AddMenuItem("运行 nightly", "整合片段并生成次日卡片")
		mLog := systray.AddMenuItem("打开运行日志", "查看 data/app.log")
		systray.AddSeparator()
		mQuit := systray.AddMenuItem("退出", "退出应用")

		go func() {
			for {
				select {
				case <-mShow.ClickedCh:
					if h.Show != nil {
						go h.Show()
					}
				case <-mPet.ClickedCh:
					if h.Pet != nil {
						go h.Pet()
					}
				case <-mShot.ClickedCh:
					if h.Screenshot != nil {
						go h.Screenshot()
					}
				case <-mCapture.ClickedCh:
					if h.ToggleCapture != nil {
						go h.ToggleCapture()
					}
				case <-mNightly.ClickedCh:
					if h.Nightly != nil {
						go h.Nightly()
					}
				case <-mLog.ClickedCh:
					if h.OpenLog != nil {
						go h.OpenLog()
					}
				case <-mQuit.ClickedCh:
					if h.Quit != nil {
						go h.Quit()
					}
					return
				}
			}
		}()
	}, func() {})
}

// Quit 关闭托盘。
func Quit() {
	systray.Quit()
}

// SetTooltip 更新托盘提示，用来显示采集状态与今日进度。
func SetTooltip(text string) {
	systray.SetTooltip(text)
}
