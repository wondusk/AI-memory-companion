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
	req.Header.Set("Content-Type", "application/zip")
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
