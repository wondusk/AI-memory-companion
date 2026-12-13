package capture

import (
	"sort"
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

	// gwlExStyle 就是 GWL_EXSTYLE（-20）。常量不能直接写成负的 uintptr，
	// 而 ^uintptr(19) 在 uintptr 的位宽下正是 -20 的补码（32/64 位都成立）。
	gwlExStyle  = ^uintptr(19)
	wsExLayered = 0x00080000
	lwaColorKey = 0x00000001
	lwaAlpha    = 0x00000002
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

	procGetWindowLongPtrW          = user32.NewProc("GetWindowLongPtrW")
	procGetWindowLongW             = user32.NewProc("GetWindowLongW")
	procGetLayeredWindowAttributes = user32.NewProc("GetLayeredWindowAttributes")
)

// desktopWindowClasses 是桌面壁纸窗口（Progman / WorkerW）。
// 任务栏（Shell_TrayWnd）虽然同属 shell 窗口，但它是真实存在、真实遮挡的窗口，
// 在「整屏是否被窗口铺满」的判定里必须算遮挡者，所以与桌面分开两个名单。
var desktopWindowClasses = map[string]bool{
	"Progman": true,
	"WorkerW": true,
}

// visibleWindow 是一次扫描里保留下来的窗口快照。
type visibleWindow struct {
	HWND    uintptr
	Rect    rect
	Title   string
	Process string
	Class   string
	// Opaque 表示窗口不透明：只有不透明窗口才能当遮挡者。
	// 录屏框、悬浮球这类透明置顶窗口下面的东西仍然可见，
	// 把它们当遮挡者会漏掉压在下面的密码管理器弹窗。
	Opaque bool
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

// windowExStyle 读取窗口扩展样式（64 位系统用 GetWindowLongPtrW，旧系统回退 GetWindowLongW）。
func windowExStyle(hwnd uintptr) uintptr {
	if procGetWindowLongPtrW.Find() == nil {
		v, _, _ := procGetWindowLongPtrW.Call(hwnd, gwlExStyle)
		return v
	}
	v, _, _ := procGetWindowLongW.Call(hwnd, gwlExStyle)
	return v
}

// windowOpaque 判断窗口是否不透明（即它能真正挡住下面的窗口）。
//
// 判定口径：
//   - 没有 WS_EX_LAYERED → 不透明；
//   - 有 WS_EX_LAYERED 但取不到属性（UpdateLayeredWindow 系的窗口）→ 保守当透明；
//   - 带 LWA_COLORKEY（色键透明）→ 透明，指定颜色处是穿透的；
//   - 带 LWA_ALPHA 且 alpha < 255 → 透明；
//   - 其余（alpha == 255 且无色键）→ 不透明。
func windowOpaque(hwnd uintptr) bool {
	if windowExStyle(hwnd)&wsExLayered == 0 {
		return true
	}
	var colorKey uint32
	var alpha uint8
	var flags uint32
	ok, _, _ := procGetLayeredWindowAttributes.Call(hwnd,
		uintptr(unsafe.Pointer(&colorKey)), uintptr(unsafe.Pointer(&alpha)), uintptr(unsafe.Pointer(&flags)))
	if ok == 0 {
		return false
	}
	if flags&lwaColorKey != 0 {
		return false
	}
	if flags&lwaAlpha == 0 {
		return true
	}
	return alpha == 255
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
						Opaque:  windowOpaque(hwnd),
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
// 调用方只会把**不透明**窗口放进 covers，透明窗口不参与遮挡判定。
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
	// 注意：covers 只在**当前窗口自己的判定之后**才追加，否则窗口会把自己算成「被遮住」。
	for _, w := range windows {
		skipped := w.HWND == skipHWND || shellWindowClasses[w.Class] ||
			(ownProcess != "" && strings.EqualFold(w.Process, ownProcess))
		if !skipped && rectsIntersect(w.Rect, target) && !fullyCovered(w.Rect, covers) {
			if why := IsExcluded(WindowInfo{HWND: w.HWND, Title: w.Title, Process: w.Process}, rules); why != "" {
				return why
			}
		}
		// 只有不透明窗口才是遮挡者：透明置顶窗口下面压着的东西仍然会被截到。
		if w.Opaque {
			covers = append(covers, w.Rect)
		}
	}
	return ""
}

// uniqSorted 排序去重（in-place 排序，返回新切片，避免与原切片别名）。
func uniqSorted(v []int32) []int32 {
	sort.Slice(v, func(i, j int) bool { return v[i] < v[j] })
	out := make([]int32, 0, len(v))
	for _, x := range v {
		if len(out) == 0 || out[len(out)-1] != x {
			out = append(out, x)
		}
	}
	return out
}

// coveredByUnion 判断 target 是否被 rects 的并集**完整**覆盖（坐标压缩后逐格判定）。
//
// 单独一个窗口盖不住、两个窗口拼起来能盖住的情况，这里算「已覆盖」——
// 与 fullyCovered（只认单个窗口整块覆盖）口径相反，因为用途不同：
// 这里问的是「桌面上还有没有露出桌面像素」，判不准时宁可当作露出桌面（跳过采集），
// 也不能把桌面内容截进记忆库。
func coveredByUnion(target rect, rects []rect) bool {
	if target.Right <= target.Left || target.Bottom <= target.Top {
		return true
	}
	clip := func(v, lo, hi int32) int32 {
		if v < lo {
			return lo
		}
		if v > hi {
			return hi
		}
		return v
	}
	xs := []int32{target.Left, target.Right}
	ys := []int32{target.Top, target.Bottom}
	var hits []rect
	for _, r := range rects {
		if !rectsIntersect(r, target) {
			continue
		}
		c := rect{
			Left:   clip(r.Left, target.Left, target.Right),
			Top:    clip(r.Top, target.Top, target.Bottom),
			Right:  clip(r.Right, target.Left, target.Right),
			Bottom: clip(r.Bottom, target.Top, target.Bottom),
		}
		if c.Right <= c.Left || c.Bottom <= c.Top {
			continue
		}
		hits = append(hits, c)
		xs = append(xs, c.Left, c.Right)
		ys = append(ys, c.Top, c.Bottom)
	}
	if len(hits) == 0 {
		return false
	}
	xs = uniqSorted(xs)
	ys = uniqSorted(ys)
	for i := 0; i+1 < len(xs); i++ {
		for j := 0; j+1 < len(ys); j++ {
			cell := rect{Left: xs[i], Top: ys[j], Right: xs[i+1], Bottom: ys[j+1]}
			ok := false
			for _, r := range hits {
				if rectContains(r, cell) {
					ok = true
					break
				}
			}
			if !ok {
				return false
			}
		}
	}
	return true
}

// desktopVisible 判断 target 区域内是否露出桌面（Progman / WorkerW）。
//
// 桌面与任务栏窗口在排除规则里被显式跳过（默认规则含 "program manager"），
// 但整屏采集会把它们像素一起截进记忆库。所以整屏模式下额外要求：
// 屏幕必须被「非桌面、不透明」的窗口完整铺满，否则不截。
func desktopVisible(windows []visibleWindow, target rect) bool {
	var covers []rect
	for _, w := range windows {
		if desktopWindowClasses[w.Class] || !w.Opaque {
			continue
		}
		covers = append(covers, w.Rect)
	}
	return !coveredByUnion(target, covers)
}

// DesktopVisibleInRect 供整屏采集判断截取区域内是否露出桌面像素。
func DesktopVisibleInRect(x, y, width, height int) bool {
	if width <= 0 || height <= 0 {
		return false
	}
	target := rect{
		Left: int32(x), Top: int32(y),
		Right: int32(x + width), Bottom: int32(y + height),
	}
	return desktopVisible(scanVisibleWindows(), target)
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
