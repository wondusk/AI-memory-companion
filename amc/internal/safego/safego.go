// Package safego 给后台 goroutine 统一套上 panic 兜底。
//
// 为什么需要：goroutine 里的 panic 不会传播给启动者，Go 运行时会直接终止整个进程。
// 对一个正在写 SQLite、可能刚录了一段语音的桌面应用来说，这意味着用户丢掉
// 未落盘的工作，而且没有任何错误现场可看——连"是哪一步崩的"都只能靠猜。
// 兜底之后只损失那一个后台任务，栈信息写进 data/app.log，主界面继续可用。
//
// 用法：
//   - Go("名字", fn)      启动一个带兜底的后台 goroutine；
//   - Run("名字", fn)     同步执行并兜底，用于长循环的每一轮——一轮 panic 不会
//     让整个循环停摆（提醒、备份、热榜这些循环一旦停摆，用户再也等不到下一次）；
//   - Recover("名字")     需要自己控制 defer 顺序时直接 defer 它。
//
// 已知代价（不要假装没有）：兜底只保证进程活着，不会修复被 panic 打断的状态。
// 如果 panic 发生在「Lock 之后、Unlock 之前」且没用 defer Unlock，那把锁会永久
// 保持，进程活着但相关功能死锁——比崩溃更难排查。本仓库被包裹的路径里，临界区
// 基本都是「取值即解锁」的几行赋值或纯函数调用，panic 概率可以忽略；新增临界区
// 里如果有可能 panic 的调用（JSON 解析、外部函数、切片下标），请写 defer Unlock。
//
// 另外：兜底不能代替修复。每次 panic 都会留下 Error 级日志与完整栈，
// 「后台任务 X panic」不是可以忽略的噪音。
package safego

import (
	"runtime/debug"

	"amc/internal/logging"
)

// Go 启动一个带 panic 兜底的后台 goroutine；name 只用于日志定位。
func Go(name string, fn func()) {
	go func() {
		defer Recover(name)
		fn()
	}()
}

// Run 同步执行 fn 并兜住 panic，返回后调用方继续（用于长循环的单轮）。
func Run(name string, fn func()) {
	defer Recover(name)
	fn()
}

// Recover 记录 panic 与栈。
//
// 分两行写：logging 会把单条日志截到 2000 字，栈和 panic 值挤在一起时
// 正好把最关键的栈顶帧挤掉。日志本身再出岔子也不能让进程死（这层兜底的意义
// 就是让进程活着），所以外面再套一个 recover。
func Recover(name string) {
	r := recover()
	if r == nil {
		return
	}
	defer func() { _ = recover() }()
	logging.Error("后台任务 %s panic：%v", name, r)
	logging.Error("后台任务 %s 栈：%s", name, debug.Stack())
}
