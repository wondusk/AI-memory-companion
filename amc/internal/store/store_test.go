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
	if version != "3" {
		t.Fatalf("schema 版本应为 3，实际 %s", version)
	}
}

func TestIdempotentInit(t *testing.T) {
	db := testDB(t)
	defer db.Close()
	if err := store.InitDB(db); err != nil {
		t.Fatalf("重复初始化失败: %v", err)
	}
	for _, table := range []string{"segment", "node", "edge", "daily_card", "document", "placeholder_map"} {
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
