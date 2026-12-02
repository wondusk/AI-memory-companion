package feed

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// jsonSpec 描述如何把一个 JSON 接口映射成条目。
// 路径用点号分隔字段名；数字表示数组下标。
type jsonSpec struct {
	// Items 指向条目数组；留空表示根对象本身就是一条。
	Items string
	// 单条字段路径（相对条目）。
	Title   string
	Body    string
	URL     string
	Author  string
	ID      string
	Date    string
	// 当一条记录里含有标题数组时（如每日早报的 news 列表），用它展开成多条。
	TitleList string
	// Prefix 拼在正文前，如年份。
	Prefix []string
	// 固定链接（接口不返回原文地址时使用）。
	FixedURL  string
	FixedID   string
	FixedDate string
}

var jsonSpecs = map[string]jsonSpec{
	"poetry": {
		// 今日诗词：{"data":{"content":"...","origin":{"title","author","dynasty"},"matchTags":[...]}}
		Title:    "data.origin.title",
		Body:     "data.content",
		Author:   "data.origin.author",
		ID:       "data.id",
		FixedURL: "https://www.jinrishici.com/",
	},
	"daily60s": {
		// 60S 每日早报：{"data":{"date","news":[...],"tip","link"}}
		TitleList: "data.news",
		Body:      "data.tip",
		Author:    "data.lunar_date",
		FixedURL:  "https://60s.viki.moe/",
		FixedDate: "data.date",
	},
	"history": {
		// 历史上的今天：{"data":{"items":[{"title","year","description","link"}]}}
		Items: "data.items",
		Title: "title",
		Body:  "description",
		URL:   "link",
		ID:    "title",
		Date:  "year",
	},
	"bingwallpaper": {
		// Bing 每日壁纸：{"images":[{"startdate","title","copyright","copyrightlink","url"}]}
		Items:     "images",
		Title:     "title",
		Body:      "copyright",
		URL:       "copyrightlink",
		ID:        "startdate",
		Date:      "startdate",
		FixedDate: "",
	},
}

// jsonFetcher 抓取结构化 JSON 接口，按预设映射转成条目。
type jsonFetcher struct{}

func (jsonFetcher) Kind() string { return KindJSON }

func (jsonFetcher) Fetch(ctx context.Context, f *Feed, _ time.Time) ([]Fetched, *Cursor, error) {
	spec, ok := jsonSpecs[f.Provider()]
	if !ok {
		return nil, nil, fmt.Errorf("不支持的数据源预设：%s", f.Provider())
	}
	raw, next, notModified, err := fetchRaw(ctx, f.URL, nil)
	if err != nil {
		return nil, nil, err
	}
	if notModified {
		return nil, next, nil
	}
	var root any
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil, next, fmt.Errorf("接口返回的不是 JSON：%w", err)
	}
	items, err := mapJSON(spec, root, time.Now())
	if err != nil {
		return nil, next, err
	}
	if len(items) == 0 {
		return nil, next, fmt.Errorf("接口里没有解析到内容（字段结构可能变了）")
	}
	return items, next, nil
}

