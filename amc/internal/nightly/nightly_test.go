package nightly_test

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"amc/internal/config"
	"amc/internal/document"
	"amc/internal/llm"
	"amc/internal/nightly"
	"amc/internal/store"
)

type fakeLLM struct {
	srv    *httptest.Server
	client *llm.Client
}

func newFakeLLM(t *testing.T, respond func(system, user string) string) *fakeLLM {
	t.Helper()
	t.Setenv("AMC_NATIVE_TOOLS", "0")
	f := &fakeLLM{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			System   string `json:"system"`
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		user := ""
		if len(req.Messages) > 0 {
			user = req.Messages[0].Content
		}
		text := respond(req.System, user)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"content": []map[string]any{{"type": "text", "text": text}},
		})
	}))
	t.Cleanup(f.srv.Close)
	f.client = llm.New(config.LLMConfig{
		APIKey: "test", BaseURL: f.srv.URL, Model: "test",
		MaxTokens: 4096, Timeout: 5 * time.Second,
	})
	return f
}

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := store.Connect(filepath.Join(t.TempDir(), "nightly.db"))
	if err != nil {
		t.Fatalf("连接数据库失败: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func insertSegment(t *testing.T, db *sql.DB, ts, text string) int64 {
	t.Helper()
	res, err := db.Exec(
		"INSERT INTO segment(ts_start, ts_end, text_masked, source) VALUES (?, ?, ?, 'manual')",
		ts, ts, text)
	if err != nil {
		t.Fatalf("插入片段失败: %v", err)
	}
	id, _ := res.LastInsertId()
	return id
}

func insertDueNode(t *testing.T, db *sql.DB, due string) int64 {
	t.Helper()
	res, err := db.Exec(`
		INSERT INTO node(type, title, content, summary, importance, status,
			source_segment_ids, created_at, updated_at, step, interval_days, due_at)
		VALUES ('concept','洛必达法则','0/0 型极限可分别求导','摘要',0.6,'active','[]',
			'2026-11-01T00:00:00','2026-11-01T00:00:00',0,1,?)`, due)
	if err != nil {
		t.Fatalf("插入到期节点失败: %v", err)
	}
	id, _ := res.LastInsertId()
	return id
}

func TestRunRejectsUnknownMode(t *testing.T) {
	db := testDB(t)
	if _, err := nightly.Run(db, nil, time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC), 8, "bogus"); err == nil {
		t.Fatal("未知模式应返回错误")
	}
}

func TestUnprocessedDates(t *testing.T) {
	db := testDB(t)
	insertSegment(t, db, "2026-11-30T09:00:00", "甲")
	insertSegment(t, db, "2026-12-01T09:00:00", "乙")
	done := insertSegment(t, db, "2026-12-02T09:00:00", "丙")
	if _, err := db.Exec("UPDATE segment SET processed=1 WHERE id=?", done); err != nil {
		t.Fatal(err)
	}
	if _, _, err := document.StoreDocument(db, "sha-doc", "", "讲义", "2026-11-29",
		[]document.SectionInput{{Label: "p.1", Text: "文档内容"}}, "2026-11-29T10:00:00"); err != nil {
		t.Fatal(err)
	}
	dates, err := nightly.UnprocessedDates(db)
	if err != nil {
		t.Fatalf("UnprocessedDates 失败: %v", err)
	}
	if !reflect.DeepEqual(dates, []string{"2026-11-30", "2026-12-01"}) {
		t.Fatalf("日期列表错误: %v", dates)
	}
}

func TestRunOfflinePreparesLocalCards(t *testing.T) {
	db := testDB(t)
	insertDueNode(t, db, "2026-11-30")
	segID := insertSegment(t, db, "2026-11-30T09:00:00", "今天学了洛必达")

	report, err := nightly.Run(db, nil, time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC), 8, "agentic")
	if err != nil {
		t.Fatalf("Run 失败: %v", err)
	}
	if len(report.Errors) == 0 || !strings.Contains(report.Errors[0], "未配置 LLM") {
		t.Fatalf("应提示未配置 LLM，实际 %v", report.Errors)
	}
	if report.Preparation == nil {
		t.Fatal("离线模式仍应生成本地模板卡片")
	}
	if report.Preparation.ReviewDate != "2026-12-01" || report.Preparation.Total != 1 || report.Preparation.LocalCards != 1 {
		t.Fatalf("本地卡片报告错误: %+v", report.Preparation)
	}
	var processed int
	if err := db.QueryRow("SELECT processed FROM segment WHERE id=?", segID).Scan(&processed); err != nil {
		t.Fatal(err)
	}
	if processed != 0 {
		t.Fatal("没有 LLM 时不应把片段标记为已处理")
	}
	var cards int
	if err := db.QueryRow("SELECT COUNT(*) FROM daily_card WHERE review_date='2026-12-01'").Scan(&cards); err != nil {
		t.Fatal(err)
	}
	if cards != 1 {
		t.Fatalf("应为次日写入 1 张卡片，实际 %d", cards)
	}
}

