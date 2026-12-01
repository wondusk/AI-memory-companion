// Package notify 发送 Windows 桌面通知（复习提醒等）。
package notify

import toast "git.sr.ht/~jackmordaunt/go-toast/v2"

// AppID 是通知里显示的应用名。
const AppID = "AI 记忆增强伙伴"

// Send 发一条通知；失败不影响主流程，调用方可以忽略错误。
func Send(title, body string) error {
	n := toast.Notification{AppID: AppID, Title: title, Body: body}
	return n.Push()
}
