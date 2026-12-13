package safego

import (
	"sync"
	"testing"
	"time"
)

// TestGoRecoversPanic 裸 goroutine 里 panic 会杀掉整个进程；经 safego.Go 之后
// 只损失这一个任务，进程继续跑。
func TestGoRecoversPanic(t *testing.T) {
	var wg sync.WaitGroup
	wg.Add(1)
	Go("panic-task", func() {
		defer wg.Done()
		panic("模拟后台任务崩溃")
	})
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("safego.Go 没有兜住 panic：goroutine 卡死或进程应已崩溃")
	}
	// 走到这里说明测试进程还活着。
}

// TestRunRecoversPanic Run 是同步版本：panic 不外泄，调用方继续执行。
func TestRunRecoversPanic(t *testing.T) {
	reached := false
	Run("panic-inline", func() { panic("boom") })
	reached = true
	if !reached {
		t.Fatal("Run 没有返回")
	}
}

// TestGoRunsFn 正常路径不能被兜底逻辑吃掉。
func TestGoRunsFn(t *testing.T) {
	ch := make(chan int, 1)
	Go("normal", func() { ch <- 42 })
	select {
	case v := <-ch:
		if v != 42 {
			t.Fatalf("got %d", v)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("正常任务没有执行")
	}
}

// TestRecoverNoPanic 没 panic 时 recover() 返回 nil，Recover 不应写日志或崩溃。
func TestRecoverNoPanic(t *testing.T) {
	func() { defer Recover("noop") }()
}
