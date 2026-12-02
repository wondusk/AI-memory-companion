package feed

import (
	"strings"
	"testing"
)

func TestPresetsAllRSS(t *testing.T) {
	if len(Presets) == 0 {
		t.Fatal("内置源目录不应为空")
	}
	seen := map[string]struct{}{}
	for _, p := range Presets {
		if p.Name == "" || p.URL == "" || p.Category == "" {
			t.Fatalf("内置源字段不完整: %+v", p)
		}
		if !strings.HasPrefix(p.URL, "http://") && !strings.HasPrefix(p.URL, "https://") {
			t.Fatalf("内置源地址非法: %s", p.URL)
		}
		if _, ok := seen[p.URL]; ok {
			t.Fatalf("内置源重复: %s", p.URL)
		}
		seen[p.URL] = struct{}{}
	}
}

func TestPresetCategoriesOrderedUnique(t *testing.T) {
	cats := PresetCategories()
	if len(cats) == 0 {
		t.Fatal("分类不应为空")
	}
	seen := map[string]struct{}{}
	for _, c := range cats {
		if _, ok := seen[c]; ok {
			t.Fatalf("分类重复: %s", c)
		}
		seen[c] = struct{}{}
	}
}

func TestBuildRSSHubURL(t *testing.T) {
	cases := []struct{ inst, route, want string }{
		{"https://rsshub.example.com", "/bilibili/user/video/123", "https://rsshub.example.com/bilibili/user/video/123"},
		{"https://rsshub.example.com/", "zhihu/hot", "https://rsshub.example.com/zhihu/hot"},
		{"https://rsshub.example.com///", "/zhihu/hot", "https://rsshub.example.com/zhihu/hot"},
		{"https://rsshub.example.com", "", ""},
	}
	for _, c := range cases {
		if got := BuildRSSHubURL(c.inst, c.route); got != c.want {
			t.Fatalf("BuildRSSHubURL(%q, %q) = %q, want %q", c.inst, c.route, got, c.want)
		}
	}
}

func TestRSSHubRoutesValid(t *testing.T) {
	seen := map[string]struct{}{}
	for _, r := range RSSHubRoutes {
		if r.Platform == "" || r.Label == "" {
			t.Fatalf("路由模板字段不完整: %+v", r)
		}
		if r.Route == "" {
			continue // 平台内嵌服务的占位项
		}
		if !strings.HasPrefix(r.Route, "/") {
			t.Fatalf("路由应以 / 开头: %s", r.Route)
		}
		if _, ok := seen[r.Route]; ok {
			t.Fatalf("路由重复: %s", r.Route)
		}
		seen[r.Route] = struct{}{}
	}
}

func TestPresetCategoriesAreStable(t *testing.T) {
	cats := PresetCategories()
	want := []string{CategoryDaily, CategoryNews, CategoryTech, CategoryAI, CategoryEngineer}
	if len(cats) != len(want) {
		t.Fatalf("分类数量应为 %d，实际 %v", len(want), cats)
	}
	for i := range want {
		if cats[i] != want[i] {
			t.Fatalf("分类顺序不符，期望 %v 实际 %v", want, cats)
		}
	}
}

func TestPresetsUseKnownKind(t *testing.T) {
	for _, p := range Presets {
		if p.Kind == "" {
			continue
		}
		if !ValidKind(p.Kind) {
			t.Fatalf("%s 的类型 %q 不受支持", p.Name, p.Kind)
		}
		if strings.TrimSpace(p.Provider) == "" {
			t.Fatalf("%s 是 JSON 源但缺少 provider", p.Name)
		}
	}
}

func TestRSSHubRoutesExcludeDirectlyFetchable(t *testing.T) {
	// 这些内容已由热榜直连，不应再出现在 RSSHub 路由里。
	forbidden := map[string]string{
		"/zhihu/hot":           "知乎热榜",
		"/bilibili/ranking/0/3/0": "B站热门",
		"/douban/movie/playing":   "豆瓣在映",
		"/weibo/search/hot":       "微博热搜",
	}
	for _, r := range RSSHubRoutes {
		if name, bad := forbidden[r.Route]; bad {
			t.Fatalf("路由 %s（%s）已能直连，应从 RSSHub 模板移除", r.Route, name)
		}
	}
}

func TestAllRoutesHaveHints(t *testing.T) {
	for _, r := range RSSHubRoutes {
		if strings.TrimSpace(r.Hint) == "" {
			t.Fatalf("路由 %s 缺少填写说明", r.Label)
		}
	}
}

func TestParseBilibiliUID(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"2267573", "2267573", true},
		{"https://space.bilibili.com/2267573", "2267573", true},
		{"https://space.bilibili.com/2267573?spm_id_from=333.337", "2267573", true},
		{"space.bilibili.com/546195/dynamic", "546195", true},
		{"  https://space.bilibili.com/8047632/  ", "8047632", true},
		{"https://example.com/123456", "", false},
		{"不是链接", "", false},
		{"", "", false},
	}
	for _, c := range cases {
		got, ok := ParseBilibiliUID(c.in)
		if ok != c.ok || got != c.want {
			t.Fatalf("ParseBilibiliUID(%q) = (%q,%v)，期望 (%q,%v)", c.in, got, ok, c.want, c.ok)
		}
	}
}
