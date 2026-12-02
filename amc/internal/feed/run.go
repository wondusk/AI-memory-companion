package feed

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"amc/internal/llm"
	"amc/internal/textutil"
)

// RunReport 是一次抓取+打分的结果。
type RunReport struct {
	Feeds      int      `json:"feeds"`
	Fetched    int      `json:"fetched"`
	Inserted   int      `json:"inserted"`
	Skipped    int      `json:"skipped"`
	Scored     int      `json:"scored"`
	Shown      int      `json:"shown"`
	Errors     []string `json:"errors"`
	Warnings   []string `json:"warnings"`
	DurationMS int64    `json:"duration_ms"`
}

// Runner 把抓取、粗筛、打分串起来。
type Runner struct {
	Store   *Store
	Client  *llm.Client
	Now     func() time.Time
	Profile InterestProfile
	// 用户显式偏好：手写关心/不关心词 + 反馈习得的主题权重。
	InterestWords []string
	BlockedWords  []string
	TokenWeights  map[string]float64
}

// RunAll 抓取所有启用源。client 可为 nil，此时只入库不打分。
func (r *Runner) RunAll(ctx context.Context, cfg FilterConfig) (RunReport, error) {
	start := time.Now()
	report := RunReport{Errors: []string{}, Warnings: []string{}}
	feeds, err := r.Store.ListFeeds()
	if err != nil {
		return report, err
	}
	now := r.now()
	day := now.Format("2006-01-02")

	for i := range feeds {
		f := &feeds[i]
		if !f.Enabled {
			continue
		}
		report.Feeds++
		items, skipped, err := r.runOne(ctx, f, cfg, now, day)
		report.Fetched += items + skipped
		report.Skipped += skipped
		if err != nil {
			report.Errors = append(report.Errors, fmt.Sprintf("%s：%v", f.Name, err))
			_ = r.Store.MarkFetch(f.ID, false, f.ETag, f.LastModified, err.Error())
			continue
		}
		report.Inserted += items
	}

	if r.Client != nil {
		scored, shown, warns, err := r.scoreAll(day)
		report.Scored = scored
		report.Shown = shown
		report.Warnings = append(report.Warnings, warns...)
		if err != nil {
			report.Warnings = append(report.Warnings, "打分失败："+err.Error())
		}
	} else {
		// 没有云端模型时也要让条目可见：统一按兜底分入库为 scored。
		scored, shown, err := r.fallbackAll()
		report.Scored = scored
		report.Shown = shown
		if err != nil {
			report.Warnings = append(report.Warnings, "入库失败："+err.Error())
		}
		report.Warnings = append(report.Warnings, "未配置 LLM，已用记忆库+源权重+新鲜度做本地排序（接入 API Key 后可获得更准确的点评）")
	}
	report.DurationMS = time.Since(start).Milliseconds()
	return report, nil
}

func (r *Runner) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// runOne 抓取单个源并落库。
func (r *Runner) runOne(ctx context.Context, f *Feed, cfg FilterConfig, now time.Time, day string) (inserted, skipped int, err error) {
	fetcher, ok := FetcherFor(f.Kind)
	if !ok {
		return 0, 0, ErrUnsupported
	}
	used, err := r.Store.CountToday(f.ID, day)
	if err != nil {
		return 0, 0, err
	}
	remaining := f.DailyCap - used
	if remaining <= 0 {
		return 0, 0, nil
	}
	// 不再因为「今天抓过」就整体跳过：源往往白天持续更新，跳过会漏掉晚发的条目。
	// 重复抓取由 ETag / Last-Modified 条件请求兜住（未变化时服务端返回 304，几乎零成本）。
	items, cursor, err := fetcher.Fetch(ctx, f, time.Time{})
	if err != nil {
		return 0, 0, err
	}
	items = DedupByID(items)
	if len(items) > remaining {
		items = items[:remaining]
	}
	// 结构化数据源（早报/诗词/历史）单条正文本来就很短，不能按长文阈值过滤。
	filter := cfg
	if f.Kind == KindJSON && filter.MinChars <= 0 {
		filter.MinChars = 2
	}
	for _, raw := range items {
		norm := Normalize(raw, now)
		if !filter.Pass(norm) {
			skipped++
			continue
		}
		norm.Title = scrub(norm.Title)
		norm.Body = scrub(norm.Body)
		norm.Author = scrub(norm.Author)
		id, added, ierr := r.Store.InsertRaw(f.ID, norm)
		if ierr != nil {
			return inserted, skipped, ierr
		}
		if !added {
			_ = id
			continue
		}
		inserted++
	}
	etag, lastMod := f.ETag, f.LastModified
	if cursor != nil {
		etag, lastMod = cursor.ETag, cursor.LastModified
	}
	if err := r.Store.MarkFetch(f.ID, true, etag, lastMod, ""); err != nil {
		return inserted, skipped, err
	}
	return inserted, skipped, nil
}

