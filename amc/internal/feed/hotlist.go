// 热榜抓取：各平台公开的榜单接口。只做普通 HTTP 请求，不绕过登录态。
package feed

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"amc/internal/config"
	"amc/internal/llm"
	"amc/internal/privacy"
	"amc/internal/safego"
	"amc/internal/textutil"
)

// HotItem 是热榜上的一条。
type HotItem struct {
	Platform string  `json:"platform"`
	Name     string  `json:"name"`
	Rank     int     `json:"rank"`
	ID       string  `json:"external_id"`
	Title    string  `json:"title"`
	URL      string  `json:"url"`
	Summary  string  `json:"summary"`
	Heat     string  `json:"heat"`
	Fetched  string  `json:"fetched_at"`
	Score    float64 `json:"score"`
	Reason   string  `json:"reason"`
}

// HotPlatform 是一个热榜平台的状态。
type HotPlatform struct {
	Key       string `json:"key"`
	Name      string `json:"name"`
	Enabled   bool   `json:"enabled"`
	LastFetch string `json:"last_fetch_at"`
	Status    string `json:"last_status"`
	Error     string `json:"last_error"`
	Count     int    `json:"item_count"`
}

// hotSource 描述一个平台的抓取方式。
type hotSource struct {
	Key     string
	Name    string
	URL     string
	Referer string
	// Parse 把响应体解析成条目（按榜单顺序）。
	Parse func(raw []byte) ([]HotItem, error)
}

const hotUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 " +
	"(KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0"

// hotSources 是内置的平台清单；顺序即界面顺序。
var hotSources = []hotSource{
	{"bing", "必应热搜", "https://cn.bing.com/hp/api/v1/carousel?format=json", "https://cn.bing.com/", parseBingHot},
	{"baidu", "百度热搜", "https://top.baidu.com/api/board?platform=pc&tab=realtime", "https://top.baidu.com/", parseBaiduHot},
	{"zhihu", "知乎热榜", "https://api.zhihu.com/topstory/hot-lists/total?limit=50", "https://www.zhihu.com/", parseZhihuHot},
	{"bilibili", "B站排行", "https://api.bilibili.com/x/web-interface/ranking/v2?rid=0&type=all", "https://www.bilibili.com/", parseBilibiliHot},
	{"toutiao", "头条热榜", "https://www.toutiao.com/hot-event/hot-board/?origin=toutiao_pc", "https://www.toutiao.com/", parseToutiaoHot},
	{"douyin", "抖音热榜", "https://www.douyin.com/aweme/v1/web/hot/search/list/", "https://www.douyin.com/", parseDouyinHot},
	{"douban", "豆瓣在映", "https://m.douban.com/rexxar/api/v2/subject_collection/movie_showing/items?start=0&count=20", "https://m.douban.com/", parseDoubanHot},
}

func hotSourceFor(key string) (hotSource, bool) {
	for _, s := range hotSources {
		if s.Key == key {
			return s, true
		}
	}
	return hotSource{}, false
}

// HotStore 负责 hot_platform / hot_item 的读写。
type HotStore struct{ DB *sql.DB }

// ListPlatforms 返回平台状态，未抓过的补成默认值。
func (s *HotStore) ListPlatforms() ([]HotPlatform, error) {
	rows, err := s.DB.Query(`SELECT key, name, enabled, COALESCE(last_fetch_at,''), last_status, last_error, item_count FROM hot_platform`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	saved := map[string]HotPlatform{}
	for rows.Next() {
		var p HotPlatform
		var enabled int
		if err := rows.Scan(&p.Key, &p.Name, &enabled, &p.LastFetch, &p.Status, &p.Error, &p.Count); err != nil {
			return nil, err
		}
		p.Enabled = enabled == 1
		saved[p.Key] = p
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]HotPlatform, 0, len(hotSources))
	for _, def := range hotSources {
		if p, ok := saved[def.Key]; ok {
			p.Name = def.Name
			out = append(out, p)
			continue
		}
		out = append(out, HotPlatform{Key: def.Key, Name: def.Name, Enabled: true, Status: "never"})
	}
	return out, nil
}