func mapJSON(spec jsonSpec, root any, now time.Time) ([]Fetched, error) {
	// FixedDate 指向根对象里的日期字段（如 daily60s 的 "data.date"），
	// 必须经 jsonPath 解析成真实值；直接把路径字符串当日期会让
	// parseLooseDate 解析失败并回落到 now，发布日期就变成了抓取时间。
	var date string
	if spec.FixedDate != "" {
		if v := jsonPath(root, spec.FixedDate); v != nil {
			date = strings.TrimSpace(fmt.Sprint(v))
		}
	}
	if date == "" && spec.Date != "" {
		if v := jsonPath(root, spec.Date); v != nil {
			date = strings.TrimSpace(fmt.Sprint(v))
		}
	}
	published := parseLooseDate(date, now)

	fixed := func(title, body, author string) Fetched {
		for _, p := range spec.Prefix {
			if s := strings.TrimSpace(p); s != "" {
				body = s + " " + body
			}
		}
		id := spec.FixedID
		if id == "" {
			id = ContentHash(spec.FixedURL + "\n" + title)
		}
		return Fetched{
			ExternalID: id, URL: spec.FixedURL, Title: title,
			Body: body, Author: author, PublishedAt: published,
		}
	}

	// 1. 标题数组模式：一条记录里含若干条标题。
	if spec.TitleList != "" {
		list, ok := jsonPath(root, spec.TitleList).([]any)
		if !ok {
			return nil, nil
		}
		body := ""
		if spec.Body != "" {
			body = cleanText(fmt.Sprint(jsonPath(root, spec.Body)))
		}
		author := ""
		if a := spec.Author; a != "" {
			if v := jsonPath(root, a); v != nil {
				author = cleanText(fmt.Sprint(v))
			}
		}
		out := make([]Fetched, 0, len(list))
		for _, entry := range list {
			title := cleanText(fmt.Sprint(entry))
			if title == "" {
				continue
			}
			out = append(out, fixed(title, body, author))
		}
		return out, nil
	}

	records := []any{root}
	if spec.Items != "" {
		list, ok := jsonPath(root, spec.Items).([]any)
		if !ok {
			return nil, fmt.Errorf("条目数组 %s 不存在", spec.Items)
		}
		records = list
	}
	out := make([]Fetched, 0, len(records))
	for _, rec := range records {
		title := ""
		if spec.Title != "" {
			if v := jsonPath(rec, spec.Title); v != nil {
				title = cleanText(fmt.Sprint(v))
			}
		}
		body := ""
		if spec.Body != "" {
			if v := jsonPath(rec, spec.Body); v != nil {
				body = cleanText(fmt.Sprint(v))
			}
		}
		if title == "" && body == "" {
			continue
		}
		author := ""
		if spec.Author != "" {
			if v := jsonPath(rec, spec.Author); v != nil {
				author = cleanText(fmt.Sprint(v))
			}
		}
		item := fixed(title, body, author)
		if spec.URL != "" {
			if v := jsonPath(rec, spec.URL); v != nil {
				item.URL = strings.TrimSpace(fmt.Sprint(v))
			}
		}
		if spec.ID != "" {
			if v := jsonPath(rec, spec.ID); v != nil {
				item.ExternalID = strings.TrimSpace(fmt.Sprint(v))
			}
		}
		if spec.Date != "" {
			if v := jsonPath(rec, spec.Date); v != nil {
				item.PublishedAt = parseLooseDate(fmt.Sprint(v), now)
			}
		}
		if item.Title == "" {
			item.Title = truncateRunes(item.Body, 40)
		}
		out = append(out, item)
	}
	return out, nil
}

// jsonPath 按 "a.b.0.c" 取值，支持数组下标。
func jsonPath(v any, path string) any {
	if path == "" {
		return v
	}
	cur := v
	for _, key := range strings.Split(path, ".") {
		switch node := cur.(type) {
		case map[string]any:
			next, ok := node[key]
			if !ok {
				return nil
			}
			cur = next
		case []any:
			idx, err := strconv.Atoi(key)
			if err != nil || idx < 0 || idx >= len(node) {
				return nil
			}
			cur = node[idx]
		default:
			return nil
		}
	}
	return cur
}

var looseDateLayouts = []string{
	"2006-01-02T15:04:05Z07:00",
	"2006-01-02T15:04:05",
	"2006-01-02 15:04:05",
	"2006-01-02",
	"20060102",
}

// parseLooseDate 解析接口里各种日期写法；失败时回落到当前时间。
func parseLooseDate(s string, now time.Time) time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return now
	}
	for _, layout := range looseDateLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	// 纯年份（历史事件）统一落到当天，保证能进入当日精选。
	if y, err := strconv.Atoi(s); err == nil && y > 0 && y < 3000 {
		return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	}
	return now
}

func truncateRunes(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}
