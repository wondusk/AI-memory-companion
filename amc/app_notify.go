package main

import (
	"amc/internal/notification"
)

// ListNotifications 返回通知中心条目；unreadOnly 只返回未读。
func (a *App) ListNotifications(unreadOnly bool, limit int) ([]notification.Item, error) {
	if err := a.ensureDB(); err != nil {
		return nil, err
	}
	return notification.List(a.db, unreadOnly, limit)
}

// NotificationUnread 返回未读数量，供侧栏角标。
func (a *App) NotificationUnread() (int, error) {
	if err := a.ensureDB(); err != nil {
		return 0, err
	}
	return notification.UnreadCount(a.db)
}

// MarkNotificationsRead 把指定通知标为已读；ids 为空时全部标记。
func (a *App) MarkNotificationsRead(ids []int64) (int, error) {
	if err := a.ensureDB(); err != nil {
		return 0, err
	}
	return notification.MarkRead(a.db, ids)
}

// ClearNotifications 清空通知中心。
func (a *App) ClearNotifications() (int, error) {
	if err := a.ensureDB(); err != nil {
		return 0, err
	}
	return notification.Clear(a.db)
}
