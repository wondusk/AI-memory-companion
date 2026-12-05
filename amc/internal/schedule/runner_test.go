package schedule

import (
	"testing"
	"time"
)

func TestStopIsIdempotent(t *testing.T) {
	r := New(22, 0, true)
	r.Start(func() {})
	r.Stop()
	r.Stop()
}

func TestUpdateAfterStopDoesNotPanic(t *testing.T) {
	r := New(22, 0, false)
	r.Start(func() {})
	r.Stop()
	r.Update(21, 30, true)
	r.Stop()
}

func TestRunnerTaskDoesNotOverlapOrRestartAfterStop(t *testing.T) {
	r := New(22, 0, true)
	started := make(chan struct{})
	release := make(chan struct{})
	if !r.tryStart(func() {
		close(started)
		<-release
	}) {
		t.Fatal("首次任务应成功启动")
	}
	<-started
	if r.tryStart(func() {}) {
		t.Fatal("上一任务未结束时不能重复启动")
	}
	close(release)

	deadline := time.Now().Add(2 * time.Second)
	for {
		r.mu.Lock()
		running := r.running
		r.mu.Unlock()
		if !running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("任务结束后未释放运行状态")
		}
		time.Sleep(time.Millisecond)
	}

	r.Stop()
	if r.tryStart(func() {}) {
		t.Fatal("Runner 停止后不能启动新任务")
	}
	if r.tryStart(nil) {
		t.Fatal("空任务不应被标记为运行")
	}
}
