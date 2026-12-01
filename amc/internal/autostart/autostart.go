// Package autostart 管理开机自启（写 HKCU 的 Run 键，不需要管理员）。
package autostart

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows/registry"
)

const (
	runKey    = `Software\Microsoft\Windows\CurrentVersion\Run`
	valueName = "AIMemoryCompanion"
	// BackgroundFlag 让自启时静默启动到托盘。
	BackgroundFlag = "--background"
)

// Enabled 返回是否已设置开机自启。
func Enabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetStringValue(valueName)
	return err == nil && v != ""
}

// Enable 把当前 exe 写入开机自启。
func Enable() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("打开注册表失败：%w", err)
	}
	defer k.Close()
	return k.SetStringValue(valueName, `"`+exe+`" `+BackgroundFlag)
}

// Disable 取消开机自启。
func Disable() error {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		// 键不存在说明本来就没开
		return nil
	}
	defer k.Close()
	if err := k.DeleteValue(valueName); err != nil && err != registry.ErrNotExist {
		return err
	}
	return nil
}
