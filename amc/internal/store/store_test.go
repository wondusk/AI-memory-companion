package store_test

import (
	"database/sql"
	"path/filepath"
	"testing"

	"amc/internal/store"
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := store.Connect(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("连接失败: %v", err)
	}
	return db
}

func TestSchemaVersion(t *testing.T) {
	db := testDB(t)
	defer db.Close()
	var version string
	if err := db.QueryRow("SELECT value FROM schema_meta WHERE key='version'").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != "9" {
		t.Fatalf("schema 版本应为 9，实际 %s", version)
	}
}

func TestIdempotentInit(t *testing.T) {
	db := testDB(t)
	defer db.Close()
	if err := store.InitDB(db); err != nil {
		t.Fatalf("重复初始化失败: %v", err)
	}
	for _, table := range []string{"segment", "node", "edge", "daily_card", "document", "placeholder_map", "llm_usage", "source_feed", "source_item", "hot_platform", "hot_item"} {
		var name string
		err := db.QueryRow("SELECT name FROM sqlite_master WHERE type='table' AND name=?", table).Scan(&name)
		if err != nil {
			t.Fatalf("缺少表 %s: %v", table, err)
		}
	}
}

func TestForeignKeysEnabled(t *testing.T) {
	db := testDB(t)
	defer db.Close()
	var enabled int
	if err := db.QueryRow("PRAGMA foreign_keys").Scan(&enabled); err != nil {
		t.Fatal(err)
	}
	if enabled != 1 {
		t.Fatalf("外键未开启")
	}
}

func TestSourceItemCascade(t *testing.T) {
	db := testDB(t)
	defer db.Close()
	res, err := db.Exec(`INSERT INTO source_feed(kind,name,url,created_at)
		VALUES ('rss','示例','https://example.com/feed','2026-12-01T00:00:00')`)
	if err != nil {
		t.Fatalf("插入订阅源失败: %v", err)
	}
	feedID, _ := res.LastInsertId()
	if _, err := db.Exec(`INSERT INTO source_item(feed_id, external_id, published_at, fetched_at)
		VALUES (?, 'g1', '2026-12-01T00:00:00', '2026-12-01T00:00:00')`, feedID); err != nil {
		t.Fatalf("插入条目失败: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO source_item(feed_id, external_id, published_at, fetched_at)
		VALUES (?, 'g1', '2026-12-01T00:00:00', '2026-12-01T00:00:00')`, feedID); err == nil {
		t.Fatal("同一订阅源重复 external_id 应当被唯一约束拒绝")
	}
	if _, err := db.Exec("DELETE FROM source_feed WHERE id=?", feedID); err != nil {
		t.Fatalf("删除订阅源失败: %v", err)
	}
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM source_item WHERE feed_id=?", feedID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("删除订阅源应级联删除条目，剩余 %d 条", count)
	}
}

func TestSegmentSourceItemColumn(t *testing.T) {
	db := testDB(t)
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO segment(ts_start, ts_end, text_masked, source, source_item_id)
		VALUES ('2026-12-01T00:00:00','2026-12-01T00:00:00','内容','feed', 12)`); err != nil {
		t.Fatalf("segment.source_item_id 应可用: %v", err)
	}
}
