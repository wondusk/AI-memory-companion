// Package schedule 提供每日定时任务（默认 22:00 运行 nightly）。
package schedule

import (
	"sync"
	"time"

	"amc/internal/safego"
)

// Runner 是一个可动态调整的每日定时器。
type Runner struct {
	mu       sync.Mutex
	hour     int
	minute   int
	enabled  bool
	fn       func()
	wake     chan struct{}
	stop     chan struct{}
	stopOnce sync.Once
	started  bool
	running  bool
	stopped  bool
}

// New 创建定时器。
func New(hour, minute int, enabled bool) *Runner {
	r := &Runner{
		hour: hour, minute: minute, enabled: enabled,
		wake: make(chan struct{}, 1), stop: make(chan struct{}),
	}
	return r
}

// Start 启动后台循环。
func (r *Runner) Start(fn func()) {
	r.mu.Lock()
	if r.started {
		r.fn = fn
		r.mu.Unlock()
		return
	}
	r.fn = fn
	r.started = true
	r.mu.Unlock()
	safego.Go("schedule-loop", r.loop)
}

// tryStart 启动一次任务；同一 Runner 的任务不重叠，停止后也不再启动新任务。
func (r *Runner) tryStart(fn func()) bool {
	if fn == nil {
		return false
	}
	r.mu.Lock()
	if r.running || r.stopped {
		r.mu.Unlock()
		return false
	}
	r.running = true
	r.mu.Unlock()
	safego.Go("schedule-job", func() {
		defer func() {
			r.mu.Lock()
			r.running = false
			r.mu.Unlock()
		}()
		fn()
	})
	return true
}

func (r *Runner) loop() {
	for {
		r.mu.Lock()
		enabled, hour, minute := r.enabled, r.hour, r.minute
		fn := r.fn
		r.mu.Unlock()

		if !enabled {
			select {
			case <-r.wake:
				continue
			case <-r.stop:
				return
			case <-time.After(time.Minute):
				continue
			}
		}
		delay := nextDelay(time.Now(), hour, minute)
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
			r.tryStart(fn)
		case <-r.wake:
			timer.Stop()
			continue
		case <-r.stop:
			timer.Stop()
			return
		}
	}
}

func nextDelay(now time.Time, hour, minute int) time.Duration {
	next := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, now.Location())
	if !next.After(now) {
		next = next.AddDate(0, 0, 1)
	}
	return time.Until(next)
}

// Update 调整时间与开关。
func (r *Runner) Update(hour, minute int, enabled bool) {
	if hour < 0 || hour > 23 {
		hour = 22
	}
	if minute < 0 || minute > 59 {
		minute = 0
	}
	r.mu.Lock()
	r.hour, r.minute, r.enabled = hour, minute, enabled
	r.mu.Unlock()
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// Stop 停止循环；可重复调用。
func (r *Runner) Stop() {
	r.stopOnce.Do(func() {
		r.mu.Lock()
		r.stopped = true
		r.mu.Unlock()
		close(r.stop)
	})
}

// ParseTime 解析 "22:00"。
func ParseTime(value string) (int, int, bool) {
	t, err := time.Parse("15:04", value)
	if err != nil {
		return 22, 0, false
	}
	return t.Hour(), t.Minute(), true
}
