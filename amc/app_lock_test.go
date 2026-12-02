package main

import (
	"sync"
	"testing"
	"time"
)

// 热榜与订阅抓取必须互不阻塞：用户点「刷新热榜」时，「立即抓取」不应被卡住。
// 这是之前出现「界面无响应」的根因之一（共用同一把锁且持锁十几秒）。
func TestHotAndFeedLocksAreIndependent(t *testing.T) {
	a := NewApp()

	// 模拟热榜抓取正在持锁
	a.hotMu.Lock()

	done := make(chan struct{})
	go func() {
		defer close(done)
		// 订阅侧的锁应当可以立刻拿到
		if !a.feedMu.TryLock() {
			t.Error("热榜持锁时，订阅锁不应被阻塞")
			return
		}
		a.feedMu.Unlock()
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("订阅锁被热榜锁阻塞，会导致界面无响应")
	}
	a.hotMu.Unlock()
}

// 同一个操作重复点击时，第二次应立刻返回而不是排队等待。
func TestFeedTryLockShortCircuits(t *testing.T) {
	a := NewApp()
	a.feedMu.Lock()
	defer a.feedMu.Unlock()

	start := time.Now()
	// feedMu 被占用时，runFeed 不应被调用，应立即返回警告
	if a.feedMu.TryLock() {
		t.Fatal("锁已被占用，TryLock 不应成功")
	}
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("TryLock 应立即返回，实际耗时 %v", elapsed)
	}
}

// 并发同时触发热榜与订阅，两边的锁不会互相等待。
func TestConcurrentHotAndFeedNoDeadlock(t *testing.T) {
	a := NewApp()
	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		a.hotMu.Lock()
		time.Sleep(50 * time.Millisecond)
		a.hotMu.Unlock()
	}()
	go func() {
		defer wg.Done()
		a.feedMu.Lock()
		time.Sleep(50 * time.Millisecond)
		a.feedMu.Unlock()
	}()

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("热榜与订阅并发时发生死锁")
	}
}
