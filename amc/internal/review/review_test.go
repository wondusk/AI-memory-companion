package review

import (
	"testing"
	"time"
)

var day = time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)

func TestIntervalLadder(t *testing.T) {
	want := []int{1, 3, 7, 14, 30, 60, 120}
	for step, interval := range want {
		if got := IntervalForStep(step); got != interval {
			t.Fatalf("step %d: 期望 %d，实际 %d", step, interval, got)
		}
	}
	if IntervalForStep(-1) != 1 || IntervalForStep(99) != 120 {
		t.Fatalf("边界处理错误")
	}
}

func TestApplyFeedback(t *testing.T) {
	cases := []struct {
		feedback string
		step     int
		wantStep int
		wantInt  int
	}{
		{"remembered", 0, 1, 3},
		{"fuzzy", 3, 3, 7},
		{"forgot", 3, 1, 1},
		{"forgot", 0, 0, 1},
	}
	for _, c := range cases {
		update, err := ApplyFeedback(c.step, 0, 0, c.feedback, day)
		if err != nil {
			t.Fatalf("反馈 %s 出错: %v", c.feedback, err)
		}
		if update.Step != c.wantStep || update.IntervalDays != c.wantInt {
			t.Fatalf("%s: 期望 step=%d interval=%d，实际 step=%d interval=%d",
				c.feedback, c.wantStep, c.wantInt, update.Step, update.IntervalDays)
		}
	}
	if _, err := ApplyFeedback(0, 0, 0, "unknown", day); err == nil {
		t.Fatalf("未知反馈应报错")
	}
}

func TestNaturalReview(t *testing.T) {
	update := NaturalReviewUpdate(2, 5, 1, day)
	if update.Step != 3 || update.Reps != 6 || update.IntervalDays != 14 {
		t.Fatalf("自然复习结果错误: %+v", update)
	}
}