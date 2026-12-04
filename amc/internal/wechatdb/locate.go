package wechatdb

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// DBPaths 描述探测到的微信 4.x 数据目录。
type DBPaths struct {
	ExePath  string `json:"exe_path"`
	DataRoot string `json:"data_root"`
	DBDir    string `json:"db_dir"`
	Found    bool   `json:"found"`
	Detail   string `json:"detail"`
}

var (
	reMessage = regexp.MustCompile(`^(biz_)?message(_[0-9]{1,2})?\.db$`)
	reContact = regexp.MustCompile(`^contact\.db$`)
	reSession = regexp.MustCompile(`^session\.db$`)
)

// detectDBDir 从候选根目录里找到含 message*.db 的 db_storage 目录。
func detectDBDir(root string) (string, bool) {
	// root 可能是 xwechat_files、微信文件保存目录，或具体账号目录。
	// 逐层向下找包含 message*.db 的目录（深度受限）。
	var best string
	filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if rel, _ := filepath.Rel(root, path); strings.Count(rel, string(os.PathSeparator)) > 4 {
				return filepath.SkipDir
			}
			return nil
		}
		if reMessage.MatchString(strings.ToLower(d.Name())) {
			best = filepath.Dir(path)
			return filepath.SkipAll
		}
		return nil
	})
	return normalizeDBRoot(best), best != ""
}

// normalizeDBRoot 把「message 子目录」回退到 db_storage 根，确保能同时读到 contact/session。
// 微信 4.x 布局：db_storage/message/message_N.db、db_storage/contact/contact.db、
// db_storage/session/session.db；只指向 message 子目录会漏掉联系人与会话。
func normalizeDBRoot(dir string) string {
	if dir == "" {
		return ""
	}
	if strings.EqualFold(filepath.Base(dir), "message") {
		parent := filepath.Dir(dir)
		if strings.EqualFold(filepath.Base(parent), "db_storage") {
			return parent
		}
	}
	// 向上找到名为 db_storage 的祖先（限 2 层）。
	cur := dir
	for i := 0; i < 2; i++ {
		if strings.EqualFold(filepath.Base(cur), "db_storage") {
			return cur
		}
		cur = filepath.Dir(cur)
	}
	return dir
}

// locateCandidates 返回可能的数据根目录（用户可覆盖）。
func locateCandidates(override string) []string {
	var out []string
	if strings.TrimSpace(override) != "" {
		out = append(out, override)
	}
	appdata := os.Getenv("APPDATA")
	if appdata != "" {
		cfgDir := filepath.Join(appdata, "Tencent", "xwechat", "config")
		if entries, err := os.ReadDir(cfgDir); err == nil {
			for _, e := range entries {
				if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".ini") {
					continue
				}
				raw, err := os.ReadFile(filepath.Join(cfgDir, e.Name()))
				if err != nil {
					continue
				}
				p := strings.Trim(string(raw), "\x00 \r\n\t")
				if p != "" {
					out = append(out, filepath.Join(p, "xwechat_files"), p)
				}
			}
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		out = append(out, filepath.Join(home, "Documents", "xwechat_files"))
	}
	out = append(out, `D:\xwechat_files`, `E:\xwechat_files`)
	return out
}

// DetectDBDir 探测微信数据库目录；override 为空时自动从常见位置找。
func DetectDBDir(override string) DBPaths {
	for _, cand := range locateCandidates(override) {
		if _, err := os.Stat(cand); err != nil {
			continue
		}
		if dir, ok := detectDBDir(cand); ok {
			return DBPaths{DataRoot: cand, DBDir: dir, Found: true, Detail: "已找到 message*.db"}
		}
	}
	return DBPaths{Found: false, Detail: "未找到微信数据目录；可在界面手动指定 xwechat_files 路径"}
}

// collectDBFiles 遍历 dbDir 收集所有可解密 .db（排除 -wal/-shm，跳过过小文件），并读取首个 4KB 取 salt。
func collectDBFiles(dbDir string) ([]dbFileInfo, error) {
	var out []dbFileInfo
	walkErr := filepath.WalkDir(dbDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		lower := strings.ToLower(d.Name())
		if !strings.HasSuffix(lower, ".db") || strings.HasSuffix(lower, "-wal") || strings.HasSuffix(lower, "-shm") {
			return nil
		}
		info, statErr := d.Info()
		if statErr != nil || info.Size() < pageSize {
			return nil
		}
		f, openErr := os.Open(path)
		if openErr != nil {
			return nil
		}
		page1 := make([]byte, pageSize)
		n, readErr := f.ReadAt(page1, 0)
		f.Close()
		if readErr != nil || n < pageSize {
			return nil
		}
		rel, _ := filepath.Rel(dbDir, path)
		out = append(out, dbFileInfo{
			rel:   rel,
			path:  path,
			salt:  hexEncode(page1[:saltSize]),
			page1: page1,
			size:  info.Size(),
		})
		return nil
	})
	if walkErr != nil {
		return nil, walkErr
	}
	if len(out) == 0 {
		return nil, errors.New("目录里没有可解密的 .db 文件")
	}
	return out, nil
}

func hexEncode(b []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, len(b)*2)
	for i, v := range b {
		out[i*2] = digits[v>>4]
		out[i*2+1] = digits[v&0x0f]
	}
	return string(out)
}
