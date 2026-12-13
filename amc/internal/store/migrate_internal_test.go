package store

// 内部测试：addColumn / addColumnIfMissing 的并发容忍。
// 用 package store 而不是 store_test，是因为要直接打 addColumn——
// 真实的 TOCTOU（PRAGMA 与 ALTER 之间被别的进程插队）无法在测试里稳定复现，
// 但「ALTER 撞上已存在的列」这半边是可以确定性地构造出来的。

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func internalDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := Connect(filepath.Join(t.TempDir(), "internal.db"))
	if err != nil {
		t.Fatalf("连接失败: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(`CREATE TABLE t (a TEXT NOT NULL DEFAULT '')`); err != nil {
		t.Fatal(err)
	}
	return db
}

func columnNames(t *testing.T, db *sql.DB, table string) []string {
	t.Helper()
	rows, err := db.Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return names
}

// TestAddColumnToleratesDuplicate 两个进程同时迁移时，后到的那次 ALTER 会撞上
// "duplicate column name"。这必须被当成成功，否则启动直接失败。
func TestAddColumnToleratesDuplicate(t *testing.T) {
	db := internalDB(t)
	if err := addColumn(db, "t", "b", "TEXT NOT NULL DEFAULT ''"); err != nil {
		t.Fatalf("首次加列失败: %v", err)
	}
	if err := addColumn(db, "t", "b", "TEXT NOT NULL DEFAULT ''"); err != nil {
		t.Fatalf("重复加列应被容忍，却返回: %v", err)
	}
	names := columnNames(t, db, "t")
	if len(names) != 2 || names[0] != "a" || names[1] != "b" {
		t.Fatalf("列应为 [a b]，实际 %v", names)
	}
}

// TestAddColumnDoesNotSwallowRealErrors 只有「列已存在」能容忍，
// 表不存在之类的真错误必须照常上抛——否则迁移会静默半途而废。
func TestAddColumnDoesNotSwallowRealErrors(t *testing.T) {
	db := internalDB(t)
	if err := addColumn(db, "no_such_table", "b", "TEXT"); err == nil {
		t.Fatal("对不存在的表加列应当报错，却被吞掉了")
	}
}

// TestAddColumnIfMissingIsIdempotent 正常路径：已存在就跳过，不存在就加。
func TestAddColumnIfMissingIsIdempotent(t *testing.T) {
	db := internalDB(t)
	for i := 0; i < 3; i++ {
		if err := addColumnIfMissing(db, "t", "b", "TEXT NOT NULL DEFAULT ''"); err != nil {
			t.Fatalf("第 %d 次调用失败: %v", i+1, err)
		}
	}
	names := columnNames(t, db, "t")
	if len(names) != 2 {
		t.Fatalf("列应恰好 2 个，实际 %v", names)
	}
}

// TestColumnExists 表不存在时 PRAGMA table_info 返回空结果（不是错误），
// 此时应判定为「不存在」并继续走 ALTER——由上面的真错误用例兜住后续。
func TestColumnExists(t *testing.T) {
	db := internalDB(t)
	got, err := columnExists(db, "t", "a")
	if err != nil || !got {
		t.Fatalf("columnExists(t,a) = %v, %v；期望 true, nil", got, err)
	}
	got, err = columnExists(db, "t", "zzz")
	if err != nil || got {
		t.Fatalf("columnExists(t,zzz) = %v, %v；期望 false, nil", got, err)
	}
}
