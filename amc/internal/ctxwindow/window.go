// Package ctxwindow 维护对话上下文的时间/长度窗口。
//
// 目的：把「最近若干轮」而不是「固定的条数」送给模型。只看条数时，
// 一段很长的旧对话会挤掉同样条数但更短的新对话；按时间过期还能避免
// 隔了很久再打开时，把上一次的旧话题当作当前上下文。
package ctxwindow

import (
	"strings"
	"time"
	"unicode/utf8"
)

// Message 是窗口内的一条消息；Structure 与 memory.Message 对齐。
type Message struct {
	Role    string
	Content string
	At      time.Time
}

// Window 是带时间与长度约束的滑动窗口。
type Window struct {
	MaxMessages int           // 最多保留的条数
	MaxRunes    int           // 最多保留的字符数（近似 token 预算）
	TTL         time.Duration // 超过该时长的消息视为过期；0 表示不过期
}

// Default 返回适合记忆助手的默认窗口：最近 12 条、约 1800 字、2 小时内。
func Default() Window {
	return Window{MaxMessages: 12, MaxRunes: 1800, TTL: 2 * time.Hour}
}

func (w Window) withDefaults() Window {
	d := Default()
	if w.MaxMessages <= 0 {
		w.MaxMessages = d.MaxMessages
	}
	if w.MaxRunes <= 0 {
		w.MaxRunes = d.MaxRunes
	}
	return w
}

// Trim 返回按窗口裁剪后的消息（旧→新）。
// now 用于判定 TTL 过期；消息 At 为零值时视为不过期，便于兼容旧数据。
func (w Window) Trim(msgs []Message, now time.Time) []Message {
	w = w.withDefaults()
	if len(msgs) == 0 {
		return nil
	}
	// 1) 时间过期：找到最后一条「仍然新鲜」的起点。
	start := 0
	if w.TTL > 0 {
		for i := len(msgs) - 1; i >= 0; i-- {
			at := msgs[i].At
			if at.IsZero() || now.Sub(at) <= w.TTL {
				start = i
				continue
			}
			// 一旦遇到过期消息，其之前的一律丢弃。
			start = i + 1
			break
		}
	}
	msgs = msgs[start:]
	// 2) 条数上限。
	if len(msgs) > w.MaxMessages {
		msgs = msgs[len(msgs)-w.MaxMessages:]
	}
	// 3) 字符预算：从新往旧累加，超过预算即截断更旧的部分。
	total := 0
	cut := 0
	for i := len(msgs) - 1; i >= 0; i-- {
		total += utf8.RuneCountInString(msgs[i].Content)
		if total > w.MaxRunes {
			cut = i + 1
			break
		}
	}
	if cut > 0 && cut < len(msgs) {
		msgs = msgs[cut:]
	}
	return append([]Message(nil), msgs...)
}

// Append 追加一条消息并按窗口裁剪，返回新的历史。
func (w Window) Append(history []Message, role, content string, now time.Time) []Message {
	content = strings.TrimSpace(content)
	if content == "" {
		return history
	}
	history = append(history, Message{Role: role, Content: content, At: now})
	return w.Trim(history, now)
}
