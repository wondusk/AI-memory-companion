package config

import (
	"os"
	"path/filepath"
	"testing"
)

// TestValidateBaseURLRejectsLinkLocal 锁住链路本地拦截。
//
// 回归背景：旧实现把链路本地检查放在 `if u.Scheme == "http"` 里面，
// 于是 https://169.254.169.254 直接通过——而云元数据接口会把 IAM 临时凭据吐给调用方。
func TestValidateBaseURLRejectsLinkLocal(t *testing.T) {
	for _, raw := range []string{
		"https://169.254.169.254",
		"https://169.254.169.254/latest/meta-data/iam/security-credentials/",
		"http://169.254.169.254",
		"https://[fe80::1]",
		"http://[fe80::1]",
		"https://[fe80::1%25eth0]", // 带 zone id，net.ParseIP 不认，需单独剥离
	} {
		if err := ValidateBaseURL(raw); err == nil {
			t.Errorf("ValidateBaseURL(%q) 应当拒绝链路本地地址，实际通过", raw)
		}
	}
}

func TestValidateBaseURLAllowsNormal(t *testing.T) {
	for _, raw := range []string{
		"", // 空串表示未配置，交给上层处理
		"https://api.deepseek.com/anthropic",
		"https://127.0.0.1:8080",
		"http://127.0.0.1:8080", // 本地自建网关，http 放行
		"https://192.168.1.10:8443",
	} {
		if err := ValidateBaseURL(raw); err != nil {
			t.Errorf("ValidateBaseURL(%q) 不应报错: %v", raw, err)
		}
	}
}

func TestValidateBaseURLRejectsInsecureAndUserinfo(t *testing.T) {
	t.Setenv("AMC_ALLOW_INSECURE_BASE_URL", "")
	for _, raw := range []string{
		"http://api.example.com",         // 明文 http 且非本地
		"https://user:pass@api.example.com", // 带 userinfo
		"ftp://api.example.com",          // 非 http(s)
		"https://",                       // 缺主机名
	} {
		if err := ValidateBaseURL(raw); err == nil {
			t.Errorf("ValidateBaseURL(%q) 应当拒绝，实际通过", raw)
		}
	}
}

func TestRootDirPrefersAMCHome(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AMC_HOME", dir)
	if got := RootDir(); got != dir {
		t.Fatalf("RootDir()=%q, want %q", got, dir)
	}
}

func TestDBPathUsesMemoryDB(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "custom.db")
	t.Setenv("MEMORY_DB", target)
	if got := DBPath(); got != target {
		t.Fatalf("DBPath()=%q, want %q", got, target)
	}
}

func TestBackupEnvPathUnderAppData(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("APPDATA", dir)
	got := BackupEnvPath()
	want := filepath.Join(dir, "AI-Memory-Companion", EnvFileName)
	if got != want {
		t.Fatalf("BackupEnvPath()=%q, want %q", got, want)
	}
	if err := os.MkdirAll(filepath.Dir(got), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(got, []byte("A=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}
