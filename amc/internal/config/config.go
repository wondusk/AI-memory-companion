// Package config 负责运行时配置：.env、数据库路径、LLM 参数。
package config

import (
	"bufio"
	"fmt"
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
