// Package review 实现间隔复习算法。
package review

import (
	"errors"
	"time"
)

// Intervals 间隔阶梯：1/3/7/14/30/60/120 天。
var Intervals = []int{1, 3, 7, 14, 30, 60, 120}

// MaxStep 最大阶段。
const MaxStep = 6

// IntervalForStep 返回阶段对应的间隔天数。
func IntervalForStep(step int) int {
	if step < 0 {
		step = 0
	}
	if step > MaxStep {
		step = MaxStep
	}
	return Intervals[step]
}

// NextDue 从 from 起算下一个到期日（YYYY-MM-DD）。
func NextDue(step int, from time.Time) string {
	return from.AddDate(0, 0, IntervalForStep(step)).Format("2006-01-02")
}

// ReviewUpdate 一次复习后的字段变化。
type ReviewUpdate struct {
	Step         int
	IntervalDays int
	DueAt        string
	Reps         int
	Lapses       int
}

// NaturalReviewUpdate 当天再次提到某节点：按一次“记得”处理。
func NaturalReviewUpdate(step, reps, lapses int, today time.Time) ReviewUpdate {
	newStep := step + 1
	if newStep > MaxStep {
		newStep = MaxStep
	}
	interval := IntervalForStep(newStep)
	return ReviewUpdate{
		Step:         newStep,
		IntervalDays: interval,
		DueAt:        today.AddDate(0, 0, interval).Format("2006-01-02"),
		Reps:         reps + 1,
		Lapses:       lapses,
	}
}

// ApplyFeedback 处理 remembered / fuzzy / forgot 三种反馈。
func ApplyFeedback(step, reps, lapses int, feedback string, today time.Time) (ReviewUpdate, error) {
	var newStep, interval, newReps, newLapses int
	switch feedback {
	case "remembered":
		newStep = step + 1
		if newStep > MaxStep {
			newStep = MaxStep
		}
		interval = IntervalForStep(newStep)
		newReps, newLapses = reps+1, lapses
	case "fuzzy":
		newStep = step
		interval = IntervalForStep(step) / 2
		if interval < 1 {
			interval = 1
		}
		newReps, newLapses = reps, lapses
	case "forgot":
		newStep = step - 2
		if newStep < 0 {
			newStep = 0
		}
		interval = 1
		newReps, newLapses = reps, lapses+1
	default:
		return ReviewUpdate{}, errors.New("未知反馈: " + feedback)
	}
	return ReviewUpdate{
		Step:         newStep,
		IntervalDays: interval,
		DueAt:        today.AddDate(0, 0, interval).Format("2006-01-02"),
		Reps:         newReps,
		Lapses:       newLapses,
	}, nil
}