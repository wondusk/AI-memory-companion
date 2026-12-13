// Package config 负责运行时配置：.env、数据库路径、LLM 参数。
package config

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"amc/internal/secret"
	"time"
)

// LLMConfig 对应 Python 版的 LLMConfig。
type LLMConfig struct {
	APIKey          string
	BaseURL         string
	Model           string
	MaxTokens       int
	Timeout         time.Duration
	Style           string // anthropic | openai
	DisableThinking bool
}

const (
	DefaultBaseURL = "https://api.deepseek.com/anthropic"
	DefaultModel   = "deepseek-flash"
)

// RootDir 返回应用根目录：AMC_HOME 优先，其次是 exe 所在目录。
//
// 只有 `go run` / `go test` 这种把可执行文件放进临时目录的场景才退回到
// "当前目录有 go.mod 就用当前目录"，避免用户从别的目录（例如源码仓库）
// 启动已安装的 amc.exe 时，数据库/模型路径被错误地切走。
func RootDir() string {
	if v := os.Getenv("AMC_HOME"); v != "" {
		if abs, err := filepath.Abs(v); err == nil {
			return abs
		}
		return v
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		if !isTempBuildDir(dir) {
			return dir
		}
	}
	if _, err := os.Stat("go.mod"); err == nil {
		if wd, err := os.Getwd(); err == nil {
			return wd
		}
	}
	wd, _ := os.Getwd()
	return wd
}

// isTempBuildDir 判断目录是否是 go run / go test 生成的临时构建目录。
func isTempBuildDir(dir string) bool {
	lower := strings.ToLower(dir)
	if strings.Contains(lower, string(filepath.Separator)+"go-build") {
		return true
	}
	tmp := strings.ToLower(os.TempDir())
	return tmp != "" && strings.HasPrefix(lower, tmp)
}

// LoadDotEnv 读取简单的 key=value 文件；已存在的环境变量优先。
func LoadDotEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		value = strings.Trim(value, `"'`)
		if key == "" {
			continue
		}
		if _, exists := os.LookupEnv(key); !exists {
			_ = os.Setenv(key, value)
		}
	}
	ApplyEncryptedToken()
}

// DBPath 返回数据库位置：MEMORY_DB 优先，否则 root/data/memory.db。
func DBPath() string {
	if v := os.Getenv("MEMORY_DB"); v != "" {
		if abs, err := filepath.Abs(v); err == nil {
			return abs
		}
		return v
	}
	return filepath.Join(RootDir(), "data", "memory.db")
}

// ValidateBaseURL 校验 LLM 服务地址。默认只允许 https 且必须是公网/内网可达主机名；
// 明文 http 仅对回环/私网地址放行（本地网关自测），或用 AMC_ALLOW_INSECURE_BASE_URL=1 显式豁免。
// 链路本地（169.254/16、fe80::/10）无论 http 还是 https 一律拒绝，并做一次 DNS 解析复检。
//
// 这一层是 API Key 外泄的主闸门：key 会跟着 BaseURL 走，缺少校验时改一个地址
// 就能把已保存的 key 发到任意主机。
func ValidateBaseURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("服务地址无效：%w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("服务地址必须使用 http(s)，当前为 %q", u.Scheme)
	}
	if u.User != nil {
		return fmt.Errorf("服务地址不允许带用户名/口令（userinfo）")
	}
	if u.Hostname() == "" {
		return fmt.Errorf("服务地址缺少主机名")
	}
	// 链路本地一律拒绝，http 和 https 都一样：云元数据服务（169.254.169.254）就在那个网段。
	// 旧实现把这个检查放在 `if u.Scheme == "http"` 里面，于是 https://169.254.169.254 直接放行。
	if err := rejectLinkLocal(u.Hostname()); err != nil {
		return err
	}
	if u.Scheme == "http" {
		allowInsecure := strings.EqualFold(strings.TrimSpace(os.Getenv("AMC_ALLOW_INSECURE_BASE_URL")), "1")
		if !allowInsecure && !isLocalHost(u.Hostname()) {
			return fmt.Errorf("服务地址必须使用 https（明文 http 会把 API Key 暴露在链路上；" +
				"本地自测可设 AMC_ALLOW_INSECURE_BASE_URL=1）")
		}
	}
	return nil
}

// parseHostIP 把主机名解析成 IP，去掉 IPv6 的方括号与 zone id（fe80::1%eth0）。
// net.ParseIP 不接受 zone id，不去掉会漏判。
func parseHostIP(host string) net.IP {
	host = strings.Trim(host, "[]")
	if i := strings.LastIndexByte(host, '%'); i > 0 {
		host = host[:i]
	}
	return net.ParseIP(host)
}

