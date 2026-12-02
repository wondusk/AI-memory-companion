package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"amc/internal/feed"
	"amc/internal/llm"
	"amc/internal/logging"
	"amc/internal/memory"
	"amc/internal/notify"
	"amc/internal/pipeline"
	"amc/internal/privacy"
	"amc/internal/schedule"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// FeedView 是订阅源的展示结构。
type FeedView struct {
	feed.Feed
	Today int `json:"today"`
}

// FeedItemInput 是前端新增/修改订阅源的入参。
type FeedItemInput struct {
	ID       int64   `json:"id"`
	Kind     string  `json:"kind"`
	Name     string  `json:"name"`
	URL      string  `json:"url"`
	Config   string  `json:"config_json"`
	Enabled  bool    `json:"enabled"`
	MinScore float64 `json:"min_score"`
	DailyCap int     `json:"daily_cap"`
	Weight   float64 `json:"weight"`
}

func (a *App) feedStore() *feed.Store {
	return &feed.Store{DB: a.db}
}

// ListFeeds 返回全部订阅源及今日条数。
func (a *App) ListFeeds() ([]FeedView, error) {
	if err := a.ensureDB(); err != nil {
		return nil, err
	}
	s := a.feedStore()
	feeds, err := s.ListFeeds()
	if err != nil {
		return nil, err
	}
	counts, err := s.DaySummary(time.Now().Format("2006-01-02"))
	if err != nil {
		counts = map[int64]int{}
	}
	feed.SortFeeds(feeds)
	out := make([]FeedView, 0, len(feeds))
	for _, f := range feeds {
		out = append(out, FeedView{Feed: f, Today: counts[f.ID]})
	}
	return out, nil
}

// CreateFeed 新增订阅源，返回落库后的记录。
func (a *App) CreateFeed(in FeedItemInput) (feed.Feed, error) {
	if err := a.ensureDB(); err != nil {
		return feed.Feed{}, err
	}
	f := feed.Feed{
		Kind: in.Kind, Name: in.Name, URL: in.URL, Config: in.Config,
		Enabled: true, MinScore: in.MinScore, DailyCap: in.DailyCap, Weight: in.Weight,
	}
	if in.ID == 0 && !in.Enabled {
		f.Enabled = true
	}
	if err := a.feedStore().CreateFeed(&f); err != nil {
		return feed.Feed{}, err
	}
	return f, nil
}

// UpdateFeed 更新订阅源。
func (a *App) UpdateFeed(in FeedItemInput) (feed.Feed, error) {
	if err := a.ensureDB(); err != nil {
		return feed.Feed{}, err
	}
	s := a.feedStore()
	f, err := s.GetFeed(in.ID)
	if err != nil || f == nil {
		return feed.Feed{}, fmt.Errorf("订阅源 %d 不存在", in.ID)
	}
	f.Kind, f.Name, f.URL, f.Config = in.Kind, in.Name, in.URL, in.Config
	f.Enabled, f.MinScore, f.DailyCap, f.Weight = in.Enabled, in.MinScore, in.DailyCap, in.Weight
	if err := s.UpdateFeed(f); err != nil {
		return feed.Feed{}, err
	}
	return *f, nil
}

// DeleteFeed 删除订阅源及其条目。
func (a *App) DeleteFeed(id int64) (bool, error) {
	if err := a.ensureDB(); err != nil {
		return false, err
	}
	return true, a.feedStore().DeleteFeed(id)
}

// TestFeed 检测地址是否可抓取，不落库。
func (a *App) TestFeed(kind, url, configJSON string) feed.TestResult {
	f := &feed.Feed{Kind: kind, Name: url, URL: url, Config: configJSON, Enabled: true}
	return feed.Test(context.Background(), f)
}

// FeedCatalog 返回内置源目录与 RSSHub 路由模板，供设置页展示。
type FeedCatalog struct {
	Presets []feed.Preset      `json:"presets"`
	Routes  []feed.RSSHubRoute `json:"routes"`
}

