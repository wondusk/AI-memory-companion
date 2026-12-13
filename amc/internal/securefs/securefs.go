// Package securefs 提供尽力而为的本地文件系统加固。
//
// Windows 下 Go 的 0o600/0o700 只影响只读位、并不设置 ACL，同机其他用户仍可能读到
// 明文数据库/密钥；本包在程序运行期用 icacls 把敏感目录收紧到「仅当前用户」，
// 作为纵深防御（真正跨用户/跨机保护仍依赖 DPAPI）。
package securefs

import (
	"os/exec"
	"os/user"
	"runtime"
)

// LockDownDir 尽力把目录 ACL 收紧到仅当前用户（Windows 用 icacls），失败静默。
func LockDownDir(dir string) {
	if runtime.GOOS != "windows" || dir == "" {
		return
	}
	u, err := user.Current()
	if err != nil || u.Username == "" {
		return
	}
	// 移除继承的 ACE，仅授予当前用户完全控制（含子项继承）。
	_ = exec.Command("icacls", dir, "/inheritance:r",
		"/grant:r", u.Username+":(OI)(CI)F").Run()
}
