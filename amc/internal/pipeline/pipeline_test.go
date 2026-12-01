package pipeline_test

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"amc/internal/config"
	"amc/internal/document"
	"amc/internal/llm"
	"amc/internal/pipeline"
	"amc/internal/store"
)

type fakeLLM struct {
	srv    *httptest.Server
	client *llm.Client
	mu     sync.Mutex
	calls  int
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
		f.mu.Lock()
		f.calls++
		f.mu.Unlock()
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

func (f *fakeLLM) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := store.Connect(filepath.Join(t.TempDir(), "pipeline.db"))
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

func TestDaySegmentsFiltersProcessedAndDocuments(t *testing.T) {
	db := testDB(t)
	want := insertSegment(t, db, "2026-11-30T09:00:00", "手动笔记")
	processed := insertSegment(t, db, "2026-11-30T09:30:00", "已处理")
	if _, err := db.Exec("UPDATE segment SET processed=1 WHERE id=?", processed); err != nil {
		t.Fatal(err)
	}
	if _, _, err := document.StoreDocument(db, "sha-1", "", "讲义", "2026-11-30",
		[]document.SectionInput{{Label: "p.1", Text: "文档内容"}}, "2026-11-30T10:00:00"); err != nil {
		t.Fatalf("写入文档失败: %v", err)
	}
	other := insertSegment(t, db, "2026-11-30T11:00:00", "同一天另一条")
	insertSegment(t, db, "2026-12-01T09:00:00", "第二天")

	payloads, ids, err := pipeline.DaySegments(db, "2026-11-30")
	if err != nil {
		t.Fatalf("DaySegments 失败: %v", err)
	}
	if !reflect.DeepEqual(ids, []int64{want, other}) {
		t.Fatalf("应只返回当天未处理的手动片段，实际 %v", ids)
	}
	if len(payloads) != 2 || payloads[0].Text != "手动笔记" {
		t.Fatalf("片段内容错误: %+v", payloads)
	}
}

func TestConsolidateDayCreatesNode(t *testing.T) {
	db := testDB(t)
	segID := insertSegment(t, db, "2026-11-30T09:00:00", "今天学了洛必达法则")
	fake := newFakeLLM(t, func(system, user string) string {
		switch {
		case strings.Contains(system, "记忆库管理"):
			return fmt.Sprintf(`{"decisions":[{"part_index":0,"action":"create","importance":0.8}]}`)
		case strings.Contains(system, "每日记忆压缩"):
			return fmt.Sprintf(`{"summary":"学习了洛必达","topics":["高数"],
				"parts":[{"type":"concept","title":"洛必达法则","summary":"0/0 型极限",
				"content":"0/0 型极限可对分子分母分别求导","importance":0.8,"source_segment_ids":[%d]}]}`, segID)
		default:
			return `{}`
		}
	})
	report, err := pipeline.ConsolidateDay(db, fake.client, "2026-11-30", 1)
	if err != nil {
		t.Fatalf("ConsolidateDay 失败: %v", err)
	}
	if report.Created != 1 || report.SegmentsProcessed != 1 || report.Parts != 1 {
		t.Fatalf("整合报告错误: %+v", report)
	}
	var processed int
	if err := db.QueryRow("SELECT processed FROM segment WHERE id=?", segID).Scan(&processed); err != nil {
		t.Fatal(err)
	}
	if processed != 1 {
		t.Fatal("成功整合后片段应标记已处理")
	}
	var title, nodeType, due string
	if err := db.QueryRow(
		"SELECT title, type, due_at FROM node WHERE type!='day'").Scan(&title, &nodeType, &due); err != nil {
		t.Fatalf("查询节点失败: %v", err)
	}
	if title != "洛必达法则" || nodeType != "concept" || due != "2026-12-01" {
		t.Fatalf("节点字段错误: title=%s type=%s due=%s", title, nodeType, due)
	}
	var edges int
	if err := db.QueryRow(`
		SELECT COUNT(*) FROM edge e
		JOIN node d ON d.id=e.dst AND d.type='day' AND d.title='2026-11-30'
		JOIN node n ON n.id=e.src AND n.title='洛必达法则'`).Scan(&edges); err != nil {
		t.Fatal(err)
	}
	if edges != 1 {
		t.Fatalf("记忆节点应有 1 条 part_of 边连到当天，实际 %d", edges)
	}
}

func TestConsolidateDayWithoutSegmentsSkipsLLM(t *testing.T) {
	db := testDB(t)
	fake := newFakeLLM(t, func(system, user string) string { return `{}` })
	report, err := pipeline.ConsolidateDay(db, fake.client, "2026-11-30", 1)
	if err != nil {
		t.Fatalf("ConsolidateDay 失败: %v", err)
	}
	if fake.callCount() != 0 {
		t.Fatalf("没有片段时不应调用 LLM，实际 %d 次", fake.callCount())
	}
	if report.Date != "2026-11-30" || report.Mode != "agentic" || report.Created != 0 {
		t.Fatalf("空报告错误: %+v", report)
	}
}

func TestProcessDocumentSkipsAlreadyProcessed(t *testing.T) {
	db := testDB(t)
	docID, _, err := document.StoreDocument(db, "sha-2", "", "讲义", "2026-11-30",
		[]document.SectionInput{{Label: "p.1", Text: "文档内容"}}, "2026-11-30T10:00:00")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE document SET status='processed' WHERE id=?", docID); err != nil {
		t.Fatal(err)
	}
	fake := newFakeLLM(t, func(system, user string) string { return `{}` })
	report, err := pipeline.ProcessDocument(db, fake.client, docID, false, 1)
	if err != nil {
		t.Fatalf("ProcessDocument 失败: %v", err)
	}
	if fake.callCount() != 0 {
		t.Fatalf("已处理文档不应再次调用 LLM，实际 %d 次", fake.callCount())
	}
	if report.DocumentID == nil || *report.DocumentID != docID {
		t.Fatalf("报告应带文档 ID，实际 %+v", report.DocumentID)
	}
	if len(report.Warnings) == 0 || !strings.Contains(report.Warnings[0], "已经处理过") {
		t.Fatalf("应提示文档已处理，实际 %v", report.Warnings)
	}
}

