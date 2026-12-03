package chatimport

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTmp(t *testing.T, name, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestParseTXT(t *testing.T) {
	content := "张三 2026-12-03 14:32\n明天下午三点开产品评审会，记得带 Q3 报告\n\n李四 2026-12-03 14:33\n好的\n\n王五 2026-12-03 14:34\n融资 8000 万，版本 1.3 已上线 https://example.com/q4"
	p := writeTmp(t, "chat.txt", content)
	res, err := ParseFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if res.Parsed < 2 {
		t.Fatalf("至少解析出 2 条有效消息，实际 %d", res.Parsed)
	}
	// 过滤后应保留高价值消息
	got := Filter(res.Messages, 0.3)
	if len(got) == 0 {
		t.Fatal("应筛出至少一条高价值消息")
	}
	foundReview := false
	for _, g := range got {
		if contains(g.Text, "产品评审会") {
			foundReview = true
		}
	}
	if !foundReview {
		t.Fatalf("应命中产品评审会消息，实际：%+v", got)
	}
}

func TestParseHTML(t *testing.T) {
	html := `<html><head><style>.x{}</style></head><body>
<div class="msg"><span class="who">张三 2026-12-03 14:32</span><p>数据库升级到 v9 融资 5000 万</p></div>
<div class="msg"><span class="who">李四 14:33</span><p>收到</p></div>
</body></html>`
	p := writeTmp(t, "chat.html", html)
	res, err := ParseFile(p)
	if err != nil {
		t.Fatal(err)
	}
	got := Filter(res.Messages, 0.25)
	if len(got) == 0 {
		t.Fatalf("HTML 应筛出高价值消息，解析到 %d 条", res.Parsed)
	}
	if !contains(got[0].Text, "v9") && !contains(got[0].Text, "融资") {
		t.Fatalf("最高分应为数据库升级消息，实际 %q", got[0].Text)
	}
}

func TestRejectUnsupported(t *testing.T) {
	p := writeTmp(t, "x.pdf", "abc")
	if _, err := ParseFile(p); err == nil {
		t.Fatal("不支持的扩展名应报错")
	}
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }
