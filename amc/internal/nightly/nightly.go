// Package nightly 实现夜间任务：处理待处理文档、整合未处理片段、预生成次日卡片。
package nightly

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"amc/internal/document"
	"amc/internal/graph"
	"amc/internal/legacy"
	"amc/internal/llm"
	"amc/internal/pipeline"
	"amc/internal/scheduler"
)

// Report 夜间任务结果。
type Report struct {
	Documents      []graph.ConsolidationReport  `json:"documents"`
	Consolidations []graph.ConsolidationReport  `json:"consolidations"`
	Preparation    *scheduler.PreparationReport `json:"preparation"`
	Errors         []string                     `json:"errors"`
}

// UnprocessedDates 返回仍有未处理、非文档片段的日期。
func UnprocessedDates(db *sql.DB) ([]string, error) {
	rows, err := db.Query(`
		SELECT DISTINCT substr(ts_start, 1, 10) AS day FROM segment
		WHERE processed=0 AND document_id IS NULL ORDER BY day`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var dates []string
	for rows.Next() {
		var day string
		if err := rows.Scan(&day); err != nil {
			return nil, err
		}
		dates = append(dates, day)
	}
	return dates, rows.Err()
}

// Run 执行夜间任务。
// acquireNightlyLock 用数据库行做跨进程互斥（CLI / GUI / 托盘多入口共用同一份库）。
// 无则占位、有则失败；超过 ttl 视为陈旧锁并回收，防止崩溃残留永久阻塞。
func acquireNightlyLock(db *sql.DB, ttl time.Duration) (func(), bool) {
	now := time.Now()
	_, _ = db.Exec("DELETE FROM app_lock WHERE name=? AND at < ?", "nightly", now.Add(-ttl).Format(time.RFC3339))
	holder := fmt.Sprintf("%d", now.UnixNano())
	res, err := db.Exec("INSERT OR IGNORE INTO app_lock(name,holder,at) VALUES(?,?,?)", "nightly", holder, now.Format(time.RFC3339))
	if err != nil {
		return func() {}, false
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return func() {}, false
	}
	return func() {
		_, _ = db.Exec("DELETE FROM app_lock WHERE name=? AND holder=?", "nightly", holder)
	}, true
}

// ErrLocked 表示另一个进程正在跑夜间整合。
//
// 导出成哨兵错误，让调用方能区分「已有实例在跑」与「整合真的失败」：
// 锁抢占是正常现象，报成"夜间整合失败"会吓到用户，而实际上什么都没坏。
var ErrLocked = errors.New("夜间整合已在其它进程中运行，请稍后再试")

func Run(db *sql.DB, client *llm.Client, baseDate time.Time, limit int, mode string) (Report, error) {
	if mode == "" {
		mode = "agentic"
	}
	if mode != "agentic" && mode != "legacy" {
		return Report{}, fmt.Errorf("未知整合模式：%s", mode)
	}
	release, ok := acquireNightlyLock(db, 30*time.Minute)
	if !ok {
		return Report{}, ErrLocked
	}
	defer release()
	report := Report{Documents: []graph.ConsolidationReport{}, Consolidations: []graph.ConsolidationReport{}, Errors: []string{}}

	if client == nil {
		report.Errors = append(report.Errors, "未配置 LLM，已跳过整合，仅准备本地模板卡片")
	} else {
		if mode == "agentic" {
			pending, err := document.PendingDocumentIDs(db, 3)
			if err != nil {
				return report, err
			}
			for _, id := range pending {
				result, err := pipeline.ProcessDocument(db, client, id, false, 1)
				if err != nil {
					report.Errors = append(report.Errors, fmt.Sprintf("文档 %d 处理失败：%v", id, err))
					continue
				}
				report.Documents = append(report.Documents, result)
			}
			exhausted, err := document.ExhaustedPendingCount(db, 3)
			if err != nil {
				return report, err
			}
			if exhausted > 0 {
				report.Errors = append(report.Errors,
					fmt.Sprintf("%d 个文档失败次数达到上限，已暂停自动重试；可用 import --force 重置", exhausted))
			}
		} else {
			pending, err := document.PendingDocumentIDs(db, 3)
			if err != nil {
				return report, err
			}
			if len(pending) > 0 {
				report.Errors = append(report.Errors, "存在待处理文档；legacy 模式不会处理它们，请使用 agentic 模式")
			}
		}

		dates, err := UnprocessedDates(db)
		if err != nil {
			return report, err
		}
		for _, day := range dates {
			var result graph.ConsolidationReport
			var err error
			if mode == "legacy" {
				result, err = legacy.Consolidate(db, client, day, nil, time.Now())
			} else {
				result, err = pipeline.ConsolidateDay(db, client, day, 1)
			}
			if err != nil {
				report.Errors = append(report.Errors, fmt.Sprintf("%s 整合失败：%v", day, err))
				continue
			}
			report.Consolidations = append(report.Consolidations, result)
		}
	}

	target := baseDate.AddDate(0, 0, 1)
	prep, err := scheduler.PrepareDailyCards(db, client.WithTask("cards"), target, limit)
	if err != nil {
		report.Errors = append(report.Errors, fmt.Sprintf("%s 出题失败：%v", target.Format("2006-01-02"), err))
	} else {
		report.Preparation = &prep
		if prep.Warning != "" {
			report.Errors = append(report.Errors, prep.Warning)
		}
	}
	return report, nil
}
