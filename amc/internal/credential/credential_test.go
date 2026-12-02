package credential

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	return NewStore(t.TempDir())
}

func TestSaveAndGetEncrypted(t *testing.T) {
	s := newStore(t)
	if err := s.Save("bilibili", map[string]string{"SESSDATA": "abc123", "bili_jct": "def"}); err != nil {
		t.Fatal(err)
	}
	r, ok := s.Get("bilibili")
	if !ok || r.Cookies["SESSDATA"] != "abc123" {
		t.Fatalf("读取失败: %+v", r)
	}
	if r.SavedAt == "" {
		t.Fatal("应记录保存时间")
	}
}

func TestFileIsEncrypted(t *testing.T) {
	s := newStore(t)
	if err := s.Save("bilibili", map[string]string{"SESSDATA": "SECRET-VALUE-XYZ"}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(s.dir, "credentials.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "SECRET-VALUE-XYZ") {
		t.Fatal("凭据文件不能出现明文 cookie")
	}
	if strings.Contains(string(raw), "SESSDATA") {
		t.Fatal("凭据文件不应出现 cookie 名")
	}
}

func TestCookieHeaderStable(t *testing.T) {
	s := newStore(t)
	_ = s.Save("bilibili", map[string]string{"b": "2", "a": "1"})
	got := s.CookieHeader("bilibili")
	if got != "a=1; b=2" {
		t.Fatalf("Cookie 头应稳定排序，实际 %q", got)
	}
}

func TestCookieHeaderEmptyWhenNotLoggedIn(t *testing.T) {
	s := newStore(t)
	if got := s.CookieHeader("weibo"); got != "" {
		t.Fatalf("未登录应返回空串，实际 %q", got)
	}
}

func TestRemove(t *testing.T) {
	s := newStore(t)
	_ = s.Save("bilibili", map[string]string{"SESSDATA": "x"})
	if err := s.Remove("bilibili"); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Get("bilibili"); ok {
		t.Fatal("移除后不应还能读到")
	}
	if _, err := os.Stat(filepath.Join(s.dir, "credentials.bin")); !os.IsNotExist(err) {
		t.Fatal("最后一个平台移除后应删除文件")
	}
}

func TestRemoveAll_ThenStatusEmpty(t *testing.T) {
	s := newStore(t)
	_ = s.Save("bilibili", map[string]string{"SESSDATA": "x"})
	_ = s.Save("weibo", map[string]string{"SUB": "y"})
	_ = s.Remove("bilibili")
	_ = s.Remove("weibo")
	for _, st := range s.Statuses() {
		if st.LoggedIn {
			t.Fatalf("%s 应显示未登录", st.Key)
		}
	}
}

func TestUnsupportedPlatform(t *testing.T) {
	s := newStore(t)
	if err := s.Save("douyin", map[string]string{"a": "b"}); err == nil {
		t.Fatal("未支持平台应报错")
	}
}

func TestStatusDoesNotLeakCookie(t *testing.T) {
	s := newStore(t)
	_ = s.Save("bilibili", map[string]string{"SESSDATA": "topsecret"})
	for _, st := range s.Statuses() {
		if strings.Contains(st.SavedAt, "topsecret") {
			t.Fatal("状态结构不能含 cookie 值")
		}
		if st.Key == "bilibili" {
			if !st.LoggedIn || !st.HasKey {
				t.Fatalf("B站应显示已登录且有会话: %+v", st)
			}
		}
	}
}

func TestHostAllowed(t *testing.T) {
	cases := []struct {
		platform, host string
		want           bool
	}{
		{"bilibili", "api.bilibili.com", true},
		{"bilibili", "bilibili.com", true},
		{"bilibili", "space.bilibili.com", true},
		{"bilibili", "evil-bilibili.com", false},
		{"bilibili", "bilibili.com.evil.cn", false},
		{"bilibili", "api.weibo.com", false},
		{"weibo", "m.weibo.cn", true},
		{"xiaohongshu", "edith.xiaohongshu.com", true},
		{"unknown", "bilibili.com", false},
	}
	for _, c := range cases {
		if got := HostAllowed(c.platform, c.host); got != c.want {
			t.Fatalf("HostAllowed(%q,%q)=%v，期望 %v", c.platform, c.host, got, c.want)
		}
	}
}

func TestOverwriteKeepsLatest(t *testing.T) {
	s := newStore(t)
	_ = s.Save("bilibili", map[string]string{"SESSDATA": "old"})
	_ = s.Save("bilibili", map[string]string{"SESSDATA": "new"})
	r, _ := s.Get("bilibili")
	if r.Cookies["SESSDATA"] != "new" {
		t.Fatalf("应覆盖为最新值，实际 %q", r.Cookies["SESSDATA"])
	}
}

func TestPlatformsHaveLoginURL(t *testing.T) {
	for _, p := range Platforms {
		if !strings.HasPrefix(p.LoginURL, "https://") {
			t.Fatalf("%s 的登录地址必须是 https: %s", p.Key, p.LoginURL)
		}
		if len(p.AllowHosts) == 0 || len(p.CookieNames) == 0 {
			t.Fatalf("%s 缺少允许域名或会话 cookie 名", p.Key)
		}
	}
}