func TestProcessDocumentCreatesNodes(t *testing.T) {
	db := testDB(t)
	docID, _, err := document.StoreDocument(db, "sha-3", "", "讲义", "2026-11-30",
		[]document.SectionInput{{Label: "p.1", Text: "矩阵的秩"}}, "2026-11-30T10:00:00")
	if err != nil {
		t.Fatal(err)
	}
	var segID int64
	if err := db.QueryRow(
		"SELECT id FROM segment WHERE document_id=? ORDER BY id LIMIT 1", docID).Scan(&segID); err != nil {
		t.Fatal(err)
	}
	fake := newFakeLLM(t, func(system, user string) string {
		switch {
		case strings.Contains(system, "记忆库管理"):
			return `{"decisions":[{"part_index":0,"action":"create","importance":0.7}]}`
		case strings.Contains(system, "文档阅读"):
			return fmt.Sprintf(`{"title":"线性代数讲义","overview":"讲矩阵的秩",
				"topics":["线代"],"parts":[{"type":"concept","title":"矩阵的秩",
				"summary":"秩的定义","content":"秩是极大线性无关组的向量个数",
				"importance":0.7,"source_segment_ids":[%d]}]}`, segID)
		default:
			return `{}`
		}
	})
	report, err := pipeline.ProcessDocument(db, fake.client, docID, false, 1)
	if err != nil {
		t.Fatalf("ProcessDocument 失败: %v", err)
	}
	if report.Created != 1 || report.DocumentID == nil || report.OverviewNodeID == nil {
		t.Fatalf("文档报告错误: %+v", report)
	}
	var status, overview string
	var partCount int
	if err := db.QueryRow(
		"SELECT status, overview, part_count FROM document WHERE id=?", docID).
		Scan(&status, &overview, &partCount); err != nil {
		t.Fatal(err)
	}
	if status != "processed" || overview != "讲矩阵的秩" || partCount != 1 {
		t.Fatalf("文档状态错误: status=%s overview=%s parts=%d", status, overview, partCount)
	}
	var nodeID int64
	if err := db.QueryRow(
		"SELECT id FROM node WHERE document_id=? AND type='concept'", docID).Scan(&nodeID); err != nil {
		t.Fatalf("应创建带 document_id 的 concept 节点: %v", err)
	}
	var processed int
	if err := db.QueryRow("SELECT processed FROM segment WHERE id=?", segID).Scan(&processed); err != nil {
		t.Fatal(err)
	}
	if processed != 1 {
		t.Fatal("文档片段应标记已处理")
	}
}

func TestBackfillSummariesOnlyFillsMissing(t *testing.T) {
	db := testDB(t)
	emptyID := insertNode(t, db, "", "空摘要节点的内容")
	keptID := insertNode(t, db, "已有摘要", "已有摘要节点的内容")
	fake := newFakeLLM(t, func(system, user string) string {
		return fmt.Sprintf(`{"summaries":[{"node_id":%d,"summary":"回填摘要"},{"node_id":999,"summary":"不存在"}]}`, emptyID)
	})
	result, err := pipeline.BackfillSummaries(db, fake.client, 0, false, pipeline.SummaryBatchSize)
	if err != nil {
		t.Fatalf("BackfillSummaries 失败: %v", err)
	}
	if result.Selected != 1 || result.Updated != 1 || len(result.Errors) != 0 {
		t.Fatalf("回填结果错误: %+v", result)
	}
	var emptySummary, keptSummary string
	if err := db.QueryRow("SELECT summary FROM node WHERE id=?", emptyID).Scan(&emptySummary); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT summary FROM node WHERE id=?", keptID).Scan(&keptSummary); err != nil {
		t.Fatal(err)
	}
	if emptySummary != "回填摘要" || keptSummary != "已有摘要" {
		t.Fatalf("摘要回填错误: empty=%q kept=%q", emptySummary, keptSummary)
	}
}

func insertNode(t *testing.T, db *sql.DB, summary, content string) int64 {
	t.Helper()
	res, err := db.Exec(`
		INSERT INTO node(type, title, content, summary, importance, status,
			source_segment_ids, created_at, updated_at)
		VALUES ('concept','洛必达法则',?,?,0.6,'active','[]',
			'2026-11-01T00:00:00','2026-11-01T00:00:00')`, content, summary)
	if err != nil {
		t.Fatalf("插入节点失败: %v", err)
	}
	id, _ := res.LastInsertId()
	return id
}