func TestRunAgenticConsolidatesAndPreparesCards(t *testing.T) {
	db := testDB(t)
	segID := insertSegment(t, db, "2026-11-30T09:00:00", "今天学了洛必达")
	cardIDPattern := regexp.MustCompile(`"node_id"\s*:\s*(\d+)`)
	fake := newFakeLLM(t, func(system, user string) string {
		switch {
		case strings.Contains(system, "记忆库管理"):
			return `{"decisions":[{"part_index":0,"action":"create","importance":0.8}]}`
		case strings.Contains(system, "每日记忆压缩"):
			return fmt.Sprintf(`{"summary":"学习了洛必达","topics":["高数"],
				"parts":[{"type":"concept","title":"洛必达法则","summary":"0/0 型极限",
				"content":"0/0 型极限可对分子分母分别求导","importance":0.8,"source_segment_ids":[%d]}]}`, segID)
		case strings.Contains(system, "主动回忆教练"):
			var cards []string
			for _, m := range cardIDPattern.FindAllStringSubmatch(user, -1) {
				cards = append(cards, fmt.Sprintf(
					`{"node_id":%s,"card_type":"clue","question":"洛必达适用于什么极限？","answer":"0/0 型"}`, m[1]))
			}
			return `{"cards":[` + strings.Join(cards, ",") + `]}`
		default:
			return `{}`
		}
	})

	report, err := nightly.Run(db, fake.client, time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC), 8, "agentic")
	if err != nil {
		t.Fatalf("Run 失败: %v", err)
	}
	if len(report.Errors) != 0 {
		t.Fatalf("不应有错误: %v", report.Errors)
	}
	if len(report.Consolidations) != 1 || report.Consolidations[0].Created != 1 {
		t.Fatalf("应整合 1 个节点，实际 %+v", report.Consolidations)
	}
	if report.Preparation == nil || report.Preparation.Total != 1 || report.Preparation.LLMCards != 1 {
		t.Fatalf("云端卡片报告错误: %+v", report.Preparation)
	}
	var processed int
	if err := db.QueryRow("SELECT processed FROM segment WHERE id=?", segID).Scan(&processed); err != nil {
		t.Fatal(err)
	}
	if processed != 1 {
		t.Fatal("整合成功后片段应标记已处理")
	}
	var cardSource string
	if err := db.QueryRow(
		"SELECT source FROM daily_card WHERE review_date='2026-12-01'").Scan(&cardSource); err != nil {
		t.Fatal(err)
	}
	if cardSource != "llm" {
		t.Fatalf("卡片来源应为 llm，实际 %s", cardSource)
	}
}

func TestRunLegacyWarnsAboutPendingDocuments(t *testing.T) {
	db := testDB(t)
	docID, _, err := document.StoreDocument(db, "sha-pending", "", "讲义", "2026-11-30",
		[]document.SectionInput{{Label: "p.1", Text: "文档内容"}}, "2026-11-30T10:00:00")
	if err != nil {
		t.Fatal(err)
	}
	insertSegment(t, db, "2026-11-30T09:00:00", "手动笔记")
	fake := newFakeLLM(t, func(system, user string) string {
		if strings.Contains(user, `"candidates"`) {
			return `{"decisions":[{"candidate_index":0,"action":"ignore"}]}`
		}
		return `{"summary":"摘要","topics":[],"candidates":[{"type":"fact","title":"要点","content":"内容","importance":0.5}]}`
	})

	report, err := nightly.Run(db, fake.client, time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC), 8, "legacy")
	if err != nil {
		t.Fatalf("Run 失败: %v", err)
	}
	found := false
	for _, msg := range report.Errors {
		if strings.Contains(msg, "legacy 模式不会处理") {
			found = true
		}
	}
	if !found {
		t.Fatalf("应提示 legacy 模式不处理待处理文档，实际 %v", report.Errors)
	}
	var status string
	if err := db.QueryRow("SELECT status FROM document WHERE id=?", docID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "pending" {
		t.Fatalf("legacy 模式不应改变文档状态，实际 %s", status)
	}
	if len(report.Consolidations) != 1 {
		t.Fatalf("应整合 1 天的手动片段，实际 %+v", report.Consolidations)
	}
}
