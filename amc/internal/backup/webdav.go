package backup

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// WebDAVConfig 是 WebDAV 目标配置。
type WebDAVConfig struct {
	// BaseURL 是 WebDAV 根地址，例如 https://dav.example.com/remote.php/dav/files/me/amc
	BaseURL  string
	Username string
	Password string
}

// WebDAVResult 描述一次上传结果。
type WebDAVResult struct {
	URL    string `json:"url"`    // 最终文件 URL
	Bytes  int64  `json:"bytes"`  // 上传字节数
	Remote string `json:"remote"` // 远端相对路径
}

// UploadWebDAV 把本地 zip 以 PUT 方式上传到 WebDAV，必要时逐级 MKCOL 建目录。
//
// 只依赖标准库，Basic Auth；上传前先确保目录存在，兼容 Nextcloud/ownCloud/坚果云等。
func UploadWebDAV(ctx context.Context, cfg WebDAVConfig, localPath string) (WebDAVResult, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		return WebDAVResult{}, fmt.Errorf("WebDAV 地址为空")
	}
	if cfg.Username == "" {
		return WebDAVResult{}, fmt.Errorf("WebDAV 用户名不能为空")
	}
	st, err := os.Stat(localPath)
	if err != nil {
		return WebDAVResult{}, fmt.Errorf("本地备份文件不存在：%w", err)
	}
	name := path.Base(strings.ReplaceAll(localPath, "\\", "/"))
	u, err := url.Parse(base + "/" + name)
	if err != nil {
		return WebDAVResult{}, fmt.Errorf("WebDAV 地址无效：%w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return WebDAVResult{}, fmt.Errorf("WebDAV 地址必须以 http:// 或 https:// 开头")
	}

	cli := &http.Client{Timeout: 60 * time.Second}

	// 逐级创建 BaseURL 对应的目录（从 host 之后的所有路径段）。
	if err := ensureCollections(ctx, cli, u, cfg); err != nil {
		return WebDAVResult{}, err
	}

	f, err := os.Open(localPath)
	if err != nil {
		return WebDAVResult{}, err
	}
	defer f.Close()

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u.String(), f)
	if err != nil {
		return WebDAVResult{}, err
	}
	req.SetBasicAuth(cfg.Username, cfg.Password)
	req.ContentLength = st.Size()
	if strings.HasSuffix(strings.ToLower(name), EncryptedExt) {
		req.Header.Set("Content-Type", "application/octet-stream")
	} else {
		req.Header.Set("Content-Type", "application/zip")
	}
	resp, err := cli.Do(req)
	if err != nil {
		return WebDAVResult{}, fmt.Errorf("上传失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return WebDAVResult{}, fmt.Errorf("WebDAV 返回 %d：%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return WebDAVResult{URL: u.String(), Bytes: st.Size(), Remote: name}, nil
}

// ensureCollections 从根到目标目录逐级 MKCOL（已存在返回 405 视为成功）。
func ensureCollections(ctx context.Context, cli *http.Client, fileURL *url.URL, cfg WebDAVConfig) error {
	segments := splitPath(fileURL.Path)
	if len(segments) <= 1 {
		return nil
	}
	// 逐级拼出目录路径（不含最后一段文件名）。
	for i := 1; i < len(segments); i++ {
		dirURL := *fileURL
		dirURL.Path = "/" + strings.Join(segments[:i], "/")
		if err := mkcol(ctx, cli, dirURL.String(), cfg); err != nil {
			return err
		}
	}
	return nil
}

func mkcol(ctx context.Context, cli *http.Client, target string, cfg WebDAVConfig) error {
	req, err := http.NewRequestWithContext(ctx, "MKCOL", target, bytes.NewReader(nil))
	if err != nil {
		return err
	}
	req.SetBasicAuth(cfg.Username, cfg.Password)
	resp, err := cli.Do(req)
	if err != nil {
		return fmt.Errorf("创建目录失败：%w", err)
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 512))
	// 201 创建成功；405 已存在；409 父目录缺失（说明顺序有误，应已处理）；301 重定向由 client 跟随。
	switch resp.StatusCode {
	case 200, 201, 204, 301, 302, 405:
		return nil
	default:
		return fmt.Errorf("MKCOL %s 返回 %d", target, resp.StatusCode)
	}
}

func splitPath(p string) []string {
	p = strings.Trim(p, "/")
	if p == "" {
		return nil
	}
	return strings.Split(p, "/")
}

