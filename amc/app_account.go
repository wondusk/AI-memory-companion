package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"amc/internal/config"
	"amc/internal/credential"
	"amc/internal/feed"
	"amc/internal/logging"
)

// credentialStore 返回凭据存储（data/credentials.bin，DPAPI 加密）。
func (a *App) credentialStore() *credential.Store {
	return credential.NewStore(filepath.Join(config.RootDir(), "data"))
}

// AccountPlatforms 返回支持登录的平台清单（不含任何凭据）。
func (a *App) AccountPlatforms() []credential.Platform {
	return credential.Platforms
}

// AccountStatuses 返回各平台登录状态；绝不返回 cookie 内容。
func (a *App) AccountStatuses() []credential.Status {
	return a.credentialStore().Statuses()
}

// LoginPlatform 打开独立登录窗口，用户完成登录后取回会话 cookie。
func (a *App) LoginPlatform(platform string) (credential.Status, error) {
	p, ok := credential.PlatformByKey(platform)
	if !ok {
		return credential.Status{}, fmt.Errorf("不支持的平台：%s", platform)
	}
	if a.ctx == nil {
		return credential.Status{}, fmt.Errorf("应用尚未启动")
	}
	logging.Info("打开 %s 登录窗口", p.Key)

	res, err := runLoginWindow(p)
	// 无论成功与否，都清掉这次登录的浏览器缓存。
	cleanupLoginData(p.Key)
	if err != nil {
		return credential.Status{}, err
	}
	if res.Err != "" {
		return credential.Status{}, fmt.Errorf("%s", res.Err)
	}
	if err := a.credentialStore().Save(p.Key, res.Cookies); err != nil {
		return credential.Status{}, err
	}
	// 只记平台与条数，绝不记 cookie 内容。
	logging.Info("%s 登录凭据已保存（%d 项）", p.Key, len(res.Cookies))
	for _, st := range a.credentialStore().Statuses() {
		if st.Key == p.Key {
			return st, nil
		}
	}
	return credential.Status{Key: p.Key, Name: p.Name, LoggedIn: true}, nil
}

// LogoutPlatform 清除某平台的登录凭据。
func (a *App) LogoutPlatform(platform string) error {
	if _, ok := credential.PlatformByKey(platform); !ok {
		return fmt.Errorf("不支持的平台：%s", platform)
	}
	if err := a.credentialStore().Remove(platform); err != nil {
		return err
	}
	logging.Info("已清除 %s 的登录凭据", platform)
	return nil
}

// FollowedCreators 读取当前登录账号关注的 UP 主（目前支持 B 站）。
func (a *App) FollowedCreators(platform string) ([]feed.FollowedUP, error) {
	p, ok := credential.PlatformByKey(platform)
	if !ok {
		return nil, fmt.Errorf("不支持的平台：%s", platform)
	}
	header := a.credentialStore().CookieHeader(p.Key)
	if header == "" {
		return nil, fmt.Errorf("请先登录%s", p.Name)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	switch p.Key {
	case "bilibili":
		return feed.FetchBilibiliFollowings(ctx, header, "")
	default:
		return nil, fmt.Errorf("%s 的关注列表暂不支持", p.Name)
	}
}

// SubscribeFollowed 把关注的 UP 主批量加成订阅源。
// onlyList 为空时订阅全部；instance 为空时用内置公共实例。
func (a *App) SubscribeFollowed(platform string, onlyList []int64, instance string) (int, error) {
	if _, ok := credential.PlatformByKey(platform); !ok {
		return 0, fmt.Errorf("不支持的平台：%s", platform)
	}
	ups, err := a.FollowedCreators(platform)
	if err != nil {
		return 0, err
	}
	want := map[int64]struct{}{}
	for _, id := range onlyList {
		want[id] = struct{}{}
	}
	inst := strings.TrimSpace(instance)
	if inst == "" {
		inst = feed.DefaultRSSHub
	}
	existing, err := a.feedStore().ListFeeds()
	if err != nil {
		return 0, err
	}
	have := map[string]struct{}{}
	for _, f := range existing {
		have[f.URL] = struct{}{}
	}
	added := 0
	for _, u := range ups {
		if len(want) > 0 {
			if _, ok := want[u.MID]; !ok {
				continue
			}
		}
		url := feed.BuildRSSHubURL(inst, "/bilibili/user/video/"+fmt.Sprint(u.MID))
		if _, ok := have[url]; ok {
			continue
		}
		f := feed.Feed{
			Kind: feed.KindRSS, Name: u.Name, URL: url,
			Enabled: true, Weight: 1.4,
		}
		if err := a.feedStore().CreateFeed(&f); err != nil {
			logging.Warn("订阅 %s 失败：%v", u.Name, err)
			continue
		}
		have[url] = struct{}{}
		added++
	}
	logging.Info("按关注列表新增订阅 %d 个", added)
	return added, nil
}