// SetEnabled 开启/关闭某平台。
func (s *HotStore) SetEnabled(key string, enabled bool) error {
	_, err := s.DB.Exec(`INSERT INTO hot_platform(key, name, enabled) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET enabled=excluded.enabled`,
		key, nameOfPlatform(key), boolInt(enabled))
	return err
}

func nameOfPlatform(key string) string {
	if src, ok := hotSourceFor(key); ok {
		return src.Name
	}
	return key
}

// Save 用一次抓取结果整体替换该平台条目。
func (s *HotStore) Save(key string, items []HotItem) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().Format("2006-01-02T15:04:05")
	// 重新抓取前保留已有点评，避免每两小时把「为什么值得看」清空。
	scores := map[string][2]any{}
	if rows, err := tx.Query("SELECT external_id, score, reason FROM hot_item WHERE platform=?", key); err == nil {
		for rows.Next() {
			var id, reason string
			var score float64
			if rows.Scan(&id, &score, &reason) == nil {
				scores[id] = [2]any{score, reason}
			}
		}
		rows.Close()
	}
	if _, err := tx.Exec("DELETE FROM hot_item WHERE platform=?", key); err != nil {
		return err
	}
	for i := range items {
		if prev, ok := scores[items[i].ID]; ok {
			if items[i].Score == 0 {
				items[i].Score = prev[0].(float64)
			}
			if items[i].Reason == "" {
				items[i].Reason = prev[1].(string)
			}
		}
	}
	for _, it := range items {
		if _, err := tx.Exec(`INSERT OR REPLACE INTO hot_item
			(platform, rank, external_id, title, url, summary, heat, fetched_at, score, reason)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			key, it.Rank, it.ID, it.Title, it.URL, it.Summary, it.Heat, now, it.Score, it.Reason); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT INTO hot_platform(key, name, enabled, last_fetch_at, last_status, last_error, item_count)
		VALUES (?, ?, 1, ?, 'ok', '', ?)
		ON CONFLICT(key) DO UPDATE SET last_fetch_at=excluded.last_fetch_at,
			last_status='ok', last_error='', item_count=excluded.item_count`,
		key, nameOfPlatform(key), now, len(items)); err != nil {
		return err
	}
	return tx.Commit()
}

// MarkError 记录失败。
func (s *HotStore) MarkError(key string, cause error) error {
	msg := ""
	if cause != nil {
		msg = textutil.Truncate(cause.Error(), 300, "…")
	}
	_, err := s.DB.Exec(`INSERT INTO hot_platform(key, name, enabled, last_status, last_error)
		VALUES (?, ?, 1, 'error', ?)
		ON CONFLICT(key) DO UPDATE SET last_status='error', last_error=excluded.last_error`,
		key, nameOfPlatform(key), msg)
	return err
}

