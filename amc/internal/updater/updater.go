// Package updater 检查 GitHub Release 并下载 NSIS 安装包。
package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"amc/internal/logging"
)

// requireSignature 判断是否强制要求安装包带有效 Authenticode 签名。
func requireSignature() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("AMC_REQUIRE_SIGNATURE")), "1")
}

// 默认从官方仓库读取 Release；可用 AMC_UPDATE_REPO 覆盖（例如 fork 自测）。
const DefaultRepo = "wondusk/AI-memory-companion"

const (
	assetPrefix   = "AI-Memory-Companion-Setup-"
	maxDownload   = 300 << 20
	requestAccept = "application/vnd.github+json"
)

var (
	apiBase      = "https://api.github.com"
	requireHTTPS = true
	allowedHosts = []string{"github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com"}
)

// Release 是可用的新版本信息。
type Release struct {
	Version     string `json:"version"`
	Tag         string `json:"tag"`
	Notes       string `json:"notes"`
	PageURL     string `json:"page_url"`
	AssetName   string `json:"asset_name"`
	AssetURL    string `json:"asset_url"`
	AssetSize   int64  `json:"asset_size"`
	Digest      string `json:"digest"`
	PublishedAt string `json:"published_at"`
}

// Repo 返回更新源仓库。
func Repo() string {
	if v := strings.TrimSpace(os.Getenv("AMC_UPDATE_REPO")); v != "" {
		return v
	}
	return DefaultRepo
}

