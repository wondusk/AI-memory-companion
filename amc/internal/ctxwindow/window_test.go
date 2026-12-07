package ctxwindow

import (
	"strings"
	"testing"
	"time"
)

func msgs(contents ...string) []Message {
	now := time.Now()
	out := make([]Message, len(contents))
	for i, c := range contents {
		out[i] = Message{Role: "user", Content: c, At: now}
	}
	return out
}

func TestTrimByCount(t *testing.T) {
	w := Window{MaxMessages: 3, MaxRunes: 10000}
	got := w.Trim(msgs("a", "b", "c", "d", "e"), time.Now())
	if len(got) != 3 || got[0].Content != "c" || got[2].Content != "e" {
		t.Fatalf("应保留最近 3 条，得到 %v", contentOf(got))
	}
}

func TestTrimByRunes(t *testing.T) {
	w := Window{MaxMessages: 10, MaxRunes: 10}
	// 每个 6 字，预算 10 只能留最近 1 条。
	got := w.Trim(msgs("一二三四五六", "五六七八九十"), time.Now())
	if len(got) != 1 || got[0].Content != "五六七八九十" {
		t.Fatalf("字符预算应只留最后 1 条，得到 %v", contentOf(got))
	}
}

func TestTrimByTTL(t *testing.T) {
	now := time.Now()
	history := []Message{
		{Role: "user", Content: "很久以前", At: now.Add(-3 * time.Hour)},
		{Role: "assistant", Content: "旧回答", At: now.Add(-90 * time.Minute)},
		{Role: "user", Content: "刚刚", At: now.Add(-1 * time.Minute)},
	}
	got := (Window{MaxMessages: 10, MaxRunes: 10000, TTL: 2 * time.Hour}).Trim(history, now)
	if len(got) != 2 || got[0].Content != "旧回答" {
		t.Fatalf("过期消息应被丢弃，得到 %v", contentOf(got))
	}
}

func TestTrimZeroAtNeverExpires(t *testing.T) {
	// 兼容旧数据：At 为零值视为不过期。
	history := []Message{{Role: "user", Content: "legacy"}, {Role: "user", Content: "new", At: time.Now()}}
	got := (Window{MaxMessages: 10, MaxRunes: 10000, TTL: time.Minute}).Trim(history, time.Now())
	if len(got) != 2 {
		t.Fatalf("零值时间不应过期，得到 %v", contentOf(got))
	}
}

func TestAppendTrims(t *testing.T) {
	w := Window{MaxMessages: 2, MaxRunes: 1000}
	h := w.Append(nil, "user", "甲", time.Now())
	h = w.Append(h, "assistant", "乙", time.Now())
	h = w.Append(h, "user", "丙", time.Now())
	if len(h) != 2 || h[0].Content != "乙" || h[1].Content != "丙" {
		t.Fatalf("Append 后应只留最近 2 条，得到 %v", contentOf(h))
	}
}

func TestAppendIgnoresBlank(t *testing.T) {
	w := Window{MaxMessages: 5, MaxRunes: 100}
	if got := w.Append(nil, "user", "   ", time.Now()); len(got) != 0 {
		t.Fatal("空白消息不应入窗口")
	}
}

func TestDefaults(t *testing.T) {
	d := Default()
	if d.MaxMessages != 12 || d.MaxRunes != 1800 || d.TTL != 2*time.Hour {
		t.Fatalf("默认值不符：%+v", d)
	}
}

func contentOf(m []Message) string {
	var parts []string
	for _, x := range m {
		parts = append(parts, x.Content)
	}
	return strings.Join(parts, "|")
}
