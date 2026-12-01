// Package usage 持久化云端 LLM 的按日/按任务用量。
package usage

import (
	"database/sql"
	"encoding/csv"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Event 是一次成功调用产生的用量。
type Event struct {
	Date   string
	Task   string
	Model  string
	Input  int
	Output int
	Calls  int
}

// Row 是按日期 + 任务聚合后的一行。
type Row struct {
	Date   string `json:"date"`
	Task   string `json:"task"`
	Model  string `json:"model"`
	Input  int64  `json:"input"`
	Output int64  `json:"output"`
	Calls  int64  `json:"calls"`
}

// Day 是按天的汇总。
type Day struct {
	Date   string `json:"date"`
	Input  int64  `json:"input"`
	Output int64  `json:"output"`
	Calls  int64  `json:"calls"`
	Tasks  []Row  `json:"tasks"`
}

// Record 写入一条用量；task 为空时记为 unknown。
func Record(db *sql.DB, ev Event) error {
	if db == nil {
		return fmt.Errorf("数据库未打开")
	}
	task := strings.TrimSpace(ev.Task)
	if task == "" {
		task = "unknown"
	}
	date := strings.TrimSpace(ev.Date)
	if date == "" {
		date = time.Now().Format("2006-01-02")
	}
	_, err := db.Exec(`
		INSERT INTO llm_usage(date, task, model, input_tokens, output_tokens, calls, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		date, task, ev.Model, ev.Input, ev.Output, ev.Calls,
		time.Now().Format("2006-01-02T15:04:05"))
	return err
}

// Since 返回 since（含）之后的按天/任务聚合。
func Since(db *sql.DB, since string) ([]Row, error) {
	if db == nil {
		return nil, fmt.Errorf("数据库未打开")
	}
	rows, err := db.Query(`
		SELECT date, task, model,
		       SUM(input_tokens), SUM(output_tokens), SUM(calls)
		FROM llm_usage
		WHERE date >= ?
		GROUP BY date, task, model
		ORDER BY date DESC, task`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Row, 0)
	for rows.Next() {
		var r Row
		if err := rows.Scan(&r.Date, &r.Task, &r.Model, &r.Input, &r.Output, &r.Calls); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Daily 返回最近 days 天（含今天）的汇总，供界面展示。
func Daily(db *sql.DB, days int) ([]Day, error) {
	if days <= 0 {
		days = 7
	}
	if days > 90 {
		days = 90
	}
	since := time.Now().AddDate(0, 0, 1-days).Format("2006-01-02")
	rows, err := Since(db, since)
	if err != nil {
		return nil, err
	}
	byDate := make(map[string]*Day)
	for _, r := range rows {
		d := byDate[r.Date]
		if d == nil {
			d = &Day{Date: r.Date}
			byDate[r.Date] = d
		}
		d.Input += r.Input
		d.Output += r.Output
		d.Calls += r.Calls
		d.Tasks = append(d.Tasks, r)
	}
	out := make([]Day, 0, len(byDate))
	for _, d := range byDate {
		sort.Slice(d.Tasks, func(i, j int) bool { return d.Tasks[i].Task < d.Tasks[j].Task })
		out = append(out, *d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Date > out[j].Date })
	return out, nil
}

// CSV 把用量行导出为 CSV 文本。
func CSV(rows []Row) string {
	var b strings.Builder
	w := csv.NewWriter(&b)
	_ = w.Write([]string{"date", "task", "model", "input_tokens", "output_tokens", "calls"})
	for _, r := range rows {
		_ = w.Write([]string{
			r.Date, r.Task, r.Model,
			strconv.FormatInt(r.Input, 10),
			strconv.FormatInt(r.Output, 10),
			strconv.FormatInt(r.Calls, 10),
		})
	}
	w.Flush()
	return b.String()
}