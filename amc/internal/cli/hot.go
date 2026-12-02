package cli

import (
	"context"
	"flag"
	"fmt"
	"time"

	"amc/internal/feed"
	"amc/internal/privacy"
)

// cmdHot 管理各平台热榜。
func cmdHot(args []string) error {
	fs := flag.NewFlagSet("hot", flag.ContinueOnError)
	platform := fs.String("platform", "", "只看某个平台，如 bing|baidu|zhihu|bilibili|toutiao|douyin|douban")
	refresh := fs.Bool("refresh", false, "立即抓取（全部启用平台）")
	on := fs.String("on", "", "启用平台")
	off := fs.String("off", "", "停用平台")
	integrated := fs.Bool("integrated", false, "查看整合后的热点事件（跨平台去重）")
	minPlat := fs.Int("min-platforms", 1, "integrated 模式下只看至少 N 个平台都报道的事件")
	if err := fs.Parse(args); err != nil {
		return err
	}
	db, client, err := connect()
	if err != nil {
		return err
	}
	defer db.Close()
	_ = client
	feed.SetScrubber(privacy.ScrubPII)
	s := &feed.HotStore{DB: db}

	switch {
	case *on != "":
		if err := s.SetEnabled(*on, true); err != nil {
			return err
		}
		fmt.Printf("已启用 %s\n", *on)
	case *off != "":
		if err := s.SetEnabled(*off, false); err != nil {
			return err
		}
		fmt.Printf("已停用 %s\n", *off)
	case *refresh:
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		report, err := (&feed.HotRunner{Store: s}).Run(ctx, nil)
		printJSON(report)
		return err
	case *integrated:
		items, err := s.AllItems(30)
		if err != nil {
			return err
		}
		clusters := feed.ClusterHot(items, feed.ClusterOptions{})
		kept := make([]feed.HotCluster, 0, len(clusters))
		for _, c := range clusters {
			if len(c.Platforms) >= *minPlat {
				kept = append(kept, c)
			}
		}
		fmt.Printf("原始 %d 条 → %d 个事件（保留 %d 个）\n", len(items), len(clusters), len(kept))
		for i, c := range kept {
			if i >= 20 {
				fmt.Printf("… 还有 %d 个\n", len(kept)-20)
				break
			}
			title := []rune(c.Title)
			if len(title) > 40 {
				title = title[:40]
			}
			fmt.Printf("  %.2f [%d平台] %s\n", c.Score, len(c.Platforms), string(title))
		}
	default:
		if *platform != "" {
			items, err := s.Items(*platform)
			if err != nil {
				return err
			}
			printJSON(items)
			return nil
		}
		plats, err := s.ListPlatforms()
		if err != nil {
			return err
		}
		for _, p := range plats {
			state := "启用"
			if !p.Enabled {
				state = "停用"
			}
			line := fmt.Sprintf("%-10s %-8s %-4s %s", p.Key, p.Name, state, p.Status)
			if p.LastFetch != "" {
				line += "  最近 " + p.LastFetch
			}
			if p.Error != "" {
				line += "  错误：" + p.Error
			}
			fmt.Println(line)
		}
	}
	return nil
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
