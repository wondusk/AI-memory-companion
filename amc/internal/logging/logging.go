// Package logging 提供轻量文件日志（data/app.log，按 5MB 轮转）。
package logging

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"amc/internal/privacy"
)

const maxSize = 5 << 20

var (
	mu   sync.Mutex
	file *os.File
	path string
)

// Init 打开日志文件；失败时回退到 stderr。
func Init(p string) {
	mu.Lock()
	defer mu.Unlock()
	path = p
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return
	}
	rotateLocked()
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		file = nil
		return
	}
	file = f
}

func rotateLocked() {
	info, err := os.Stat(path)
	if err != nil || info.Size() < maxSize {
		return
	}
	_ = os.Rename(path, path+".1")
}

func logf(level, format string, args ...any) {
	msg := privacy.ScrubPII(fmt.Sprintf(format, args...))
	if runes := []rune(msg); len(runes) > 2000 {
		msg = string(runes[:2000]) + "…"
	}
	line := fmt.Sprintf("%s [%s] %s\n",
		time.Now().Format("2006-01-02 15:04:05"), level, msg)
	mu.Lock()
	defer mu.Unlock()
	if file == nil {
		_, _ = os.Stderr.WriteString(line)
		return
	}
	// 日志不逐行 fsync：fsync 每次都会强制刷盘，热榜/采集频繁写日志时
	// 会造成明显的磁盘 I/O；进程正常退出时再统一刷一次即可。
	_, _ = file.WriteString(line)
}

// Info 记录普通日志。
func Info(format string, args ...any) { logf("INFO", format, args...) }

// Warn 记录警告。
func Warn(format string, args ...any) { logf("WARN", format, args...) }

// Error 记录错误。
func Error(format string, args ...any) { logf("ERROR", format, args...) }

// Close 关闭日志文件。
func Close() {
	mu.Lock()
	defer mu.Unlock()
	if file != nil {
		_ = file.Sync()
		_ = file.Close()
		file = nil
	}
}

// Tail 返回日志文件最后 n 行；文件不存在时返回空切片。
func Tail(n int) []string {
	if n <= 0 {
		n = 60
	}
	mu.Lock()
	p := path
	mu.Unlock()
	if p == "" {
		return []string{}
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return []string{}
	}
	text := strings.TrimRight(string(data), "\r\n")
	if text == "" {
		return []string{}
	}
	lines := strings.Split(text, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = strings.TrimSuffix(line, "\r")
	}
	return out
}
