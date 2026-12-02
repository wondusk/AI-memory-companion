package feed

import "strings"

// 内置源的分类。按「内容形态」分，不再混用栏目与领域两种维度。
const (
	CategoryDaily    = "每日精品"
	CategoryNews     = "新闻"
	CategoryTech     = "科技"
	CategoryAI       = "AI"
	CategoryEngineer = "工程"
)

// Preset 是一条内置推荐源。全部在 2026-12-02 实测可直接抓取（≥1 条）。
// 平台热榜不在这里，见 hotlist.go；个人账号见 RSSHubRoutes。
type Preset struct {
	Category string `json:"category"`
	Name     string `json:"name"`
	URL      string `json:"url"`
	Desc     string `json:"desc"`
	// Kind 默认 rss；预设 JSON 接口填 json。
	Kind string `json:"kind,omitempty"`
	// Provider 是 JSON 数据源映射预设名（见 jsonSpecs）。
	Provider string `json:"provider,omitempty"`
}

// ConfigJSON 把预设的数据源信息序列化到 source_feed.config_json。
func (p Preset) ConfigJSON() string {
	if p.Provider == "" {
		return "{}"
	}
	return `{"provider":"` + p.Provider + `"}`
}

// dailyJSON 构造一条 JSON 数据源预设，避免手写空字段。
func dailyJSON(category, name, url, desc, provider string) Preset {
	return Preset{Category: category, Name: name, URL: url, Desc: desc, Kind: KindJSON, Provider: provider}
}

// rssPreset 构造一条 RSS 预设。
func rssPreset(category, name, url, desc string) Preset {
	return Preset{Category: category, Name: name, URL: url, Desc: desc}
}

// Presets 是内置源目录，按分类排列。加入前仍会走一次真实抓取检测。
var Presets = []Preset{
	// 每日精品：非新闻类，每天内容不同，适合单独看
	dailyJSON(CategoryDaily, "历史上的今天", "https://60s.viki.moe/v2/today_in_history", "每天若干条当日历史事件", "history"),
	dailyJSON(CategoryDaily, "每日一文（今日诗词）", "https://v2.jinrishici.com/one.json", "每天一首古诗词", "poetry"),
	dailyJSON(CategoryDaily, "Bing 每日壁纸", "https://www.bing.com/HPImageArchive.aspx?format=js&idx=0&n=7&mkt=zh-CN", "必应每日壁纸与背景故事", "bingwallpaper"),

	// 新闻
	rssPreset(CategoryNews, "人民网 · 时政", "http://www.people.com.cn/rss/politics.xml", "权威时政新闻"),
	rssPreset(CategoryNews, "中国新闻网 · 滚动", "https://www.chinanews.com.cn/rss/scroll-news.xml", "综合新闻滚动更新"),
	rssPreset(CategoryNews, "IT之家", "https://www.ithome.com/rss/", "国内科技新闻，更新最快"),
	rssPreset(CategoryNews, "36氪", "https://www.36kr.com/feed", "创业与商业科技报道"),

	// 科技
	rssPreset(CategoryTech, "少数派", "https://sspai.com/feed", "数字生活与效率工具"),
	rssPreset(CategoryTech, "爱范儿", "https://www.ifanr.com/feed", "消费电子与产品评测"),
	rssPreset(CategoryTech, "极客公园", "https://www.geekpark.net/rss", "科技趋势与产品观察"),
	rssPreset(CategoryTech, "雷峰网", "https://www.leiphone.com/feed", "AI 与前沿科技报道"),
	rssPreset(CategoryTech, "InfoQ 中文", "https://www.infoq.cn/feed", "架构、后端与工程实践"),
	rssPreset(CategoryTech, "开源中国", "https://www.oschina.net/news/rss", "开源项目与社区动态"),
	rssPreset(CategoryTech, "Solidot", "https://www.solidot.org/index.rss", "奇客资讯，科技简讯"),
	rssPreset(CategoryTech, "Appinn 小众软件", "https://www.appinn.com/feed/", "小而美的软件推荐"),

	// AI
	rssPreset(CategoryAI, "量子位", "https://www.qbitai.com/feed", "中文 AI 资讯"),
	rssPreset(CategoryAI, "OpenAI News", "https://openai.com/news/rss.xml", "OpenAI 官方发布"),

	// 工程
	rssPreset(CategoryEngineer, "阮一峰的网络日志", "https://www.ruanyifeng.com/blog/atom.xml", "技术随笔与周刊"),
	rssPreset(CategoryEngineer, "GitHub Blog", "https://github.blog/feed/", "GitHub 官方工程与产品博客"),
	rssPreset(CategoryEngineer, "Cloudflare Blog", "https://blog.cloudflare.com/rss/", "网络、边缘计算与基础设施"),
}

