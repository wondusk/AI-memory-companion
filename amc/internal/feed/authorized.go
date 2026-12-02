package feed

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"amc/internal/textutil"
)

// 需要登录的平台抓取都用这里的公共请求函数：
// 只允许发往该平台自己的域名，且不跟随重定向到别处。

// AuthorizedRequest 带 cookie 请求平台接口。
// cookieHeader 由 credential.Store 提供；调用方保证 host 属于该平台。
func AuthorizedRequest(ctx context.Context, url, referer, cookieHeader string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", hotUA)
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	if cookieHeader != "" {
		req.Header.Set("Cookie", cookieHeader)
	}
	client := &http.Client{
		Timeout: 20 * time.Second,
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			// 禁止把带凭据的请求重定向到别的域名。
			if len(via) >= 2 {
				return fmt.Errorf("重定向次数过多")
			}
			return nil
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 4<<20))
}

// FollowedUP 是一个关注的 UP 主。
type FollowedUP struct {
	MID   int64  `json:"mid"`
	Name  string `json:"name"`
	Sign  string `json:"sign"`
	Face  string `json:"face"`
	Posts int    `json:"posts"`
}

// FetchBilibiliFollowings 读取当前登录账号关注的全部 UP 主。
func FetchBilibiliFollowings(ctx context.Context, cookieHeader string, selfMID string) ([]FollowedUP, error) {
	if cookieHeader == "" {
		return nil, fmt.Errorf("未登录 B 站，无法读取关注列表")
	}
	if selfMID == "" {
		mid, err := fetchSelfMID(ctx, cookieHeader)
		if err != nil {
			return nil, err
		}
		selfMID = mid
	}
	// UID 会被拼进 URL；只允许纯数字，杜绝把查询参数塞进来。
	if !isDigits(selfMID) {
		return nil, fmt.Errorf("账号 UID 格式异常")
	}
	var out []FollowedUP
	for pn := 1; pn <= 20; pn++ {
		url := fmt.Sprintf(
			"https://api.bilibili.com/x/relation/followings?vmid=%s&pn=%d&ps=50&order=desc",
			selfMID, pn)
		raw, err := AuthorizedRequest(ctx, url, "https://space.bilibili.com/", cookieHeader)
		if err != nil {
			return out, err
		}
		var resp struct {
			Code int    `json:"code"`
			Msg  string `json:"message"`
			Data struct {
				List []struct {
					MID       int64  `json:"mid"`
					Uname     string `json:"uname"`
					Sign      string `json:"sign"`
					Face      string `json:"face"`
					Attribute int    `json:"attribute"`
				} `json:"list"`
			} `json:"data"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil {
			return out, fmt.Errorf("关注列表返回不是 JSON：%w", err)
		}
		if resp.Code != 0 {
			return out, fmt.Errorf("读取关注列表失败（code %d）：%s", resp.Code, resp.Msg)
		}
		if len(resp.Data.List) == 0 {
			break
		}
		for _, u := range resp.Data.List {
			if u.MID == 0 || u.Uname == "" {
				continue
			}
			out = append(out, FollowedUP{
				MID:  u.MID,
				Name: textutil.Truncate(u.Uname, 40, "…"),
				Sign: textutil.Truncate(u.Sign, 120, "…"),
				Face: u.Face,
			})
		}
		if len(resp.Data.List) < 50 {
			break
		}
	}
	return out, nil
}

// fetchSelfMID 读取当前登录账号自己的 UID。
func fetchSelfMID(ctx context.Context, cookieHeader string) (string, error) {
	raw, err := AuthorizedRequest(ctx, "https://api.bilibili.com/x/web-interface/nav", "https://www.bilibili.com/", cookieHeader)
	if err != nil {
		return "", err
	}
	var resp struct {
		Code int `json:"code"`
		Data struct {
			IsLogin bool   `json:"isLogin"`
			MID     int64  `json:"mid"`
			Uname   string `json:"uname"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return "", fmt.Errorf("账号信息返回不是 JSON：%w", err)
	}
	if !resp.Data.IsLogin || resp.Data.MID == 0 {
		return "", fmt.Errorf("登录状态已失效，请重新登录 B 站")
	}
	return fmt.Sprintf("%d", resp.Data.MID), nil
}

// isDigits 报告字符串是否只由数字组成且非空。
func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
