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
