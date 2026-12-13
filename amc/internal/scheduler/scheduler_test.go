package scheduler_test

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"amc/internal/graph"
	"amc/internal/scheduler"
	"amc/internal/store"
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := store.Connect(filepath.Join(t.TempDir(), "sched.db"))
	if err != nil {
		t.Fatalf("连接失败: %v", err)
	}
	return db
}

func TestTodayQueueUsesLocalFallback(t *testing.T) {
	db := testDB(t)
	defer db.Close()
	today := time.Now()
	due := today.Format("2006-01-02")
	id, err := graph.InsertNode(db, "concept", "矩阵的秩", "秩等于行阶梯形非零行数", 0.8, nil, &due,
		today.Format("2006-01-02T15:04:05"), "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	cards, err := scheduler.GetTodayQueue(db, nil, today, 8, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(cards) != 1 || cards[0].NodeID != id {
		t.Fatalf("今日队列错误: %+v", cards)
	}
	if cards[0].Source != "local" {
		t.Fatalf("无 LLM 时应使用本地模板，实际 %s", cards[0].Source)
	}
	if cards[0].Question == "" || cards[0].Answer == "" {
		t.Fatalf("卡片为空")
	}
}

func TestPrepareDailyCardsAndCache(t *testing.T) {
	db := testDB(t)
	defer db.Close()
	tomorrow := time.Now().AddDate(0, 0, 1)
	due := tomorrow.Format("2006-01-02")
	_, err := graph.InsertNode(db, "event", "线性代数课", "讲了矩阵的秩", 0.7, nil, &due,
		time.Now().Format("2006-01-02T15:04:05"), "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	report, err := scheduler.PrepareDailyCards(db, nil, tomorrow, 8)
	if err != nil {
		t.Fatal(err)
	}
	if report.Total != 1 || report.LocalCards != 1 {
		t.Fatalf("预生成结果错误: %+v", report)
	}
	cards, err := scheduler.GetTodayQueue(db, nil, tomorrow, 8, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(cards) != 1 || cards[0].Source != "cache" {
		t.Fatalf("应命中缓存，实际 %+v", cards)
	}
}

func TestSubmitFeedbackAdvancesStep(t *testing.T) {
	db := testDB(t)
	defer db.Close()
	today := time.Now()
	due := today.Format("2006-01-02")
	id, err := graph.InsertNode(db, "fact", "Vosk 模型", "中文小模型", 0.8, nil, &due,
		today.Format("2006-01-02T15:04:05"), "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	result, err := scheduler.SubmitFeedback(db, id, "clue", "remembered", today)
	if err != nil {
		t.Fatal(err)
	}
	if result.StepBefore != 0 || result.StepAfter != 1 || result.IntervalDays != 3 {
		t.Fatalf("反馈结果错误: %+v", result)
	}
	var logs int
	if err := db.QueryRow("SELECT COUNT(*) FROM review_log WHERE node_id=?", id).Scan(&logs); err != nil {
		t.Fatal(err)
	}
	if logs != 1 {
		t.Fatalf("应写入 1 条 review_log")
	}
}

func TestSetImportanceRemovesFromReview(t *testing.T) {
	db := testDB(t)
	defer db.Close()
	today := time.Now()
	due := today.Format("2006-01-02")
	id, err := graph.InsertNode(db, "concept", "低价值", "琐事", 0.8, nil, &due,
		today.Format("2006-01-02T15:04:05"), "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	result, err := scheduler.SetNodeImportance(db, id, 0.2, today)
	if err != nil {
		t.Fatal(err)
	}
	if result.Reviewable {
		t.Fatalf("低重要度应移出复习")
	}
	var dueAt sql.NullString
	if err := db.QueryRow("SELECT due_at FROM node WHERE id=?", id).Scan(&dueAt); err != nil {
		t.Fatal(err)
	}
	if dueAt.Valid {
		t.Fatalf("due_at 应为 NULL")
	}
}

func TestDeleteNodePrunesUnusedPlaceholder(t *testing.T) {
	db := testDB(t)
	defer db.Close()
	today := time.Now()
	// 唯一引用 [人物1] 的节点被删除后，其真实值映射应被清理。
	if _, err := db.Exec(
		"INSERT INTO placeholder_map(placeholder, real_value, kind) VALUES ('[人物1]', '张三', 'person')"); err != nil {
		t.Fatal(err)
	}
	id, err := graph.InsertNode(db, "person", "[人物1]", "电话 [手机1]", 0.8, nil, nil,
		today.Format("2006-01-02T15:04:05"), "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(
		"INSERT INTO placeholder_map(placeholder, real_value, kind) VALUES ('[手机1]', '13812345678', 'phone')"); err != nil {
		t.Fatal(err)
	}
	if ok, err := scheduler.DeleteNode(db, id); err != nil || !ok {
		t.Fatalf("删除失败: %v %v", ok, err)
	}
	var left int
	if err := db.QueryRow("SELECT COUNT(*) FROM placeholder_map WHERE placeholder IN ('[人物1]','[手机1]')").Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Fatalf("无引用的 placeholder_map 应被清理，剩余 %d", left)
	}
}

func TestDeleteNodeKeepsReferencedPlaceholder(t *testing.T) {
	db := testDB(t)
	defer db.Close()
	today := time.Now()
	if _, err := db.Exec(
		"INSERT INTO placeholder_map(placeholder, real_value, kind) VALUES ('[人物1]', '张三', 'person')"); err != nil {
		t.Fatal(err)
	}
	// 另一个仍存在的片段继续引用 [人物1]，删除节点不应清掉映射。
	if _, err := db.Exec(
		"INSERT INTO segment(ts_start, ts_end, text_masked, source) VALUES (?, ?, '[人物1] 的备忘', 'manual')",
		today.Format("2006-01-02T15:04:05"), today.Format("2006-01-02T15:04:05")); err != nil {
		t.Fatal(err)
	}
	id, err := graph.InsertNode(db, "person", "[人物1]", "节点内容", 0.8, nil, nil,
		today.Format("2006-01-02T15:04:05"), "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := scheduler.DeleteNode(db, id); err != nil || !ok {
		t.Fatalf("删除失败: %v %v", ok, err)
	}
	var left int
	if err := db.QueryRow("SELECT COUNT(*) FROM placeholder_map WHERE placeholder='[人物1]'").Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 1 {
		t.Fatalf("仍被其它片段引用的映射必须保留，实际 %d", left)
	}
}

func TestDeleteNodeCascades(t *testing.T) {
	db := testDB(t)
	defer db.Close()
	today := time.Now()
	due := today.Format("2006-01-02")
	id, err := graph.InsertNode(db, "fact", "待删除", "内容", 0.8, nil, &due,
		today.Format("2006-01-02T15:04:05"), "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := scheduler.SubmitFeedback(db, id, "clue", "remembered", today); err != nil {
		t.Fatal(err)
	}
	ok, err := scheduler.DeleteNode(db, id)
	if err != nil || !ok {
		t.Fatalf("删除失败: %v %v", ok, err)
	}
	var nodes, logs int
	_ = db.QueryRow("SELECT COUNT(*) FROM node WHERE id=?", id).Scan(&nodes)
	_ = db.QueryRow("SELECT COUNT(*) FROM review_log WHERE node_id=?", id).Scan(&logs)
	if nodes != 0 || logs != 0 {
		t.Fatalf("级联删除失败: nodes=%d logs=%d", nodes, logs)
	}
}