// rejectLinkLocal 拒绝链路本地地址（169.254/16、fe80::/10）：先看字面量，再做一次 DNS 解析复检。
//
// 为什么必须解析：攻击者可以用一个解析到 169.254.169.254 的域名绕过字面量检查，
// 而云元数据接口会把 IAM 临时凭据直接吐给调用方。
//
// 已知局限（不要高估它）：这是「校验时」检查，解析结果与实际连接之间存在时间窗口，
// 恶意 DNS 可以做 rebinding。彻底闭合需要在 http.Transport 的 DialContext 里按已校验 IP
// 拨号（feed 包的 safeDialContext 就是这样做的）。BaseURL 由用户手工配置、改动需要二次确认，
// 这里的残余风险可接受。
func rejectLinkLocal(host string) error {
	if ip := parseHostIP(host); ip != nil {
		if ip.IsLinkLocalUnicast() {
			return fmt.Errorf("服务地址不能指向链路本地地址 %s（云元数据服务所在网段）", ip)
		}
		return nil // 字面量 IP 已检查过，无需再解析
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupIP(ctx, "ip", host)
	if err != nil {
		// 解析失败不拦截：离线环境或内网 DNS 不可达时不应阻止用户配置。
		// 代价是「校验时解析失败、连接时解析成功」的 rebinding 路径仍然存在。
		return nil
	}
	for _, ip := range addrs {
		if ip.IsLinkLocalUnicast() {
			return fmt.Errorf("服务地址 %q 解析到链路本地地址 %s（云元数据服务所在网段），已拒绝", host, ip)
		}
	}
	return nil
}

// isLocalHost 判断是否回环/本机私网地址（用于放行本地自建的兼容网关）。
//
// 注意不含链路本地（169.254/16、fe80::/10）：云元数据服务就在那里，
// 不能因为「看起来像内网」就把它放进 BaseURL。
func isLocalHost(host string) bool {
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback() || ip.IsPrivate()
	}
	return false
}

// HostOf 返回地址里的 host:port（用于错误提示与「换主机」判定）。
func HostOf(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return strings.TrimSpace(raw)
	}
	if u.Host == "" {
		return strings.TrimSpace(raw)
	}
	return u.Host
}

// SameBaseHost 判断两个地址是否指向同一主机（用于「换主机必须重新输入 Key」）。
func SameBaseHost(a, b string) bool {
	ha, hb := baseHost(a), baseHost(b)
	if ha == "" || hb == "" {
		return ha == hb
	}
	return strings.EqualFold(ha, hb)
}

func baseHost(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	return u.Host
}

// FromEnv 构造 LLM 配置。
func FromEnv() (LLMConfig, error) {
	key := os.Getenv("ANTHROPIC_AUTH_TOKEN")
	if key == "" {
		key = os.Getenv("ANTHROPIC_API_KEY")
	}
	if key == "" {
		return LLMConfig{}, fmt.Errorf(
			"未找到 API key：请在 %s 中设置 ANTHROPIC_AUTH_TOKEN",
			filepath.Join(RootDir(), ".env"))
	}
	base := os.Getenv("ANTHROPIC_BASE_URL")
	if base == "" {
		base = DefaultBaseURL
	}
	if err := ValidateBaseURL(base); err != nil {
		return LLMConfig{}, err
	}
	model := os.Getenv("DEEPSEEK_MODEL")
	if model == "" {
		model = DefaultModel
	}
	maxTokens := 4096
	if v := os.Getenv("DEEPSEEK_MAX_TOKENS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			maxTokens = n
		}
	}
	timeout := 30 * time.Second
	if v := os.Getenv("DEEPSEEK_TIMEOUT"); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil && f > 0 {
			timeout = time.Duration(f * float64(time.Second))
		}
	}
	style := strings.ToLower(strings.TrimSpace(os.Getenv("LLM_API_STYLE")))
	if style == "" {
		// DashScope 等 OpenAI 兼容网关的路径里带 compatible-mode，可直接识别。
		if strings.Contains(strings.ToLower(base), "compatible-mode") {
			style = "openai"
		} else {
			style = "anthropic"
		}
	}
	if style != "openai" {
		style = "anthropic"
	}
	disableThinking := false
	if v := strings.ToLower(strings.TrimSpace(os.Getenv("LLM_DISABLE_THINKING"))); v != "" {
		disableThinking = v == "1" || v == "true" || v == "yes" || v == "on"
	}
	return LLMConfig{
		APIKey:          key,
		BaseURL:         base,
		Model:           model,
		MaxTokens:       maxTokens,
		Timeout:         timeout,
		Style:           style,
		DisableThinking: disableThinking,
	}, nil
}

