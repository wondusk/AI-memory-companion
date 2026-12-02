package cli

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"strings"
	"time"

	"amc/internal/feed"
	"amc/internal/llm"
	"amc/internal/privacy"
)

// cmdFeed 管理外部信息源：列表、新增、删除、抓取、查看精选与健康状态。
func cmdFeed(args []string) error {
	fs := flag.NewFlagSet("feed", flag.ContinueOnError)
	add := fs.String("add", "", "新增订阅源（RSS 地址）")
	name := fs.String("name", "", "订阅源显示名")
	provider := fs.String("provider", "", "JSON 数据源预设：daily60s|history|poetry|bingwallpaper")
	preset := fs.String("preset", "", "按内置源名称一键添加，如「历史上的今天」")
	bili := fs.String("bilibili", "", "订阅 B 站 UP 主：UID 或空间链接")
	instance := fs.String("rsshub", "", "RSSHub 实例地址（默认内置公共实例）")
	remove := fs.Int64("remove", 0, "删除订阅源 ID")
	run := fs.Bool("run", false, "立即抓取并打分")
	items := fs.Bool("items", false, "查看某天精选")
	status := fs.Bool("status", false, "查看源健康状态")
	day := fs.String("date", "", "日期（默认今天）")
	minScore := fs.Float64("min-score", 0, "精选最低分")
	if err := fs.Parse(args); err != nil {
		return err
	}

	db, client, err := connect()
	if err != nil {
		return err
	}
	defer db.Close()
	s := &feed.Store{DB: db}
	feed.SetScrubber(privacy.ScrubPII)

	switch {
	case strings.TrimSpace(*preset) != "":
		added := false
		for _, p := range feed.Presets {
			if p.Name != strings.TrimSpace(*preset) {
				continue
			}
			kind := p.Kind
			if kind == "" {
				kind = feed.KindRSS
			}
			f := feed.Feed{Kind: kind, Name: p.Name, URL: p.URL, Config: p.ConfigJSON(), Enabled: true}
			if err := s.CreateFeed(&f); err != nil {
				return err
			}
			fmt.Printf("已新增内置源 #%d %s\n", f.ID, f.Name)
			added = true
			break
		}
		if !added {
			var names []string
			for _, p := range feed.Presets {
				names = append(names, p.Name)
			}
			return fmt.Errorf("没有名为 %q 的内置源；可用：%s", *preset, strings.Join(names, "、"))
		}
	case strings.TrimSpace(*bili) != "":
		uid, ok := feed.ParseBilibiliUID(*bili)
		if !ok {
			return fmt.Errorf("没找到 UID：可以填纯数字，或直接粘贴 UP 主空间链接")
		}
		inst := strings.TrimSpace(*instance)
		if inst == "" {
			inst = feed.DefaultRSSHub
		}
		url := feed.BuildRSSHubURL(inst, "/bilibili/user/video/"+uid)
		name := "B站 UP " + uid
		if owner := feed.FetchFeedTitle(context.Background(), url); owner != "" {
			name = owner
		}
		f := feed.Feed{Kind: feed.KindRSS, Name: name, URL: url, Enabled: true, Weight: 1.4}
		if err := s.CreateFeed(&f); err != nil {
			return err
		}
		fmt.Printf("已订阅「%s」\n  地址：%s\n", name, url)
	case *remove > 0:
		if err := s.DeleteFeed(*remove); err != nil {
			return err
		}
		fmt.Printf("已删除订阅源 %d\n", *remove)
	case strings.TrimSpace(*add) != "":
		kind := feed.KindRSS
		config := "{}"
		if strings.TrimSpace(*provider) != "" {
			kind = feed.KindJSON
			config = `{"provider":"` + strings.TrimSpace(*provider) + `"}`
		}
		f := feed.Feed{Kind: kind, Name: *name, URL: *add, Config: config, Enabled: true}
		if err := s.CreateFeed(&f); err != nil {
			return err
		}
		fmt.Printf("已新增订阅源 #%d %s\n", f.ID, f.Name)
	case *run:
		report, err := runFeedCLI(db, client)
		printJSON(report)
		return err
	case *items:
		d := time.Now()
		if strings.TrimSpace(*day) != "" {
			parsed, perr := time.Parse("2006-01-02", *day)
			if perr != nil {
				return fmt.Errorf("日期格式应为 2006-01-02: %w", perr)
			}
			d = parsed
		}
		list, err := s.ListItems(d.Format("2006-01-02"), *minScore, 0, 100)
		if err != nil {
			return err
		}
		feed.SortByScore(list)
		printJSON(list)
	case *status:
		report, err := feed.HealthReport(s, time.Now(), 48)
		if err != nil {
			return err
		}
		printJSON(report)
	default:
		feeds, err := s.ListFeeds()
		if err != nil {
			return err
		}
		feed.SortFeeds(feeds)
		if len(feeds) == 0 {
			fmt.Println("还没有订阅源；用 amc feed --add <RSS 地址> --name 名称 添加")
			return nil
		}
		for _, f := range feeds {
			state := "已启用"
			if !f.Enabled {
				state = "已停用"
			}
			line := fmt.Sprintf("#%d [%s] %s  %s  阈值 %.2f  上限 %d", f.ID, f.Kind, f.Name, state, f.MinScore, f.DailyCap)
			if f.LastStatus == "error" {
				line += "  最近失败：" + f.LastError
			}
			fmt.Println(line)
		}
	}
	return nil
}

// runFeedCLI 与 GUI 走同一条抓取编排。
func runFeedCLI(db *sql.DB, client *llm.Client) (feed.RunReport, error) {
	profile := feed.InterestProfile{}
	if p, err := feed.LoadInterest(db, 12); err == nil {
		profile = p
	}
	var taskClient *llm.Client
	if client != nil {
		taskClient = client.WithTask("feed")
	}
	runner := &feed.Runner{Store: &feed.Store{DB: db}, Client: taskClient, Profile: profile}
	return runner.RunAll(context.Background(), feed.FilterConfig{})
}
