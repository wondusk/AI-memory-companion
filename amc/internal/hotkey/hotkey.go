// Package hotkey 注册 Windows 全局热键（独立线程消息循环）。
package hotkey

import (
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32               = windows.NewLazySystemDLL("user32.dll")
	procRegisterHotKey   = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey = user32.NewProc("UnregisterHotKey")
	procGetMessage       = user32.NewProc("GetMessageW")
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
	go func() {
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
				go callback()
			}
		}
		procUnregisterHotKey.Call(0, uintptr(id))
	}()
	if err := <-ready; err != nil {
		return nil, err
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