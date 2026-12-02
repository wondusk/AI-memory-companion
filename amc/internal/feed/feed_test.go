package feed

import (
	"context"
	"database/sql"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"amc/internal/config"
	"amc/internal/llm"
	"amc/internal/store"
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := store.Connect(filepath.Join(t.TempDir(), "feed.db"))
	if err != nil {
		t.Fatalf("连接数据库失败: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

const rssSample = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:content="http://purl.org/rss/1.0/modules/content/">
<channel>
  <title>示例博客</title>
  <item>
    <title>关于向量检索的实践</title>
    <link>https://example.com/post/1</link>
    <description>&lt;p&gt;我们 在 项目里 用到了 &lt;b&gt;BM25&lt;/b&gt; 和向量混合检索。&lt;/p&gt;</description>
    <guid>post-1</guid>
    <pubDate>Mon, 01 Dec 2026 10:00:00 +0800</pubDate>
  </item>
  <item>
    <title>短</title>
    <link>https://example.com/post/2</link>
    <description>短</description>
    <guid>post-2</guid>
  </item>
</channel>
</rss>`

const atomSample = `<?xml version="1.0" encoding="utf-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <title>Atom 示例</title>
  <entry>
    <title>SQLite WAL 的并发读写</title>
    <id>urn:uuid:1234</id>
    <updated>2026-12-01T09:00:00Z</updated>
    <link rel="alternate" href="https://example.com/atom/1"/>
    <summary>WAL 模式下读写可以并发，但写入仍然串行。</summary>
    <author><name>某作者</name></author>
  </entry>
</feed>`

func TestParseRSS(t *testing.T) {
	items, err := ParseFeedXML([]byte(rssSample))
	if err != nil {
		t.Fatalf("解析 RSS 失败: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("应解析出 2 条，实际 %d", len(items))
	}
	if items[0].ExternalID != "post-1" {
		t.Fatalf("external id 错误: %s", items[0].ExternalID)
	}
	if items[0].Title != "关于向量检索的实践" {
		t.Fatalf("标题错误: %s", items[0].Title)
	}
	if items[0].Body != "我们 在 项目里 用到了 BM25 和向量混合检索。" {
		t.Fatalf("正文未正确去标签: %q", items[0].Body)
	}
	if items[0].PublishedAt.IsZero() {
		t.Fatal("pubDate 应解析成功")
	}
}

func TestParseAtom(t *testing.T) {
	items, err := ParseFeedXML([]byte(atomSample))
	if err != nil {
		t.Fatalf("解析 Atom 失败: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("应解析出 1 条，实际 %d", len(items))
	}
	if items[0].URL != "https://example.com/atom/1" {
		t.Fatalf("link 解析错误: %s", items[0].URL)
	}
	if items[0].Author != "某作者" {
		t.Fatalf("作者解析错误: %s", items[0].Author)
	}
}

func TestParseInvalidXML(t *testing.T) {
	if _, err := ParseFeedXML([]byte("<html><body>not a feed</body></html>")); err == nil {
		t.Fatal("非订阅源内容应当报错")
	}
}

func TestParseHTMLPage(t *testing.T) {
	page := []byte("<!DOCTYPE html>\n<html><head><title>某平台</title></head><body>内容</body></html>")
	_, err := ParseFeedXML(page)
	if err == nil {
		t.Fatal("HTML 页面应当报错")
	}
	if !strings.Contains(err.Error(), "网页而不是 RSS/Atom") {
		t.Fatalf("错误信息应明确指出返回的是网页，实际：%v", err)
	}
}

func TestFilterPass(t *testing.T) {
	cfg := FilterConfig{MinChars: 5}
	if !cfg.Pass(Fetched{Title: "标题", Body: "这是一段足够长的正文内容"}) {
		t.Fatal("正常内容应通过")
	}
	if cfg.Pass(Fetched{Title: "标题", Body: "短"}) {
		t.Fatal("过短内容应被过滤")
	}
	blocked := FilterConfig{MinChars: 2, Blocked: []string{"广告"}}
	if blocked.Pass(Fetched{Title: "含广告", Body: "这是一段正文"}) {
		t.Fatal("命中屏蔽词应被过滤")
	}
	kw := FilterConfig{MinChars: 2, Keywords: []string{"SQLite"}}
	if !kw.Pass(Fetched{Title: "SQLite 调优", Body: "正文足够长"}) {
		t.Fatal("命中关键词应保留")
	}
	if kw.Pass(Fetched{Title: "无关内容", Body: "正文足够长"}) {
		t.Fatal("未命中关键词应丢弃")
	}
}

func TestDedup(t *testing.T) {
	items := []Fetched{
		{ExternalID: "a", Title: "t", Body: "b"},
		{ExternalID: "a", Title: "t2", Body: "b2"},
		{ExternalID: "b", Title: "t", Body: "b"},
	}
	got := Dedup(items)
	if len(got) != 1 {
		t.Fatalf("去重后应剩 1 条，实际 %d", len(got))
	}
}

func TestNormalizeTruncates(t *testing.T) {
	long := ""
	for i := 0; i < MaxBodyChars+50; i++ {
		long += "字"
	}
	out := Normalize(Fetched{Title: "x", Body: long}, time.Now())
	if len([]rune(out.Body)) > MaxBodyChars {
		t.Fatalf("正文应被截断到 %d，实际 %d", MaxBodyChars, len([]rune(out.Body)))
	}
	if out.ExternalID == "" {
		t.Fatal("缺 external_id 时应基于内容生成")
	}
}

func TestValidateFeed(t *testing.T) {
	f := Feed{Kind: "RSS", URL: "https://example.com/feed"}
	if err := f.Validate(); err != nil {
		t.Fatalf("合法源不应报错: %v", err)
	}
	if f.Kind != KindRSS || f.MinScore != 0.6 || f.DailyCap != 30 || f.Weight != 1.0 {
		t.Fatalf("默认值未补齐: %+v", f)
	}
	bad := Feed{Kind: "webpage", URL: "https://example.com"}
	if err := bad.Validate(); err == nil {
		t.Fatal("不支持的 kind 应报错")
	}
}

func TestSSRFBlocked(t *testing.T) {
	cases := []string{
		"http://169.254.169.254/latest/meta-data/",
		"http://100.64.0.1/feed",
		"ftp://example.com/feed",
	}
	for _, raw := range cases {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("测试地址无法解析：%s", raw)
		}
		if err := validatePublicURL(u); err == nil {
			t.Fatalf("应拒绝：%s", raw)
		}
	}
	// 回环与内网是自建 RSSHub 的推荐用法，必须放行。
	for _, raw := range []string{"http://127.0.0.1:1200/feed", "http://192.168.1.10:1200/feed", "https://example.com/feed"} {
		u, _ := url.Parse(raw)
		if err := validatePublicURL(u); err != nil {
			t.Fatalf("%s 不应被拒绝: %v", raw, err)
		}
	}
}

func TestIsBlockedIP(t *testing.T) {
	for _, raw := range []string{"169.254.169.254", "100.64.0.1", "0.0.0.0", "fe80::1", "224.0.0.1"} {
		if ip := net.ParseIP(raw); ip == nil || !isBlockedIP(ip) {
			t.Fatalf("%s 应被判定为受限地址", raw)
		}
	}
	for _, raw := range []string{"8.8.8.8", "127.0.0.1", "10.1.2.3", "192.168.0.1"} {
		if ip := net.ParseIP(raw); ip == nil || isBlockedIP(ip) {
			t.Fatalf("%s 不应被判定为受限", raw)
		}
	}
}

func TestRunnerFetchAndScore(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		w.Header().Set("ETag", `"v1"`)
		_, _ = w.Write([]byte(rssSample))
	}))
	t.Cleanup(srv.Close)

	db := testDB(t)
	s := &Store{DB: db}
	f := &Feed{Kind: KindRSS, Name: "示例博客", URL: srv.URL, Enabled: true}
	if err := s.CreateFeed(f); err != nil {
		t.Fatal(err)
	}

	fake := newFakeLLM(t, func(system, user string) string {
		return `{"items":[{"id":1,"score":0.88,"reason":"与你的检索项目相关","tags":["检索"]}]}`
	})
	runner := &Runner{Store: s, Client: fake.client.WithTask("feed")}
	report, err := runner.RunAll(context.Background(), FilterConfig{MinChars: 5})
	if err != nil {
		t.Fatalf("抓取失败: %v", err)
	}
	if report.Inserted != 1 {
		t.Fatalf("应入库 1 条（短的被过滤），实际 %d", report.Inserted)
	}
	if report.Skipped != 1 {
		t.Fatalf("应有 1 条被过滤，实际 %d", report.Skipped)
	}
	items, err := s.ListItems(time.Now().Format("2006-01-02"), 0, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("应能查到 1 条精选，实际 %d", len(items))
	}
	if items[0].Score <= 0.8 {
		t.Fatalf("打分未写入: %.2f", items[0].Score)
	}
	if items[0].Reason != "与你的检索项目相关" {
		t.Fatalf("理由未写入: %s", items[0].Reason)
	}

	got, err := s.GetFeed(f.ID)
	if err != nil || got == nil {
		t.Fatalf("读取订阅源失败: %v", err)
	}
	if got.ETag != `"v1"` || got.LastStatus != "ok" {
		t.Fatalf("抓取元信息未记录: etag=%q status=%q", got.ETag, got.LastStatus)
	}
}

func TestRunnerRejectsMetadataURL(t *testing.T) {
	db := testDB(t)
	s := &Store{DB: db}
	f := &Feed{Kind: KindRSS, Name: "元数据", URL: "http://169.254.169.254/latest/meta-data/", Enabled: true}
	if err := s.CreateFeed(f); err != nil {
		t.Fatal(err)
	}
	runner := &Runner{Store: s}
	report, err := runner.RunAll(context.Background(), FilterConfig{})
	if err != nil {
		t.Fatalf("整体不应失败: %v", err)
	}
	if len(report.Errors) == 0 {
		t.Fatal("云元数据地址应产生错误")
	}
	got, _ := s.GetFeed(f.ID)
	if got.LastStatus != "error" {
		t.Fatalf("应记录失败状态，实际 %s", got.LastStatus)
	}
}

func TestScoreBatchIgnoresUnknownIDs(t *testing.T) {
	fake := newFakeLLM(t, func(system, user string) string {
		return `{"items":[{"id":999,"score":1,"reason":"x"}]}`
	})
	items := []Item{{ID: 1, Title: "t", Body: "b"}}
	got, err := ScoreBatch(fake.client, InterestProfile{}, items)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("未知 id 应被丢弃，实际 %d", len(got))
	}
}

func TestAdjustWeightAndFeedback(t *testing.T) {
	db := testDB(t)
	s := &Store{DB: db}
	f := &Feed{Kind: KindRSS, Name: "x", URL: "https://example.com/feed", Enabled: true}
	if err := s.CreateFeed(f); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		if err := s.AdjustWeight(f.ID, true); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := s.GetFeed(f.ID)
	if got.Weight > 1.5 {
		t.Fatalf("权重应被夹在 1.5，实际 %.2f", got.Weight)
	}
	for i := 0; i < 40; i++ {
		_ = s.AdjustWeight(f.ID, false)
	}
	got, _ = s.GetFeed(f.ID)
	if got.Weight < 0.5 {
		t.Fatalf("权重应被夹在 0.5，实际 %.2f", got.Weight)
	}
}

func TestHealthReportAndAlert(t *testing.T) {
	db := testDB(t)
	s := &Store{DB: db}
	ok := &Feed{Kind: KindRSS, Name: "正常", URL: "https://example.com/a", Enabled: true}
	bad := &Feed{Kind: KindRSS, Name: "失败源", URL: "https://example.com/b", Enabled: true}
	for _, f := range []*Feed{ok, bad} {
		if err := s.CreateFeed(f); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.MarkFetch(bad.ID, false, "", "", "源返回 HTTP 403"); err != nil {
		t.Fatal(err)
	}
	report, err := HealthReport(s, time.Now(), 48)
	if err != nil {
		t.Fatal(err)
	}
	if len(report) != 2 || report[0].Name != "失败源" {
		t.Fatalf("失败源应排在首位: %+v", report)
	}
	if text := AlertText(report); text == "" {
		t.Fatal("应生成告警文案")
	}
}

func TestParseFilterKeywordsAndMinChars(t *testing.T) {
	cfg := ParseFilter(`{"keywords":["项目"],"blocked":["广告"]}`)
	if len(cfg.Keywords) != 1 || cfg.Keywords[0] != "项目" {
		t.Fatalf("关键词未解析: %+v", cfg)
	}
	if len(cfg.Blocked) != 1 || cfg.Blocked[0] != "广告" {
		t.Fatalf("屏蔽词未解析: %+v", cfg)
	}
	cfg2 := ParseFilter(`{"min_chars":25}`)
	if cfg2.effectiveMinChars() != 25 {
		t.Fatalf("显式配置应生效，实际 %d", cfg2.effectiveMinChars())
	}
	cfg3 := ParseFilter("")
	if cfg3.effectiveMinChars() != defaultMinChars {
		t.Fatalf("空配置应回落到默认 %d，实际 %d", defaultMinChars, cfg3.effectiveMinChars())
	}
}

func TestBriefAndPromote(t *testing.T) {
	items := []Item{
		{Title: "第一条", FeedName: "A", Body: "正文", Reason: "相关"},
		{Title: "第二条", FeedName: "B", Body: "正文2"},
	}
	title, body := Brief(items)
	if title != "今日精选 2 条" || body == "" {
		t.Fatalf("通知文案异常: %q / %q", title, body)
	}
	if t2, b2 := Brief(nil); t2 != "" || b2 != "" {
		t.Fatal("空列表不应产生文案")
	}
	text, key := Promote(&items[0])
	if key != "feed:0" || text == "" {
		t.Fatalf("存入文本异常: %q / %q", key, text)
	}
}

// newFakeLLM 起一个只返回固定文本的 Anthropic 兼容服务。
type fakeLLM struct {
	client *llm.Client
}

func newFakeLLM(t *testing.T, respond func(system, user string) string) *fakeLLM {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			System   string `json:"system"`
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		user := ""
		if len(req.Messages) > 0 {
			user = req.Messages[0].Content
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"content": []map[string]any{{"type": "text", "text": respond(req.System, user)}},
		})
	}))
	t.Cleanup(srv.Close)
	return &fakeLLM{client: llm.New(config.LLMConfig{
		APIKey: "test", BaseURL: srv.URL, Model: "test", MaxTokens: 4096, Timeout: 5 * time.Second,
	})}
}

func TestNormalizeFillsShortBodyWithTitle(t *testing.T) {
	out := Normalize(Fetched{Title: "微软 Ignite 2026 回顾", Body: ""}, time.Now())
	if len([]rune(out.Body)) < 12 {
		t.Fatalf("空正文应由标题补足，实际 %q", out.Body)
	}
	if !strings.HasPrefix(out.Body, "微软 Ignite 2026 回顾") {
		t.Fatalf("补足后应以标题开头，实际 %q", out.Body)
	}
	long := Fetched{Title: "标题", Body: "这是一段足够长的正文内容，不应该被标题覆盖掉。"}
	got := Normalize(long, time.Now())
	if got.Body != long.Body {
		t.Fatalf("正常正文不应被改动，实际 %q", got.Body)
	}
}

func connectForTest(path string) (*sql.DB, error) {
	return store.Connect(path)
}

func TestFetchFeedTitle(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(`<?xml version="1.0"?><rss version="2.0"><channel>
			<title>DIYgod 的 bilibili 空间</title>
			<item><title>视频</title><link>https://x</link><description>d</description></item>
		</channel></rss>`))
	}))
	t.Cleanup(srv.Close)
	got := FetchFeedTitle(context.Background(), srv.URL)
	if got != "DIYgod 的 bilibili 空间" {
		t.Fatalf("应取到频道标题，实际 %q", got)
	}
}
