package feed

import (
	"sort"
	"strings"

	"amc/internal/textutil"
)

// HotCluster 是「同一个事件」在多个平台上的聚合结果。
// 热榜各平台大量重复（实测百度 top25 有 52% 在别处也出现），
// 不合并的话用户看到的是同一件事说五遍。
type HotCluster struct {
	// Title 取排名最高那条的标题，作为事件名。
	Title string `json:"title"`
	// URL 取代表链接（优先排名最高的平台）。
	URL string `json:"url"`
	// Platforms 是覆盖的平台 key，按排名先后排列。
	Platforms []string `json:"platforms"`
	// PlatformNames 是对应的显示名，前端直接用。
	PlatformNames []string `json:"platform_names"`
	// BestRank 是各平台中最好的名次。
	BestRank int `json:"best_rank"`
	// Heat 是能解析出的最大热度值（数值型才算）。
	Heat int64 `json:"heat"`
	// Members 保留原始条目，便于展开查看各平台说法。
	Members []HotItem `json:"members"`
	// Score 是聚合后的事件重要性（0–1）。
	Score float64 `json:"score"`
	// Reason 是一句可读说明。
	Reason string `json:"reason"`
}

// ClusterOptions 控制聚合的宽严。
type ClusterOptions struct {
	// Similarity 是同事件判定阈值，默认 0.6。
	Similarity float64
	// MaxPerPlatform 每个平台最多取多少条参与聚合。
	MaxPerPlatform int
}

func (o ClusterOptions) normalized() ClusterOptions {
	if o.Similarity <= 0 {
		o.Similarity = 0.6
	}
	if o.MaxPerPlatform <= 0 {
		o.MaxPerPlatform = 30
	}
	return o
}

// ClusterHot 把多个平台的热榜条目按「同一事件」聚合。
//
// 算法：先用标题共现的字符 bigram 相似度建图，再用并查集连通。
// 相比逐个比较后贪心合并，并查集能处理 A≈B、B≈C 但 A 与 C 不甚相似的情况。
func ClusterHot(items []HotItem, opt ClusterOptions) []HotCluster {
	opt = opt.normalized()
	if len(items) == 0 {
		return nil
	}

	// 按平台限制条数，避免排名很靠后的条目也参与聚合造成误连。
	limited := make([]HotItem, 0, len(items))
	perPlatform := map[string]int{}
	for _, it := range items {
		if perPlatform[it.Platform] >= opt.MaxPerPlatform {
			continue
		}
		perPlatform[it.Platform]++
		limited = append(limited, it)
	}

	parent := make([]int, len(limited))
	for i := range parent {
		parent[i] = i
	}
	find := func(x int) int {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}
	union := func(a, b int) {
		ra, rb := find(a), find(b)
		if ra != rb {
			parent[rb] = ra
		}
	}

	// 先做一轮粗筛：只比较「共享至少一个 3-gram」的候选，避免 O(n²) 全量。
	// 每个标题的 3-gram、bigram 与紧凑串都只预计算一次，避免在成对比较时反复重建。
	grams := make([]map[string]struct{}, len(limited))
	bigrams := make([]map[string]struct{}, len(limited))
	compacts := make([][]rune, len(limited))
	for i, it := range limited {
		grams[i] = ngrams(it.Title, 3)
		bigrams[i] = bigramsOf(it.Title)
		compacts[i] = compactRunes(it.Title)
	}
	for i := 0; i < len(limited); i++ {
		for j := i + 1; j < len(limited); j++ {
			if !shareAny(grams[i], grams[j]) {
				continue
			}
			if titleSimilarityPrepared(compacts[i], compacts[j], bigrams[i], bigrams[j]) >= opt.Similarity {
				union(i, j)
			}
		}
	}

	groups := map[int][]HotItem{}
	order := []int{}
	for i := range limited {
		root := find(i)
		if _, ok := groups[root]; !ok {
			order = append(order, root)
		}
		groups[root] = append(groups[root], limited[i])
	}

	platformRank := map[string]int{}
	for idx, s := range hotSources {
		platformRank[s.Key] = idx
	}

	clusters := make([]HotCluster, 0, len(order))
	for _, root := range order {
		members := groups[root]
		sort.SliceStable(members, func(a, b int) bool {
			return members[a].Rank < members[b].Rank
		})
		c := buildCluster(members, platformRank)
		clusters = append(clusters, c)
	}

	sort.SliceStable(clusters, func(i, j int) bool {
		if clusters[i].Score != clusters[j].Score {
			return clusters[i].Score > clusters[j].Score
		}
		return clusters[i].BestRank < clusters[j].BestRank
	})
	return clusters
}

func buildCluster(members []HotItem, platformRank map[string]int) HotCluster {
	c := HotCluster{Members: members, BestRank: 1 << 30}
	seen := map[string]struct{}{}
	type platHit struct {
		key  string
		name string
		rank int
	}
	var plats []platHit
	for _, m := range members {
		if _, ok := seen[m.Platform]; !ok {
			seen[m.Platform] = struct{}{}
			plats = append(plats, platHit{m.Platform, m.Name, m.Rank})
		}
		if m.Rank < c.BestRank {
			c.BestRank = m.Rank
			c.Title = m.Title
			c.URL = m.URL
		}
		if v := parseHeat(m.Heat); v > c.Heat {
			c.Heat = v
		}
	}
	sort.SliceStable(plats, func(i, j int) bool {
		if plats[i].rank != plats[j].rank {
			return plats[i].rank < plats[j].rank
		}
		return platformRank[plats[i].key] < platformRank[plats[j].key]
	})
	for _, p := range plats {
		c.Platforms = append(c.Platforms, p.key)
		c.PlatformNames = append(c.PlatformNames, p.name)
	}
	c.Score, c.Reason = clusterScore(c)
	return c
}

