// Package notification 把系统通知落库，供「通知中心」查看历史。
//
// 发系统 toast 与写库分开：写库失败不影响提示，toast 失败也不影响留痕。
package notification

import (
	"database/sql"
	"fmt"
	"time"
)

// Item 是一条通知。
type Item struct {
	ID        int64  `json:"id"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	Link      string `json:"link"`
	CreatedAt string `json:"created_at"`
	ReadAt    string `json:"read_at"`
}

// Add 写入一条通知，返回新 ID。
func Add(db *sql.DB, kind, title, body, link string) (int64, error) {
	if db == nil {
		return 0, fmt.Errorf("数据库未打开")
	}
	res, err := db.Exec(
		`INSERT INTO notification(kind, title, body, link, created_at) VALUES(?,?,?,?,?)`,
		kind, title, body, link, time.Now().Format(time.RFC3339),
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// List 返回最近的通知；unreadOnly 为 true 时只返回未读。
func List(db *sql.DB, unreadOnly bool, limit int) ([]Item, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	q := `SELECT id, kind, title, body, link, created_at, read_at FROM notification`
	if unreadOnly {
		q += ` WHERE read_at=''`
	}
	q += ` ORDER BY id DESC LIMIT ?`
	rows, err := db.Query(q, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Item, 0, limit)
	for rows.Next() {
		var it Item
		if err := rows.Scan(&it.ID, &it.Kind, &it.Title, &it.Body, &it.Link, &it.CreatedAt, &it.ReadAt); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// UnreadCount 返回未读数量。
func UnreadCount(db *sql.DB) (int, error) {
	if db == nil {
		return 0, nil
	}
	var n int
	err := db.QueryRow(`SELECT COUNT(*) FROM notification WHERE read_at=''`).Scan(&n)
	return n, err
}

// MarkRead 把指定 ID 标为已读；ids 为空时全部标记。
func MarkRead(db *sql.DB, ids []int64) (int, error) {
	now := time.Now().Format(time.RFC3339)
	if len(ids) == 0 {
		res, err := db.Exec(`UPDATE notification SET read_at=? WHERE read_at=''`, now)
		if err != nil {
			return 0, err
		}
		n, _ := res.RowsAffected()
		return int(n), nil
	}
	n := 0
	for _, id := range ids {
		res, err := db.Exec(`UPDATE notification SET read_at=? WHERE id=? AND read_at=''`, now, id)
		if err != nil {
			return n, err
		}
		affected, _ := res.RowsAffected()
		n += int(affected)
	}
	return n, nil
}

// Clear 删除全部通知。
func Clear(db *sql.DB) (int, error) {
	res, err := db.Exec(`DELETE FROM notification`)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}
