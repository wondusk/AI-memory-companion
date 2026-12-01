package memory_test

import (
	"encoding/json"
	"testing"

	"amc/internal/graph"
	"amc/internal/memory"
)

func TestListReportsAndSummary(t *testing.T) {
	db := recycleTestDB(t)
	mk := func(date string, r graph.ConsolidationReport) {
		raw, _ := json.Marshal(r)
		if _, err := db.Exec(`INSERT INTO consolidation_report(date, report_json, created_at) VALUES(?,?,?)`,
			date, string(raw), date+"T22:10:00"); err != nil {
			t.Fatal(err)
		}
	}
	mk("2026-11-30", graph.ConsolidationReport{Date: "2026-11-30", Mode: "agentic",
		SegmentsProcessed: 12, Created: 3, Merged: 1, Linked: 2, Ignored: 1, Warnings: []string{"卡生成失败"}})
	mk("2026-11-29", graph.ConsolidationReport{Date: "2026-11-29", Mode: "legacy",
		SegmentsProcessed: 5, Created: 1, Superseded: 2})

	rows, err := memory.ListReports(db, 10)
	if err != nil {
		t.Fatalf("ListReports: %v", err)
	}
	if len(rows) != 2 || rows[0].Date != "2026-11-30" {
		t.Fatalf("应按日期倒序返回 2 条，实际 %+v", rows)
	}
	if rows[0].Report.Created != 3 || rows[0].Report.Mode != "agentic" {
		t.Fatalf("报告解析异常: %+v", rows[0].Report)
	}

	stats := memory.SummarizeReports(rows)
	if stats.Days != 2 || stats.Segments != 17 || stats.Created != 4 || stats.Merged != 1 ||
		stats.Linked != 2 || stats.Ignored != 1 || stats.Superseded != 2 || stats.Warnings != 1 {
		t.Fatalf("汇总异常: %+v", stats)
	}
}

func TestListReportsToleratesBrokenJSON(t *testing.T) {
	db := recycleTestDB(t)
	if _, err := db.Exec(`INSERT INTO consolidation_report(date, report_json, created_at) VALUES('2026-12-01','{not json','2026-12-01T22:00:00')`); err != nil {
		t.Fatal(err)
	}
	rows, err := memory.ListReports(db, 5)
	if err != nil {
		t.Fatalf("坏 JSON 不应报错: %v", err)
	}
	if len(rows) != 1 || rows[0].Report.Date != "2026-12-01" {
		t.Fatalf("坏 JSON 行仍应返回日期: %+v", rows)
	}
}
