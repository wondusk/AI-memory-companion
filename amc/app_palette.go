package main

import (
	"sort"
	"strconv"
	"strings"

	"amc/internal/memory"
)

// PaletteItem 是命令面板里的一条结果。
type PaletteItem struct {
	Kind   string `json:"kind"` // memory / feed / hot / chat / doc / nav
	Title  string `json:"title"`
	Sub    string `json:"sub"`
	Ref    string `json:"ref"` // 节点 ID、条目 URL、路由 key 等
	Target string `json:"target"`
}

// PaletteSearch 跨记忆、精选、热榜、聊天片段、文档做统一搜索。
// 输入为空时返回导航候选。
func (a *App) PaletteSearch(query string, limit int) ([]PaletteItem, error) {
	if err := a.ensureDB(); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 40
	}
	q := strings.TrimSpace(query)
	nav := paletteNav()
	if q == "" {
		if len(nav) > limit {
			nav = nav[:limit]
		}
		return nav, nil
	}
	lower := strings.ToLower(q)
	out := make([]PaletteItem, 0, limit)

	for _, n := range nav {
		if strings.Contains(strings.ToLower(n.Title+" "+n.Sub), lower) {
			out = append(out, n)
		}
	}

	if nodes, err := memory.SearchNodesWithVectors(a.db, q, 12, a.loadVectors(), a.queryVector(q)); err == nil {
		for _, n := range nodes {
			out = append(out, PaletteItem{
				Kind: "memory", Title: n.Title, Sub: nodeSub(n),
				Ref: strconv.FormatInt(n.ID, 10), Target: "memory",
			})
		}
	}

	if items, err := a.feedStore().Search(q, 6); err == nil {
		for _, it := range items {
			out = append(out, PaletteItem{Kind: "feed", Title: it.Title, Sub: it.FeedName, Ref: it.URL, Target: "feed"})
		}
	}

	if rows, err := a.db.Query(`
		SELECT s.id, COALESCE(s.text,''), COALESCE(n.title,'')
		FROM segment s LEFT JOIN node n ON n.id=s.node_id
		WHERE s.source='chat' AND s.text LIKE ? ORDER BY s.id DESC LIMIT 6`, "%"+q+"%"); err == nil {
		defer rows.Close()
		for rows.Next() {
			var id int64
			var text, title string
			if rows.Scan(&id, &text, &title) == nil {
				out = append(out, PaletteItem{
					Kind: "chat", Title: clip(text, 60), Sub: "聊天片段 · " + title,
					Ref: strconv.FormatInt(id, 10), Target: "chat",
				})
			}
		}
	}

	if rows, err := a.db.Query(`SELECT id, title FROM document WHERE archived=0 AND title LIKE ? ORDER BY id DESC LIMIT 5`, "%"+q+"%"); err == nil {
		defer rows.Close()
		for rows.Next() {
			var id int64
			var title string
			if rows.Scan(&id, &title) == nil {
				out = append(out, PaletteItem{Kind: "doc", Title: title, Sub: "文档", Ref: strconv.FormatInt(id, 10), Target: "capture"})
			}
		}
	}

	if plats, err := a.hotStore().ListPlatforms(); err == nil {
		for _, p := range plats {
			if !p.Enabled {
				continue
			}
			items, err := a.hotStore().Items(p.Key)
			if err != nil {
				continue
			}
			for _, it := range items {
				if strings.Contains(strings.ToLower(it.Title), lower) {
					out = append(out, PaletteItem{Kind: "hot", Title: it.Title, Sub: "热榜 · " + it.Name, Ref: it.URL, Target: "hot"})
					if len(out) > limit*2 {
						break
					}
				}
			}
		}
	}

	result := rankPalette(out, lower)
	if len(result) > limit {
		result = result[:limit]
	}
	return result, nil
}

func paletteNav() []PaletteItem {
	return []PaletteItem{
		{Kind: "nav", Title: "概览", Sub: "总览与待办", Ref: "dashboard", Target: "dashboard"},
		{Kind: "nav", Title: "记忆库", Sub: "全部记忆节点", Ref: "memory", Target: "memory"},
		{Kind: "nav", Title: "助手", Sub: "对话式检索", Ref: "chat", Target: "chat"},
		{Kind: "nav", Title: "采集", Sub: "屏幕 / 录音 / 文档 / 聊天", Ref: "capture", Target: "capture"},
		{Kind: "nav", Title: "精选", Sub: "订阅源精选", Ref: "feed", Target: "feed"},
		{Kind: "nav", Title: "热榜", Sub: "各平台热榜", Ref: "hot", Target: "hot"},
		{Kind: "nav", Title: "整合报告", Sub: "夜间整合结果", Ref: "reports", Target: "reports"},
		{Kind: "nav", Title: "写作", Sub: "生成文档与手写笔记", Ref: "doc", Target: "doc"},
		{Kind: "nav", Title: "记忆图谱", Sub: "节点与连线", Ref: "graph", Target: "graph"},
		{Kind: "nav", Title: "桌宠", Sub: "复习卡片", Ref: "pet", Target: "pet-mode"},
		{Kind: "nav", Title: "通知中心", Sub: "系统通知历史", Ref: "notifications", Target: "notifications"},
		{Kind: "nav", Title: "设置", Sub: "模型 / API / 数据 / 外观", Ref: "settings", Target: "settings"},
	}
}

func rankPalette(items []PaletteItem, lower string) []PaletteItem {
	seen := make(map[string]bool, len(items))
	out := items[:0]
	for _, it := range items {
		key := it.Kind + "|" + it.Ref + "|" + it.Title
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, it)
	}
	weight := func(kind string) int {
		switch kind {
		case "nav":
			return 0
		case "memory":
			return 1
		case "feed", "hot":
			return 2
		default:
			return 3
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if weight(out[i].Kind) != weight(out[j].Kind) {
			return weight(out[i].Kind) < weight(out[j].Kind)
		}
		return strings.Contains(strings.ToLower(out[i].Title), lower) &&
			!strings.Contains(strings.ToLower(out[j].Title), lower)
	})
	return out
}

func nodeSub(n memory.NodeView) string {
	labels := map[string]string{"todo": "待办", "event": "事件", "person": "人物", "concept": "概念", "fact": "事实", "day": "日程"}
	t := labels[n.Type]
	if t == "" {
		t = n.Type
	}
	if n.Summary != "" {
		return t + " · " + clip(n.Summary, 40)
	}
	return t
}

func clip(s string, n int) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
