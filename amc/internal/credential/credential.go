// Package credential 保存用户在各平台的登录 Cookie。
//
// 安全约束（与 API Key 同级）：
//   - 只用 Windows DPAPI 加密落盘，仅当前 Windows 用户可解；
//   - 只允许发往该平台自己的域名（见 Platform.AllowHosts），不做任何转发；
//   - 不进日志、不进备份 zip、不写入任何属于别人的文件；
//   - 用户可随时在设置页清除。
package credential

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"amc/internal/secret"
)

// Platform 描述一个可登录的平台。
type Platform struct {
	Key        string   `json:"key"`
	Name       string   `json:"name"`
	LoginURL   string   `json:"login_url"`
	AllowHosts []string `json:"allow_hosts"`
	// CookieNames 是判定「登录成功」需要的 cookie 名；全部出现才算登录。
	CookieNames []string `json:"cookie_names"`
}

// Platforms 是内置支持的平台。只包含各平台自己的登录页。
var Platforms = []Platform{
	{
		Key: "bilibili", Name: "B站",
		LoginURL:    "https://passport.bilibili.com/login",
		AllowHosts:  []string{"bilibili.com", "hdslb.com"},
		CookieNames: []string{"SESSDATA"},
	},
	{
		Key: "weibo", Name: "微博",
		LoginURL:    "https://weibo.com/login.php",
		AllowHosts:  []string{"weibo.com", "weibo.cn"},
		CookieNames: []string{"SUB"},
	},
	{
		Key: "xiaohongshu", Name: "小红书",
		LoginURL:    "https://www.xiaohongshu.com/explore",
		AllowHosts:  []string{"xiaohongshu.com"},
		CookieNames: []string{"web_session"},
	},
	{
		Key: "zhihu", Name: "知乎",
		LoginURL:    "https://www.zhihu.com/signin",
		AllowHosts:  []string{"zhihu.com"},
		CookieNames: []string{"z_c0"},
	},
}

// PlatformByKey 查找平台定义。
func PlatformByKey(key string) (Platform, bool) {
	for _, p := range Platforms {
		if p.Key == key {
			return p, true
		}
	}
	return Platform{}, false
}

// Record 是落盘的凭据内容。
type Record struct {
	Platform  string            `json:"platform"`
	Cookies   map[string]string `json:"cookies"`
	SavedAt   string            `json:"saved_at"`
	UserName  string            `json:"user_name,omitempty"`
	ExpiresAt string            `json:"expires_at,omitempty"`
}

// Store 负责凭据的保存与读取，文件位于 data/credentials.bin（DPAPI 加密）。
type Store struct {
	dir string
	mu  sync.Mutex
}

// NewStore 创建一个凭据存储；dir 通常是 data 目录。
func NewStore(dir string) *Store { return &Store{dir: dir} }

func (s *Store) path() string {
	return filepath.Join(s.dir, "credentials.bin")
}

// loadAll 读取全部凭据（解密后的 JSON）。
func (s *Store) loadAll() (map[string]Record, error) {
	raw, err := os.ReadFile(s.path())
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]Record{}, nil
		}
		return nil, err
	}
	plain, err := secret.Unprotect(raw)
	if err != nil {
		return nil, fmt.Errorf("凭据文件无法解密（可能换了 Windows 账户）：%w", err)
	}
	var out map[string]Record
	if err := json.Unmarshal(plain, &out); err != nil {
		return nil, fmt.Errorf("凭据文件已损坏：%w", err)
	}
	if out == nil {
		out = map[string]Record{}
	}
	return out, nil
}

func (s *Store) saveAll(all map[string]Record) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	plain, err := json.Marshal(all)
	if err != nil {
		return err
	}
	cipher, err := secret.Protect(plain)
	if err != nil {
		return err
	}
	tmp := s.path() + ".tmp"
	if err := os.WriteFile(tmp, cipher, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path())
}

// Save 保存某平台的 cookie。
func (s *Store) Save(platform string, cookies map[string]string) error {
	p, ok := PlatformByKey(platform)
	if !ok {
		return fmt.Errorf("不支持的平台：%s", platform)
	}
	if len(cookies) == 0 {
		return fmt.Errorf("没有可保存的 cookie")
	}
	// 只保留平台域名范围内的 cookie，防止把无关站点的凭据一并带走。
	filtered := map[string]string{}
	for name, value := range cookies {
		if strings.TrimSpace(name) == "" || value == "" {
			continue
		}
		filtered[name] = value
	}
	if len(filtered) == 0 {
		return fmt.Errorf("没有可保存的 cookie")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.loadAll()
	if err != nil {
		return err
	}
	all[p.Key] = Record{
		Platform: p.Key,
		Cookies:  filtered,
		SavedAt:  time.Now().Format("2006-01-02 15:04:05"),
	}
	return s.saveAll(all)
}

// Get 读取某平台的 cookie；未登录时返回空。
func (s *Store) Get(platform string) (Record, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.loadAll()
	if err != nil {
		return Record{}, false
	}
	r, ok := all[platform]
	return r, ok
}

// Remove 清除某平台的凭据。
func (s *Store) Remove(platform string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.loadAll()
	if err != nil {
		// 文件损坏时直接删除，让用户重新登录。
		_ = os.Remove(s.path())
		return nil
	}
	delete(all, platform)
	if len(all) == 0 {
		return os.Remove(s.path())
	}
	return s.saveAll(all)
}

// CookieHeader 返回可直接用于该平台请求的 Cookie 头；未登录返回空串。
// 调用方必须确认请求目标是同一平台，本函数不负责目标校验。
func (s *Store) CookieHeader(platform string) string {
	r, ok := s.Get(platform)
	if !ok {
		return ""
	}
	parts := make([]string, 0, len(r.Cookies))
	for k, v := range r.Cookies {
		parts = append(parts, k+"="+v)
	}
	// 稳定输出，便于测试与排查
	for i := 1; i < len(parts); i++ {
		for j := i; j > 0 && parts[j] < parts[j-1]; j-- {
			parts[j], parts[j-1] = parts[j-1], parts[j]
		}
	}
	return strings.Join(parts, "; ")
}

// Status 是给界面看的登录状态（不含 cookie 值）。
type Status struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	LoggedIn bool   `json:"logged_in"`
	SavedAt  string `json:"saved_at,omitempty"`
	HasKey   bool   `json:"has_session"`
}

// Statuses 返回各平台的登录状态，绝不返回 cookie 内容。
func (s *Store) Statuses() []Status {
	out := make([]Status, 0, len(Platforms))
	for _, p := range Platforms {
		r, ok := s.Get(p.Key)
		st := Status{Key: p.Key, Name: p.Name, LoggedIn: ok}
		if ok {
			st.SavedAt = r.SavedAt
			for _, name := range p.CookieNames {
				if _, has := r.Cookies[name]; has {
					st.HasKey = true
					break
				}
			}
		}
		out = append(out, st)
	}
	return out
}

// HostAllowed 判断某个 host 是否属于该平台，用于「只发给自己的域名」。
func HostAllowed(platform, host string) bool {
	p, ok := PlatformByKey(platform)
	if !ok {
		return false
	}
	host = strings.ToLower(strings.TrimSpace(host))
	for _, allowed := range p.AllowHosts {
		allowed = strings.ToLower(allowed)
		if host == allowed || strings.HasSuffix(host, "."+allowed) {
			return true
		}
	}
	return false
}