// Agent 相关常量：与 Python 版 agent_common 对齐。
const (
	AgentMaxTokens = 32768
	AgentTimeout   = 120 * time.Second
)

// EnvFileName 是配置文件名称。
const EnvFileName = ".env"

// SecretPath 返回 DPAPI 加密的 API Key 文件路径。
func SecretPath() string {
	return filepath.Join(RootDir(), "data", "secret.bin")
}

// ApplyEncryptedToken 如果存在 DPAPI 加密的 key，用它覆盖环境变量。
func ApplyEncryptedToken() {
	token, ok, err := secret.Load(SecretPath())
	if err != nil || !ok || strings.TrimSpace(token) == "" {
		return
	}
	_ = os.Setenv("ANTHROPIC_AUTH_TOKEN", token)
	_ = os.Setenv("ANTHROPIC_API_KEY", token)
}

// BackupEnvPath 返回旧版用户级明文配置备份路径（仅用于兼容清理，不再写入）。
func BackupEnvPath() string {
	base := os.Getenv("APPDATA")
	if base == "" {
		return ""
	}
	return filepath.Join(base, "AI-Memory-Companion", EnvFileName)
}

// EncryptedEnvBackupPath 返回 DPAPI 加密的用户级配置备份文件路径。
// DPAPI 为当前 Windows 用户作用域：拷到别的机器或换用户均无法解密，与 data/secret.bin 同级安全。
func EncryptedEnvBackupPath() string {
	base := os.Getenv("APPDATA")
	if base == "" {
		return ""
	}
	return filepath.Join(base, "AI-Memory-Companion", "env_backup.bin")
}

// LoadEnvWithBackup 优先读取 root/.env；缺失时从用户级加密备份恢复，避免重装丢配置。
// 备份明显无效（示例地址/无 token）或设置了 AMC_NO_ENV_RESTORE=1 时不恢复。
func LoadEnvWithBackup(root string) {
	primary := filepath.Join(root, EnvFileName)
	if _, err := os.Stat(primary); err == nil {
		LoadDotEnv(primary)
		return
	}
	if os.Getenv("AMC_NO_ENV_RESTORE") == "1" {
		LoadDotEnv(primary)
		return
	}
	// 优先恢复 DPAPI 加密的配置备份（新版格式）。
	if enc := EncryptedEnvBackupPath(); enc != "" {
		if data, ok, _ := secret.Load(enc); ok && looksLikeValidEnv([]byte(data)) {
			if os.WriteFile(primary, []byte(data), 0o600) == nil {
				LoadDotEnv(primary)
				return
			}
		}
	}
	// 兼容旧版明文备份：恢复后立即删除明文副本，避免残留。
	backup := BackupEnvPath()
	if backup != "" {
		if data, err := os.ReadFile(backup); err == nil && looksLikeValidEnv(data) {
			if os.WriteFile(primary, data, 0o600) == nil {
				_ = os.Remove(backup)
				LoadDotEnv(primary)
				return
			}
		}
	}
	LoadDotEnv(primary)
}

// looksLikeValidEnv 判断配置是否值得备份/恢复：必须有 token，且不能是示例地址。
func looksLikeValidEnv(data []byte) bool {
	text := string(data)
	if strings.TrimSpace(text) == "" {
		return false
	}
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		for _, prefix := range []string{"ANTHROPIC_AUTH_TOKEN=", "ANTHROPIC_API_KEY="} {
			if strings.HasPrefix(trimmed, prefix) {
				value := strings.TrimSpace(strings.TrimPrefix(trimmed, prefix))
				lowerValue := strings.ToLower(value)
				if len(value) < 8 || strings.Contains(lowerValue, "your") ||
					strings.Contains(lowerValue, "example") || strings.HasPrefix(value, "<") ||
					strings.Contains(lowerValue, "xxx") {
					continue
				}
				return true
			}
		}
	}
	return false
}

// SaveEnvBackup 把 root/.env 备份到用户级位置。
// 安全约束：备份内容一律经 Windows DPAPI（当前用户作用域）加密后保存，
// 绝不再落明文副本（旧版直接复制 .env，重装或误共享目录会泄漏 API key）；
// DPAPI 不可用时宁可不备份。
func SaveEnvBackup(root string) {
	data, err := os.ReadFile(filepath.Join(root, EnvFileName))
	if err != nil || !looksLikeValidEnv(data) {
		return
	}
	target := EncryptedEnvBackupPath()
	if target == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return
	}
	if err := secret.Save(target, string(data)); err != nil {
		return
	}
	// 清理历史版本遗留的明文备份。
	_ = os.Remove(BackupEnvPath())
}
