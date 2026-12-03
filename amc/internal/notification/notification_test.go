package notification_test

import (
	"database/sql"
	"testing"

	"amc/internal/notification"
	"amc/internal/store"
)

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+t.TempDir()+"/n.db?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	if err := store.InitDB(db); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestAddListMarkClear(t *testing.T) {
	db := openDB(t)
	if _, err := notification.Add(db, "feed", "今日精选", "3 条", "feed"); err != nil {
		t.Fatal(err)
	}
	if _, err := notification.Add(db, "nightly", "夜间整合完成", "新建 2", "reports"); err != nil {
		t.Fatal(err)
	}
	all, err := notification.List(db, false, 10)
	if err != nil || len(all) != 2 {
		t.Fatalf("List = %d, %v", len(all), err)
	}
	if all[0].Title != "夜间整合完成" {
		t.Fatalf("应按 id 倒序，实际首条 %q", all[0].Title)
	}
	if n, err := notification.UnreadCount(db); err != nil || n != 2 {
		t.Fatalf("UnreadCount = %d, %v", n, err)
	}
	if n, err := notification.MarkRead(db, []int64{all[0].ID}); err != nil || n != 1 {
		t.Fatalf("MarkRead one = %d, %v", n, err)
	}
	if n, _ := notification.UnreadCount(db); n != 1 {
		t.Fatalf("剩余未读应为 1，实际 %d", n)
	}
	if n, err := notification.MarkRead(db, nil); err != nil || n != 1 {
		t.Fatalf("MarkRead all = %d, %v", n, err)
	}
	if n, _ := notification.UnreadCount(db); n != 0 {
		t.Fatalf("全部已读后应为 0，实际 %d", n)
	}
	if n, err := notification.Clear(db); err != nil || n != 2 {
		t.Fatalf("Clear = %d, %v", n, err)
	}
}

func TestListUnreadOnly(t *testing.T) {
	db := openDB(t)
	id, _ := notification.Add(db, "todo", "待办提醒", "1 项", "dashboard")
	_, _ = notification.Add(db, "feed", "精选", "x", "feed")
	if _, err := notification.MarkRead(db, []int64{id}); err != nil {
		t.Fatal(err)
	}
	unread, err := notification.List(db, true, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(unread) != 1 || unread[0].Kind != "feed" {
		t.Fatalf("只应返回未读的 feed，实际 %+v", unread)
	}
}
