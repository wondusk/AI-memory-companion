package feed

import (
	"context"
	"fmt"
	"sort"
	"time"
)

// TestResult 是「检测此源」的结果。
type TestResult struct {
	OK       bool     `json:"ok"`
	Count    int      `json:"count"`
	Error    string   `json:"error"`
	Samples  []string `json:"samples"`
	Kind     string   `json:"kind"`
	Resolved string   `json:"resolved"`
}

// Test 抓取一次但不落库，用于添加源之前的连通性检测。
func Test(ctx context.Context, f *Feed) TestResult {
	res := TestResult{Kind: f.Kind}
	if err := f.Validate(); err != nil {
		res.Error = err.Error()
		return res
	}
	fetcher, ok := FetcherFor(f.Kind)
	if !ok {
		res.Error = ErrUnsupported.Error()
		return res
	}
	f.ETag, f.LastModified = "", ""
	// 公共 RSSHub 实例首次抓取可能较慢（含反向抓取上游），给足时间并重试一次。
	items, err := testFetch(ctx, fetcher, f)
	if err != nil {
		time.Sleep(1500 * time.Millisecond)
		items, err = testFetch(ctx, fetcher, f)
	}
	if err != nil {
		res.Error = err.Error()
		return res
	}
	res.OK = true
	res.Count = len(items)
	res.Resolved = f.URL
	for i, it := range items {
		if i >= 3 {
			break
		}
		res.Samples = append(res.Samples, it.Title)
	}
	return res
}

func testFetch(ctx context.Context, fetcher Fetcher, f *Feed) ([]Fetched, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	items, _, err := fetcher.Fetch(ctx, f, time.Time{})
	return items, err
}

// Health 汇总各源的健康状态，供设置页展示与失效提示。
type Health struct {
	FeedID    int64  `json:"feed_id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Status    string `json:"status"`
	Error     string `json:"error"`
	LastFetch string `json:"last_fetch_at"`
	Today     int    `json:"today"`
	Stale     bool   `json:"stale"`
}

// HealthReport 返回全部源的健康状态；超过 staleHours 未成功抓取的标记为过期。
func HealthReport(s *Store, now time.Time, staleHours int) ([]Health, error) {
	if staleHours <= 0 {
		staleHours = 48
	}
	feeds, err := s.ListFeeds()
	if err != nil {
		return nil, err
	}
	today := now.Format("2006-01-02")
	counts, err := s.DaySummary(today)
	if err != nil {
		counts = map[int64]int{}
	}
	out := make([]Health, 0, len(feeds))
	for _, f := range feeds {
		h := Health{
			FeedID: f.ID, Name: f.Name, Kind: f.Kind,
			Status: f.LastStatus, Error: f.LastError,
			LastFetch: f.LastFetchAt, Today: counts[f.ID],
		}
		if h.Status == "" {
			h.Status = "never"
		}
		if f.LastFetchAt == "" {
			h.Stale = f.Enabled
		} else if t, err := time.Parse("2006-01-02T15:04:05", f.LastFetchAt); err == nil {
			h.Stale = f.Enabled && now.Sub(t) > time.Duration(staleHours)*time.Hour
		}
		out = append(out, h)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if (out[i].Status == "error") != (out[j].Status == "error") {
			return out[i].Status == "error"
		}
		if out[i].Stale != out[j].Stale {
			return out[i].Stale
		}
		return out[i].FeedID < out[j].FeedID
	})
	return out, nil
}

// AlertText 把健康问题转成一条通知文案；无问题时返回空串。
func AlertText(report []Health) string {
	var broken, stale, empty []string
	for _, h := range report {
		switch {
		case h.Status == "error":
			broken = append(broken, h.Name)
		case h.Stale:
			stale = append(stale, h.Name)
		case h.Today == 0 && h.Status == "ok":
			empty = append(empty, h.Name)
		}
	}
	switch {
	case len(broken) > 0 && len(stale) > 0:
		return fmt.Sprintf("%d 个源抓取失败，%d 个源长时间没有更新", len(broken), len(stale))
	case len(broken) > 0:
		return fmt.Sprintf("%d 个信息源抓取失败：%s", len(broken), joinNames(broken))
	case len(stale) > 0:
		return fmt.Sprintf("%d 个信息源长时间没有更新：%s", len(stale), joinNames(stale))
	case len(empty) > 0:
		return fmt.Sprintf("%d 个信息源今天没有新内容：%s", len(empty), joinNames(empty))
	}
	return ""
}

func joinNames(names []string) string {
	if len(names) > 3 {
		names = append(names[:3:3], "等")
	}
	out := ""
	for i, n := range names {
		if i > 0 {
			out += "、"
		}
		out += n
	}
	return out
}
