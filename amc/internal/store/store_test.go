package store_test

import (
	"database/sql"
	"path/filepath"
	"testing"

	"amc/internal/phmap"
	"amc/internal/store"

	_ "modernc.org/sqlite"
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
	if version != "11" {
		t.Fatalf("schema 版本应为 11，实际 %s", version)
	}
}

func TestIdempotentInit(t *testing.T) {
	db := testDB(t)
	defer db.Close()
	if err := store.InitDB(db); err != nil {
		t.Fatalf("重复初始化失败: %v", err)
	}
	for _, table := range []string{"segment", "node", "edge", "daily_card", "document", "placeholder_map", "llm_usage", "source_feed", "source_item", "hot_platform", "hot_item", "node_signal"} {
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

// TestInitDBRepairsStrangerBaseline 复现「库被其他实现（如 Python schema v3）打过
// 版本号、但缺少 Go 需要的列」的场景：InitDB 必须无视 version、幂等补齐所有列/表，
// 否则按 version 数字跳过 v2→v3 会漏建 document.archived，导致文档功能报 no such column。
func TestInitDBRepairsStrangerBaseline(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Python v3 风格的旧库：document 无 archived、node 无 embedding_model，version=3。
	for _, s := range []string{
		`CREATE TABLE schema_meta(key TEXT PRIMARY KEY, value TEXT)`,
		`CREATE TABLE node(id INTEGER PRIMARY KEY, type TEXT, status TEXT, due_at TEXT)`,
		`CREATE TABLE segment(id INTEGER PRIMARY KEY, ts_start TEXT, processed INTEGER, document_id INTEGER, chat_meta TEXT)`,
		`CREATE TABLE document(id INTEGER PRIMARY KEY, status TEXT, attempts INTEGER NOT NULL DEFAULT 0)`,
		`INSERT INTO schema_meta(key, value) VALUES('version','3')`,
	} {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("准备旧库失败: %v", err)
		}
	}

	if err := store.InitDB(db); err != nil {
		t.Fatalf("InitDB 应能修复外来基线: %v", err)
	}

	hasColumn := func(table, col string) bool {
		rows, err := db.Query("PRAGMA table_info(" + table + ")")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var cid, notnull, pk int
			var name, ctype string
			var dflt sql.NullString
			if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
				t.Fatal(err)
			}
			if name == col {
				return true
			}
		}
		return false
	}
	for _, c := range []struct{ table, col string }{
		{"document", "archived"},
		{"node", "embedding_model"},
		{"node", "summary"},
		{"segment", "source_item_id"},
		{"segment", "chat_meta"},
	} {
		if !hasColumn(c.table, c.col) {
			t.Fatalf("表 %s 缺少列 %s（迁移被 version 跳过）", c.table, c.col)
		}
	}

	var v string
	if err := db.QueryRow("SELECT value FROM schema_meta WHERE key='version'").Scan(&v); err != nil {
		t.Fatal(err)
	}
	if v != "11" {
		t.Fatalf("version 应为 11，实际 %s", v)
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

// TestConnectMigratesPlaintextPlaceholders 回归：任何入口打开库都会把 placeholder_map
// 里的明文真实值改写成 DPAPI 密文（InitDB 里的 phmap.Migrate）。这条接线如果被摘掉，
// 老用户库里的真实姓名/手机号会一直以明文存放。
func TestConnectMigratesPlaintextPlaceholders(t *testing.T) {
	path := filepath.Join(t.TempDir(), "migrate.db")
	db, err := store.Connect(path)
	if err != nil {
		t.Fatalf("连接失败: %v", err)
	}
	if _, err := db.Exec(
		"INSERT INTO placeholder_map(placeholder, real_value, kind) VALUES ('[人物1]', '张三', 'person')"); err != nil {
		t.Fatalf("写入明文行失败: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db2, err := store.Connect(path)
	if err != nil {
		t.Fatalf("重新连接失败: %v", err)
	}
	defer db2.Close()
	var stored string
	if err := db2.QueryRow("SELECT real_value FROM placeholder_map WHERE placeholder='[人物1]'").Scan(&stored); err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	if !phmap.Sealed(stored) {
		t.Fatalf("重新打开库后应已改写成密文，实际 %q", stored)
	}
	m, _, err := phmap.Load(db2)
	if err != nil {
		t.Fatalf("解密失败: %v", err)
	}
	if m["[人物1]"] != "张三" {
		t.Fatalf("改写后应仍能读回真实值：%+v", m)
	}
}