// FeedCatalogInfo 获取内置源目录。
func (a *App) FeedCatalogInfo() FeedCatalog {
	return FeedCatalog{Presets: feed.Presets, Routes: feed.RSSHubRoutes}
}

// AddPresetFeed 一键添加内置源；先做一次真实抓取检测，失败则不入库。
func (a *App) AddPresetFeed(url, name string) (feed.TestResult, error) {
	return a.AddPreset(feed.Preset{Name: name, URL: url, Kind: feed.KindRSS})
}

// AddPreset 按内置源定义添加：JSON 数据源会带上映射预设与类型。
func (a *App) AddPreset(p feed.Preset) (feed.TestResult, error) {
	if err := a.ensureDB(); err != nil {
		return feed.TestResult{}, err
	}
	kind := p.Kind
	if kind == "" {
		kind = feed.KindRSS
	}
	config := p.ConfigJSON()
	test := feed.Test(context.Background(), &feed.Feed{
		Kind: kind, Name: p.Name, URL: p.URL, Config: config, Enabled: true,
	})
	if !test.OK {
		return test, nil
	}
	feeds, err := a.feedStore().ListFeeds()
	if err != nil {
		return test, err
	}
	for _, f := range feeds {
		if f.URL == p.URL {
			return test, fmt.Errorf("这个源已经添加过了")
		}
	}
	f := feed.Feed{Kind: kind, Name: p.Name, URL: p.URL, Config: config, Enabled: true}
	if err := a.feedStore().CreateFeed(&f); err != nil {
		return test, err
	}
	return test, nil
}

// RunFeedNow 手动触发一次抓取与打分。
func (a *App) RunFeedNow() (feed.RunReport, error) {
	if err := a.ensureDB(); err != nil {
		return feed.RunReport{}, err
	}
	if !a.feedMu.TryLock() {
		return feed.RunReport{
			Errors:   []string{},
			Warnings: []string{"订阅源正在抓取中，请稍候"},
		}, nil
	}
	defer a.feedMu.Unlock()
	return a.runFeed()
}

func (a *App) runFeed() (feed.RunReport, error) {
	feeds, err := a.feedStore().ListFeeds()
	if err != nil {
		return feed.RunReport{}, err
	}
	if len(feeds) == 0 {
		return feed.RunReport{Warnings: []string{"还没有配置信息源"}}, nil
	}
	profile := feed.InterestProfile{}
	if a.loadSettings().FeedUseInterest {
		if p, err := feed.LoadInterest(a.db, 12); err == nil {
			profile = p
		}
	}
	pref := a.loadPreference()
	profile.InterestWords = pref.InterestWords
	profile.BlockedWords = pref.BlockedWords
	client := a.llmClient()
	var taskClient *llm.Client
	if client != nil {
		taskClient = client.WithTask("feed")
	}
	runner := &feed.Runner{
		Store: a.feedStore(), Client: taskClient, Profile: profile,
		InterestWords: pref.InterestWords, BlockedWords: pref.BlockedWords, TokenWeights: pref.TokenWeights,
	}
	report, err := runner.RunAll(context.Background(), feed.FilterConfig{})
	if report.Shown > 0 {
		memory.InvalidateSearchCache()
	}
	return report, err
}

// FeedItems 返回某天的精选条目。
func (a *App) FeedItems(dateStr string, minScore float64, feedID int64) ([]feed.Item, error) {
	if err := a.ensureDB(); err != nil {
		return nil, err
	}
	day, err := parseDate(dateStr)
	if err != nil {
		return nil, err
	}
	if minScore <= 0 {
		minScore = 0
	}
	items, err := a.feedStore().ListItems(day.Format("2006-01-02"), minScore, feedID, 100)
	if err != nil {
		return nil, err
	}
	feed.SortByScore(items)
	return items, nil
}