// RemoteFile 是 WebDAV 目录里的一个备份文件。
type RemoteFile struct {
	Name      string `json:"name"`
	URL       string `json:"url"`
	Size      int64  `json:"size"`
	Href      string `json:"href"`
	Encrypted bool   `json:"encrypted"`
}

// ListWebDAV 用 PROPFIND 列出 BaseURL 目录下的 zip 备份文件（按名称倒序，最新在前）。
func ListWebDAV(ctx context.Context, cfg WebDAVConfig) ([]RemoteFile, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		return nil, fmt.Errorf("WebDAV 地址为空")
	}
	u, err := url.Parse(base + "/")
	if err != nil {
		return nil, fmt.Errorf("WebDAV 地址无效：%w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("WebDAV 地址必须以 http:// 或 https:// 开头")
	}
	cli := &http.Client{Timeout: 60 * time.Second}
	body := `<?xml version="1.0" encoding="utf-8"?>
<d:propfind xmlns:d="DAV:"><d:prop><d:getcontentlength/><d:resourcetype/></d:prop></d:propfind>`
	req, err := http.NewRequestWithContext(ctx, "PROPFIND", u.String(), strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(cfg.Username, cfg.Password)
	req.Header.Set("Depth", "1")
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	resp, err := cli.Do(req)
	if err != nil {
		return nil, fmt.Errorf("列目录失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMultiStatus && resp.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("PROPFIND 返回 %d：%s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	return parsePropfind(data, u), nil
}

// PROPFIND 响应解析用的正则：包级只编译一次，避免每次列目录重复编译。
var (
	propfindRespRe  = regexp.MustCompile(`(?is)<(?:d:|D:)?response>(.*?)</(?:d:|D:)?response>`)
	propfindHrefRe  = regexp.MustCompile(`(?is)<(?:d:|D:)?href>(.*?)</(?:d:|D:)?href>`)
	propfindSizeRe  = regexp.MustCompile(`(?is)<(?:d:|D:)?getcontentlength>(\d+)</(?:d:|D:)?getcontentlength>`)
	propfindIsColRe = regexp.MustCompile(`(?is)<(?:d:|D:)?collection\s*/>`)
)

// parsePropfind 解析 PROPFIND 响应里的文件（仅 .zip，跳过目录自身）。
func parsePropfind(data []byte, base *url.URL) []RemoteFile {
	files := []RemoteFile{}
	// 逐个 <d:response> / <response> 块解析，兼容 D: / d: 前缀。
	for _, blk := range propfindRespRe.FindAllStringSubmatch(string(data), -1) {
		block := blk[1]
		if propfindIsColRe.MatchString(block) {
			continue // 目录
		}
		hm := propfindHrefRe.FindStringSubmatch(block)
		if hm == nil {
			continue
		}
		href := strings.TrimSpace(hm[1])
		name := path.Base(href)
		lower := strings.ToLower(name)
		if !strings.HasSuffix(lower, ".zip") && !strings.HasSuffix(lower, EncryptedExt) {
			continue
		}
		var size int64
		if sm := propfindSizeRe.FindStringSubmatch(block); sm != nil {
			size, _ = strconv.ParseInt(sm[1], 10, 64)
		}
		// 绝对 href 直接可用；相对 href 以 base 解析。
		fileURL := href
		if pu, err := url.Parse(href); err == nil && !pu.IsAbs() {
			fileURL = base.ResolveReference(pu).String()
		}
		files = append(files, RemoteFile{Name: name, URL: fileURL, Size: size, Href: href, Encrypted: strings.HasSuffix(lower, EncryptedExt)})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name > files[j].Name })
	return files
}

// DownloadWebDAV 把远端文件下载到本地 dest。
func DownloadWebDAV(ctx context.Context, cfg WebDAVConfig, fileURL, dest string) (int64, error) {
	if fileURL == "" {
		return 0, fmt.Errorf("远端文件地址为空")
	}
	cli := &http.Client{Timeout: 5 * time.Minute}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fileURL, nil)
	if err != nil {
		return 0, err
	}
	req.SetBasicAuth(cfg.Username, cfg.Password)
	resp, err := cli.Do(req)
	if err != nil {
		return 0, fmt.Errorf("下载失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return 0, fmt.Errorf("下载返回 %d：%s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return 0, err
	}
	out, err := os.Create(dest)
	if err != nil {
		return 0, err
	}
	n, copyErr := io.Copy(out, resp.Body)
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(dest)
		return 0, copyErr
	}
	if closeErr != nil {
		_ = os.Remove(dest)
		return 0, closeErr
	}
	return n, nil
}
