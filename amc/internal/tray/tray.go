// Package tray 提供系统托盘图标与菜单。
package tray

import (
	"sync"

	"fyne.io/systray"

	"amc/internal/safego"
)

// Handlers 托盘菜单回调。
type Handlers struct {
	Show          func()
	Pet           func()
	Screenshot    func()
	Nightly       func()
	ToggleCapture func()
	ToggleAudio   func()
	OpenLog       func()
	Quit          func()
}

// State 托盘需要展示的运行状态。
type State struct {
	ScreenOn    bool
	AudioOn     bool
	LastCapture string
}

var (
	mu         sync.Mutex
	screenItem *systray.MenuItem
	audioItem  *systray.MenuItem
	statusItem *systray.MenuItem
	state      State
)

// Start 启动托盘（在独立 goroutine 中运行消息循环）。
func Start(icon []byte, h Handlers) {
	safego.Go("tray", func() { systray.Run(func() {
		if len(icon) > 0 {
			systray.SetIcon(icon)
		}
		systray.SetTitle("AI 记忆增强伙伴")
		systray.SetTooltip("AI 记忆增强伙伴 · 双击打开控制中心")

		mShow := systray.AddMenuItem("打开控制中心", "显示主窗口")
		mPet := systray.AddMenuItem("桌宠模式", "切换到复习卡片")
		systray.AddSeparator()
		mScreen := systray.AddMenuItem("屏幕采集：已关闭", "在屏幕读取与停止之间切换")
		mAudio := systray.AddMenuItem("录音：已关闭", "麦克风实时转写")
		mStatus := systray.AddMenuItem("上次采集 —", "最近一次屏幕采集时间")
		mStatus.Disable()
		systray.AddSeparator()
		mShot := systray.AddMenuItem("手动截图  Ctrl+Alt+E", "读取当前前台窗口")
		mNightly := systray.AddMenuItem("运行 nightly", "整合片段并生成次日卡片")
		mLog := systray.AddMenuItem("打开运行日志", "查看 data/app.log")
		systray.AddSeparator()
		mQuit := systray.AddMenuItem("退出", "退出应用")

		mu.Lock()
		screenItem, audioItem, statusItem = mScreen, mAudio, mStatus
		applyLocked(state)
		mu.Unlock()

		// 菜单回调都是「用户点了就执行一次」的动作，统一带 panic 兜底：
		// 其中任何一个崩掉都不该带走整个托盘（托盘没了用户就没法退出应用）。
		fire := func(name string, fn func()) {
			if fn != nil {
				safego.Go(name, fn)
			}
		}
		safego.Go("tray-clicks", func() {
			for {
				select {
				case <-mShow.ClickedCh:
					fire("tray-show", h.Show)
				case <-mPet.ClickedCh:
					fire("tray-pet", h.Pet)
				case <-mScreen.ClickedCh:
					fire("tray-capture", h.ToggleCapture)
				case <-mAudio.ClickedCh:
					fire("tray-audio", h.ToggleAudio)
				case <-mShot.ClickedCh:
					fire("tray-screenshot", h.Screenshot)
				case <-mNightly.ClickedCh:
					fire("tray-nightly", h.Nightly)
				case <-mLog.ClickedCh:
					fire("tray-log", h.OpenLog)
				case <-mQuit.ClickedCh:
					fire("tray-quit", h.Quit)
					return
				}
			}
		})
	}, func() {}) })
}

// Update 刷新托盘菜单里的运行状态；状态未变化时跳过。
func Update(s State) {
	mu.Lock()
	defer mu.Unlock()
	if screenItem != nil && s == state {
		return
	}
	state = s
	applyLocked(s)
}

func applyLocked(s State) {
	if screenItem == nil {
		return
	}
	screenItem.SetTitle(screenTitle(s.ScreenOn))
	audioItem.SetTitle(audioTitle(s.AudioOn))
	statusItem.SetTitle(statusTitle(s.LastCapture))
	systray.SetTooltip(tooltipFor(s))
}

func screenTitle(on bool) string {
	if on {
		return "屏幕采集：已开启"
	}
	return "屏幕采集：已关闭"
}

func audioTitle(on bool) string {
	if on {
		return "录音：已开启"
	}
	return "录音：已关闭"
}

func statusTitle(last string) string {
	if last == "" {
		return "上次采集 —"
	}
	return "上次采集 " + last
}

func tooltipFor(s State) string {
	tooltip := "AI 记忆增强伙伴"
	if s.ScreenOn {
		tooltip += " · 屏幕采集中"
	}
	if s.AudioOn {
		tooltip += " · 录音中"
	}
	if !s.ScreenOn && !s.AudioOn {
		tooltip += " · 待机"
	}
	return tooltip
}

// SetTooltip 更新托盘提示，用来显示采集状态与今日进度。
func SetTooltip(text string) {
	systray.SetTooltip(text)
}

// Quit 关闭托盘。
func Quit() {
	systray.Quit()
}
