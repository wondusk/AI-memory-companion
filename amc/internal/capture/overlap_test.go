package capture

import (
	"os"
	"strings"
	"testing"
)

func rulesForTest() ExclusionRules {
	return ExclusionRules{
		TitleKeywords: []string{"keepass", "密码"},
		Processes:     []string{"bitwarden"},
	}
}

func win(hwnd uintptr, l, t, r, b int32, title, process, class string) visibleWindow {
	return visibleWindow{
		HWND:    hwnd,
		Rect:    rect{Left: l, Top: t, Right: r, Bottom: b},
		Title:   title,
		Process: process,
		Class:   class,
		Opaque:  true, // 默认不透明：与旧实现的遮挡口径一致
	}
}

// transp 把窗口标记成透明（录屏框、悬浮球这类置顶层叠窗口）。
func transp(w visibleWindow) visibleWindow {
	w.Opaque = false
	return w
}

// TestOverlappingExcludedDetectsVisibleExcludedWindow 被排除的窗口落在截取区域内、
// 且没有被更高层窗口整块盖住时，必须拦下（这是旧实现完全没有的检查）。
// 列表按 Z 序排列：第一个是最上层——排除窗口压在记事本之上，就是「可见」。
func TestOverlappingExcludedDetectsVisibleExcludedWindow(t *testing.T) {
	target := rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}
	windows := []visibleWindow{
		win(2, 100, 100, 400, 300, "KeePass - 密码库", "keepass.exe", "KeePass"),
		win(1, 0, 0, 800, 600, "记事本", "notepad.exe", "Notepad"),
	}
	if why := overlappingExcluded(windows, target, rulesForTest(), 0, ""); why == "" {
		t.Fatal("可见的被排除窗口必须拦下")
	}
}

// TestOverlappingExcludedIgnoresFullyCoveredWindow 被更高层窗口整块盖住的排除窗口
// 不算「可见」，不能因此把正常采集全部挡掉。
func TestOverlappingExcludedIgnoresFullyCoveredWindow(t *testing.T) {
	target := rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}
	windows := []visibleWindow{
		win(1, 0, 0, 1920, 1080, "浏览器", "chrome.exe", "Chrome_WidgetWin_1"),
		win(2, 100, 100, 400, 300, "KeePass", "keepass.exe", "KeePass"),
	}
	if why := overlappingExcluded(windows, target, rulesForTest(), 0, ""); why != "" {
		t.Fatalf("被整块遮住的窗口不应拦下，却得到：%s", why)
	}
}

// TestOverlappingExcludedCatchesPartiallyCoveredWindow 只被遮住一部分仍算可见。
func TestOverlappingExcludedCatchesPartiallyCoveredWindow(t *testing.T) {
	target := rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}
	windows := []visibleWindow{
		win(1, 0, 0, 300, 1080, "浏览器", "chrome.exe", "Chrome_WidgetWin_1"),
		win(2, 100, 100, 400, 300, "KeePass", "keepass.exe", "KeePass"),
	}
	if why := overlappingExcluded(windows, target, rulesForTest(), 0, ""); why == "" {
		t.Fatal("只被遮住一部分的排除窗口必须拦下")
	}
}

// TestOverlappingExcludedSkipsOutsideTarget 不与截取区域相交的窗口不参与判定。
func TestOverlappingExcludedSkipsOutsideTarget(t *testing.T) {
	target := rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}
	windows := []visibleWindow{win(1, 2000, 0, 2400, 600, "KeePass", "keepass.exe", "KeePass")}
	if why := overlappingExcluded(windows, target, rulesForTest(), 0, ""); why != "" {
		t.Fatalf("另一块屏幕上的窗口不应拦下，却得到：%s", why)
	}
}

// TestOverlappingExcludedSkipsOwnProcess 应用自己的窗口不参与判定。
func TestOverlappingExcludedSkipsOwnProcess(t *testing.T) {
	target := rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}
	windows := []visibleWindow{win(1, 0, 0, 1920, 1080, "KeePass", "keepass.exe", "KeePass")}
	if why := overlappingExcluded(windows, target, rulesForTest(), 0, "keepass.exe"); why != "" {
		t.Fatalf("自身进程的窗口不应拦下，却得到：%s", why)
	}
}

// TestOverlappingExcludedSkipsAlreadyCheckedForeground 已单独判过排除规则的前台窗口
// 不再重复判定（它本来就会被 IsExcluded(info) 拦下）。
func TestOverlappingExcludedSkipsAlreadyCheckedForeground(t *testing.T) {
	target := rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}
	windows := []visibleWindow{win(1, 0, 0, 1920, 1080, "KeePass", "keepass.exe", "KeePass")}
	if why := overlappingExcluded(windows, target, rulesForTest(), 1, ""); why != "" {
		t.Fatalf("前台窗口不应重复判定，却得到：%s", why)
	}
}

