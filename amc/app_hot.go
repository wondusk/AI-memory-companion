package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"amc/internal/feed"
	"amc/internal/llm"
	"amc/internal/logging"
	"amc/internal/safego"
)

// hotStore 返回热榜存储。
func (a *App) hotStore() *feed.HotStore {
	return &feed.HotStore{DB: a.db}
}

// HotPlatforms 返回各热榜平台的状态。
func (a *App) HotPlatforms() ([]feed.HotPlatform, error) {
	if err := a.ensureDB(); err != nil {
		return nil, err
	}
	return a.hotStore().ListPlatforms()
}

// SetHotPlatform 开启/关闭某个热榜平台。
func (a *App) SetHotPlatform(key string, enabled bool) (bool, error) {
	if err := a.ensureDB(); err != nil {
		return false, err
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return false, fmt.Errorf("平台标识不能为空")
	}
	return true, a.hotStore().SetEnabled(key, enabled)
}

// HotItems 返回某平台当前榜单（已静态音条目）。
func (a *App) HotItems(platform string) ([]feed.HotItem, error) {
	if err := a.ensureDB(); err != nil {
		return nil, err
	}
	platform = strings.TrimSpace(platform)
	items, err := a.hotStore().Items(platform)
	if err != nil {
		return nil, err
	}
	muted, _ := (&feed.PreferenceStore{DB: a.db}).MutedSet("hot")
	if len(muted) == 0 {
		return items, nil
	}
	out := items[:0]
	for _, it := range items {
		if _, ok := muted[it.Platform+"|"+it.ID]; ok {
			continue
		}
		out = append(out, it)
	}
	return out, nil
}

// HotAll 返回全部启用平台前十，供热榜页首屏汇总。
func (a *App) HotAll() ([]feed.HotItem, error) {
	if err := a.ensureDB(); err != nil {
		return nil, err
	}
	return a.hotStore().AllItems(10)
}