// Items 返回某平台当前榜单。
func (s *HotStore) Items(key string) ([]HotItem, error) {
	rows, err := s.DB.Query(`SELECT platform, rank, external_id, title, url, summary, heat, fetched_at, score, reason
		FROM hot_item WHERE platform=? ORDER BY rank`, key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HotItem{}
	for rows.Next() {
		var it HotItem
		if err := rows.Scan(&it.Platform, &it.Rank, &it.ID, &it.Title, &it.URL, &it.Summary, &it.Heat, &it.Fetched, &it.Score, &it.Reason); err != nil {
			return nil, err
		}
		it.Name = nameOfPlatform(it.Platform)
		out = append(out, it)
	}
	return out, rows.Err()
}

// AllItems 返回全部已启用平台的条目，供打分使用。
func (s *HotStore) AllItems(limitPerPlatform int) ([]HotItem, error) {
	if limitPerPlatform <= 0 {
		limitPerPlatform = 30
	}
	rows, err := s.DB.Query(`
		SELECT i.platform, i.rank, i.external_id, i.title, i.url, i.summary, i.heat, i.fetched_at, i.score, i.reason
		FROM hot_item i JOIN hot_platform p ON p.key=i.platform
		WHERE p.enabled=1 AND i.rank <= ?
		ORDER BY i.platform, i.rank`, limitPerPlatform)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HotItem{}
	for rows.Next() {
		var it HotItem
		if err := rows.Scan(&it.Platform, &it.Rank, &it.ID, &it.Title, &it.URL, &it.Summary, &it.Heat, &it.Fetched, &it.Score, &it.Reason); err != nil {
			return nil, err
		}
		it.Name = nameOfPlatform(it.Platform)
		out = append(out, it)
	}
	return out, rows.Err()
}

// HotReport 是一次全平台抓取的结果。
type HotReport struct {
	Platforms int      `json:"platforms"`
	Items     int      `json:"items"`
	Errors    []string `json:"errors"`
}

// HotRunner 并发抓取各平台，单平台失败不影响其他。
type HotRunner struct {
	Store *HotStore
}

// Run 抓取指定平台；keys 为空时抓取全部已启用平台。
func (r *HotRunner) Run(ctx context.Context, keys []string) (HotReport, error) {
	report := HotReport{Errors: []string{}}
	platforms, err := r.Store.ListPlatforms()
	if err != nil {
		return report, err
	}
	enabled := map[string]bool{}
	for _, p := range platforms {
		enabled[p.Key] = p.Enabled
	}
	var targets []hotSource
	if len(keys) == 0 {
		for _, s := range hotSources {
			if enabled[s.Key] {
				targets = append(targets, s)
			}
		}
	} else {
		for _, k := range keys {
			if s, ok := hotSourceFor(k); ok {
				targets = append(targets, s)
			}
		}
	}
	report.Platforms = len(targets)
	if len(targets) == 0 {
		return report, nil
	}

	type result struct {
		key   string
		name  string
		items []HotItem
		err   error
	}
	ch := make(chan result, len(targets))
	var wg sync.WaitGroup
	for _, src := range targets {
		wg.Add(1)
		safego.Go("hot-fetch", func() {
			defer wg.Done()
			items, err := fetchHot(ctx, src)
			ch <- result{key: src.Key, name: src.Name, items: items, err: err}
		})
	}
	wg.Wait()
	close(ch)
	for res := range ch {
		if res.err != nil {
			report.Errors = append(report.Errors, fmt.Sprintf("%s：%v", res.name, res.err))
			_ = r.Store.MarkError(res.key, res.err)
			continue
		}
		if err := r.Store.Save(res.key, res.items); err != nil {
			report.Errors = append(report.Errors, fmt.Sprintf("%s 入库失败：%v", res.name, err))
			continue
		}
		report.Items += len(res.items)
	}
	return report, nil
}

const hotFetchAttempts = 3 // 首次 + 2 次重试，覆盖网络抖动与平台短暂限流

// fetchHot 抓取单平台榜单；对网络错误 / 5xx / 429 做有限次指数退避重试。
// 4xx（除 429）、URL 校验失败、解析失败属于确定性失败，不重试。
func fetchHot(ctx context.Context, s hotSource) ([]HotItem, error) {
	var lastErr error
	for attempt := 0; attempt < hotFetchAttempts; attempt++ {
		if attempt > 0 {
			delay := time.Duration(600*(1<<(attempt-1))) * time.Millisecond // 600ms, 1.2s
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(delay):
			}
		}
		items, retryable, err := fetchHotOnce(ctx, s)
		if err == nil {
			return items, nil
		}
		lastErr = err
		if !retryable || ctx.Err() != nil {
			break
		}
	}
	return nil, lastErr
}

