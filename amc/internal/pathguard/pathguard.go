// Package pathguard 拦截显而易见的密钥/系统敏感路径。
//
// 为什么放在独立包里：这两条守卫原先定义在 package main（app.go），
// 结果只有 Wails 绑定的方法（ImportDocument / ImportChatFile / CheckOCR / 模型路径）
// 受保护，而 CLI 的导入入口——`amc import`（新旧两条路径）与 `amc importchat`——完全没有检查。
// CLI 与 GUI 共用同一个库、同一个云端出口，防护口径不该因为入口不同而不同。
//
// 已知局限（不要高估它）：这是宽松黑名单，改个文件名或把文件复制到别处就能绕过。
// 换成白名单会直接破坏「导入任意文档」这个功能本身，所以这里只挡最明显的目标，
// 真正的边界是「用户自己选路径」这个交互——webview 被注入后能读到的，
// 取决于用户在文件选择框里点了什么。
//
// `amc wechat` / `amc qq` 不走这里：它们读的是微信/QQ 自己的数据库目录（格式固定、
// 本来就在 AppData 一带），按路径黑名单拦截只会误伤，且已由 `--yes` 显式确认把关。
package pathguard

import (
	"path/filepath"
	"strings"
)

// IsSensitiveImportPath 拦截文档导入路径（比 IsSecretPath 更严，含系统目录）。
//
// 用于「内容会被读入并发往云端」的入口：一旦放行，文件内容就进了记忆库与 prompt。
//
// 不拦整个 AppData：那是每用户可写的普通数据区（用户文档、临时目录
// C:\Users\<u>\AppData\Local\Temp 都在里面），一刀切会把正常导入全部误伤——
// CI 的离线验证和大量用户的默认下载/临时目录就落在这里。真正的密钥文件靠
// isSecretBase 的文件名规则与本函数列出的密钥/系统目录识别。
func IsSensitiveImportPath(p string) bool {
	ap, err := filepath.Abs(p)
	if err != nil {
		return true
	}
	low := strings.ToLower(ap)
	for _, seg := range []string{`\.ssh\`, `\.aws\`, `\.gnupg\`, `\windows\`, `\program files`, `\.git\`} {
		if strings.Contains(low, seg) {
			return true
		}
	}
	return isSecretBase(filepath.Base(ap))
}

// IsSecretPath 仅拦截明显的密钥/凭据文件（不含 AppData 等正常数据目录），
// 用于「用户本就会选任意路径」的入口（OCR 引擎目录、模型文件、聊天记录导出）。
func IsSecretPath(p string) bool {
	ap, err := filepath.Abs(p)
	if err != nil {
		return true
	}
	low := strings.ToLower(ap)
	for _, seg := range []string{`\.ssh\`, `\.aws\`, `\.gnupg\`, `\.git\`} {
		if strings.Contains(low, seg) {
			return true
		}
	}
	return isSecretBase(filepath.Base(ap))
}

func isSecretBase(base string) bool {
	switch strings.ToLower(base) {
	case ".env", "secret.bin", "id_rsa", "id_ed25519", "credentials", ".credentials", "env.bak.bin":
		return true
	}
	return false
}