// SearchFeedItems 在精选条目里搜索。
func (a *App) SearchFeedItems(query string) ([]feed.Item, error) {
	if err := a.ensureDB(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(query) == "" {
		return []feed.Item{}, nil
	}
	return a.feedStore().Search(query, 50)
}

// FeedFeedback 记录「有用/没用」。
// 除了微调源权重，还会把该条目的主题词写入偏好（有用 +、没用 −），
// 并把「没用」的条目记成可恢复的静音项，而不是永久隐藏。
func (a *App) FeedFeedback(itemID int64, useful bool) (bool, error) {
	if err := a.ensureDB(); err != nil {
		return false, err
	}
	s := a.feedStore()
	item, err := s.GetItem(itemID)
	if err != nil || item == nil {
		return false, fmt.Errorf("条目 %d 不存在", itemID)
	}
	if err := s.AdjustWeight(item.FeedID, useful); err != nil {
		return false, err
	}
	pref := &feed.PreferenceStore{DB: a.db}
	delta := 0.15
	if !useful {
		delta = -0.15
	}
	_ = pref.NudgeTokens(feed.TopTokens(item.Title+"\n"+item.Body, 6), delta)
	if !useful {
		if err := pref.Mute("feed", fmt.Sprint(item.ID), item.Title); err != nil {
			return false, err
		}
		return true, s.SetStatus(itemID, feed.StatusMuted)
	}
	// 之前如果被静音过，现在点「有用」就当恢复。
	_ = pref.Unmute("feed", fmt.Sprint(item.ID))
	return true, nil
}

// HotFeedback 对一条热榜做「有用/没用」，与订阅共用偏好与静音机制。
// ref 形如 "platform|external_id"。
func (a *App) HotFeedback(platform, externalID string, title string, useful bool) (bool, error) {
	if err := a.ensureDB(); err != nil {
		return false, err
	}
	pref := &feed.PreferenceStore{DB: a.db}
	ref := platform + "|" + externalID
	delta := 0.15
	if !useful {
		delta = -0.15
	}
	_ = pref.NudgeTokens(feed.TopTokens(title, 6), delta)
	if !useful {
		return true, pref.Mute("hot", ref, title)
	}
	return true, pref.Unmute("hot", ref)
}

// RestoreMuted 恢复一条被静音的内容，让它重新出现在精选/推荐里。
func (a *App) RestoreMuted(kind, ref string) (bool, error) {
	if err := a.ensureDB(); err != nil {
		return false, err
	}
	pref := &feed.PreferenceStore{DB: a.db}
	if kind == "feed" {
		var id int64
		if _, err := fmt.Sscan(ref, &id); err == nil {
			_ = a.feedStore().SetStatus(id, feed.StatusShown)
		}
	}
	return true, pref.Unmute(kind, ref)
}

// MutedList 返回某类（feed/hot）被静音的内容清单。
func (a *App) MutedList(kind string) ([]feed.MutedRef, error) {
	if err := a.ensureDB(); err != nil {
		return nil, err
	}
	return (&feed.PreferenceStore{DB: a.db}).Muted(kind)
}

// PromoteFeedItem 把一条精选存入记忆库：写片段并立即整合。
func (a *App) PromoteFeedItem(itemID int64) (int, error) {
	if err := a.ensureDB(); err != nil {
		return 0, err
	}
	s := a.feedStore()
	item, err := s.GetItem(itemID)
	if err != nil || item == nil {
		return 0, fmt.Errorf("条目 %d 不存在", itemID)
	}
	existing, persons, err := loadPlaceholders(a.db)
	if err != nil {
		return 0, err
	}
	text, _ := feed.Promote(item)
	masked, _ := maskAndSave(a.db, text, persons, existing)
	ts := time.Now().Format("2006-01-02T15:04:05")
	res, err := a.db.Exec(
		"INSERT INTO segment(ts_start, ts_end, text_masked, source, source_item_id) VALUES (?, ?, ?, 'feed', ?)",
		ts, ts, masked, itemID)
	if err != nil {
		return 0, err
	}
	segID, _ := res.LastInsertId()
	_ = segID
	client := a.llmClient()
	if client == nil {
		// 没配置模型时不尝试整合：片段已入库，夜间任务会处理。
		if err := s.SetItemNodeIDs(itemID, nil); err != nil {
			return 0, err
		}
		return 0, nil
	}
	before, err := a.nodeIDsForDay(ts[:10])
	if err != nil {
		return 0, err
	}
	if _, err := pipeline.ConsolidateDay(a.db, client.WithTask("feed"), ts[:10], 1); err != nil {
		// 片段已经写入，夜间任务会重试整合；不要把这种情况报成失败。
		logging.Warn("精选条目 %d 已入库，但立即整合失败：%v", itemID, err)
		if err := s.SetItemNodeIDs(itemID, nil); err != nil {
			return 0, err
		}
		return 0, nil
	}
	after, err := a.nodeIDsForDay(ts[:10])
	if err != nil {
		return 0, err
	}
	var newIDs []int64
	for id := range after {
		if _, ok := before[id]; !ok {
			newIDs = append(newIDs, id)
		}
	}
	if err := s.SetItemNodeIDs(itemID, newIDs); err != nil {
		return len(newIDs), err
	}
	memory.InvalidateSearchCache()
	return len(newIDs), nil
}

func (a *App) nodeIDsForDay(day string) (map[int64]struct{}, error) {
	rows, err := a.db.Query(`SELECT id FROM node WHERE substr(created_at,1,10)=?`, day)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]struct{}{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = struct{}{}
	}
	return out, rows.Err()
}

