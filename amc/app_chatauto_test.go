package main

import (
	"strings"
	"testing"
)

// TestParseChatAutoTarget 覆盖「微信:名」「QQ:名」「裸名」三种配置写法。
func TestParseChatAutoTarget(t *testing.T) {
	cases := []struct {
		in       string
		platform string
		name     string
		ok       bool
	}{
		{"微信:AI 研发群", "wechat", "AI 研发群", true},
		{"微信：家人群", "wechat", "家人群", true},
		{"QQ:123456", "qq", "123456", true},
		{"qq:测试", "qq", "测试", true},
		{"wx:notes", "wechat", "notes", true},
		{"家人群", "", "家人群", true},
		{"  ", "", "", false},
		{"微信:", "", "", false},
	}
	for _, c := range cases {
		got, ok := parseChatAutoTarget(c.in)
		if ok != c.ok {
			t.Fatalf("%q ok=%v, 期望 %v", c.in, ok, c.ok)
		}
		if ok && (got.Platform != c.platform || got.Name != c.name) {
			t.Fatalf("%q 解析为 %+v, 期望 platform=%q name=%q", c.in, got, c.platform, c.name)
		}
	}
}

func TestMatchSessionName(t *testing.T) {
	if !matchSessionName("AI 研发群", "AI 研发群（32）") {
		t.Fatal("会话名包含配置名应匹配")
	}
	if !matchSessionName("家人群", "家人群") {
		t.Fatal("完全相等应匹配")
	}
	if matchSessionName("研发", "家人群") {
		t.Fatal("无关会话不应匹配")
	}
	if matchSessionName("", "家人群") || matchSessionName("家人群", "") {
		t.Fatal("空串不应匹配")
	}
}

func TestChatAutoLink(t *testing.T) {
	if got := chatAutoLink(ChatAutoReport{}); got != "wechat" {
		t.Fatalf("空报告应回退微信页，实际 %q", got)
	}
	onlyQQ := ChatAutoReport{Sessions: []ChatAutoSessionReport{{Platform: "qq"}, {Platform: "qq"}}}
	if got := chatAutoLink(onlyQQ); got != "qq" {
		t.Fatalf("纯 QQ 日报应跳 QQ 页，实际 %q", got)
	}
	mixed := ChatAutoReport{Sessions: []ChatAutoSessionReport{{Platform: "qq"}, {Platform: "wechat"}}}
	if got := chatAutoLink(mixed); got != "wechat" {
		t.Fatalf("含微信的报告应跳微信页，实际 %q", got)
	}
}

func TestChatAutoBody(t *testing.T) {
	report := ChatAutoReport{
		Sessions: []ChatAutoSessionReport{
			{Platform: "wechat", Session: "研发群", NewItems: 3, Written: 2, Top: []string{"版本 0.2.3 今天发布", "明天评审接口"}},
			{Platform: "qq", Session: "家人群", NewItems: 0},
		},
		Warnings: []string{"微信未连接"},
	}
	body := chatAutoBody(report)
	for _, want := range []string{"分析了 2 个会话", "微信·研发群 3 条新内容", "已入库 2", "1 条提示", "版本 0.2.3 今天发布"} {
		if !strings.Contains(body, want) {
			t.Fatalf("正文缺少 %q：%s", want, body)
		}
	}
}