// TestOverlappingExcludedSkipsShellWindows 桌面/任务栏窗口不参与判定。
//
// 这一条单独测：默认排除规则里有 "program manager"，而桌面窗口（Progman）几乎总是
// 可见且铺满屏幕——不跳过的话，整屏采集（FullScreen）会被桌面窗口永久挡掉。
func TestOverlappingExcludedSkipsShellWindows(t *testing.T) {
	target := rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}
	rules := ExclusionRules{TitleKeywords: []string{"program manager", "keepass"}}
	windows := []visibleWindow{
		win(1, 0, 0, 1920, 1080, "Program Manager", "explorer.exe", "Progman"),
		win(2, 0, 1040, 1920, 1080, "KeePass", "keepass.exe", "Shell_TrayWnd"),
		win(3, 0, 0, 1920, 1080, "KeePass", "keepass.exe", "WorkerW"),
	}
	if why := overlappingExcluded(windows, target, rules, 0, ""); why != "" {
		t.Fatalf("桌面/任务栏窗口不应拦下，却得到：%s", why)
	}
}

// TestOverlappingExcludedEmptyRules 规则为空时不做任何扫描判定。
func TestOverlappingExcludedEmptyRules(t *testing.T) {
	target := rect{Left: 0, Top: 0, Right: 100, Bottom: 100}
	windows := []visibleWindow{win(1, 0, 0, 100, 100, "KeePass", "keepass.exe", "KeePass")}
	if why := overlappingExcluded(windows, target, ExclusionRules{}, 0, ""); why != "" {
		t.Fatalf("空规则不应拦下，却得到：%s", why)
	}
}

func TestRectGeometry(t *testing.T) {
	a := rect{Left: 0, Top: 0, Right: 100, Bottom: 100}
	if !rectsIntersect(a, rect{Left: 50, Top: 50, Right: 150, Bottom: 150}) {
		t.Fatal("相交判定失败")
	}
	if rectsIntersect(a, rect{Left: 100, Top: 0, Right: 200, Bottom: 100}) {
		t.Fatal("仅边界相接不算相交")
	}
	if !rectContains(a, rect{Left: 10, Top: 10, Right: 90, Bottom: 90}) {
		t.Fatal("包含判定失败")
	}
	if rectContains(a, rect{Left: 10, Top: 10, Right: 110, Bottom: 90}) {
		t.Fatal("超出右边界不应算包含")
	}
}

// TestCapturePathsCheckOverlap 门禁：两条截屏路径都必须调用区域重叠检查。
// 去掉调用等于把「排除规则只作用于前台窗口」这个旧缺陷放回去。
func TestCapturePathsCheckOverlap(t *testing.T) {
	need := map[string]string{
		"screen.go": "excludedOverlapReason(",
		"scroll.go": "excludedOverlapReason(",
	}
	for file, needle := range need {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), needle) {
			t.Fatalf("%s 未调用 %s：排除规则必须覆盖截取区域内实际可见的窗口", file, needle)
		}
	}
}

// TestScanVisibleWindowsOnLiveDesktop 在真实桌面上跑一遍枚举：不得 panic、
// 矩形必须为正、且 Z 序遍历不会失控。
func TestScanVisibleWindowsOnLiveDesktop(t *testing.T) {
	windows := scanVisibleWindows()
	if len(windows) == 0 {
		t.Skip("当前会话没有可见顶层窗口（无桌面会话），跳过")
	}
	if len(windows) > maxWindowScan {
		t.Fatalf("枚举数量超过上限：%d", len(windows))
	}
	for _, w := range windows {
		if w.Rect.Right <= w.Rect.Left || w.Rect.Bottom <= w.Rect.Top {
			t.Fatalf("窗口 %d 的矩形非正：%+v", w.HWND, w.Rect)
		}
	}
	// 用一条不可能命中的规则跑完整判定，确认不会误拦。
	rules := ExclusionRules{TitleKeywords: []string{"__amc_no_such_title__"}, Processes: []string{"__amc_no_such_process__"}}
	if why := excludedOverlapReason(0, 0, 1920, 1080, rules, 0, ""); why != "" {
		t.Fatalf("不可能命中的规则却拦下了：%s", why)
	}
}

