// Package procenv 为外部子进程生成"净化"的环境变量，避免把 API Key 等
// 敏感值继承给 OCR/llama-server/PowerShell/安装器等第三方进程。
package procenv

import "strings"

// denied 是需要从子进程环境中剔除的敏感变量名（大小写不敏感）。
var denied = map[string]struct{}{
	"ANTHROPIC_AUTH_TOKEN":    {},
	"ANTHROPIC_API_KEY":       {},
	"DEEPSEEK_API_KEY":        {},
	"OPENAI_API_KEY":          {},
	"AMC_BACKUP_PASSPHRASE":   {},
}

// From 返回去掉敏感项的 env 副本（保持 "K=V" 形式）。
func From(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		name := kv
		if i := strings.IndexByte(kv, '='); i >= 0 {
			name = kv[:i]
		}
		if _, bad := denied[strings.ToUpper(name)]; bad {
			continue
		}
		out = append(out, kv)
	}
	return out
}