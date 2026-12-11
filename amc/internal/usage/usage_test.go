package usage

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"amc/internal/store"
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := store.Connect(filepath.Join(t.TempDir(), "usage.db"))
	if err != nil {
		t.Fatalf("连接失败: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestRecordAndDaily(t *testing.T) {
	db := testDB(t)
	day := time.Now().Format("2006-01-02")
	for _, ev := range []Event{
		{Date: day, Task: "chat", Model: "m", Input: 10, Output: 5, Calls: 1},
		{Date: day, Task: "chat", Model: "m", Input: 20, Output: 5, Calls: 1},
		{Date: day, Task: "nightly", Model: "m", Input: 30, Output: 10, Calls: 1},
	} {
		if err := Record(db, ev); err != nil {
			t.Fatalf("Record: %v", err)
		}
	}
	rows, err := Since(db, day)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("期望 2 行，得到 %d", len(rows))
	}
	days, err := Daily(db, 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(days) != 1 || days[0].Input != 60 || days[0].Output != 20 || days[0].Calls != 3 {
		t.Fatalf("汇总错误: %+v", days)
	}
	text := CSV(rows)
	if !strings.Contains(text, "date,task,model") || !strings.Contains(text, "nightly") {
		t.Fatalf("CSV 内容异常: %s", text)
	}
}