// scoreAll 给全部 raw 条目打分并落库。
func (r *Runner) scoreAll(day string) (scored, shown int, warnings []string, err error) {
	feeds, err := r.Store.ListFeeds()
	if err != nil {
		return 0, 0, nil, err
	}
	for i := range feeds {
		f := &feeds[i]
		pending, err := r.Store.RawPending(f.ID, BatchLimit)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s 读取待打分条目失败：%v", f.Name, err))
			continue
		}
		if len(pending) == 0 {
			continue
		}
		result, err := ScoreBatch(r.Client, r.Profile, pending)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s 打分失败，已按 0.4 兜底：%v", f.Name, err))
			result = map[int64]scoreItem{}
		}
		for _, it := range pending {
			s, ok := result[it.ID]
			score := 0.4
			reason := "未获得模型评分"
			tags := []string{}
			if ok {
				score = s.Score * f.Weight
				if score > 1 {
					score = 1
				}
				reason = s.Reason
				tags = s.Tags
			}
			status := StatusScored
			if score >= f.MinScore {
				status = StatusShown
				shown++
			}
			if err := r.Store.SetScore(it.ID, score, reason, tags, status); err != nil {
				warnings = append(warnings, fmt.Sprintf("写入评分失败：%v", err))
				continue
			}
			scored++
		}
	}
	return scored, shown, warnings, nil
}

// fallbackAll 在没有模型时按兜底分放行全部待处理条目。
// fallbackAll 在没有云端模型时用本地打分器排序。
// 依据记忆库兴趣画像 + 源权重 + 新鲜度，保证不配 API Key 也能按相关性看。
func (r *Runner) fallbackAll() (scored, shown int, err error) {
	feeds, err := r.Store.ListFeeds()
	if err != nil {
		return 0, 0, err
	}
	now := r.now()
	for i := range feeds {
		f := &feeds[i]
		if _, err := r.Store.RecheckThresholds(f.ID, f.MinScore); err != nil {
			return scored, shown, err
		}
		pending, err := r.Store.RawPending(f.ID, 500)
		if err != nil {
			return scored, shown, err
		}
		if len(pending) == 0 {
			continue
		}
		local := NewLocalScorer(r.Profile, ParseFilter(f.Config).Keywords).
			WithPreference(r.InterestWords, r.BlockedWords, r.TokenWeights)
		for _, it := range pending {
			score, reason := local.Score(it, f.Weight, now)
			status := StatusScored
			if score >= f.MinScore {
				status = StatusShown
				shown++
			}
			if err := r.Store.SetScore(it.ID, score, reason, nil, status); err != nil {
				return scored, shown, err
			}
			scored++
		}
	}
	return scored, shown, nil
}

// scrub 对抓到的外部文本做 PII 脱敏（复用全局规则）。
var scrub = func(s string) string { return s }

// SetScrubber 注入脱敏函数，避免 feed 包直接依赖上层组装。
func SetScrubber(fn func(string) string) {
	if fn != nil {
		scrub = fn
	}
}

// TopShown 返回某天分数最高的若干条，供每日通知使用。
func TopShown(db *sql.DB, day string, limit int) ([]Item, error) {
	s := &Store{DB: db}
	items, err := s.ListItems(day, 0, 0, 200)
	if err != nil {
		return nil, err
	}
	SortByScore(items)
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	return items, nil
}

// Brief 生成每日通知正文。
func Brief(items []Item) (title, body string) {
	if len(items) == 0 {
		return "", ""
	}
	titles := make([]string, 0, 3)
	for i, it := range items {
		if i >= 3 {
			break
		}
		t := strings.TrimSpace(it.Title)
		if t == "" {
			t = it.FeedName
		}
		titles = append(titles, textutil.Truncate(t, 30, "…"))
	}
	title = fmt.Sprintf("今日精选 %d 条", len(items))
	body = strings.Join(titles, "；")
	if len(items) > 3 {
		body += " 等"
	}
	return title, body
}

// Promote 把一条精选转成记忆片段文本，交由现有整合管线处理。
func Promote(it *Item) (text, sourceKey string) {
	header := it.Title
	if it.FeedName != "" {
		header = "来源：" + it.FeedName + "｜" + header
	}
	if it.URL != "" {
		header += "\n链接：" + it.URL
	}
	text = header + "\n\n" + it.Body
	if it.Reason != "" {
		text += "\n\n筛选理由：" + it.Reason
	}
	return text, fmt.Sprintf("feed:%d", it.ID)
}

// ParseFilter 从 JSON 配置里读粗筛规则。
func ParseFilter(raw string) FilterConfig {
	var cfg struct {
		Keywords []string `json:"keywords"`
		Blocked  []string `json:"blocked"`
		MinChars int      `json:"min_chars"`
	}
	_ = json.Unmarshal([]byte(raw), &cfg)
	return FilterConfig{Keywords: cfg.Keywords, Blocked: cfg.Blocked, MinChars: cfg.MinChars}
}

// SortFeeds 按状态排序：错误优先，便于用户发现问题源。
func SortFeeds(feeds []Feed) {
	sort.SliceStable(feeds, func(i, j int) bool {
		ai, aj := feeds[i].LastStatus, feeds[j].LastStatus
		if (ai == "error") != (aj == "error") {
			return ai == "error"
		}
		return feeds[i].ID < feeds[j].ID
	})
}