// fetchHotOnce 执行一次抓取；retryable 表示该错误是否值得重试。
func fetchHotOnce(ctx context.Context, s hotSource) (items []HotItem, retryable bool, err error) {
	req, err := http.NewRequestWithContext(ctx, "GET", s.URL, nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("User-Agent", hotUA)
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Accept-Language", "zh-CN,zh-Hans;q=0.9")
	req.Header.Set("Referer", s.Referer)
	if err := validatePublicURL(req.URL); err != nil {
		return nil, false, err
	}
	client := &http.Client{
		Timeout: 15 * time.Second,
		// 缺这一行就是 N-32：CheckRedirect 只校验「重定向目标」，管不到首次建连。
		// validatePublicURL 是校验时检查，解析结果与实际拨号之间存在时间窗口——
		// 恶意 DNS 可以先返回公网 IP 通过校验，再在拨号时换成 169.254.169.254（rebinding）。
		// fetcher.httpClient 一直带着 safeDialContext，热榜这条路径漏了。
		Transport: &http.Transport{DialContext: safeDialContext},
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return fmt.Errorf("重定向过多")
			}
			return validatePublicURL(r.URL)
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, true, err // 网络层错误（超时 / 连接失败）值得重试
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		retryable = resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
		return nil, retryable, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, false, err
	}
	parsed, err := s.Parse(raw)
	if err != nil {
		return nil, false, err
	}
	for i := range parsed {
		parsed[i].Platform = s.Key
		parsed[i].Rank = i + 1
	}
	return parsed, false, nil
}

// ---- 各平台解析 ----

func decodeJSON(raw []byte) (map[string]any, error) {
	var v map[string]any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, fmt.Errorf("返回的不是 JSON：%w", err)
	}
	return v, nil
}

func parseBingHot(raw []byte) ([]HotItem, error) {
	root, err := decodeJSON(raw)
	if err != nil {
		return nil, err
	}
	blocks, _ := root["data"].([]any)
	var out []HotItem
	for _, b := range blocks {
		blk, ok := b.(map[string]any)
		if !ok || blk["typeName"] != "TrendingNow" {
			continue
		}
		items, _ := blk["items"].([]any)
		for _, it := range items {
			m, ok := it.(map[string]any)
			if !ok {
				continue
			}
			title := cleanText(fmt.Sprint(m["title"]))
			if title == "" {
				continue
			}
			out = append(out, HotItem{
				ID:      hashKey("bing", title),
				Title:   title,
				URL:     absoluteURL("https://cn.bing.com", fmt.Sprint(m["url"])),
				Summary: cleanText(fmt.Sprint(m["longTitle"])),
			})
		}
	}
	return out, nil
}

func parseBaiduHot(raw []byte) ([]HotItem, error) {
	root, err := decodeJSON(raw)
	if err != nil {
		return nil, err
	}
	data, _ := root["data"].(map[string]any)
	cards, _ := data["cards"].([]any)
	var out []HotItem
	for _, c := range cards {
		card, ok := c.(map[string]any)
		if !ok {
			continue
		}
		items, _ := card["content"].([]any)
		for _, it := range items {
			m, ok := it.(map[string]any)
			if !ok {
				continue
			}
			title := cleanText(fmt.Sprint(m["word"]))
			if title == "" {
				continue
			}
			out = append(out, HotItem{
				ID:      hashKey("baidu", title),
				Title:   title,
				URL:     absoluteURL("https://www.baidu.com", fmt.Sprint(m["rawUrl"])),
				Summary: cleanText(fmt.Sprint(m["desc"])),
				Heat:    fmt.Sprint(m["hotScore"]),
			})
		}
	}
	return out, nil
}

func parseZhihuHot(raw []byte) ([]HotItem, error) {
	root, err := decodeJSON(raw)
	if err != nil {
		return nil, err
	}
	list, _ := root["data"].([]any)
	var out []HotItem
	for _, it := range list {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		target, _ := m["target"].(map[string]any)
		title := cleanText(fmt.Sprint(target["title"]))
		if title == "" {
			continue
		}
		qid := fmt.Sprint(target["id"])
		out = append(out, HotItem{
			ID:      hashKey("zhihu", qid),
			Title:   title,
			URL:     "https://www.zhihu.com/question/" + qid,
			Summary: cleanText(fmt.Sprint(target["excerpt"])),
			Heat:    cleanText(fmt.Sprint(m["detail_text"])),
		})
	}
	return out, nil
}