// RefreshHot 立即抓取热榜；platform 为空表示全部启用平台。
func (a *App) RefreshHot(platform string) (feed.HotReport, error) {
	if err := a.ensureDB(); err != nil {
		return feed.HotReport{}, err
	}
	// 热榜与订阅抓取互不相干，用独立锁，避免一方慢把另一方卡住。
	// TryLock：已有抓取在跑时立即返回，避免用户连点堆出一串等待。
	if !a.hotMu.TryLock() {
		return feed.HotReport{Errors: []string{"热榜正在刷新中，请稍候"}}, nil
	}
	defer a.hotMu.Unlock()
	var keys []string
	if p := strings.TrimSpace(platform); p != "" {
		keys = []string{p}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	return (&feed.HotRunner{Store: a.hotStore()}).Run(ctx, keys)
}

// hotRefreshJob 按间隔抓取热榜；供定时器与启动时调用。
func (a *App) hotRefreshJob() {
	report, err := a.RefreshHot("")
	if err != nil {
		logging.Warn("热榜抓取失败：%v", err)
		return
	}
	if len(report.Errors) > 0 {
		logging.Warn("热榜部分平台失败：%s", strings.Join(report.Errors, "；"))
	}
	logging.Info("热榜已刷新：%d 个平台，%d 条", report.Platforms, report.Items)
	if report.Items > 0 {
		if n, err := a.ScoreHotNow(); err != nil {
			logging.Warn("热榜打分失败：%v", err)
		} else {
			logging.Info("热榜打分完成：%d 条", n)
		}
	}
}

// startHotRunner 启动热榜的独立定时刷新。
func (a *App) startHotRunner() {
	safego.Go("hot-runner", func() {
		// 启动后稍等，避免和模型解压、数据库自检抢资源。
		if a.sleepOrStop(2 * time.Minute) {
			return
		}
		for {
			safego.Run("hot-refresh-tick", func() {
				if a.loadSettings().HotEnabled {
					a.hotRefreshJob()
				}
			})
			hours := a.loadSettings().HotIntervalHours
			if hours <= 0 {
				hours = 2
			}
			if a.sleepOrStop(time.Duration(hours) * time.Hour) {
				return
			}
		}
	})
}

// ScoreHotNow 给当前热榜条目打分；返回写入条数。
func (a *App) ScoreHotNow() (int, error) {
	if err := a.ensureDB(); err != nil {
		return 0, err
	}
	items, err := a.hotStore().AllItems(20)
	if err != nil {
		return 0, err
	}
	if len(items) == 0 {
		return 0, nil
	}
	pref := a.loadPreference()
	batch := make([]feed.HotScoreItem, 0, len(items))
	for _, it := range items {
		batch = append(batch, feed.HotScoreItem{
			Platform: it.Platform, ID: it.ID, Title: it.Title,
			Summary: it.Summary, Rank: it.Rank,
		})
	}
	var client *llm.Client
	if c := a.llmClient(); c != nil {
		client = c.WithTask("feed")
	}
	scores, err := feed.ScoreHot(client, pref, batch)
	if err != nil {
		return 0, err
	}
	written := 0
	for _, it := range items {
		s, ok := scores[it.Platform+"|"+it.ID]
		if !ok {
			continue
		}
		if err := a.hotStore().SetHotScore(it.Platform, it.ID, s.Score, s.Reason); err != nil {
			continue
		}
		written++
	}
	return written, nil
}

// loadPreference 汇总用户的推荐偏好：记忆库兴趣画像 + 手写关心/不关心词 + 反馈习得主题。
func (a *App) loadPreference() feed.HotScoreInput {
	s := a.loadSettings()
	in := feed.HotScoreInput{
		InterestWords: s.InterestTopics,
		BlockedWords:  s.BlockedTopics,
	}
	if s.FeedUseInterest {
		if p, err := feed.LoadInterest(a.db, 12); err == nil {
			in.Profile = p
		}
	}
	if weights, err := (&feed.PreferenceStore{DB: a.db}).TokenWeights(); err == nil {
		in.TokenWeights = weights
	}
	return in
}

// TodayPicks 保留给旧接口，等价于整合视图。
func (a *App) TodayPicks() ([]feed.HotMixEntry, error) {
	return a.TodayIntegrated()
}

// HotClusters 返回跨平台聚合后的热点事件。
// 同一事件在 5 个平台上榜时只出现一次，并注明覆盖平台数。
func (a *App) HotClusters(minPlatforms int) ([]feed.HotCluster, error) {
	if err := a.ensureDB(); err != nil {
		return nil, err
	}
	items, err := a.hotStore().AllItems(30)
	if err != nil {
		return nil, err
	}
	clusters := feed.ClusterHot(items, feed.ClusterOptions{})
	if minPlatforms <= 0 {
		return clusters, nil
	}
	kept := make([]feed.HotCluster, 0, len(clusters))
	for _, c := range clusters {
		if len(c.Platforms) >= minPlatforms {
			kept = append(kept, c)
		}
	}
	return kept, nil
}

// TodayIntegrated 是「推荐」视图：只从热榜按权重生成。
// 订阅长文在「精选」页单独查看，不混入这里的推荐。
func (a *App) TodayIntegrated() ([]feed.HotMixEntry, error) {
	if err := a.ensureDB(); err != nil {
		return nil, err
	}
	out := []feed.HotMixEntry{}
	muted, _ := (&feed.PreferenceStore{DB: a.db}).MutedSet("hot")

	// 跨平台热点事件，按评分（含兴趣/偏好加权）排序
	if clusters, err := a.HotClusters(1); err == nil {
		for _, c := range clusters {
			if isHotClusterMuted(c, muted) {
				continue
			}
			out = append(out, feed.HotMixEntry{
				Kind:     "hot",
				Title:    c.Title,
				Source:   clusterSource(c),
				URL:      c.URL,
				Reason:   c.Reason,
				Score:    c.Score,
				Platform: strings.Join(c.Platforms, ","),
				Rank:     c.BestRank,
			})
		}
	}

	sortByScore(out)
	if len(out) > 40 {
		out = out[:40]
	}
	return out, nil
}

// isHotClusterMuted 判断聚合事件里是否所有成员都被静音。
func isHotClusterMuted(c feed.HotCluster, muted map[string]struct{}) bool {
	if len(muted) == 0 || len(c.Members) == 0 {
		return false
	}
	for _, it := range c.Members {
		if _, ok := muted[it.Platform+"|"+it.ID]; !ok {
			return false
		}
	}
	return true
}

func clusterSource(c feed.HotCluster) string {
	if len(c.PlatformNames) == 0 {
		return "热榜"
	}
	if len(c.PlatformNames) == 1 {
		return c.PlatformNames[0]
	}
	return fmt.Sprintf("%d 个平台热议", len(c.PlatformNames))
}

func sortByScore(items []feed.HotMixEntry) {
	for i := 1; i < len(items); i++ {
		for j := i; j > 0 && items[j].Score > items[j-1].Score; j-- {
			items[j], items[j-1] = items[j-1], items[j]
		}
	}
}
