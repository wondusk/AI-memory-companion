package main

import (
	"fmt"
	"strings"
	"time"
)

// CalendarDay 是日历里一天的活动摘要。
type CalendarDay struct {
	Date    string `json:"date"`
	Created int    `json:"created"`
	Due     int    `json:"due"`
	Cards   int    `json:"cards"`
	Total   int    `json:"total"`
}

// CalendarMonths 返回某月（YYYY-MM）每天的记录密度。
func (a *App) CalendarMonths(month string) ([]CalendarDay, error) {
	if err := a.ensureDB(); err != nil {
		return nil, err
	}
	month = strings.TrimSpace(month)
	t, err := time.Parse("2006-01", month)
	if err != nil {
		return nil, fmt.Errorf("月份格式应为 YYYY-MM")
	}
	start := t.Format("2006-01-02")
	end := t.AddDate(0, 1, 1).Format("2006-01-02")
	byDate := map[string]*CalendarDay{}
	get := func(d string) *CalendarDay {
		if v, ok := byDate[d]; ok {
			return v
		}
		v := &CalendarDay{Date: d}
		byDate[d] = v
		return v
	}

	rows, err := a.db.Query(`SELECT substr(created_at,1,10), COUNT(*) FROM node
		WHERE status='active' AND type!='day' AND created_at>=? AND created_at<?
		GROUP BY substr(created_at,1,10)`, start, end)
	if err == nil {
		for rows.Next() {
			var d string
			var n int
			if rows.Scan(&d, &n) == nil && d >= start && d < end {
				get(d).Created = n
			}
		}
		rows.Close()
	}

	rows, err = a.db.Query(`SELECT substr(due_at,1,10), COUNT(*) FROM node
		WHERE status='active' AND type='todo' AND due_at IS NOT NULL AND due_at>=? AND due_at<?
		GROUP BY substr(due_at,1,10)`, start, end)
	if err == nil {
		for rows.Next() {
			var d string
			var n int
			if rows.Scan(&d, &n) == nil && d >= start && d < end {
				get(d).Due = n
			}
		}
		rows.Close()
	}

	rows, err = a.db.Query(`SELECT review_date, COUNT(*) FROM daily_card
		WHERE review_date>=? AND review_date<? GROUP BY review_date`, start, end)
	if err == nil {
		for rows.Next() {
			var d string
			var n int
			if rows.Scan(&d, &n) == nil && d >= start && d < end {
				get(d).Cards = n
			}
		}
		rows.Close()
	}

	out := make([]CalendarDay, 0, len(byDate))
	for _, v := range byDate {
		v.Total = v.Created + v.Due + v.Cards
		out = append(out, *v)
	}
	return out, nil
}

// CalendarDayNodes 返回某天的记忆节点（供点开某天查看）。
func (a *App) CalendarDayNodes(date string) ([]map[string]any, error) {
	if err := a.ensureDB(); err != nil {
		return nil, err
	}
	day := strings.TrimSpace(date)
	if _, err := time.Parse("2006-01-02", day); err != nil {
		return nil, fmt.Errorf("日期格式应为 YYYY-MM-DD")
	}
	rows, err := a.db.Query(`SELECT id, type, title, COALESCE(summary,''), importance, COALESCE(due_at,'')
		FROM node WHERE status='active' AND type!='day' AND (
		    substr(created_at,1,10)=? OR (type='todo' AND substr(due_at,1,10)=?)
		) ORDER BY importance DESC, id DESC LIMIT 100`, day, day)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]map[string]any, 0)
	for rows.Next() {
		var id int64
		var typ, title, summary, due string
		var importance float64
		if err := rows.Scan(&id, &typ, &title, &summary, &importance, &due); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"id": id, "type": typ, "title": title,
			"summary": summary, "importance": importance, "due_at": due,
		})
	}
	return out, rows.Err()
}
