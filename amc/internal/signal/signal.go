// Package signal 记录节点级信号（同一事实重复出现、用户反馈），供重要度重算使用。
package signal

import (
	"database/sql"
	"fmt"
	"time"
)

// DB 兼容 *sql.DB 与 *sql.Tx，便于在写入事务里记录信号。
type DB interface {
	Exec(query string, args ...any) (sql.Result, error)
	QueryRow(query string, args ...any) *sql.Row
}

// KindRepeat 表示同一事实再次出现并合并进已有节点。
const KindRepeat = "repeat"

const (
	// RepeatStep 是每次重复出现带来的重要度加成。
	RepeatStep = 0.05
	// RepeatCap 是重复加成的累计上限，避免靠重复把重要度顶满。
	RepeatCap = 0.15
)

// Record 写入一条节点信号。
func Record(db DB, nodeID int64, kind string, delta float64, source string) error {
	if db == nil || nodeID == 0 || kind == "" {
		return fmt.Errorf("信号参数无效")
	}
	_, err := db.Exec(
		`INSERT INTO node_signal(node_id, kind, delta, source, created_at) VALUES (?, ?, ?, ?, ?)`,
		nodeID, kind, delta, source, time.Now().Format("2006-01-02T15:04:05"))
	return err
}

// Count 统计节点某类信号已有多少条。
func Count(db DB, nodeID int64, kind string) (int, error) {
	var n int
	err := db.QueryRow(`SELECT COUNT(*) FROM node_signal WHERE node_id=? AND kind=?`, nodeID, kind).Scan(&n)
	return n, err
}

// RepeatBonus 返回重复出现累计带来的重要度加成，总量不超过 RepeatCap。
func RepeatBonus(repeatCount int) float64 {
	if repeatCount <= 0 {
		return 0
	}
	bonus := float64(repeatCount) * RepeatStep
	if bonus > RepeatCap {
		return RepeatCap
	}
	return bonus
}
