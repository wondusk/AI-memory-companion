package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestNewer(t *testing.T) {
	cases := []struct {
		candidate, current string
		want               bool
	}{
		{"0.3.1", "0.3.0", true},
		{"0.3.0", "0.3.0", false},
		{"0.2.9", "0.3.0", false},
		{"v1.0.0", "0.9.9", true},
		{"0.3.0-beta", "0.2.9", true},
		{"0.10.0", "0.9.0", true},
	}
	for _, c := range cases {
		if got := Newer(c.candidate, c.current); got != c.want {
			t.Fatalf("Newer(%q,%q) = %v, want %v", c.candidate, c.current, got, c.want)
		}
	}
}

func TestCheckFindsSetupAsset(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/acme/app/releases/latest" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name": "v0.4.0",
			"html_url": "https://github.com/acme/app/releases/tag/v0.4.0",
			"body":     "新版本说明",
			"assets": []map[string]any{
				{"name": "AI-Memory-Companion-0.4.0-portable.zip", "browser_download_url": "https://github.com/acme/app/releases/download/v0.4.0/app.zip", "size": 10},
				{"name": "AI-Memory-Companion-Setup-0.4.0.exe", "browser_download_url": "https://github.com/acme/app/releases/download/v0.4.0/app.exe", "size": 20},
			},
		})
	}))
	defer server.Close()
	oldBase := apiBase
	apiBase = server.URL
	defer func() { apiBase = oldBase }()

	release, err := Check(context.Background(), server.Client(), "acme/app", "0.3.0")
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if release == nil || release.Version != "0.4.0" {
		t.Fatalf("release = %+v", release)
	}
	if release.AssetName != "AI-Memory-Companion-Setup-0.4.0.exe" || release.AssetSize != 20 {
		t.Fatalf("asset = %+v", release)
	}
}

func TestCheckReturnsNilWhenUpToDate(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": "v0.3.0"})
	}))
	defer server.Close()
	oldBase := apiBase
	apiBase = server.URL
	defer func() { apiBase = oldBase }()

	release, err := Check(context.Background(), server.Client(), "acme/app", "0.3.0")
	if err != nil || release != nil {
		t.Fatalf("release=%+v err=%v", release, err)
	}
}

