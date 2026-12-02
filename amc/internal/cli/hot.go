package cli

import (
	"context"
	"flag"
	"fmt"
	"sort"
	"strings"
	"time"

	"amc/internal/feed"
	"amc/internal/privacy"
)

func splitWords(csv string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(csv, func(r rune) bool {
		return r == ',' || r == '，' || r == ';' || r == '；'
	}) {
		if w = strings.TrimSpace(w); w != "" {
			out = append(out, w)
		}
	}
	return out
}

// cmdHot 管理各平台热榜。
func cmdHot(args []string) error {
	fs := flag.NewFlagSet("hot", flag.ContinueOnError)
	platform := fs.String("platform", "", "只看某个平台，如 bing|baidu|zhihu|bilibili|toutiao|douyin|douban")
	refresh := fs.Bool("refresh", false, "立即抓取（全部启用平台）")
	on := fs.String("on", "", "启用平台")
	off := fs.String("off", "", "停用平台")
	integrated := fs.Bool("integrated", false, "查看整合后的热点事件（跨平台去重）")
	minPlat := fs.Int("min-platforms", 1, "integrated 模式下只看至少 N 个平台都报道的事件")
	score := fs.Bool("score", false, "用本地打分（兴趣+偏好）给当前热榜排序并输出")
	interest := fs.String("interest", "", "临时关心词，逗号分隔（配合 --score）")
	blocked := fs.String("blocked", "", "临时不关心词，逗号分隔（配合 --score）")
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
	case *score:
		items, err := s.AllItems(20)
		if err != nil {
			return err
		}
		batch := make([]feed.HotScoreItem, 0, len(items))
		for _, it := range items {
			batch = append(batch, feed.HotScoreItem{
				Platform: it.Platform, ID: it.ID, Title: it.Title, Summary: it.Summary, Rank: it.Rank,
			})
		}
		in := feed.HotScoreInput{
			InterestWords: splitWords(*interest),
			BlockedWords:  splitWords(*blocked),
		}
		scores, err := feed.ScoreHot(nil, in, batch)
		if err != nil {
			return err
		}
		type ranked struct {
			Platform string  `json:"platform"`
			Title    string  `json:"title"`
			Rank     int     `json:"rank"`
			Score    float64 `json:"score"`
			Reason   string  `json:"reason"`
		}
		out := make([]ranked, 0, len(items))
		for _, it := range items {
			sc, ok := scores[it.Platform+"|"+it.ID]
			if !ok {
				continue
			}
			out = append(out, ranked{Platform: it.Platform, Title: it.Title, Rank: it.Rank, Score: sc.Score, Reason: sc.Reason})
		}
		sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
		return printJSON(out)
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
