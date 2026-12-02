package main

import (
	"fmt"
	"time"

	"amc/internal/feed"
	"amc/internal/logging"
	"amc/internal/memory"
	"amc/internal/pipeline"
)

// PromoteResult 是批量沉淀的结果。
type PromoteResult struct {
	Saved   int      `json:"saved"`   // 成功写入记忆库的条目数
	Skipped int      `json:"skipped"` // 已存过或没有内容的
	Nodes   int      `json:"nodes"`   // 新生成的记忆节点数
	Errors  []string `json:"errors"`
}

// PromoteToday 把今天的高分精选一次性存入记忆库并整合。
// minScore 为 0 时默认 0.6。
func (a *App) PromoteToday(minScore float64) (PromoteResult, error) {
	if err := a.ensureDB(); err != nil {
		return PromoteResult{}, err
	}
	if minScore <= 0 {
		minScore = 0.6
	}
	day := time.Now().Format("2006-01-02")
	items, err := a.feedStore().ListItems(day, minScore, 0, 100)
	if err != nil {
		return PromoteResult{}, err
	}
	return a.promoteItems(items)
}

// PromoteMarked 把「有用」但还没入库的条目存入记忆库。
func (a *App) PromoteMarked() (PromoteResult, error) {
	if err := a.ensureDB(); err != nil {
		return PromoteResult{}, err
	}
	s := a.feedStore()
	all, err := s.ListItems(time.Now().Format("2006-01-02"), 0, 0, 200)
	if err != nil {
		return PromoteResult{}, err
	}
	marked := make([]feed.Item, 0, len(all))
	for _, it := range all {
		if len(it.NodeIDs) > 0 {
			continue
		}
		marked = append(marked, it)
	}
	return a.promoteItems(marked)
}

func (a *App) promoteItems(items []feed.Item) (PromoteResult, error) {
	result := PromoteResult{Errors: []string{}}
	if len(items) == 0 {
		return result, nil
	}
	existing, persons, err := loadPlaceholders(a.db)
	if err != nil {
		return result, err
	}
	day := time.Now().Format("2006-01-02")
	before, err := a.nodeIDsForDay(day)
	if err != nil {
		return result, err
	}
	for _, it := range items {
		text, _ := feed.Promote(&it)
		masked, _ := maskAndSave(a.db, text, persons, existing)
		ts := time.Now().Format("2006-01-02T15:04:05")
		if _, err := a.db.Exec(
			"INSERT INTO segment(ts_start, ts_end, text_masked, source, source_item_id) VALUES (?, ?, ?, 'feed', ?)",
			ts, ts, masked, it.ID); err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("%s：%v", it.Title, err))
			continue
		}
		result.Saved++
	}
	if result.Saved == 0 {
		return result, nil
	}
	client := a.llmClient()
	if client == nil {
		// 没有模型：片段已入库，夜间任务会处理，这里不报错。
		if err := a.feedStore().SetStatusBatch(items, feed.StatusPromoted); err != nil {
			logging.Warn("批量标记已存入失败：%v", err)
		}
		return result, nil
	}
	if _, err := pipeline.ConsolidateDay(a.db, client.WithTask("feed"), day, 1); err != nil {
		logging.Warn("批量沉淀后整合失败（片段已入库，夜间会重试）：%v", err)
	}
	after, err := a.nodeIDsForDay(day)
	if err != nil {
		return result, err
	}
	var newIDs []int64
	for id := range after {
		if _, ok := before[id]; !ok {
			newIDs = append(newIDs, id)
		}
	}
	result.Nodes = len(newIDs)
	if err := a.feedStore().SetStatusBatch(items, feed.StatusPromoted); err != nil {
		result.Errors = append(result.Errors, err.Error())
	}
	for _, it := range items {
		_ = a.feedStore().SetItemNodeIDs(it.ID, newIDs)
	}
	memory.InvalidateSearchCache()
	return result, nil
}
