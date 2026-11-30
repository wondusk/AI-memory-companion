// Package demo 提供可重复生成的演示数据。
package demo

import (
	"database/sql"
	"time"

	"amc/internal/graph"
	"amc/internal/scheduler"
)

// Seed 写入 3 个今日到期节点和卡片，返回节点数。
func Seed(db *sql.DB) (int, error) {
	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	for _, table := range []string{"daily_card", "review_log", "edge", "node", "daily_summary"} {
		if _, err := tx.Exec("DELETE FROM " + table); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}

	now := time.Now()
	today := now.Format("2006-01-02")
	ts := now.Format("2006-01-02T15:04:05")
	due := today
	dayID, err := graph.InsertNode(db, "day", today, "演示日", 1.0, nil, nil, ts, "", nil, nil)
	if err != nil {
		return 0, err
	}

	type demoNode struct {
		typ, title, content string
		importance          float64
	}
	nodes := []demoNode{
		{"concept", "洛必达法则", "当极限是 0/0 或 ∞/∞ 型时，可以对分子分母分别求导后再求极限。使用前必须确认满足未定式条件，且导数极限存在。", 0.9},
		{"event", "周四线性代数课", "周四上午的线性代数课讲了矩阵的秩：秩等于行阶梯形中非零行的数量，也等于列向量组的最大线性无关组大小。", 0.8},
		{"fact", "Vosk 中文模型", "Vosk 的 vosk-model-small-cn-0.22 是轻量中文模型，约 40MB，适合离线实时转写，但专有名词准确率一般。", 0.6},
	}
	var ids []int64
	for _, n := range nodes {
		id, err := graph.InsertNode(db, n.typ, n.title, n.content, n.importance, nil, &due, ts, "", nil, nil)
		if err != nil {
			return 0, err
		}
		ids = append(ids, id)
		if err := graph.AddEdge(db, id, dayID, "part_of", ts); err != nil {
			return 0, err
		}
	}
	if _, err := scheduler.PrepareDailyCards(db, nil, now, scheduler.DefaultDailyLimit); err != nil {
		return 0, err
	}
	return len(ids), nil
}