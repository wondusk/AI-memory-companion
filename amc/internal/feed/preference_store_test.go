package feed

import (
	"path/filepath"
	"testing"

	"amc/internal/store"
)

func newPrefDB(t *testing.T) *PreferenceStore {
	t.Helper()
	db, err := store.Connect(filepath.Join(t.TempDir(), "pref.db"))
	if err != nil {
		t.Fatalf("连接失败: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return &PreferenceStore{DB: db}
}

func TestPreferenceNudgeAndClamp(t *testing.T) {
	s := newPrefDB(t)
	for i := 0; i < 20; i++ {
		if err := s.NudgeTokens([]string{"量子"}, 0.15); err != nil {
			t.Fatal(err)
		}
	}
	w, err := s.TokenWeights()
	if err != nil {
		t.Fatal(err)
	}
	if w["量子"] > 1.0 {
		t.Fatalf("权重应夹在 1.0 以内，实际 %.2f", w["量子"])
	}
	if w["量子"] <= 0 {
		t.Fatalf("正向反馈后权重应为正，实际 %.2f", w["量子"])
	}
	// 负向叠加并回落到 0
	_ = s.SetTokenWeight("量子", 0)
	w2, _ := s.TokenWeights()
	if _, ok := w2["量子"]; ok {
		t.Fatalf("权重置 0 应删除记录")
	}
}

func TestMuteAndRestore(t *testing.T) {
	s := newPrefDB(t)
	if err := s.Mute("hot", "bing|abc", "某明星绯闻"); err != nil {
		t.Fatal(err)
	}
	set, err := s.MutedSet("hot")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := set["bing|abc"]; !ok {
		t.Fatalf("静音项应出现在集合里")
	}
	list, _ := s.Muted("hot")
	if len(list) != 1 || list[0].Title != "某明星绯闻" {
		t.Fatalf("静音清单不正确: %+v", list)
	}
	if err := s.Unmute("hot", "bing|abc"); err != nil {
		t.Fatal(err)
	}
	set2, _ := s.MutedSet("hot")
	if _, ok := set2["bing|abc"]; ok {
		t.Fatalf("恢复后不应还在集合里")
	}
}
