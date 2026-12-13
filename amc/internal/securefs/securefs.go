// Package securefs 提供尽力而为的本地文件系统加固。
//
// Windows 下 Go 的 0o600/0o700 只影响只读位、并不设置 ACL，同机其他用户仍可能读到
// 明文数据库/密钥；本包在程序运行期用 icacls 把敏感目录收紧到「仅当前用户 +
// SYSTEM + Administrators」，作为纵深防御（真正跨用户/跨机保护仍依赖 DPAPI）。
package securefs

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"

	"amc/internal/logging"
	"amc/internal/procenv"
)

// 内置主体的 SID：用 SID 而不是本地化显示名（中文系统里「Administrators」
// 可能叫别的名字，icacls 按名字解析会失败或解析到别的账户）。
const (
	sidLocalSystem    = "*S-1-5-18"     // NT AUTHORITY\SYSTEM
	sidAdministrators = "*S-1-5-32-544" // BUILTIN\Administrators
)

// LockDownDir 尽力把目录 ACL 收紧到「当前用户 + SYSTEM + Administrators」。
//
// 为什么分三趟 icacls（这不是冗余，是被实测逼出来的）：
//
//	第 1 趟 带 /T，给目录与**已存在**的每个子项各加一条不带继承标志的 F 授权。
//	         这里必须用纯 F：icacls 对**文件**授予 (OI)(CI) 时会把整条 ACE 丢掉，
//	         配上 /inheritance:r 之后子文件得到的是**空 DACL**——连当前用户自己
//	         都再也读不了 memory.db（实测「Access is denied」）。过去只写
//	         (OI)(CI)F + /T 的版本，正是这样把已有数据库锁死的。
//	第 2 趟 只作用于根目录，补 (OI)(CI)F，让**今后**在根目录新建的子项继承。
//	第 3 趟 逐个子目录补 (OI)(CI)F。已存在的子目录在第 1 趟后是「受保护且无可继承
//	         ACE」的状态，不补的话，往 data/sub/ 里新建的文件同样会拿到空 DACL。
//
// 另外三个容易踩的点：
//   - 必须显式补回 SYSTEM 与 Administrators。`/inheritance:r` 会把继承来的 ACE
//     一并移除，只留当前用户的话，备份服务、Defender、计划任务这些以 SYSTEM
//     身份运行的组件就再也读不到自己的文件。
//   - 失败不能静默。收紧失败意味着目录仍是默认 ACL（明文库同机可读），
//     这属于「用户以为做了保护其实没有」，必须留日志。
//   - 收紧后**必须**保证当前用户仍能读写，否则应用自己就打不开库了——
//     securefs_test.go 对此有断言。
func LockDownDir(dir string) {
	if runtime.GOOS != "windows" || strings.TrimSpace(dir) == "" {
		return
	}
	me := currentPrincipal()
	if me == "" {
		logging.Warn("收紧目录权限失败：取不到当前用户（%s）", dir)
		return
	}
	plain := []string{"/grant:r", me + ":F", "/grant:r", sidLocalSystem + ":F", "/grant:r", sidAdministrators + ":F"}
	inherit := []string{
		"/grant:r", me + ":(OI)(CI)F",
		"/grant:r", sidLocalSystem + ":(OI)(CI)F",
		"/grant:r", sidAdministrators + ":(OI)(CI)F",
	}
	// 逐条 append 成新切片，避免复用 plain/inherit 的底层数组。
	build := func(head []string, tail ...string) []string {
		args := make([]string, 0, len(head)+len(tail))
		args = append(args, head...)
		return append(args, tail...)
	}

	// 第 1 趟：目录 + 全部已存在子项，先拿到不带继承标志的完全控制权。
	pass1 := build([]string{dir, "/inheritance:r"}, plain...)
	pass1 = build(pass1, "/T", "/C")
	if err := icacls(pass1...); err != nil {
		logging.Warn("收紧目录权限失败（%s）：%v", dir, err)
		return
	}
	// 第 2 趟：根目录补可继承授权。
	if err := icacls(build([]string{dir, "/inheritance:r"}, inherit...)...); err != nil {
		logging.Warn("收紧目录继承权限失败（%s）：%v", dir, err)
		return
	}
	// 第 3 趟：已存在的子目录同样补上，否则往里新建的文件会拿到空 DACL。
	// 目录数量通常是个位数（data/、backups/、models/…），逐个调用开销可以接受。
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // 读不到就跳过，不影响其余目录
		}
		if !d.IsDir() || p == dir {
			return nil
		}
		if err := icacls(build([]string{p}, inherit...)...); err != nil {
			logging.Warn("收紧子目录继承权限失败（%s）：%v", p, err)
		}
		return nil
	})
}

// icacls 执行一次 icacls；失败时把命令输出带上，方便定位（中文系统输出是 GBK，
// 这里不转码，日志里看到乱码也能凭路径判断）。
//
// 环境变量按 procenv 白名单裁剪：icacls 是系统工具，用不到 API Key，
// 「子进程不继承密钥」这条规则不留例外。
func icacls(args ...string) error {
	cmd := exec.Command("icacls", args...)
	cmd.Env = procenv.From(os.Environ())
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("icacls %s：%v；%s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// currentPrincipal 返回 icacls 能直接解析的当前用户主体。
//
// 优先用 SID（u.Uid）：它与语言、域名、本地账户改名都无关，跨机器最稳；
// 退化到 Username 是为了兼容 Uid 拿不到的少数环境。
func currentPrincipal() string {
	u, err := user.Current()
	if err != nil || u == nil {
		return ""
	}
	if strings.HasPrefix(u.Uid, "S-1-") {
		return "*" + u.Uid
	}
	return strings.TrimSpace(u.Username)
}

// IsUnder 判断 path 是否位于 root 目录内（含 root 本身）。
//
// 用于「只加固应用自己的目录」：MEMORY_DB 指向别处时，Connect 仍会调用
// LockDownDir(filepath.Dir(path))，那等于把用户某个无关目录（甚至整个
// Documents）的继承权限整个拆掉——破坏性远大于收益。
func IsUnder(root, path string) bool {
	if root == "" || path == "" {
		return false
	}
	rel, err := relClean(root, path)
	if err != nil {
		return false
	}
	return !strings.HasPrefix(rel, "..")
}

func relClean(root, path string) (string, error) {
	root = strings.TrimRight(root, `\/`)
	path = strings.TrimRight(path, `\/`)
	if strings.EqualFold(root, path) {
		return ".", nil
	}
	prefix := root + string(sep())
	if !strings.HasPrefix(strings.ToLower(path), strings.ToLower(prefix)) {
		return "", fmt.Errorf("不在目录内")
	}
	return path[len(prefix):], nil
}

func sep() rune {
	if runtime.GOOS == "windows" {
		return '\\'
	}
	return '/'
}