// TestTransparentWindowDoesNotOcclude 透明置顶窗口不能当遮挡者：
// 录屏框/悬浮球下面压着的密码管理器弹窗仍然会被截到，必须拦下。
func TestTransparentWindowDoesNotOcclude(t *testing.T) {
	target := rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}
	overlay := transp(win(3, 0, 0, 1920, 1080, "录屏框", "recorder.exe", "Recorder"))
	keepass := win(2, 100, 100, 400, 300, "KeePass", "keepass.exe", "KeePass")
	windows := []visibleWindow{overlay, keepass}
	if why := overlappingExcluded(windows, target, rulesForTest(), 0, ""); why == "" {
		t.Fatal("透明窗口之下的被排除窗口必须拦下")
	}
	// 对照：同一组窗口，遮挡者不透明时才算遮住。
	opaque := []visibleWindow{win(3, 0, 0, 1920, 1080, "录屏框", "recorder.exe", "Recorder"), keepass}
	if why := overlappingExcluded(opaque, target, rulesForTest(), 0, ""); why != "" {
		t.Fatalf("不透明窗口整块遮住时不应拦下，却得到：%s", why)
	}
}

// TestCoveredByUnion 并集覆盖判定：两个窗口拼起来能盖满算覆盖，留缝算未覆盖。
func TestCoveredByUnion(t *testing.T) {
	target := rect{Left: 0, Top: 0, Right: 100, Bottom: 100}
	tiled := []rect{{Left: 0, Top: 0, Right: 100, Bottom: 50}, {Left: 0, Top: 50, Right: 100, Bottom: 100}}
	if !coveredByUnion(target, tiled) {
		t.Fatal("两块矩形拼满目标区域时应判定为已覆盖")
	}
	gap := []rect{{Left: 0, Top: 0, Right: 100, Bottom: 50}, {Left: 0, Top: 60, Right: 100, Bottom: 100}}
	if coveredByUnion(target, gap) {
		t.Fatal("留有缝隙时不应判定为已覆盖")
	}
	if coveredByUnion(target, nil) {
		t.Fatal("没有任何矩形时不应判定为已覆盖")
	}
	if coveredByUnion(target, []rect{{Left: 200, Top: 200, Right: 300, Bottom: 300}}) {
		t.Fatal("目标区域之外的矩形不应参与覆盖")
	}
	// 超出目标的矩形要先裁剪再参与判定，不能把覆盖范围算到目标外面去。
	if coveredByUnion(target, []rect{{Left: -500, Top: -500, Right: 50, Bottom: 50}}) {
		t.Fatal("只盖住四分之一时不应判定为已覆盖")
	}
}

// TestDesktopVisible 整屏采集的桌面判定：桌面窗口不算遮挡者，任务栏算。
func TestDesktopVisible(t *testing.T) {
	target := rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}
	// 只有一个最大化窗口 + 任务栏：桌面完全被盖住。
	covered := []visibleWindow{
		win(1, 0, 0, 1920, 1040, "浏览器", "chrome.exe", "Chrome_WidgetWin_1"),
		win(2, 0, 1040, 1920, 1080, "任务栏", "explorer.exe", "Shell_TrayWnd"),
		win(3, 0, 0, 1920, 1080, "Program Manager", "explorer.exe", "Progman"),
	}
	if desktopVisible(covered, target) {
		t.Fatal("屏幕被窗口铺满时不应判定为露出桌面")
	}
	// 窗口没有铺满：桌面像素会进截图。
	partial := []visibleWindow{
		win(1, 100, 100, 900, 600, "浏览器", "chrome.exe", "Chrome_WidgetWin_1"),
		win(2, 0, 0, 1920, 1080, "Program Manager", "explorer.exe", "Progman"),
	}
	if !desktopVisible(partial, target) {
		t.Fatal("窗口未铺满屏幕时必须判定为露出桌面")
	}
	// 透明置顶窗口不能把桌面「盖住」。
	transparent := []visibleWindow{
		transp(win(1, 0, 0, 1920, 1080, "悬浮球", "float.exe", "Float")),
	}
	if !desktopVisible(transparent, target) {
		t.Fatal("透明窗口不应算作遮住桌面")
	}
}

// TestFullScreenPathChecksDesktop 门禁：整屏采集路径必须调用桌面露出检查。
func TestFullScreenPathChecksDesktop(t *testing.T) {
	data, err := os.ReadFile("screen.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "r.FullScreen && DesktopVisibleInRect(") {
		t.Fatal("screen.go 未调用 DesktopVisibleInRect(：整屏采集会把桌面像素写进记忆库")
	}
}
