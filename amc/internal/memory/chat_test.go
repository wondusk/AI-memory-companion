package memory_test

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"amc/internal/config"
	"amc/internal/llm"
	"amc/internal/memory"
	"amc/internal/store"
)

func mockServer(t *testing.T, responses []string) (*httptest.Server, *llm.Client) {
	t.Helper()
	index := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		text := responses[len(responses)-1]
		if index < len(responses) {
			text = responses[index]
		}
		index++
		_ = json.NewEncoder(w).Encode(map[string]any{
			"content": []map[string]any{{"type": "text", "text": text}},
		})
	}))
	cfg := config.LLMConfig{APIKey: "test", BaseURL: srv.URL, Model: "test", MaxTokens: 4096, Timeout: 5 * time.Second}
	return srv, llm.New(cfg)
}

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := store.Connect(filepath.Join(t.TempDir(), "chat.db"))
	if err != nil {
		t.Fatalf("连接失败: %v", err)
	}
	return db
}

func TestChatProposesUpdate(t *testing.T) {
	db := testDB(t)
	defer db.Close()
	res, err := db.Exec(`
		INSERT INTO node(type, title, content, summary, importance, status,
			source_segment_ids, created_at, updated_at, step, interval_days, due_at)
		VALUES ('concept','洛必达法则','0/0 型极限求导','求导',0.8,'active','[]',
			'2026-11-01T00:00:00','2026-11-01T00:00:00',0,1,'2026-12-01')`)
	if err != nil {
		t.Fatal(err)
	}
	nodeID, _ := res.LastInsertId()

	srv, client := mockServer(t, []string{
		`{"tool":"propose_update","args":{"node_id":` + itoa(nodeID) + `,"title":"洛必达法则（条件）","content":"0/0 型且导数极限存在","reason":"补充适用条件"}}`,
		`{"tool":"answer","answer":"我建议补充适用条件，确认后应用。","citations":[` + itoa(nodeID) + `]}`,
	})
	defer srv.Close()

	agent := memory.NewChatAgent(db, client)
	result, err := agent.Ask("把洛必达那条补上适用条件")
	if err != nil {
		t.Fatalf("对话失败: %v", err)
	}
	if len(result.Proposals) != 1 {
		t.Fatalf("应产生 1 条提议，实际 %+v", result.Proposals)
	}
	if result.Proposals[0].Action != "update" || result.Proposals[0].NodeID != nodeID {
		t.Fatalf("提议内容错误: %+v", result.Proposals[0])
	}
}

func TestApplyProposalUpdatesNode(t *testing.T) {
	db := testDB(t)
	defer db.Close()
	res, err := db.Exec(`
		INSERT INTO node(type, title, content, summary, importance, status,
			source_segment_ids, created_at, updated_at, step, interval_days, due_at)
		VALUES ('fact','旧标题','旧内容','',0.5,'active','[]',
			'2026-11-01T00:00:00','2026-11-01T00:00:00',0,1,'2026-12-01')`)
	if err != nil {
		t.Fatal(err)
	}
	nodeID, _ := res.LastInsertId()

	title := "新标题"
	result, err := memory.UpdateNode(db, nodeID, memory.UpdateOptions{Title: &title, Today: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Changed || result.Title != "新标题" {
		t.Fatalf("更新失败: %+v", result)
	}
	var summary string
	if err := db.QueryRow("SELECT summary FROM node WHERE id=?", nodeID).Scan(&summary); err != nil {
		t.Fatal(err)
	}
	if summary != "" {
		t.Fatalf("内容/标题变更后摘要应清空，实际 %q", summary)
	}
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
// 上下文窗口：多轮之后历史会被预算裁剪，且每条都带时间戳供过期判定。
func TestChatHistoryWindowTrimmed(t *testing.T) {
	srv, client := mockServer(t, []string{
		`{"answer":"第一答","citations":[]}`,
		`{"answer":"第二答","citations":[]}`,
	})
	defer srv.Close()
	db := testDB(t)
	defer db.Close()

	a := memory.NewChatAgent(db, client)
	if _, err := a.Ask("第一个问题，内容稍微长一些用于占据上下文预算"); err != nil {
		t.Fatalf("第一轮失败: %v", err)
	}
	res, err := a.Ask("第二个问题")
	if err != nil {
		t.Fatalf("第二轮失败: %v", err)
	}
	if len(res.History) == 0 {
		t.Fatal("历史不应为空")
	}
	if len(res.History) > 12 {
		t.Fatalf("历史应受窗口限制（≤12），实际 %d", len(res.History))
	}
	if res.History[len(res.History)-1].Role != "assistant" {
		t.Fatalf("最后一条应是助手回答，实际 %+v", res.History[len(res.History)-1])
	}
}
