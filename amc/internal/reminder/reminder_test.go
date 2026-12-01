package reminder

import (
	"path/filepath"
	"testing"
)

func TestFilterOnlyReturnsNewItemsForToday(t *testing.T) {
	seen := map[string]string{"1": "2026-12-01", "2": "2026-11-30"}
	items := []Candidate{
		{ID: 1, Title: "今早已提醒"},
		{ID: 2, Title: "昨天提醒过"},
		{ID: 3, Title: "新的到期项"},
	}
	got := Filter(items, "2026-12-01", seen)
	if len(got) != 2 {
		t.Fatalf("Filter 返回 %d 项，期望 2 项：%+v", len(got), got)
	}
	if got[0].ID != 2 || got[1].ID != 3 {
		t.Fatalf("Filter 结果顺序不对：%+v", got)
	}
	if seen["2"] != "2026-12-01" || seen["3"] != "2026-12-01" {
		t.Fatalf("Filter 未更新已提醒状态：%v", seen)
	}
}

func TestFilterIsIdempotentWithinOneDay(t *testing.T) {
	seen := map[string]string{}
	items := []Candidate{{ID: 7, Title: "交报告"}}
	if got := Filter(items, "2026-12-01", seen); len(got) != 1 {
		t.Fatalf("首次提醒应返回 1 项，得到 %d", len(got))
	}
	if got := Filter(items, "2026-12-01", seen); len(got) != 0 {
		t.Fatalf("同一天重复检查不应再次提醒，得到 %d 项", len(got))
	}
	if got := Filter(items, "2026-12-02", seen); len(got) != 1 {
		t.Fatalf("换天后应重新提醒，得到 %d 项", len(got))
	}
}

func TestStateRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reminder_state.json")
	state := map[string]string{"9": "2026-12-01"}
	if err := SaveState(path, state); err != nil {
		t.Fatalf("SaveState 失败：%v", err)
	}
	loaded := LoadState(path)
	if loaded["9"] != "2026-12-01" {
		t.Fatalf("LoadState 丢失数据：%v", loaded)
	}
	if empty := LoadState(filepath.Join(t.TempDir(), "missing.json")); len(empty) != 0 {
		t.Fatalf("缺失文件应返回空表：%v", empty)
	}
}
