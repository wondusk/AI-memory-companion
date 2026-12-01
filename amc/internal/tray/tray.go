// Package tray 提供系统托盘图标与菜单。
package tray

import (
	"sync"

	"fyne.io/systray"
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
	go systray.Run(func() {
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
				case <-mScreen.ClickedCh:
					if h.ToggleCapture != nil {
						go h.ToggleCapture()
					}
				case <-mAudio.ClickedCh:
					if h.ToggleAudio != nil {
						go h.ToggleAudio()
					}
				case <-mShot.ClickedCh:
					if h.Screenshot != nil {
						go h.Screenshot()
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
