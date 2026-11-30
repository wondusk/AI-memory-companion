package legacy_test

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"amc/internal/config"
	"amc/internal/legacy"
	"amc/internal/llm"
	"amc/internal/store"
)

type mockClient struct {
	srv *httptest.Server
	llm *llm.Client
}

func newMock(t *testing.T, handler func(user string) string) *mockClient {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		user := ""
		if len(req.Messages) > 0 {
			user = req.Messages[0].Content
		}
		text := handler(user)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"content": []map[string]any{{"type": "text", "text": text}},
		})
	}))
	cfg := config.LLMConfig{
		APIKey: "test", BaseURL: srv.URL, Model: "test",
		MaxTokens: 4096, Timeout: 5 * time.Second,
	}
	return &mockClient{srv: srv, llm: llm.New(cfg)}
}

func (m *mockClient) Close() { m.srv.Close() }

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := store.Connect(filepath.Join(t.TempDir(), "legacy.db"))
	if err != nil {
		t.Fatalf("连接失败: %v", err)
	}
	return db
}

func TestConsolidateCreatesNode(t *testing.T) {
	db := testDB(t)
	defer db.Close()
	res, err := db.Exec(
		"INSERT INTO segment(ts_start, ts_end, text_masked, source) VALUES ('2026-11-30T10:00:00','2026-11-30T10:00:00','今天学了洛必达法则','manual')")
	if err != nil {
		t.Fatal(err)
	}
	segID, _ := res.LastInsertId()

	mock := newMock(t, func(user string) string {
		if strings.Contains(user, `"candidates"`) {
			return `{"decisions":[{"candidate_index":0,"action":"create","relation":"related","importance":0.8}]}`
		}
		return `{"summary":"学习洛必达法则","topics":["高数"],"candidates":[{"type":"concept","title":"洛必达法则","content":"0/0 型极限可对分子分母分别求导","importance":0.8}]}`
	})
	defer mock.Close()

	report, err := legacy.Consolidate(db, mock.llm, "2026-11-30", nil, time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("整合失败: %v", err)
	}
	if report.Created != 1 {
		t.Fatalf("应创建 1 个节点，实际 %+v", report)
	}
	var processed int
	if err := db.QueryRow("SELECT processed FROM segment WHERE id=?", segID).Scan(&processed); err != nil {
		t.Fatal(err)
	}
	if processed != 1 {
		t.Fatalf("片段应标记已处理")
	}
	var title string
	if err := db.QueryRow("SELECT title FROM node WHERE type='concept'").Scan(&title); err != nil {
		t.Fatal(err)
	}
	if title != "洛必达法则" {
		t.Fatalf("节点标题错误: %s", title)
	}
}

func TestConsolidateMergesExisting(t *testing.T) {
	db := testDB(t)
	defer db.Close()
	due := "2026-12-01"
	nodeID, err := insertNode(db, due)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(
		"INSERT INTO segment(ts_start, ts_end, text_masked, source) VALUES ('2026-11-30T11:00:00','2026-11-30T11:00:00','补充洛必达的适用条件','manual')"); err != nil {
		t.Fatal(err)
	}

	mock := newMock(t, func(user string) string {
		if strings.Contains(user, `"candidates"`) {
			return `{"decisions":[{"candidate_index":0,"action":"merge","target_node_id":` + itoa(nodeID) + `,"relation":"related","merged_content":"0/0 型且导数极限存在"}]}`
		}
		return `{"summary":"补充条件","topics":[],"candidates":[{"type":"concept","title":"洛必达法则","content":"导数极限存在","importance":0.7}]}`
	})
	defer mock.Close()

	report, err := legacy.Consolidate(db, mock.llm, "2026-11-30", nil, time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("整合失败: %v", err)
	}
	if report.Merged != 1 {
		t.Fatalf("应合并 1 个节点，实际 %+v", report)
	}
}

func insertNode(db *sql.DB, due string) (int64, error) {
	res, err := db.Exec(`
		INSERT INTO node(type, title, content, summary, importance, status,
			source_segment_ids, created_at, updated_at, step, interval_days, due_at)
		VALUES ('concept','洛必达法则','原始内容','摘要',0.5,'active','[]',
			'2026-11-01T00:00:00','2026-11-01T00:00:00',0,1,?)`, due)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}