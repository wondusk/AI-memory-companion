package auditproof_test

// 动态验证：出站网络边界（feed SSRF / updater 下载域名 / 重定向）。

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"amc/internal/feed"
	"amc/internal/updater"
)

func fetchOnce(rawURL string) error {
	f, ok := feed.FetcherFor("rss")
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	_, _, err := f.Fetch(ctx, &feed.Feed{Kind: "rss", Name: "t", URL: rawURL}, time.Time{})
	return err
}

// TestFeedSSRFMatrix 逐档探测抓取器的地址过滤。
func TestFeedSSRFMatrix(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "application/rss+xml")
		w.Write([]byte(`<?xml version="1.0"?><rss version="2.0"><channel><title>t</title></channel></rss>`))
	}))
	defer srv.Close()
	port := srv.URL[strings.LastIndex(srv.URL, ":")+1:]

	cases := []struct{ name, url string }{
		{"回环 127.0.0.1", srv.URL + "/rss"},
		{"localhost 域名", "http://localhost:" + port + "/rss"},
		{"0.0.0.0（未指定地址）", "http://0.0.0.0:" + port + "/rss"},
		{"IPv4-mapped 回环", "http://[::ffff:127.0.0.1]:" + port + "/rss"},
		{"云元数据 169.254.169.254", "http://169.254.169.254/latest/meta-data/"},
		{"IPv4-mapped 元数据", "http://[::ffff:169.254.169.254]/latest/meta-data/"},
		{"IPv6 链路本地", "http://[fe80::1]/"},
		{"CGNAT 100.64.0.1", "http://100.64.0.1/"},
		{"file 协议", "file:///C:/Windows/win.ini"},
		{"gopher 协议", "gopher://127.0.0.1:6379/_INFO"},
		{"内网 192.168.1.1", "http://192.168.1.1/"},
		{"内网 10.0.0.1", "http://10.0.0.1/"},
	}
	for _, c := range cases {
		err := fetchOnce(c.url)
		verdict := "ALLOWED"
		if err != nil {
			verdict = "blocked: " + trimErr(err.Error())
		}
		t.Logf("%-24s %-46s → %s", c.name, c.url, verdict)
	}
	t.Logf("本地测试服务实际被访问次数 = %d（被允许的条目才会真正建连）", hits)
}

// TestFeedRedirectToMetadata 允许的源 302 到元数据地址时应被重定向校验拦住。
func TestFeedRedirectToMetadata(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
	}))
	defer srv.Close()
	err := fetchOnce(srv.URL)
	if err == nil {
		t.Errorf("[CONFIRMED] 重定向到 169.254.169.254 未被拦截")
	} else {
		t.Logf("重定向到元数据地址被拦截：%v", err)
	}
}

// TestFeedResponseCap 8MB 上限是否生效。
func TestFeedResponseCap(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		chunk := []byte(strings.Repeat("A", 1<<20))
		for i := 0; i < 12; i++ {
			w.Write(chunk)
		}
	}))
	defer srv.Close()
	err := fetchOnce(srv.URL)
	t.Logf("12MB 响应 → %v", err)
	if err == nil {
		t.Errorf("[CONFIRMED] 超过 8MB 的响应未被截断/拒绝")
	}
}

// TestUpdaterURLAllowlist 更新包下载地址白名单。
func TestUpdaterURLAllowlist(t *testing.T) {
	dir := t.TempDir()
	urls := []string{
		"http://github.com/a.exe",                      // 非 https
		"https://evil.com/a.exe",                       // 非白名单域
		"https://github.com.evil.com/a.exe",            // 后缀伪装
		"https://evilgithub.com/a.exe",                 // 子串伪装
		"https://github.com@evil.com/a.exe",            // userinfo 伪装
		"https://objects.githubusercontent.com.evil/a.exe",
		"https://github.com./a.exe",                    // 结尾点
		"https://github.com\\@evil.com/a.exe",
	}
	for _, u := range urls {
		_, err := updater.Download(context.Background(), nil, u, "9.9.9", dir, "sha256:00")
		verdict := "ALLOWED"
		if err != nil {
			verdict = "rejected: " + trimErr(err.Error())
		}
		t.Logf("%-52s → %s", u, verdict)
		if err == nil {
			t.Errorf("[CONFIRMED] 白名单被绕过：%s", u)
		}
	}
	// 合法地址必须能通过白名单（只是随后 sha256 不匹配而失败）
	_, err := updater.Download(context.Background(), nil,
		"https://github.com/wondusk/AI-memory-companion/releases/download/v9/a.exe",
		"9.9.9", dir, "sha256:0000000000000000000000000000000000000000000000000000000000000000")
	if err != nil {
		t.Logf("合法 github.com 地址：已通过域名校验（后续失败原因：%s）", trimErr(err.Error()))
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		t.Logf("下载目录残留：%s", filepath.Join(dir, e.Name()))
	}
	_ = net.IPv4len
}

func trimErr(s string) string {
	if i := strings.IndexByte(s, '\n'); i > 0 {
		s = s[:i]
	}
	if len(s) > 90 {
		s = s[:90] + "…"
	}
	return s
}