func parseBilibiliHot(raw []byte) ([]HotItem, error) {
	root, err := decodeJSON(raw)
	if err != nil {
		return nil, err
	}
	data, _ := root["data"].(map[string]any)
	list, _ := data["list"].([]any)
	var out []HotItem
	for _, it := range list {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		title := cleanText(fmt.Sprint(m["title"]))
		if title == "" {
			continue
		}
		author := ""
		if ow, ok := m["owner"].(map[string]any); ok {
			author = cleanText(fmt.Sprint(ow["name"]))
		}
		summary := cleanText(fmt.Sprint(m["desc"]))
		if author != "" {
			summary = author + "：" + summary
		}
		heat := ""
		if stat, ok := m["stat"].(map[string]any); ok {
			if v, ok := stat["view"].(float64); ok {
				heat = fmt.Sprintf("%d", int64(v))
			}
		}
		out = append(out, HotItem{
			ID:      hashKey("bilibili", fmt.Sprint(m["bvid"])),
			Title:   title,
			URL:     "https://www.bilibili.com/video/" + fmt.Sprint(m["bvid"]),
			Summary: summary,
			Heat:    heat,
		})
	}
	return out, nil
}

func parseToutiaoHot(raw []byte) ([]HotItem, error) {
	root, err := decodeJSON(raw)
	if err != nil {
		return nil, err
	}
	list, _ := root["data"].([]any)
	var out []HotItem
	for _, it := range list {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		title := cleanText(fmt.Sprint(m["Title"]))
		if title == "" {
			continue
		}
		out = append(out, HotItem{
			ID:    hashKey("toutiao", fmt.Sprint(m["ClusterId"])),
			Title: title,
			URL:   strings.TrimSpace(fmt.Sprint(m["Url"])),
			Heat:  fmt.Sprint(m["HotValue"]),
		})
	}
	return out, nil
}

func parseDouyinHot(raw []byte) ([]HotItem, error) {
	root, err := decodeJSON(raw)
	if err != nil {
		return nil, err
	}
	data, _ := root["data"].(map[string]any)
	list, _ := data["word_list"].([]any)
	var out []HotItem
	for _, it := range list {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		word := cleanText(fmt.Sprint(m["word"]))
		if word == "" {
			continue
		}
		out = append(out, HotItem{
			ID:    hashKey("douyin", word),
			Title: word,
			URL:   "https://www.douyin.com/search/" + url.PathEscape(word),
			Heat:  fmt.Sprint(m["hot_value"]),
		})
	}
	return out, nil
}

func parseDoubanHot(raw []byte) ([]HotItem, error) {
	root, err := decodeJSON(raw)
	if err != nil {
		return nil, err
	}
	list, _ := root["subject_collection_items"].([]any)
	var out []HotItem
	for _, it := range list {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		title := cleanText(fmt.Sprint(m["title"]))
		if title == "" {
			continue
		}
		summary := cleanText(fmt.Sprint(m["card_subtitle"]))
		out = append(out, HotItem{
			ID:      hashKey("douban", fmt.Sprint(m["id"])),
			Title:   title,
			URL:     strings.TrimSpace(fmt.Sprint(m["url"])),
			Summary: summary,
			Heat:    fmt.Sprint(m["rating"]),
		})
	}
	return out, nil
}

// ---- 小工具 ----

func hashKey(platform, value string) string {
	return platform + ":" + ContentHash(value)[:16]
}

func absoluteURL(base, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		return raw
	}
	if !strings.HasPrefix(raw, "/") {
		raw = "/" + raw
	}
	return strings.TrimRight(base, "/") + raw
}

// SetHotScore 写入热榜条目的相关性与理由。
func (s *HotStore) SetHotScore(platform, externalID string, score float64, reason string) error {
	_, err := s.DB.Exec(`UPDATE hot_item SET score=?, reason=? WHERE platform=? AND external_id=?`,
		score, textutil.Truncate(reason, 60, "…"), platform, externalID)
	return err
}

const hotScoreSystem = `你在帮用户从各平台热榜里挑出跟他相关的条目。
输入是「兴趣画像」和一批热榜条目（含平台与排名）。只输出 JSON，不要解释：
{"items":[{"platform":"bing","id":"bing:abc","score":0.7,"reason":"与你关注的方向相关"}]}

评分口径：
- 0.8 以上：直接关系用户的学习、工作或正在做的项目
- 0.5 左右：同一领域，值得知道
- 0.2 以下：娱乐八卦、与用户无关的时事
- reason 不超过 30 字，必须点出具体内容，禁止「值得一读」这类空话。
- 保留 [人物1] 等脱敏占位符。
` + privacy.PlaceholderRule

