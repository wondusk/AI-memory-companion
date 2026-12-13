package usage

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func budgetDB(t *testing.T) *sql.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "usage.db")
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`CREATE TABLE llm_usage (
	    id            INTEGER PRIMARY KEY AUTOINCREMENT,
	    date          TEXT NOT NULL,
	    task          TEXT NOT NULL,
	    model         TEXT NOT NULL DEFAULT '',
	    input_tokens  INTEGER NOT NULL DEFAULT 0,
	    output_tokens INTEGER NOT NULL DEFAULT 0,
	    calls         INTEGER NOT NULL DEFAULT 0,
	    created_at    TEXT NOT NULL
	)`); err != nil {
		t.Fatal(err)
	}
	return db
}

func record(t *testing.T, db *sql.DB, date string, in, out int) {
	t.Helper()
	if err := Record(db, Event{Date: date, Task: "test", Model: "m", Input: in, Output: out, Calls: 1}); err != nil {
		t.Fatal(err)
	}
}

func TestBudgetBlocksWhenExceeded(t *testing.T) {
	db := budgetDB(t)
	today := "2026-12-13"
	record(t, db, today, 900, 100) // 1000
	b := &Budget{DB: db, Limit: 1000, Now: func() time.Time { return time.Date(2026, 12, 13, 12, 0, 0, 0, time.Local) }}
	if err := b.Check(); err == nil {
		t.Fatal("达到上限时必须拒绝")
	} else if !errors.Is(err, ErrDailyLimitExceeded) {
		t.Fatalf("错误应包装 ErrDailyLimitExceeded，实际 %v", err)
	}
}

func TestBudgetAllowsUnderLimit(t *testing.T) {
	db := budgetDB(t)
	record(t, db, "2026-12-13", 400, 100)
	b := &Budget{DB: db, Limit: 1000, Now: func() time.Time { return time.Date(2026, 12, 13, 12, 0, 0, 0, time.Local) }}
	if err := b.Check(); err != nil {
		t.Fatalf("未达上限不应拒绝: %v", err)
	}
}

func TestBudgetOnlyCountsToday(t *testing.T) {
	db := budgetDB(t)
	record(t, db, "2026-12-12", 5000, 5000) // 昨天的大额用量
	b := &Budget{DB: db, Limit: 1000, Now: func() time.Time { return time.Date(2026, 12, 13, 12, 0, 0, 0, time.Local) }}
	if err := b.Check(); err != nil {
		t.Fatalf("昨天的用量不应计入今天: %v", err)
	}
}

func TestBudgetDisabledWhenZeroOrNil(t *testing.T) {
	db := budgetDB(t)
	record(t, db, "2026-12-13", 10_000, 10_000)
	now := func() time.Time { return time.Date(2026, 12, 13, 12, 0, 0, 0, time.Local) }
	if err := (&Budget{DB: db, Limit: 0, Now: now}).Check(); err != nil {
		t.Fatalf("Limit=0 表示关闭上限: %v", err)
	}
	if err := (&Budget{DB: nil, Limit: 100, Now: now}).Check(); err != nil {
		t.Fatalf("无数据库时不应拦截: %v", err)
	}
	var nilBudget *Budget
	if err := nilBudget.Check(); err != nil {
		t.Fatalf("nil 预算不应拦截: %v", err)
	}
}

func TestLimitFromEnv(t *testing.T) {
	t.Setenv("AMC_DAILY_TOKEN_LIMIT", "")
	if got := LimitFromEnv(); got != DefaultDailyTokenLimit {
		t.Fatalf("空环境变量应取默认值，实际 %d", got)
	}
	t.Setenv("AMC_DAILY_TOKEN_LIMIT", "12345")
	if got := LimitFromEnv(); got != 12345 {
		t.Fatalf("应读取环境变量，实际 %d", got)
	}
	t.Setenv("AMC_DAILY_TOKEN_LIMIT", "0")
	if got := LimitFromEnv(); got != 0 {
		t.Fatalf("0 表示关闭上限，实际 %d", got)
	}
	t.Setenv("AMC_DAILY_TOKEN_LIMIT", "abc")
	if got := LimitFromEnv(); got != DefaultDailyTokenLimit {
		t.Fatalf("无法解析时应退回默认值，实际 %d", got)
	}
	t.Setenv("AMC_DAILY_TOKEN_LIMIT", "-5")
	if got := LimitFromEnv(); got != DefaultDailyTokenLimit {
		t.Fatalf("负数应退回默认值，实际 %d", got)
	}
}