// FeedStatus 返回源健康状态。
func (a *App) FeedStatus() ([]feed.Health, error) {
	if err := a.ensureDB(); err != nil {
		return nil, err
	}
	return feed.HealthReport(a.feedStore(), time.Now(), 48)
}

// OpenURL 用系统浏览器打开精选条目原文。
func (a *App) OpenURL(rawURL string) error {
	rawURL = strings.TrimSpace(rawURL)
	if !strings.HasPrefix(rawURL, "http://") && !strings.HasPrefix(rawURL, "https://") {
		return fmt.Errorf("只支持打开 http/https 链接")
	}
	if a.ctx == nil {
		return fmt.Errorf("应用尚未启动")
	}
	runtime.BrowserOpenURL(a.ctx, rawURL)
	return nil
}

// ===== 定时任务 =====

func (a *App) startFeedRunner() {
	s := a.loadSettings()
	hour, minute, ok := schedule.ParseTime(s.FeedBriefTime)
	if !ok {
		hour, minute = 8, 30
	}
	runner := schedule.New(hour, minute, s.FeedEnabled)
	runner.Start(func() { a.feedDailyJob() })
	a.feedMu.Lock()
	a.feedRunner = runner
	a.feedMu.Unlock()
}

func (a *App) updateFeedRunner(s Settings) {
	hour, minute, ok := schedule.ParseTime(s.FeedBriefTime)
	if !ok {
		hour, minute = 8, 30
	}
	a.feedMu.Lock()
	runner := a.feedRunner
	a.feedMu.Unlock()
	if runner != nil {
		runner.Update(hour, minute, s.FeedEnabled)
	}
}