// clusterScore 综合覆盖平台数与排名给事件打分。
// 多个平台同时上榜，说明是当天的大事件；只有一家报道的多是平台自身偏好。
func clusterScore(c HotCluster) (float64, string) {
	n := len(c.Platforms)
	base := 0.35
	switch {
	case n >= 4:
		base = 0.95
	case n == 3:
		base = 0.85
	case n == 2:
		base = 0.72
	}
	// 名次越靠前越高，最多加 0.05
	if c.BestRank > 0 && c.BestRank <= 3 {
		base += 0.05
	} else if c.BestRank <= 10 {
		base += 0.02
	}
	if base > 1 {
		base = 1
	}
	reason := ""
	switch {
	case n >= 4:
		reason = "多个平台同时在榜的头条"
	case n == 3:
		reason = "三个平台同时上榜"
	case n == 2:
		reason = "两个平台同时上榜"
	default:
		reason = "仅单个平台上榜"
	}
	return base, reason
}

// ngrams 生成字符 n-gram 集合（已去掉标点与空白）。
func ngrams(s string, n int) map[string]struct{} {
	s = strings.Join(strings.Fields(textutil.NormalizeSpace(s)), "")
	runes := []rune(s)
	out := make(map[string]struct{}, len(runes))
	if len(runes) < n {
		if len(runes) > 0 {
			out[string(runes)] = struct{}{}
		}
		return out
	}
	for i := 0; i+n <= len(runes); i++ {
		out[string(runes[i:i+n])] = struct{}{}
	}
	return out
}

func shareAny(a, b map[string]struct{}) bool {
	if len(a) > len(b) {
		a, b = b, a
	}
	for k := range a {
		if _, ok := b[k]; ok {
			return true
		}
	}
	return false
}

// titleSimilarity 衡量两个标题是否指同一事件。
//
// 判据取最大值，但都要求「短标题的大部分都被覆盖」，
// 否则「巴菲特去世」会把「巴菲特只买过2家中国公司股票」也吸进来
// ——它们共享人名，却是两件事。
func titleSimilarity(a, b string) float64 {
	ra, rb := compactRunes(a), compactRunes(b)
	if len(ra) == 0 || len(rb) == 0 {
		return 0
	}
	return titleSimilarityPrepared(ra, rb, bigramsOf(a), bigramsOf(b))
}

// titleSimilarityPrepared 与 titleSimilarity 等价，但接收调用方预计算好的紧凑串与
// bigram 集合，避免在成对聚合时对同一标题反复 NormalizeSpace / 切片 / 建 bigram。
func titleSimilarityPrepared(ra, rb []rune, A, B map[string]struct{}) float64 {
	if len(ra) == 0 || len(rb) == 0 {
		return 0
	}
	inter := 0
	for k := range A {
		if _, ok := B[k]; ok {
			inter++
		}
	}
	shorterBigrams := len(A)
	shorterRunes := len(ra)
	if len(B) < shorterBigrams {
		shorterBigrams = len(B)
	}
	if len(rb) < shorterRunes {
		shorterRunes = len(rb)
	}
	if shorterBigrams == 0 || shorterRunes == 0 {
		return 0
	}
	coverage := float64(inter) / float64(shorterBigrams)

	// 共同子串占「较短标题」的比例：两个标题共享 6 字，
	// 但短标题只有 7 字时是同一件事；短标题有 20 字时只是提到了同一个主体。
	common := longestCommonSubstringRunes(ra, rb)
	ratio := float64(common) / float64(shorterRunes)

	var substrScore float64
	switch {
	case common >= 8 && ratio >= 0.5:
		substrScore = 1
	case common >= 6 && ratio >= 0.4:
		substrScore = 0.9
	case common >= 5 && ratio >= 0.35:
		substrScore = 0.78
	}

	// 两边都需要有足够多的共同片段，避免只共享一个实体就合并。
	if common < 3 {
		coverage *= 0.7
	}
	if substrScore > coverage {
		return substrScore
	}
	return coverage
}

func compactRunes(s string) []rune {
	return []rune(strings.Join(strings.Fields(textutil.NormalizeSpace(s)), ""))
}

// longestCommonSubstringRunes 返回两个字符串最长公共子串的字符数。
func longestCommonSubstringRunes(ra, rb []rune) int {
	if len(ra) == 0 || len(rb) == 0 {
		return 0
	}
	if len(ra) > len(rb) {
		ra, rb = rb, ra
	}
	prev := make([]int, len(ra)+1)
	cur := make([]int, len(ra)+1)
	best := 0
	for i := 1; i <= len(rb); i++ {
		for j := 1; j <= len(ra); j++ {
			if rb[i-1] == ra[j-1] {
				cur[j] = prev[j-1] + 1
				if cur[j] > best {
					best = cur[j]
				}
			} else {
				cur[j] = 0
			}
		}
		prev, cur = cur, prev
		for j := range cur {
			cur[j] = 0
		}
	}
	return best
}

func bigramsOf(s string) map[string]struct{} {
	s = strings.Join(strings.Fields(textutil.NormalizeSpace(s)), "")
	runes := []rune(s)
	out := make(map[string]struct{}, len(runes))
	for i := 0; i+1 < len(runes); i++ {
		out[string(runes[i:i+2])] = struct{}{}
	}
	return out
}

func parseHeat(s string) int64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	var v int64
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0
		}
		v = v*10 + int64(r-'0')
		if v > 1<<50 {
			return 0
		}
	}
	return v
}