// PresetCategories 返回出现过的分类（保持顺序）。
func PresetCategories() []string {
	seen := map[string]struct{}{}
	var out []string
	for _, p := range Presets {
		if _, ok := seen[p.Category]; ok {
			continue
		}
		seen[p.Category] = struct{}{}
		out = append(out, p.Category)
	}
	return out
}

// RSSHubRoute 是个人账号的 RSSHub 路由模板；:uid 之类的占位符会被替换。
type RSSHubRoute struct {
	Platform    string   `json:"platform"`
	Label       string   `json:"label"`
	Route       string   `json:"route"`
	Hint        string   `json:"hint"`
	Params      []string `json:"params"`
	NeedsJS     bool     `json:"needs_js"`
	NeedsCookie bool     `json:"needs_cookie"`
}

// RSSHubRoutes 只收录「热榜页无法直接获取」的个人账号内容。
// 知乎热榜、B站热门、豆瓣在映已由热榜页直连，不再重复列在这里。
var RSSHubRoutes = []RSSHubRoute{
	{Platform: "bilibili", Label: "B站 UP 主投稿", Route: "/bilibili/user/video/:uid",
		Hint: "UP 主空间地址里的数字 UID", Params: []string{"uid"}},
	{Platform: "bilibili", Label: "B站 UP 主动态", Route: "/bilibili/user/dynamic/:uid",
		Hint: "UP 主空间地址里的数字 UID（含动态与转发）", Params: []string{"uid"}, NeedsJS: true},
	{Platform: "zhihu", Label: "知乎用户动态", Route: "/zhihu/people/activities/:uid",
		Hint: "用户主页 URL 中 people/ 后那串 ID", Params: []string{"uid"}, NeedsJS: true},
	{Platform: "weibo", Label: "微博用户", Route: "/weibo/user/:uid",
		Hint: "微博主页 URL 里的数字 UID", Params: []string{"uid"}, NeedsJS: true, NeedsCookie: true},
	{Platform: "xiaohongshu", Label: "小红书用户笔记", Route: "/xiaohongshu/user/:uid/notes",
		Hint: "主页 URL 的 user/profile/ 后那串 ID", Params: []string{"uid"}, NeedsJS: true, NeedsCookie: true},
}

// RoutePlaceholders 返回路由里需要填写的占位符名（去掉冒号）。
func RoutePlaceholders(route string) []string {
	var out []string
	for i := 0; i < len(route); i++ {
		if route[i] != ':' {
			continue
		}
		j := i + 1
		for j < len(route) && (route[j] == '_' ||
			route[j] >= 'a' && route[j] <= 'z' ||
			route[j] >= 'A' && route[j] <= 'Z' ||
			route[j] >= '0' && route[j] <= '9') {
			j++
		}
		if j > i+1 {
			out = append(out, route[i+1:j])
		}
		i = j - 1
	}
	return out
}

// FillRoute 用参数替换占位符；返回缺失的参数名，便于调用方提示。
func FillRoute(route string, params map[string]string) (string, []string) {
	out := route
	var missing []string
	for _, name := range RoutePlaceholders(route) {
		value := ""
		if params != nil {
			value = params[name]
		}
		if value == "" {
			missing = append(missing, name)
			continue
		}
		out = strings.ReplaceAll(out, ":"+name, value)
	}
	return out, missing
}

// BuildRSSHubURL 把实例地址与路由拼成完整地址；route 为空时返回空串。
func BuildRSSHubURL(instance, route string) string {
	inst := trimRightSlash(instance)
	if route == "" {
		return ""
	}
	if route[0] != '/' {
		route = "/" + route
	}
	return inst + route
}

func trimRightSlash(s string) string {
	for len(s) > 0 && s[len(s)-1] == '/' {
		s = s[:len(s)-1]
	}
	return s
}

// DefaultRSSHub 是一个实测可用的公共实例，作为「一键订阅」的默认值。
// 它随时可能失效或被限流，所以界面上允许替换。
const DefaultRSSHub = "https://rsshub.liumingye.cn"

// ParseBilibiliUID 从用户粘贴的内容里取出 UP 主 UID。
// 支持：纯数字、"https://space.bilibili.com/123456"、带参数的链接。
func ParseBilibiliUID(input string) (string, bool) {
	s := strings.TrimSpace(input)
	if s == "" {
		return "", false
	}
	// 纯数字
	allDigits := true
	for _, r := range s {
		if r < '0' || r > '9' {
			allDigits = false
			break
		}
	}
	if allDigits {
		return s, true
	}
	// 从 URL 里找 /<数字>
	lower := strings.ToLower(s)
	if !strings.Contains(lower, "bilibili.com") && !strings.Contains(lower, "b23.tv") {
		return "", false
	}
	start := -1
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			// 数字串结束；至少 3 位才算 UID，避免路径里的年份误判
			if i-start >= 3 {
				return s[start:i], true
			}
			start = -1
		}
	}
	if start >= 0 && len(s)-start >= 3 {
		return s[start:], true
	}
	return "", false
}