// feedDailyJob 抓取 → 打分 → 推送一条每日精选。
func (a *App) feedDailyJob() {
	s := a.loadSettings()
	if !s.FeedEnabled {
		return
	}
	a.feedMu.Lock()
	report, err := a.runFeed()
	a.feedMu.Unlock()
	if err != nil {
		logging.Warn("信息源抓取失败：%v", err)
	}
	if len(report.Errors) > 0 {
		logging.Warn("信息源抓取有 %d 个失败：%s", len(report.Errors), strings.Join(report.Errors, "；"))
	}

	yesterday := time.Now().AddDate(0, 0, -1).Format("2006-01-02")
	items, err := feed.TopShown(a.db, yesterday, 5)
	if err != nil {
		logging.Warn("读取精选失败：%v", err)
		return
	}
	if len(items) == 0 {
		items, _ = feed.TopShown(a.db, time.Now().Format("2006-01-02"), 5)
	}
	if s.FeedDailyPush {
		if title, body := feed.Brief(items); title != "" {
			if err := notify.Send(title, body); err != nil {
				logging.Warn("发送精选通知失败：%v", err)
			}
		}
	}
	if health, err := feed.HealthReport(a.feedStore(), time.Now(), 48); err == nil {
		if text := feed.AlertText(health); text != "" {
			_ = notify.Send("信息源需要关注", text)
		}
	}
}

// FeedDailyBrief 手动生成今日精选通知（供前端按钮使用）。
func (a *App) FeedDailyBrief() (string, error) {
	if err := a.ensureDB(); err != nil {
		return "", err
	}
	day := time.Now().Format("2006-01-02")
	items, err := feed.TopShown(a.db, day, 5)
	if err != nil {
		return "", err
	}
	if len(items) == 0 {
		items, _ = feed.TopShown(a.db, time.Now().AddDate(0, 0, -1).Format("2006-01-02"), 5)
	}
	title, body := feed.Brief(items)
	if title == "" {
		return "", nil
	}
	if err := notify.Send(title, body); err != nil {
		return "", err
	}
	return title, nil
}

func init() {
	feed.SetScrubber(privacy.ScrubPII)
}

// FeedFilterView 是一个源的粗筛规则。
type FeedFilterView struct {
	FeedID   int64    `json:"feed_id"`
	Name     string   `json:"name"`
	Keywords []string `json:"keywords"`
	Blocked  []string `json:"blocked"`
	MinChars int      `json:"min_chars"`
}

// FeedFilters 返回各源的过滤规则。
func (a *App) FeedFilters() ([]FeedFilterView, error) {
	if err := a.ensureDB(); err != nil {
		return nil, err
	}
	feeds, err := a.feedStore().ListFeeds()
	if err != nil {
		return nil, err
	}
	out := make([]FeedFilterView, 0, len(feeds))
	for _, f := range feeds {
		cfg := feed.ParseFilter(f.Config)
		out = append(out, FeedFilterView{
			FeedID: f.ID, Name: f.Name,
			Keywords: cfg.Keywords, Blocked: cfg.Blocked, MinChars: cfg.MinChars,
		})
	}
	return out, nil
}

// SetFeedFilter 保存某个源的关键词/屏蔽词；留空表示不过滤。
func (a *App) SetFeedFilter(feedID int64, keywords, blocked []string) (bool, error) {
	if err := a.ensureDB(); err != nil {
		return false, err
	}
	s := a.feedStore()
	f, err := s.GetFeed(feedID)
	if err != nil {
		return false, err
	}
	if f == nil {
		return false, fmt.Errorf("订阅源 %d 不存在", feedID)
	}
	payload, err := json.Marshal(map[string]any{
		"keywords": cleanList(keywords),
		"blocked":  cleanList(blocked),
	})
	if err != nil {
		return false, err
	}
	f.Config = string(payload)
	if f.ProviderName() != "" {
		f.Config = withProvider(string(payload), f.ProviderName())
	}
	return true, s.UpdateFeed(f)
}

func cleanList(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		if t := strings.TrimSpace(s); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// withProvider 把已有的 provider 写回配置，避免被关键词覆盖掉。
func withProvider(config, provider string) string {
	var m map[string]any
	if err := json.Unmarshal([]byte(config), &m); err != nil || m == nil {
		m = map[string]any{}
	}
	m["provider"] = provider
	b, err := json.Marshal(m)
	if err != nil {
		return config
	}
	return string(b)
}
