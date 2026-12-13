package feed

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ErrUnsupported 表示源类型没有对应实现。
var ErrUnsupported = errors.New("该源类型暂不支持自动抓取")

const (
	maxFetchBytes = 8 << 20
	fetchTimeout  = 20 * time.Second
	maxRedirects  = 3
	fetchUA       = "AI-Memory-Companion/feed (+local)"
)

// Fetcher 抓取某类信息源。
type Fetcher interface {
	Kind() string
	// Fetch 返回增量条目；since 为零值时表示首次抓取。
	Fetch(ctx context.Context, f *Feed, since time.Time) (items []Fetched, next *Cursor, err error)
}

// Cursor 是下次条件请求要带的头。
type Cursor struct {
	ETag         string
	LastModified string
}

var registry = map[string]Fetcher{}

// Register 注册一个抓取器。
func Register(f Fetcher) { registry[f.Kind()] = f }

func init() {
	Register(rssFetcher{})
	Register(jsonFetcher{})
}

// FetcherFor 返回源类型对应实现。
func FetcherFor(kind string) (Fetcher, bool) {
	f, ok := registry[strings.ToLower(kind)]
	return f, ok
}

// httpClient 只跟随有限次重定向，每次重定向都重新校验目标地址。
func httpClient() *http.Client {
	return &http.Client{
		Timeout:   fetchTimeout,
		Transport: &http.Transport{DialContext: safeDialContext},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return fmt.Errorf("重定向超过 %d 次", maxRedirects)
			}
			return validatePublicURL(req.URL)
		},
	}
}

// safeDialContext 在真正建连时再次解析并按已校验的 IP 拨号，闭合 DNS-rebinding TOCTOU。
// 仍允许用户自建的回环/内网源，但拒绝链路本地/云元数据等受限地址。
func safeDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, network, addr)
	}
	ips, err := net.LookupIP(host)
	if err != nil || len(ips) == 0 {
		return nil, fmt.Errorf("域名解析失败：%s", host)
	}
	for _, ip := range ips {
		if isBlockedIP(ip) {
			return nil, fmt.Errorf("拒绝访问受限地址：%s", ip)
		}
	}
	return (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, network, net.JoinHostPort(ips[0].String(), port))
}

// validatePublicURL 拒绝把抓取请求打到云元数据或链路本地地址。
//
// 允许回环与内网地址是刻意的：自建 RSSHub / NAS 上的订阅源是推荐用法，
// 而本地桌面程序里 URL 由用户本人填写，不存在越权边界。
func validatePublicURL(u *url.URL) error {
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("只允许 http/https 地址")
	}
	host := u.Hostname()
	if host == "" {
		return fmt.Errorf("地址缺少主机名")
	}
	ips, err := net.LookupIP(host)
	if err != nil {
		// 解析失败交给实际请求报错，避免把 DNS 抖动误判成受限地址。
		return nil
	}
	for _, ip := range ips {
		if isBlockedIP(ip) {
			return fmt.Errorf("拒绝访问云元数据或链路本地地址：%s", ip)
		}
	}
	return nil
}

// isBlockedIP 拦截云元数据与链路本地地址；回环与内网保留给自建服务。
func isBlockedIP(ip net.IP) bool {
	if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsUnspecified() || ip.IsMulticast() {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		// 云厂商元数据通常落在 169.254/16（已由 link-local 覆盖），
		// 这里再挡掉 100.64/10 运营商 NAT 与 192.0.0.0/24 特殊段。
		if v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127 {
			return true
		}
		if v4[0] == 192 && v4[1] == 0 && v4[2] == 0 {
			return true
		}
	}
	return false
}

// fetchRaw 发起一次受限的 GET，返回响应体和条件请求相关头。
func fetchRaw(ctx context.Context, rawURL string, cur *Cursor) (body []byte, next *Cursor, notModified bool, err error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, nil, false, fmt.Errorf("地址无效：%w", err)
	}
	if err := validatePublicURL(u); err != nil {
		return nil, nil, false, err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if err != nil {
		return nil, nil, false, err
	}
	req.Header.Set("User-Agent", fetchUA)
	req.Header.Set("Accept", "application/rss+xml, application/atom+xml, application/xml, text/xml, */*")
	if cur != nil {
		if cur.ETag != "" {
			req.Header.Set("If-None-Match", cur.ETag)
		}
		if cur.LastModified != "" {
			req.Header.Set("If-Modified-Since", cur.LastModified)
		}
	}
	resp, err := httpClient().Do(req)
	if err != nil {
		return nil, nil, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified {
		return nil, cur, true, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, nil, false, fmt.Errorf("源返回 HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxFetchBytes+1))
	if err != nil {
		return nil, nil, false, err
	}
	if len(raw) > maxFetchBytes {
		return nil, nil, false, fmt.Errorf("源响应超过 8 MB，已中止")
	}
	return raw, &Cursor{ETag: resp.Header.Get("ETag"), LastModified: resp.Header.Get("Last-Modified")}, false, nil
}
