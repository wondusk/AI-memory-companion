package feed

import (
	"testing"
)

func TestClusterMergesSameEvent(t *testing.T) {
	items := []HotItem{
		{Platform: "bing", Name: "必应热搜", Rank: 1, Title: "“股神”巴菲特去世", URL: "https://a"},
		{Platform: "baidu", Name: "百度热搜", Rank: 2, Title: "巴菲特去世：只把0.5%遗产留给孩子", URL: "https://b"},
		{Platform: "toutiao", Name: "头条热榜", Rank: 1, Title: "“股神”巴菲特去世", URL: "https://c"},
		{Platform: "zhihu", Name: "知乎热榜", Rank: 3, Title: "股神巴菲特去世，如何评价他的一生？", URL: "https://d"},
		{Platform: "douyin", Name: "抖音热榜", Rank: 2, Title: "让世界见识到中餐的厉害", URL: "https://e"},
	}
	clusters := ClusterHot(items, ClusterOptions{})
	if len(clusters) != 2 {
		t.Fatalf("应聚成 2 个事件（巴菲特 / 中餐），实际 %d", len(clusters))
	}
	top := clusters[0]
	if len(top.Platforms) != 4 {
		t.Fatalf("巴菲特事件应覆盖 4 个平台，实际 %v", top.Platforms)
	}
	if top.Score < 0.9 {
		t.Fatalf("四平台上榜应高分，实际 %.2f", top.Score)
	}
	if top.URL == "" || top.Title == "" {
		t.Fatalf("代表条目不应为空: %+v", top)
	}
}

func TestClusterKeepsUnrelatedApart(t *testing.T) {
	items := []HotItem{
		{Platform: "bing", Rank: 1, Title: "某地发生地震"},
		{Platform: "baidu", Rank: 1, Title: "国足 2 比 4 不敌塞尔维亚"},
		{Platform: "toutiao", Rank: 1, Title: "百城房价出炉"},
	}
	clusters := ClusterHot(items, ClusterOptions{})
	if len(clusters) != 3 {
		t.Fatalf("三条无关内容不应合并，实际 %d 组", len(clusters))
	}
	for _, c := range clusters {
		if len(c.Platforms) != 1 {
			t.Fatalf("单平台上榜的事件不应合并: %+v", c.Platforms)
		}
	}
}

func TestClusterSinglePlatformScoresLow(t *testing.T) {
	clusters := ClusterHot([]HotItem{{Platform: "bing", Rank: 1, Title: "只在必应出现"}}, ClusterOptions{})
	if len(clusters) != 1 {
		t.Fatal("应有一组")
	}
	if clusters[0].Score >= 0.72 {
		t.Fatalf("单平台不应达到双平台的分数，实际 %.2f", clusters[0].Score)
	}
}

func TestClusterRespectsPerPlatformLimit(t *testing.T) {
	var items []HotItem
	for i := 1; i <= 50; i++ {
		items = append(items, HotItem{Platform: "baidu", Rank: i, Title: "不同内容" + string(rune('A'+i%26)) + string(rune('a'+i%20))})
	}
	clusters := ClusterHot(items, ClusterOptions{MaxPerPlatform: 10})
	total := 0
	for _, c := range clusters {
		total += len(c.Members)
	}
	if total > 10 {
		t.Fatalf("单平台应最多参与 10 条，实际 %d", total)
	}
}

func TestTitleSimilarity(t *testing.T) {
	if titleSimilarity("“股神”巴菲特去世", "“股神”巴菲特去世") < 0.99 {
		t.Fatal("完全相同应接近 1")
	}
	if titleSimilarity("巴菲特去世", "巴菲特去世：只把0.5%遗产留给孩子") < 0.6 {
		t.Fatal("同一事件的简繁标题应判为相似")
	}
	if titleSimilarity("国足不敌塞尔维亚", "百城房价出炉") > 0.2 {
		t.Fatal("无关标题应低分")
	}
}

func TestNgramsShort(t *testing.T) {
	g := ngrams("短", 3)
	if len(g) != 1 {
		t.Fatalf("短于 n 时应返回整体，实际 %v", g)
	}
}
