package memory

import (
	"database/sql"
	"encoding/json"

	"amc/internal/graph"
)

// ReportRow 是某一天的整合报告。
type ReportRow struct {
	Date      string                    `json:"date"`
	CreatedAt string                    `json:"created_at"`
	Report    graph.ConsolidationReport `json:"report"`
}

// ReportStats 是最近几份报告的汇总。
type ReportStats struct {
	Days       int `json:"days"`
	Segments   int `json:"segments"`
	Created    int `json:"created"`
	Merged     int `json:"merged"`
	Linked     int `json:"linked"`
	Ignored    int `json:"ignored"`
	Superseded int `json:"superseded"`
	Warnings   int `json:"warnings"`
}

// ListReports 返回最近的整合报告（按日期倒序）。
func ListReports(db *sql.DB, limit int) ([]ReportRow, error) {
	if limit <= 0 {
		limit = 30
	}
	if limit > 200 {
		limit = 200
	}
	rows, err := db.Query(`SELECT date, created_at, report_json FROM consolidation_report
		ORDER BY date DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ReportRow, 0, limit)
	for rows.Next() {
		var row ReportRow
		var raw string
		if err := rows.Scan(&row.Date, &row.CreatedAt, &raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &row.Report); err != nil {
			// 损坏的报告不影响其他条目
			row.Report = graph.ConsolidationReport{Date: row.Date}
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// SummarizeReports 汇总多份报告，供界面画统计卡片。
func SummarizeReports(rows []ReportRow) ReportStats {
	var stats ReportStats
	for _, row := range rows {
		r := row.Report
		stats.Days++
		stats.Segments += r.SegmentsProcessed
		stats.Created += r.Created
		stats.Merged += r.Merged
		stats.Linked += r.Linked
		stats.Ignored += r.Ignored
		stats.Superseded += r.Superseded
		stats.Warnings += len(r.Warnings)
	}
	return stats
}