func TestDownloadWritesVerifiedFile(t *testing.T) {
	t.Setenv("AMC_REQUIRE_SIGNATURE", "")
	t.Setenv("AMC_UPDATE_PUBLISHER", "")
	payload := append([]byte("MZ"), make([]byte, 2<<20)...)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer server.Close()

	oldHosts := allowedHosts
	allowedHosts = append(append([]string{}, oldHosts...), "127.0.0.1")
	oldHTTPS := requireHTTPS
	requireHTTPS = false
	defer func() {
		allowedHosts = oldHosts
		requireHTTPS = oldHTTPS
	}()

	dir := t.TempDir()
	sum := sha256.Sum256(payload)
	path, err := Download(context.Background(), server.Client(), server.URL+"/asset.exe", "0.4.0", dir, "sha256:"+hex.EncodeToString(sum[:]))
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	if filepath.Dir(path) != dir {
		t.Fatalf("download path = %s", path)
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() != int64(len(payload)) {
		t.Fatalf("stat = %v, %v", info, err)
	}
}

func TestDownloadVerifiesDigest(t *testing.T) {
	t.Setenv("AMC_REQUIRE_SIGNATURE", "")
	t.Setenv("AMC_UPDATE_PUBLISHER", "")
	payload := append([]byte("MZ"), make([]byte, 2<<20)...)
	sum := sha256.Sum256(payload)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer server.Close()

	oldHosts := allowedHosts
	allowedHosts = append(append([]string{}, oldHosts...), "127.0.0.1")
	oldHTTPS := requireHTTPS
	requireHTTPS = false
	defer func() {
		allowedHosts = oldHosts
		requireHTTPS = oldHTTPS
	}()

	dir := t.TempDir()
	if _, err := Download(context.Background(), server.Client(), server.URL+"/asset.exe", "0.4.0", dir, digest); err != nil {
		t.Fatalf("digest 匹配时应成功: %v", err)
	}
	if _, err := Download(context.Background(), server.Client(), server.URL+"/asset.exe", "0.4.0", dir, "sha256:0000"); err == nil {
		t.Fatal("digest 不匹配时必须拒绝")
	}
}

func TestDownloadRejectsForeignHost(t *testing.T) {
	if _, err := Download(context.Background(), nil, "https://evil.example.com/app.exe", "0.4.0", t.TempDir(), ""); err == nil {
		t.Fatalf("应拒绝非 GitHub 域名")
	}
}

// TestSignaturePolicy 签名策略口径：显式开关、当前 exe 已签名（防降级）、
// 发布者 pinning 三条都会强制要求签名；历史未签名安装保持只告警。
func TestSignaturePolicy(t *testing.T) {
	t.Setenv("AMC_REQUIRE_SIGNATURE", "")
	t.Setenv("AMC_UPDATE_PUBLISHER", "")
	if p := currentSignaturePolicy(false); p.RequireSigned || p.Publisher != "" {
		t.Fatalf("未签名安装 + 无开关时应只告警：%+v", p)
	}
	if p := currentSignaturePolicy(true); !p.RequireSigned {
		t.Fatal("当前 exe 已签名时必须强制要求更新包签名（防降级）")
	}
	t.Setenv("AMC_REQUIRE_SIGNATURE", "1")
	if p := currentSignaturePolicy(false); !p.RequireSigned {
		t.Fatal("AMC_REQUIRE_SIGNATURE=1 时必须强制要求签名")
	}
	t.Setenv("AMC_REQUIRE_SIGNATURE", "")
	t.Setenv("AMC_UPDATE_PUBLISHER", "Acme Corp")
	p := currentSignaturePolicy(false)
	if !p.RequireSigned || p.Publisher != "Acme Corp" {
		t.Fatalf("配置发布者 pinning 后必须强制签名并带上主体：%+v", p)
	}
	if p.reason() == "" {
		t.Fatal("拒绝原因不应为空")
	}
}

// TestDownloadRejectsUnsignedWhenRunningSigned 当前安装已签名时，未签名的更新包必须拒绝
// （攻击者把已签名版本换成未签名版本，是替换二进制剩下的唯一一条路）。
func TestDownloadRejectsUnsignedWhenRunningSigned(t *testing.T) {
	t.Setenv("AMC_REQUIRE_SIGNATURE", "")
	t.Setenv("AMC_UPDATE_PUBLISHER", "")
	old := runningExeSigned
	runningExeSigned = func() bool { return true }
	defer func() { runningExeSigned = old }()

	payload := append([]byte("MZ"), make([]byte, 1<<20)...)
	sum := sha256.Sum256(payload)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer server.Close()

	oldHosts := allowedHosts
	allowedHosts = append(append([]string{}, oldHosts...), "127.0.0.1")
	oldHTTPS := requireHTTPS
	requireHTTPS = false
	defer func() {
		allowedHosts = oldHosts
		requireHTTPS = oldHTTPS
	}()

	if _, err := Download(context.Background(), server.Client(), server.URL+"/asset.exe",
		"0.4.0", t.TempDir(), "sha256:"+hex.EncodeToString(sum[:])); err == nil {
		t.Fatal("当前安装已签名时，未签名更新包必须被拒绝")
	}
}

// TestDownloadRejectsWhenPublisherPinned 配置 AMC_UPDATE_PUBLISHER 后，
// 签名主体对不上（或干脆没签名）一律拒绝。
func TestDownloadRejectsWhenPublisherPinned(t *testing.T) {
	t.Setenv("AMC_REQUIRE_SIGNATURE", "")
	t.Setenv("AMC_UPDATE_PUBLISHER", "Definitely-Not-Us")
	old := runningExeSigned
	runningExeSigned = func() bool { return false }
	defer func() { runningExeSigned = old }()

	payload := append([]byte("MZ"), make([]byte, 1<<20)...)
	sum := sha256.Sum256(payload)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer server.Close()

	oldHosts := allowedHosts
	allowedHosts = append(append([]string{}, oldHosts...), "127.0.0.1")
	oldHTTPS := requireHTTPS
	requireHTTPS = false
	defer func() {
		allowedHosts = oldHosts
		requireHTTPS = oldHTTPS
	}()

	if _, err := Download(context.Background(), server.Client(), server.URL+"/asset.exe",
		"0.4.0", t.TempDir(), "sha256:"+hex.EncodeToString(sum[:])); err == nil {
		t.Fatal("配置发布者 pinning 后，未签名更新包必须被拒绝")
	}
}

// TestSignerSubjectRejectsUnsignedFile 未签名文件必须返回错误（失败即拒绝）。
func TestSignerSubjectRejectsUnsignedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "unsigned.exe")
	if err := os.WriteFile(path, append([]byte("MZ"), make([]byte, 4096)...), 0o600); err != nil {
		t.Fatal(err)
	}
	if subject, err := SignerSubject(path); err == nil {
		t.Fatalf("未签名文件不应返回签名主体，却得到 %q", subject)
	}
}
