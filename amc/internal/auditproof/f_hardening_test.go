package auditproof_test

// 回归门禁：BaseURL 校验（H-3）与 WebDAV 恢复地址校验（L-2）。

import (
	"strings"
	"testing"

	"amc/internal/backup"
	"amc/internal/config"
)

func TestBaseURLRejected(t *testing.T) {
	bad := []string{
		"http://evil.example",            // 明文 http 到公网 → 拒绝
		"file:///C:/windows/win.ini",     // 非 http(s) → 拒绝
		"https://user:pass@evil.example", // userinfo 伪装 → 拒绝
		"https://",                       // 缺主机 → 拒绝
		"gopher://evil.example",          // 协议不对 → 拒绝
	}
	for _, b := range bad {
		t.Setenv("ANTHROPIC_BASE_URL", b)
		t.Setenv("ANTHROPIC_AUTH_TOKEN", "sk-x")
		if _, err := config.FromEnv(); err == nil {
			t.Errorf("FromEnv 接受了非法 BaseURL：%q", b)
		} else {
			t.Logf("拒绝 %-38q → %v", b, err)
		}
	}
}

func TestBaseURLAccepted(t *testing.T) {
	good := []string{
		"https://api.deepseek.com/anthropic",
		"https://models.sjtu.edu.cn/api/v1",
		"http://127.0.0.1:8080/v1",  // 回环明文：本地自建网关的既定例外
		"http://localhost:8000/v1",  // 同上
	}
	for _, b := range good {
		t.Setenv("ANTHROPIC_BASE_URL", b)
		t.Setenv("ANTHROPIC_AUTH_TOKEN", "sk-x")
		if _, err := config.FromEnv(); err != nil {
			t.Errorf("FromEnv 误拒合法 BaseURL %q：%v", b, err)
		}
	}
}

func TestSameBaseHost(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"https://api.deepseek.com/anthropic", "https://api.deepseek.com/v1", true},
		{"https://api.deepseek.com", "https://evil.example", false},
		{"https://api.deepseek.com", "https://api.deepseek.com.evil.example", false},
		{"https://a.example:8443/x", "https://a.example/x", false},
	}
	for _, c := range cases {
		if got := config.SameBaseHost(c.a, c.b); got != c.want {
			t.Errorf("SameBaseHost(%q,%q)=%v，期望 %v", c.a, c.b, got, c.want)
		}
	}
}

func TestWebDAVFileURLValidation(t *testing.T) {
	base := "https://dav.example.com/remote.php/dav/files/me/amc"
	ok := []string{
		base + "/amc-backup-20261213.zip",
		"https://dav.example.com/remote.php/dav/files/me/amc/sub/x.amcbackup",
	}
	for _, u := range ok {
		if err := backup.ValidateFileURL(base, u); err != nil {
			t.Errorf("应放行 %s：%v", u, err)
		}
	}

	bad := []string{
		"https://dav.example.com.attacker.tld/x.zip",           // 同前缀主机名（旧实现在这里漏）
		"https://evil.example/remote.php/dav/files/me/amc/x.zip", // 完全不同主机
		"https://dav.example.com:8443/remote.php/dav/files/me/amc/x.zip", // 端口不同
		"https://dav.example.com/other/dir/x.zip",              // 不在保存的目录下
		"http://dav.example.com/remote.php/dav/files/me/amc/x.zip", // 明文 http
		"https://dav.example.com/remote.php/dav/files/me/amc/../evil/x.zip", // 目录穿越
	}
	for _, u := range bad {
		if err := backup.ValidateFileURL(base, u); err == nil {
			t.Errorf("[CONFIRMED] 非法恢复地址被接受：%s", u)
		} else {
			t.Logf("拒绝 %-62q → %v", u, err)
		}
	}

	// 不带路径的 base：同前缀主机名依然必须被拒绝
	if err := backup.ValidateFileURL("https://dav.example.com", "https://dav.example.com.attacker.tld/x.zip"); err == nil {
		t.Errorf("[CONFIRMED] base 无路径时同前缀主机名绕过")
	}
}

func TestParsePropfindDropsForeignHost(t *testing.T) {
	// 通过 ListWebDAV 无法离线驱动，这里直接校验 url 解析后的行为约定：
	// 绝对 href 只有同主机才可作为下载地址（实现见 parsePropfind）。
	base := "https://dav.example.com/dav/"
	if err := backup.ValidateFileURL(base, "https://evil.example/x.zip"); err == nil {
		t.Fatalf("异主机绝对 URL 应被拒绝")
	}
	if !strings.Contains(base, "dav.example.com") {
		t.Fatal("fixture 不合法")
	}
}