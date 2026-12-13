package capture

import (
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// 截屏采集的是**屏幕像素**，不是「前台窗口的像素」。屏幕上任何叠在前台窗口之上
// （或在前台窗口之外的区域里）的窗口——密码管理器弹窗、验证码通知、另一个聊天窗口——
// 都会一起进截图、一起被 OCR、一起进记忆库。
//
// 旧实现只在 `IsExcluded(info)` 里检查**前台窗口本身**：排除规则对「实际会被截到
// 的其它窗口」完全无效；`Reader.FullScreen` 更直接，把截取区域换成整屏，等于把
// 规则覆盖范围从「一个窗口」放大到「桌面上的一切」。这里补上真正与截取区域对应的检查：
// 枚举可见顶层窗口，凡是落在截取区域内、且没有被更高层窗口完全遮住的窗口，都按同一套
// 排除规则判定一遍，命中就不截。

const (
	gwHwndNext    = 2
	maxWindowScan = 512
	maxTitleLen   = 4096
)

// shellWindowClasses 是桌面/任务栏窗口类。它们几乎总是可见且覆盖全屏，
// 而默认排除规则里恰好有 "program manager"——不排除的话整屏采集会被桌面窗口
// 永久挡掉（排除规则本意是「前台是桌面时不采」，不是「桌面上有东西时不采」）。
var shellWindowClasses = map[string]bool{
	"Progman":                true,
	"WorkerW":                true,
	"Shell_TrayWnd":          true,
	"Shell_SecondaryTrayWnd": true,
}

var (
	procGetTopWindow  = user32.NewProc("GetTopWindow")
	procGetWindow     = user32.NewProc("GetWindow")
	procGetClassNameW = user32.NewProc("GetClassNameW")
)

// visibleWindow 是一次扫描里保留下来的窗口快照。
type visibleWindow struct {
	HWND    uintptr
	Rect    rect
	Title   string
	Process string
	Class   string
}

// windowTitle 读取窗口标题，长度做上限保护（恶意/异常窗口可以声明超长标题）。
func windowTitle(hwnd uintptr) string {
	length, _, _ := procGetWindowTextLengthW.Call(hwnd)
	if length == 0 {
		return ""
	}
	if length > maxTitleLen {
		length = maxTitleLen
	}
	buf := make([]uint16, int(length)+1)
	procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return windows.UTF16ToString(buf)
}

func windowClass(hwnd uintptr) string {
	buf := make([]uint16, 256)
	n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

// scanVisibleWindows 按 Z 序（最上层在前）枚举可见、未最小化的顶层窗口。
//
// 用 GetTopWindow + GetWindow(GW_HWNDNEXT) 而不是 EnumWindows：后者需要
// windows.NewCallback，而 Go 的回调槽是**固定且不回收**的（上限约 2000 个），
// 采集是每秒级的高频循环，几十小时就会把槽耗尽后 panic。
func scanVisibleWindows() []visibleWindow {
	var out []visibleWindow
	hwnd, _, _ := procGetTopWindow.Call(0)
	for i := 0; hwnd != 0 && i < maxWindowScan; i++ {
		if vis, _, _ := procIsWindowVisible.Call(hwnd); vis != 0 {
			if iconic, _, _ := procIsIconic.Call(hwnd); iconic == 0 {
				var r rect
				if ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r))); ok != 0 &&
					r.Right > r.Left && r.Bottom > r.Top {
					var pid uint32
					procGetWindowThreadProcessID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
					out = append(out, visibleWindow{
						HWND:    hwnd,
						Rect:    r,
						Title:   windowTitle(hwnd),
						Process: processName(pid),
						Class:   windowClass(hwnd),
					})
				}
			}
		}
		next, _, _ := procGetWindow.Call(hwnd, gwHwndNext)
		if next == hwnd {
			break
		}
		hwnd = next
	}
	return out
}

func rectsIntersect(a, b rect) bool {
	return a.Left < b.Right && b.Left < a.Right && a.Top < b.Bottom && b.Top < a.Bottom
}

func rectContains(outer, inner rect) bool {
	return outer.Left <= inner.Left && outer.Top <= inner.Top &&
		outer.Right >= inner.Right && outer.Bottom >= inner.Bottom
}

// fullyCovered 判断 r 是否被更高层的某个窗口整块盖住。
//
// 只认「单个窗口整块覆盖」：被多个窗口拼起来盖住的情况算「未遮住」，宁可多拦一次。
// 另外这里把任何可见窗口都当不透明处理——透明置顶窗口（录屏框、悬浮球）之下若压着
// 被排除的窗口，本检查会漏掉，属于残留风险，见 SECURITY-NOTES.md。
func fullyCovered(r rect, covers []rect) bool {
	for _, c := range covers {
		if rectContains(c, r) {
			return true
		}
	}
	return false
}

// overlappingExcluded 在按 Z 序排列的窗口里，找出与 target 相交、且未被更高层窗口
// 完全遮住的窗口中第一个命中排除规则的原因；没有则返回 ""。
func overlappingExcluded(windows []visibleWindow, target rect, rules ExclusionRules, skipHWND uintptr, ownProcess string) string {
	if len(rules.TitleKeywords)+len(rules.Processes) == 0 {
		return ""
	}
	var covers []rect
	for _, w := range windows {
		if w.HWND == skipHWND || shellWindowClasses[w.Class] ||
			(ownProcess != "" && strings.EqualFold(w.Process, ownProcess)) {
			covers = append(covers, w.Rect)
			continue
		}
		if !rectsIntersect(w.Rect, target) {
			covers = append(covers, w.Rect)
			continue
		}
		if fullyCovered(w.Rect, covers) {
			covers = append(covers, w.Rect)
			continue
		}
		if why := IsExcluded(WindowInfo{HWND: w.HWND, Title: w.Title, Process: w.Process}, rules); why != "" {
			return why
		}
		covers = append(covers, w.Rect)
	}
	return ""
}

// excludedOverlapReason 检查即将截取的屏幕区域内是否有被排除的窗口可见。
//
// skipHWND 是已经单独判过排除规则的前台窗口；ownProcess 用来忽略应用自己的窗口。
func excludedOverlapReason(x, y, width, height int, rules ExclusionRules, skipHWND uintptr, ownProcess string) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	target := rect{
		Left: int32(x), Top: int32(y),
		Right: int32(x + width), Bottom: int32(y + height),
	}
	return overlappingExcluded(scanVisibleWindows(), target, rules, skipHWND, ownProcess)
}