// Check 查询最新 Release；没有更新时返回 nil, nil。
func Check(ctx context.Context, client *http.Client, repo, current string) (*Release, error) {
	if client == nil {
		client = &http.Client{
			Timeout: 15 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 3 {
					return fmt.Errorf("重定向过多")
				}
				return validateAssetURL(req.URL.String())
			},
		}
	}
	endpoint := strings.TrimRight(apiBase, "/") + "/repos/" + repo + "/releases/latest"
	req, err := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("accept", requestAccept)
	req.Header.Set("user-agent", "AI-Memory-Companion-Updater")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("检查更新返回 HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var payload struct {
		TagName     string `json:"tag_name"`
		HTMLURL     string `json:"html_url"`
		Body        string `json:"body"`
		PublishedAt string `json:"published_at"`
		Assets      []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
			Size               int64  `json:"size"`
			Digest             string `json:"digest"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&payload); err != nil {
		return nil, fmt.Errorf("解析 Release 失败: %w", err)
	}
	version := strings.TrimPrefix(strings.TrimSpace(payload.TagName), "v")
	if version == "" || !Newer(version, current) {
		return nil, nil
	}
	release := &Release{
		Version:     version,
		Tag:         payload.TagName,
		Notes:       payload.Body,
		PageURL:     payload.HTMLURL,
		PublishedAt: payload.PublishedAt,
	}
	for _, asset := range payload.Assets {
		if strings.HasPrefix(asset.Name, assetPrefix) && strings.HasSuffix(strings.ToLower(asset.Name), ".exe") {
			release.AssetName = asset.Name
			release.AssetURL = asset.BrowserDownloadURL
			release.AssetSize = asset.Size
			release.Digest = asset.Digest
			break
		}
	}
	return release, nil
}

// Newer 判断 candidate 是否比 current 新（简单语义版本比较）。
func Newer(candidate, current string) bool {
	c := parseVersion(candidate)
	cur := parseVersion(current)
	for i := 0; i < 3; i++ {
		if c[i] != cur[i] {
			return c[i] > cur[i]
		}
	}
	return false
}

func parseVersion(raw string) [3]int {
	raw = strings.TrimPrefix(strings.TrimSpace(raw), "v")
	if i := strings.IndexAny(raw, "-+"); i >= 0 {
		raw = raw[:i]
	}
	var out [3]int
	for i, part := range strings.Split(raw, ".") {
		if i > 2 {
			break
		}
		n, _ := strconv.Atoi(strings.TrimSpace(part))
		out[i] = n
	}
	return out
}

// Download 下载安装包到 destDir，并校验是 Windows 可执行文件。
// expectedDigest 形如 "sha256:xxxx" 或裸 hex；非空时下载内容必须与之一致。
func Download(ctx context.Context, client *http.Client, assetURL, version, destDir, expectedDigest string) (string, error) {
	if err := validateAssetURL(assetURL); err != nil {
		return "", err
	}
	if client == nil {
		client = &http.Client{
			Timeout: 10 * time.Minute,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 3 {
					return fmt.Errorf("重定向过多")
				}
				return validateAssetURL(req.URL.String())
			},
		}
	}
	req, err := http.NewRequestWithContext(ctx, "GET", assetURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("user-agent", "AI-Memory-Companion-Updater")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("下载安装包返回 HTTP %d", resp.StatusCode)
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", err
	}
	target := filepath.Join(destDir, assetPrefix+version+".exe")
	tmp := target + ".part"
	file, err := os.Create(tmp)
	if err != nil {
		return "", err
	}
	hasher := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(file, hasher), io.LimitReader(resp.Body, maxDownload+1))
	closeErr := file.Close()
	if copyErr != nil {
		os.Remove(tmp)
		return "", copyErr
	}
	if closeErr != nil {
		os.Remove(tmp)
		return "", closeErr
	}
	if written > maxDownload {
		os.Remove(tmp)
		return "", fmt.Errorf("安装包超过 %d MB，已中止", maxDownload>>20)
	}
	if err := verifyExecutable(tmp); err != nil {
		os.Remove(tmp)
		return "", err
	}
	// Authenticode：digest 只能证明「内容与 GitHub 上的一致」，签名才能证明
	// 「发布者是我们」。默认在签名无效时只告警（老版本仍未签名），
	// 设置 AMC_REQUIRE_SIGNATURE=1 后强制要求签名。
	signed, sigErr := VerifySignature(tmp)
	if sigErr != nil || !signed {
		if requireSignature() {
			os.Remove(tmp)
			if sigErr != nil {
				return "", fmt.Errorf("安装包签名校验失败，已拒绝自动更新：%w", sigErr)
			}
			return "", fmt.Errorf("安装包没有有效的 Authenticode 签名，已拒绝自动更新（AMC_REQUIRE_SIGNATURE=1）")
		}
		logging.Warn("更新包未通过 Authenticode 校验（%v），当前策略仅告警", sigErr)
	} else {
		logging.Info("更新包 Authenticode 签名有效：%s", filepath.Base(tmp))
	}
	want := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(expectedDigest)), "sha256:")
	if want == "" {
		os.Remove(tmp)
		return "", fmt.Errorf("该发布未提供 sha256 校验值，已拒绝自动更新（防供应链投毒）")
	}
	got := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(want, got) {
		os.Remove(tmp)
		return "", fmt.Errorf("安装包 sha256 不匹配：期望 %s，实际 %s", want, got)
	}
	if err := os.Rename(tmp, target); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return target, nil
}

func validateAssetURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("下载地址无效: %w", err)
	}
	if requireHTTPS && parsed.Scheme != "https" {
		return fmt.Errorf("只允许 https 下载地址")
	}
	for _, host := range allowedHosts {
		if parsed.Hostname() == host || strings.HasSuffix(parsed.Hostname(), "."+host) {
			return nil
		}
	}
	return fmt.Errorf("下载地址不在允许的域名内: %s", parsed.Hostname())
}

func verifyExecutable(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	header := make([]byte, 2)
	if _, err := io.ReadFull(file, header); err != nil {
		return fmt.Errorf("安装包为空或读取失败: %w", err)
	}
	if string(header) != "MZ" {
		return fmt.Errorf("下载内容不是 Windows 可执行文件")
	}
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if info.Size() < 1<<20 {
		return fmt.Errorf("安装包体积异常（%d 字节）", info.Size())
	}
	return nil
}
