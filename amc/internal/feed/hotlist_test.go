package feed

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func hotTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := connectForTest(filepath.Join(t.TempDir(), "hot.db"))
	if err != nil {
		t.Fatalf("连接失败: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestParseBingHot(t *testing.T) {
	raw := []byte(`{"data":[{"typeName":"TrendingNow","items":[
		{"title":"标题一","url":"/search?q=a","longTitle":"长标题一"},
		{"title":"","url":"/search?q=b"},
		{"title":"标题二","url":"https://cn.bing.com/search?q=c"}]},
		{"typeName":"Other","items":[{"title":"不该进来","url":"/x"}]}]}`)
	items, err := parseBingHot(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("应解析 2 条（跳过空标题与其他区块），实际 %d", len(items))
	}
	if items[0].URL != "https://cn.bing.com/search?q=a" {
		t.Fatalf("相对链接未补全: %s", items[0].URL)
	}
	if items[1].URL != "https://cn.bing.com/search?q=c" {
		t.Fatalf("绝对链接应保留: %s", items[1].URL)
	}
}

func TestParseBaiduHot(t *testing.T) {
	raw := []byte(`{"data":{"cards":[{"content":[
		{"word":"百度一","desc":"说明一","hotScore":"900","rawUrl":"https://www.baidu.com/s?wd=1"}]}]}}`)
	items, err := parseBaiduHot(raw)
	if err != nil || len(items) != 1 {
		t.Fatalf("解析失败: %v len=%d", err, len(items))
	}
	if items[0].Heat != "900" || items[0].URL == "" {
		t.Fatalf("字段未映射: %+v", items[0])
	}
}

func TestParseBilibiliHot(t *testing.T) {
	raw := []byte(`{"data":{"list":[{"title":"视频","bvid":"BV1xx","desc":"简介","owner":{"name":"UP主"},"stat":{"view":12345}}]}}`)
	items, err := parseBilibiliHot(raw)
	if err != nil || len(items) != 1 {
		t.Fatalf("解析失败: %v", err)
	}
	if items[0].URL != "https://www.bilibili.com/video/BV1xx" {
		t.Fatalf("链接错误: %s", items[0].URL)
	}
	if items[0].Heat != "12345" {
		t.Fatalf("播放量未映射: %s", items[0].Heat)
	}
	if !strings.HasPrefix(items[0].Summary, "UP主：") {
		t.Fatalf("作者未拼进摘要: %s", items[0].Summary)
	}
}

func TestHotStoreSaveAndList(t *testing.T) {
	db := hotTestDB(t)
	s := &HotStore{DB: db}
	items := []HotItem{
		{Rank: 1, ID: "x1", Title: "第一条", URL: "https://a", Heat: "10"},
		{Rank: 2, ID: "x2", Title: "第二条"},
	}
	if err := s.Save("bing", items); err != nil {
		t.Fatal(err)
	}
	got, err := s.Items("bing")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Title != "第一条" {
		t.Fatalf("读取异常: %+v", got)
	}
	// 再次保存应整体替换，不留旧条目
	if err := s.Save("bing", items[:1]); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Items("bing")
	if len(got) != 1 {
		t.Fatalf("重复保存应替换为 1 条，实际 %d", len(got))
	}
	plats, err := s.ListPlatforms()
	if err != nil {
		t.Fatal(err)
	}
	var bing *HotPlatform
	for i := range plats {
		if plats[i].Key == "bing" {
			bing = &plats[i]
		}
	}
	if bing == nil || bing.Status != "ok" || bing.Count != 1 {
		t.Fatalf("平台状态未更新: %+v", bing)
	}
}

func TestHotPlatformToggle(t *testing.T) {
	db := hotTestDB(t)
	s := &HotStore{DB: db}
	if err := s.SetEnabled("douyin", false); err != nil {
		t.Fatal(err)
	}
	plats, _ := s.ListPlatforms()
	for _, p := range plats {
		if p.Key == "douyin" && p.Enabled {
			t.Fatal("抖音应已关闭")
		}
	}
	if err := s.MarkError("douyin", errString("boom")); err != nil {
		t.Fatal(err)
	}
	plats, _ = s.ListPlatforms()
	for _, p := range plats {
		if p.Key == "douyin" {
			if p.Status != "error" || p.Error == "" {
				t.Fatalf("失败状态未记录: %+v", p)
			}
			if p.Enabled {
				t.Fatal("标记失败不应把平台重新打开")
			}
		}
	}
}

type errString string

func (e errString) Error() string { return string(e) }
