package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/wailsapp/go-webview2/pkg/edge"

	"amc/internal/credential"
	"amc/internal/logging"
)

// loginWindow 是一个独立的 WebView2 窗口，只用来让用户登录平台并取回会话 cookie。
//
// 设计取舍：
//   - 不复用主窗口：主窗口加载的是应用自身页面，混入第三方站点会让 XSS 面变大；
//   - 独立的 WebView2 数据目录：与应用页面的存储隔离，退出即删；
//   - 取到 cookie 后立即关闭窗口并清空该目录，不在磁盘上留浏览器缓存。
type loginWindow struct {
	mu      sync.Mutex
	hwnd    uintptr
	webview *edge.Chromium
	done        chan loginResult
	closed      bool
	wantCapture bool
}

type loginResult struct {
	Cookies map[string]string
	Err     string
}

// 这些是 Win32 常量，独立窗口用最小依赖手写，避免再引入额外包。
const (
	loginWSOverlappedWindow = 0x00CF0000
	loginWSVisible          = 0x10000000
	loginCWUseDefault       = 0x80000000

	loginWMPaint = 0x000F
	loginWMClose = 0x0010
	loginWMDestroy = 0x0002

	loginSWShow = 5
)

var (
	procRegisterClassExW = user32Login.NewProc("RegisterClassExW")
	procCreateWindowExW  = user32Login.NewProc("CreateWindowExW")
	procShowWindow       = user32Login.NewProc("ShowWindow")
	procDestroyWindow    = user32Login.NewProc("DestroyWindow")
	procDefWindowProcW   = user32Login.NewProc("DefWindowProcW")
	procPeekMessageW     = user32Login.NewProc("PeekMessageW")
	procGetMessageW      = user32Login.NewProc("GetMessageW")
	procTranslateMessage = user32Login.NewProc("TranslateMessage")
	procDispatchMessageW = user32Login.NewProc("DispatchMessageW")
	procPostQuitMessage  = user32Login.NewProc("PostQuitMessage")
)

var (
	user32Login = windows.NewLazySystemDLL("user32.dll")
	kernel32Login = windows.NewLazySystemDLL("kernel32.dll")
	procGetModuleHandleW = kernel32Login.NewProc("GetModuleHandleW")
)

var (
	ole32Login        = windows.NewLazySystemDLL("ole32.dll")
	procOleInitialize = ole32Login.NewProc("OleInitialize")
	procOleUninit     = ole32Login.NewProc("OleUninitialize")
)

// oleInitialize 在当前线程初始化 COM（STA）。
// WebView2 要求单线程套间，必须在创建控制器之前调用。
func oleInitialize() error {
	r, _, _ := procOleInitialize.Call(0)
	const (
		sOK    = 0
		sFalse = 1
		rpcEChangedMode = 0x80010106
	)
	hr := uint32(r)
	if hr == sOK || hr == sFalse {
		return nil
	}
	if hr == rpcEChangedMode {
		// 线程已是别的套间模式，WebView2 无法工作，直接给出可读原因。
		return fmt.Errorf("当前线程的 COM 套间模式不兼容（0x%X）", hr)
	}
	return fmt.Errorf("初始化 COM 失败（0x%X）", hr)
}

func oleUninitialize() {
	procOleUninit.Call()
}

// getModuleHandle 返回当前进程的模块句柄。
func getModuleHandle() (windows.Handle, error) {
	r, _, err := procGetModuleHandleW.Call(0)
	if r == 0 {
		return 0, err
	}
	return windows.Handle(r), nil
}

// runLoginWindow 阻塞运行登录窗口，直到用户完成登录或关闭窗口。
func runLoginWindow(p credential.Platform) (loginResult, error) {
	lw := &loginWindow{done: make(chan loginResult, 1)}
	if err := lw.run(p); err != nil {
		return loginResult{Err: err.Error()}, err
	}
	select {
	case res := <-lw.done:
		return res, nil
	case <-time.After(10 * time.Minute):
		lw.close()
		return loginResult{Err: "登录窗口超时关闭"}, nil
	}
}

type wndClassEx struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     windows.Handle
	HIcon         windows.Handle
	HCursor       windows.Handle
	HbrBackground windows.Handle
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       windows.Handle
}

