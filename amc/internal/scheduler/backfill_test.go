package scheduler_test

// 桌宠补卡（N-17）的两条回归：
//  1. 云端出题失败必须留下日志，而不是 `generated, _ = …` 静默吞掉；
//  2. 补卡写回 daily_card 必须是一个事务——旧实现逐条 DELETE + INSERT 且两个错误
//     都丢弃，中途失败会留下「删了没插」的空档，那张卡此后再也命不中缓存。

import (
	"database/sql"
	"testing"
	"time"

	"amc/internal/config"
	"amc/internal/graph"
	"amc/internal/llm"
	"amc/internal/scheduler"
)

// failingClient 返回一个必然失败的云端客户端：指向本机关闭的端口，且不重试。
func failingClient() *llm.Client {
	c := llm.New(config.LLMConfig{
		APIKey:  "test",
		BaseURL: "http://127.0.0.1:1",
		Model:   "test",
		Style:   "anthropic",
		Timeout: 2 * time.Second,
	})
	c.Retries = 0
	return c
}

func insertDueNode(t *testing.T, db *sql.DB, title, content, due string) int64 {
	t.Helper()
	id, err := graph.InsertNode(db, "concept", title, content, 0.8, nil, &due,
		time.Now().Format("2006-01-02T15:04:05"), "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// TestBackfillRollsBackOnWriteFailure 写回中途失败时必须整体回滚。
func TestBackfillRollsBackOnWriteFailure(t *testing.T) {
	db := testDB(t)
	defer db.Close()
	today := time.Now()
	dateStr := today.Format("2006-01-02")

	a := insertDueNode(t, db, "矩阵的秩", "秩等于行阶梯形非零行数", dateStr)
	b := insertDueNode(t, db, "特征值", "Av=λv", dateStr)

	// 预置两张「陈旧」缓存卡（content_hash 与当前节点不匹配，因此不会命中缓存，
	// 会走补卡分支并先 DELETE 再 INSERT）。
	for _, n := range []struct {
		id    int64
		title string
	}{{a, "旧卡A"}, {b, "旧卡B"}} {
		if _, err := db.Exec(`INSERT INTO daily_card(review_date, node_id, card_type, question, answer,
			step, content_hash, source, created_at) VALUES (?, ?, 'clue', ?, '旧答案', 0, 'stale-hash', 'local', ?)`,
			dateStr, n.id, n.title, time.Now().Format(time.RFC3339)); err != nil {
			t.Fatal(err)
		}
	}
	// 让 node b 的 INSERT 必然失败：事务必须整体回滚，a 的旧卡也不能被删掉。
	if _, err := db.Exec(`CREATE TRIGGER boom BEFORE INSERT ON daily_card WHEN NEW.node_id = ` +
		itoa64(b) + ` BEGIN SELECT RAISE(ABORT, 'boom'); END;`); err != nil {
		t.Fatal(err)
	}

	// useCache=false：两张卡都算 missing，必然进入补卡写回。
	cards, err := scheduler.GetTodayQueue(db, failingClient(), today, 8, false)
	if err != nil {
		t.Fatalf("补卡写回失败不应让队列请求失败：%v", err)
	}
	if len(cards) != 2 {
		t.Fatalf("应仍返回 2 张卡（从内存），实际 %d", len(cards))
	}
	for _, c := range cards {
		if c.Source != "local" {
			t.Errorf("云端失败时应回落到本地模板，实际 %s", c.Source)
		}
	}

	// 两张旧卡都必须原样还在：任何一张消失都说明事务没有回滚。
	for _, want := range []struct {
		id    int64
		title string
	}{{a, "旧卡A"}, {b, "旧卡B"}} {
		var q string
		err := db.QueryRow(`SELECT question FROM daily_card WHERE review_date=? AND node_id=?`,
			dateStr, want.id).Scan(&q)
		if err != nil {
			t.Errorf("节点 %d 的旧卡应仍在（事务应回滚）：%v", want.id, err)
			continue
		}
		if q != want.title {
			t.Errorf("节点 %d 的旧卡应保持 %q，实际 %q", want.id, want.title, q)
		}
	}
}

// TestBackfillWritesCacheOnLLMFailure 云端失败时仍然要写回本地卡片，
// 否则每次进桌宠都会重新请求一遍云端。
func TestBackfillWritesCacheOnLLMFailure(t *testing.T) {
	db := testDB(t)
	defer db.Close()
	today := time.Now()
	dateStr := today.Format("2006-01-02")
	id := insertDueNode(t, db, "矩阵的秩", "秩等于行阶梯形非零行数", dateStr)

	cards, err := scheduler.GetTodayQueue(db, failingClient(), today, 8, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(cards) != 1 || cards[0].Source != "local" {
		t.Fatalf("应返回 1 张本地卡，实际 %+v", cards)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM daily_card WHERE review_date=? AND node_id=?`,
		dateStr, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("云端失败后仍应写入 1 条本地缓存卡，实际 %d", n)
	}
	// 再取一次应当命中缓存，不再补卡。
	cards, err = scheduler.GetTodayQueue(db, failingClient(), today, 8, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(cards) != 1 || cards[0].Source != "cache" {
		t.Fatalf("第二次应命中缓存，实际 %+v", cards)
	}
}

func itoa64(v int64) string {
	if v == 0 {
		return "0"
	}
	var b []byte
	for v > 0 {
		b = append([]byte{byte('0' + v%10)}, b...)
		v /= 10
	}
	return string(b)
}
