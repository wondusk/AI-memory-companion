// Package reminder 负责待办到期提醒的去重筛选与状态持久化。
package reminder

import (
	"encoding/json"
	"os"
	"strconv"
)

// Candidate 是一条待办提醒。
type Candidate struct {
	ID    int64
	Title string
	DueAt string
}

// Filter 返回今天尚未提醒过的候选项，并把这些项记为今天已提醒。
// seen 以节点 ID 为键，值为最近一次提醒日期（YYYY-MM-DD）。
func Filter(items []Candidate, today string, seen map[string]string) []Candidate {
	out := make([]Candidate, 0, len(items))
	for _, item := range items {
		key := strconv.FormatInt(item.ID, 10)
		if seen[key] == today {
			continue
		}
		seen[key] = today
		out = append(out, item)
	}
	return out
}

// LoadState 读取提醒状态；文件缺失或损坏时返回空表。
func LoadState(path string) map[string]string {
	state := make(map[string]string)
	data, err := os.ReadFile(path)
	if err != nil {
		return state
	}
	_ = json.Unmarshal(data, &state)
	if state == nil {
		state = make(map[string]string)
	}
	return state
}

// SaveState 把提醒状态写回磁盘。
func SaveState(path string, state map[string]string) error {
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}
