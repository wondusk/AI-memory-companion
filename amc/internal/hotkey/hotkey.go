// Package hotkey 注册 Windows 全局热键（独立线程消息循环）。
package hotkey

import (
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"amc/internal/safego"
)

var (
	user32                = windows.NewLazySystemDLL("user32.dll")
	procRegisterHotKey    = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey  = user32.NewProc("UnregisterHotKey")
	procGetMessage        = user32.NewProc("GetMessageW")
	procPostThreadMessage = user32.NewProc("PostThreadMessageW")
)

const (
	ModAlt     = 0x0001
	ModControl = 0x0002
	ModShift   = 0x0004

	wmHotkey = 0x0312
	wmQuit   = 0x0012
)

type msg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      struct{ X, Y int32 }
}

// Hotkey 是一个已注册的全局热键。
type Hotkey struct {
	id       int32
	threadID uint32
	stop     chan struct{}
}

// Start 在独立线程注册热键并监听。
func Start(id int32, modifiers, vk uint32, callback func()) (*Hotkey, error) {
	ready := make(chan error, 1)
	h := &Hotkey{id: id, stop: make(chan struct{})}
	safego.Go("hotkey-loop", func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		h.threadID = windows.GetCurrentThreadId()
		ok, _, err := procRegisterHotKey.Call(0, uintptr(id), uintptr(modifiers), uintptr(vk))
		if ok == 0 {
			ready <- fmt.Errorf("注册热键失败: %v", err)
			return
		}
		ready <- nil
		var m msg
		for {
			r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if r == 0 || r == ^uintptr(0) {
				break
			}
			if m.Message == wmHotkey && int32(m.WParam) == id {
				safego.Go("hotkey-callback", callback)
			}
		}
		procUnregisterHotKey.Call(0, uintptr(id))
	})
	// 监听 goroutine 现在带 panic 兜底（safego）：万一它在发 ready 之前就崩了，
	// 进程不会死，但这里会永远卡在 <-ready。用超时把「崩溃」和「注册失败」
	// 一起转成可返回的错误。
	select {
	case err := <-ready:
		if err != nil {
			return nil, err
		}
	case <-time.After(5 * time.Second):
		return nil, fmt.Errorf("注册热键超时：监听线程没有回应")
	}
	return h, nil
}

// Stop 退出消息循环并注销热键。
func (h *Hotkey) Stop() {
	if h == nil {
		return
	}
	procPostThreadMessage.Call(uintptr(h.threadID), wmQuit, 0, 0)
	procUnregisterHotKey.Call(0, uintptr(h.id))
}

// CtrlAltE 返回 Ctrl+Alt+E 的修饰符与虚拟键码。
func CtrlAltE() (uint32, uint32) {
	return ModControl | ModAlt, 0x45
}

// Parse 解析并规范化全局热键，例如 ctrl+alt+e → Ctrl+Alt+E。
// 为避免误触，至少要求一个 Ctrl/Alt/Shift 修饰键和一个普通按键。
func Parse(value string) (modifiers, vk uint32, normalized string, err error) {
	keyName := ""
	for _, part := range strings.Split(value, "+") {
		token := strings.ToLower(strings.TrimSpace(part))
		switch token {
		case "ctrl", "control":
			modifiers |= ModControl
		case "alt":
			modifiers |= ModAlt
		case "shift":
			modifiers |= ModShift
		case "":
			return 0, 0, "", fmt.Errorf("热键中存在空白按键")
		default:
			if keyName != "" {
				return 0, 0, "", fmt.Errorf("热键只能包含一个普通按键")
			}
			keyName = token
			vk, err = virtualKey(token)
			if err != nil {
				return 0, 0, "", err
			}
		}
	}
	if modifiers == 0 || keyName == "" {
		return 0, 0, "", fmt.Errorf("热键需同时包含修饰键（Ctrl/Alt/Shift）和普通按键")
	}
	names := make([]string, 0, 4)
	if modifiers&ModControl != 0 {
		names = append(names, "Ctrl")
	}
	if modifiers&ModAlt != 0 {
		names = append(names, "Alt")
	}
	if modifiers&ModShift != 0 {
		names = append(names, "Shift")
	}
	names = append(names, displayKey(keyName))
	return modifiers, vk, strings.Join(names, "+"), nil
}

func virtualKey(key string) (uint32, error) {
	if len(key) == 1 && ((key[0] >= 'a' && key[0] <= 'z') || (key[0] >= '0' && key[0] <= '9')) {
		return uint32(strings.ToUpper(key)[0]), nil
	}
	if strings.HasPrefix(key, "f") {
		n, err := strconv.Atoi(strings.TrimPrefix(key, "f"))
		if err == nil && n >= 1 && n <= 24 {
			return uint32(0x70 + n - 1), nil
		}
	}
	keys := map[string]uint32{
		"space": 0x20, "home": 0x24, "end": 0x23,
		"insert": 0x2d, "delete": 0x2e, "printscreen": 0x2c,
	}
	if vk, ok := keys[key]; ok {
		return vk, nil
	}
	return 0, fmt.Errorf("不支持的热键按键：%s", key)
}

func displayKey(key string) string {
	if len(key) == 1 {
		return strings.ToUpper(key)
	}
	if strings.HasPrefix(key, "f") {
		return strings.ToUpper(key)
	}
	return strings.ToUpper(key[:1]) + key[1:]
}