// HotScoreItem 是送进模型的一条热榜。
type HotScoreItem struct {
	Platform string
	ID       string
	Title    string
	Summary  string
	Rank     int
}

// HotScoreInput 热榜打分输入：兴趣画像 + 显式偏好 + 习得主题权重。
type HotScoreInput struct {
	Profile       InterestProfile
	InterestWords []string
	BlockedWords  []string
	TokenWeights  map[string]float64
}

// ScoreHot 给热榜条目打相关性分。
// client 为 nil 时用与订阅同一套本地打分器（兴趣画像 + 关心/不关心词 + 习得主题），
// 而不是只按名次排序——否则没配 API Key 的热榜推荐就没有任何个性化。
func ScoreHot(client *llm.Client, in HotScoreInput, items []HotScoreItem) (map[string]scoreItem, error) {
	out := map[string]scoreItem{}
	if len(items) == 0 {
		return out, nil
	}
	if client == nil {
		profile := in.Profile
		profile.InterestWords = in.InterestWords
		profile.BlockedWords = in.BlockedWords
		local := NewLocalScorer(profile, nil).WithPreference(in.InterestWords, in.BlockedWords, in.TokenWeights)
		now := time.Now()
		for _, it := range items {
			item := Item{Title: it.Title, Body: it.Summary}
			score, reason := local.Score(item, 1.0, now)
			// 热榜排名本身也是一种信号：同分时靠前的略优，幅度要小，不能盖过兴趣。
			score += clamp(0.05-float64(it.Rank)*0.002, 0, 0.05)
			if score > 1 {
				score = 1
			}
			out[it.Platform+"|"+it.ID] = scoreItem{Score: score, Reason: reason}
		}
		return out, nil
	}
	payload := make([]map[string]any, 0, len(items))
	for _, it := range items {
		payload = append(payload, map[string]any{
			"platform": it.Platform,
			"id":       it.ID,
			"rank":     it.Rank,
			"title":    it.Title,
			"summary":  textutil.Truncate(it.Summary, 200, "…"),
		})
	}
	profile := in.Profile
	body, err := json.MarshalIndent(map[string]any{
		"interest": map[string]any{
			"recent_memories": []string{}, // N-3 隐私：不再上云记忆标题/摘要
			"recent_topics":   profile.Topics,
			"care_topics":     append(profile.InterestWords, in.InterestWords...),
			"avoid_topics":    append(profile.BlockedWords, in.BlockedWords...),
		},
		"items": payload,
	}, "", "  ")
	if err != nil {
		return out, err
	}
	raw, err := client.CompleteJSON(hotScoreSystem, string(body), config.AgentMaxTokens, nil)
	if err != nil {
		return out, err
	}
	data, ok := raw.(map[string]any)
	if !ok {
		return out, fmt.Errorf("热榜打分类结果不是 JSON 对象")
	}
	list, _ := data["items"].([]any)
	valid := map[string]struct{}{}
	for _, it := range items {
		valid[it.ID] = struct{}{}
	}
	for _, entry := range list {
		obj, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		platform := textutil.CleanString(obj["platform"])
		id := textutil.CleanString(obj["id"])
		if _, ok := valid[id]; !ok {
			continue
		}
		score, ok := asFloat(obj["score"])
		if !ok {
			continue
		}
		if score < 0 {
			score = 0
		}
		if score > 1 {
			score = 1
		}
		out[platform+"|"+id] = scoreItem{
			Score:  score,
			Reason: textutil.CleanString(obj["reason"]),
		}
	}
	return out, nil
}

// HotMixEntry 是混排进精选的一条（来源可能是作者源或热榜）。
type HotMixEntry struct {
	Kind     string  `json:"kind"` // feed | hot
	Title    string  `json:"title"`
	Source   string  `json:"source"`
	URL      string  `json:"url"`
	Summary  string  `json:"summary"`
	Reason   string  `json:"reason"`
	Score    float64 `json:"score"`
	Platform string  `json:"platform,omitempty"`
	Rank     int     `json:"rank,omitempty"`
}