func (lw *loginWindow) run(p credential.Platform) error {
	// Win32 窗口与 WebView2 都绑定在创建它们的线程上：不锁定 OS 线程，
	// Go 调度器一旦把 goroutine 挪走，消息循环和 COM 调用就会失效（表现为界面卡死）。
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// 线程内必须先初始化 COM（STA），否则 WebView2 创建会失败或卡住。
	if err := oleInitialize(); err != nil {
		return err
	}
	defer oleUninitialize()

	className, _ := windows.UTF16PtrFromString("AMCLoginWindow")
	title, _ := windows.UTF16PtrFromString("登录 " + p.Name + "（登录完成后可关闭本窗口）")

	// 获取当前可执行文件的模块句柄；失败时用 0，Windows 会按进程默认处理。
	instance, _ := getModuleHandle()

	wndProc := windows.NewCallback(func(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
		switch msg {
		case loginWMPaint:
			r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
			return r
		case loginWMClose:
			// 只标记关闭意图并销毁窗口；COM 读取放到消息循环结束之后，
			// 避免在窗口过程里做阻塞调用导致界面卡住。
			lw.wantCapture = true
			procDestroyWindow.Call(hwnd)
			return 0
		case loginWMDestroy:
			procPostQuitMessage.Call(0)
			return 0
		}
		r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
		return r
	})

	wc := wndClassEx{
		CbSize:        uint32(unsafe.Sizeof(wndClassEx{})),
		LpfnWndProc:   wndProc,
		HInstance:     instance,
		LpszClassName: className,
	}
	if r, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		// 类已存在不是致命错误（重复打开）
		logging.Warn("注册登录窗口类失败（可能已存在）：%v", err)
	}

	const width, height = 1100, 820
	hwnd, _, err := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(title)),
		loginWSOverlappedWindow|loginWSVisible,
		loginCWUseDefault, loginCWUseDefault, width, height,
		0, 0, uintptr(instance), 0,
	)
	if hwnd == 0 {
		return fmt.Errorf("创建登录窗口失败：%w", err)
	}
	lw.hwnd = hwnd

	webview := edge.NewChromium()
	// 独立数据目录，避免把登录态写进应用自身页面的存储。
	webview.DataPath = loginDataPath(p.Key)
	// 底层默认的错误处理会直接退出进程，这里换成记录日志。
	webview.SetErrorCallback(func(err error) {
		logging.Warn("登录窗口 WebView2 错误：%v", err)
	})
	if !webview.Embed(uintptr(hwnd)) {
		return fmt.Errorf("初始化 WebView2 失败（请确认已安装 WebView2 运行时）")
	}
	lw.webview = webview
	// Resize 会按窗口客户区自动调整，不需要手算尺寸。
	webview.Resize()
	webview.Navigate(p.LoginURL)

	procShowWindow.Call(hwnd, loginSWShow)

	var msg [48]byte
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
	// 消息循环已结束，此时再读 cookie 是安全的。
	if lw.wantCapture && lw.webview != nil {
		lw.capture(p)
	}
	lw.finish()
	return nil
}

// capture 读取 WebView2 里的全部 cookie（含 HttpOnly），筛选出该平台的会话。
func (lw *loginWindow) capture(p credential.Platform) {
	lw.mu.Lock()
	if lw.closed {
		lw.mu.Unlock()
		return
	}
	lw.closed = true
	lw.mu.Unlock()

	cm, err := lw.webview.GetCookieManager()
	if err != nil {
		lw.done <- loginResult{Err: "无法读取浏览器 Cookie：" + err.Error()}
		return
	}
	defer cm.Release()

	cookies := map[string]string{}
	for _, host := range p.AllowHosts {
		uri := "https://" + host + "/"
		list, err := cm.GetCookies(uri)
		if err != nil || list == nil {
			continue
		}
		count, _ := list.GetCount()
		for i := uint32(0); i < count; i++ {
			c, err := list.GetItem(i)
			if err != nil || c == nil {
				continue
			}
			name, _ := c.GetName()
			value, _ := c.GetValue()
			domain, _ := c.GetDomain()
			c.Release()
			if name == "" || value == "" {
				continue
			}
			// 只保留该平台域名下的 cookie，杜绝把别的站点凭据带走。
			if !hostMatches(domain, p.AllowHosts) {
				continue
			}
			cookies[name] = value
		}
		list.Release()
	}

	if len(cookies) == 0 {
		lw.done <- loginResult{Err: "没有拿到任何 Cookie：可能还没登录完成，或平台改了登录方式"}
		return
	}
	// 必须具备该平台的会话 cookie，否则说明登录没成功。
	hasSession := false
	for _, name := range p.CookieNames {
		if _, ok := cookies[name]; ok {
			hasSession = true
			break
		}
	}
	if !hasSession {
		lw.done <- loginResult{
			Cookies: nil,
			Err:     "登录未完成：没有找到 " + strings.Join(p.CookieNames, "/") + "，请在窗口里完成登录后再关闭",
		}
		return
	}
	lw.done <- loginResult{Cookies: cookies}
}

func (lw *loginWindow) finish() {
	if lw.webview != nil {
		lw.mu.Lock()
		closed := lw.closed
		lw.closed = true
		lw.mu.Unlock()
		if !closed {
			lw.done <- loginResult{Err: "登录窗口已关闭，未检测到登录状态"}
		}
	}
}

func (lw *loginWindow) close() {
	if lw.hwnd != 0 {
		procDestroyWindow.Call(lw.hwnd)
	}
}

// hostMatches 判断某个 cookie 的 domain 是否属于允许列表。
func hostMatches(domain string, allowed []string) bool {
	d := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(domain), "."))
	for _, a := range allowed {
		a = strings.ToLower(a)
		if d == a || strings.HasSuffix(d, "."+a) {
			return true
		}
	}
	return false
}

// loginDataPath 返回登录窗口专用的 WebView2 数据目录。
// 与主窗口隔离，登录完成后由 cleanupLoginData 删除，避免残留浏览缓存。
func loginDataPath(platform string) string {
	return filepath.Join(os.TempDir(), "amc-login-"+platform)
}

// cleanupLoginData 删除登录窗口的数据目录。
func cleanupLoginData(platform string) {
	dir := loginDataPath(platform)
	if dir == "" {
		return
	}
	// 只删除我们自己在 Temp 下创建的那个固定前缀目录。
	if !strings.HasPrefix(filepath.Base(dir), "amc-login-") {
		return
	}
	if err := os.RemoveAll(dir); err != nil {
		logging.Warn("清理登录缓存失败：%v", err)
	}
}
