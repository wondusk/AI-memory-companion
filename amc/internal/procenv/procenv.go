// Package procenv 为外部子进程生成"净化"的环境变量，避免把 API Key 等
// 敏感值继承给 OCR/llama-server/PowerShell/安装器等第三方进程。
package procenv

import "strings"

// allowed 是允许透传给子进程的环境变量名（大小写不敏感）。
//
// 为什么用白名单而不是黑名单：黑名单只能挡「已经知道名字」的变量。旧实现只列了 5 个
// （ANTHROPIC_AUTH_TOKEN / ANTHROPIC_API_KEY / DEEPSEEK_API_KEY / OPENAI_API_KEY /
// AMC_BACKUP_PASSPHRASE），而 AMC_DB_KEY（SQLCipher 库密钥）、任意 *_KEY / *_TOKEN /
// *_SECRET、AWS_*、GITHUB_TOKEN 都会原样透传——换一个没被列出的名字就能拿到密钥。
//
// 白名单的代价是「漏配会让子进程缺变量」，但缺变量是功能立刻坏掉、当场就能发现；
// 漏放密钥是静默泄露、几乎发现不了。两种错误的可发现性不对称，所以选白名单。
//
// 新增子进程后如果它启动失败并提示缺环境变量，把变量名加到这里。
var allowed = map[string]struct{}{
	// 进程查找与系统
	"PATH": {}, "PATHEXT": {}, "COMSPEC": {}, "SYSTEMROOT": {}, "WINDIR": {},
	"SYSTEMDRIVE": {}, "OS": {},
	// CPU 信息（OCR 引擎与 llama-server 用它决定线程数）
	"NUMBER_OF_PROCESSORS": {}, "PROCESSOR_ARCHITECTURE": {},
	"PROCESSOR_IDENTIFIER": {}, "PROCESSOR_LEVEL": {}, "PROCESSOR_REVISION": {},
	// 用户与临时目录
	"TEMP": {}, "TMP": {}, "USERPROFILE": {}, "HOMEDRIVE": {}, "HOMEPATH": {},
	"USERNAME": {}, "USERDOMAIN": {}, "LOGONSERVER": {}, "SESSIONNAME": {},
	"COMPUTERNAME": {},
	// 应用数据目录（llama-server / OCR 引擎的模型与缓存）
	"APPDATA": {}, "LOCALAPPDATA": {}, "PROGRAMDATA": {},
	"PROGRAMFILES": {}, "PROGRAMFILES(X86)": {},
	"COMMONPROGRAMFILES": {}, "COMMONPROGRAMFILES(X86)": {},
	"ALLUSERSPROFILE": {}, "PUBLIC": {},
	// PowerShell（Windows 系统 OCR 走 powershell.exe）
	"PSMODULEPATH": {},
	// GPU 运行时（非敏感，但 llama-server 少了会退化成 CPU 推理）
	"CUDA_PATH": {}, "CUDA_VISIBLE_DEVICES": {},
	"HIP_PATH": {}, "HIP_VISIBLE_DEVICES": {},
}

// allowedPrefixes 是允许透传的变量名前缀（大小写不敏感）。
//
// LOCAL_OCR_<ENGINE>_DIR 目前只被父进程读取（见 ocr/sidecar.go 的 ResolveEngineDir
// 与 allowedEngineOverride），子进程用不到；保留前缀是为了兼容将来引擎自己读它。
// 路径本身不是敏感信息。
var allowedPrefixes = []string{"LOCAL_OCR_"}

// From 返回只含白名单项的 env 副本（保持 "K=V" 形式）。
//
// 注意：返回的是「裁剪后的环境」，不是「原环境减去敏感项」。新增子进程时如果它
// 因为缺环境变量而启动失败，先确认变量名是否该加进 allowed。
func From(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		name := kv
		if i := strings.IndexByte(kv, '='); i >= 0 {
			name = kv[:i]
		}
		if !isAllowed(name) {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func isAllowed(name string) bool {
	upper := strings.ToUpper(name)
	if _, ok := allowed[upper]; ok {
		return true
	}
	for _, p := range allowedPrefixes {
		if strings.HasPrefix(upper, p) {
			return true
		}
	}
	return false
}
