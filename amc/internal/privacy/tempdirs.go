package privacy

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

// 直连读取把数据库解密副本放在 os.TempDir()/amc-qqdump-*、amc-wxdump-*。
// 正常断开/退出会删除；进程被强杀或崩溃时会残留，这里在下次启动时清掉。
// 新目录名带 PID（amc-qqdump-<pid>-*），只删除进程已不存在的目录；
// 旧版随机名无法判断归属，超过 24 小时才删。

const procQueryLimited = 0x1000

func CleanStaleDumps(prefixes ...string) int {
	return CleanStaleDumpsIn(os.TempDir(), prefixes...)
}

func CleanStaleDumpsIn(dir string, prefixes ...string) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	removed := 0
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		matched := false
		for _, p := range prefixes {
			if strings.HasPrefix(name, p) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		rest := name
		for _, p := range prefixes {
			if strings.HasPrefix(rest, p) {
				rest = strings.TrimPrefix(rest, p)
				break
			}
		}
		pidPart := rest
		dash := strings.IndexByte(rest, '-')
		if dash > 0 {
			pidPart = rest[:dash]
		}
		pid, perr := strconv.Atoi(pidPart)
		if dash > 0 && perr == nil && pid > 0 {
			info, ierr := e.Info()
			if ierr != nil {
				continue // 读不到时间就不删，宁可多留一天
			}
			if processOwnsDump(uint32(pid), info.ModTime()) {
				continue
			}
		} else {
			info, ierr := e.Info()
			if ierr != nil || time.Since(info.ModTime()) < 24*time.Hour {
				continue
			}
		}
		if os.RemoveAll(filepath.Join(dir, name)) == nil {
			removed++
		}
	}
	return removed
}

// processOwnsDump 判断 pid 对应的进程是否**就是**创建这个转储目录的那个进程。
//
// 只看「进程还在不在」是不够的：Windows 的 PID 会被复用。一个早已崩溃的实例留下
// amc-qqdump-1234-…，之后任何进程拿到 1234 这个 PID，这份明文数据库副本就会被
// 永久保留——旧实现正是这样把残留明文留在了磁盘上。
//
// 判定规则：进程存活 **且** 进程的创建时间不晚于目录的修改时间。目录是在进程启动
// 之后由它创建的，所以「进程创建时间 > 目录时间」只可能意味着 PID 已被别的进程复用。
// 取不到进程时间（权限不足等）时一律保守保留，宁可多留一天也不误删正在使用的目录。
func processOwnsDump(pid uint32, dirMod time.Time) bool {
	h, err := windows.OpenProcess(procQueryLimited, false, pid)
	if err != nil {
		// 进程已退出 → 可以删；只是没权限打开（多半是系统进程）→ 保守保留。
		return errors.Is(err, windows.ERROR_ACCESS_DENIED)
	}
	defer windows.CloseHandle(h)
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &creation, &exit, &kernel, &user); err != nil {
		return true
	}
	return stillOwnedByLiveProcess(true, creation.Nanoseconds(), dirMod)
}

// stillOwnedByLiveProcess 是判定的纯函数部分：进程存活，且创建时间不晚于目录修改时间。
//
// 单独拆出来是因为**真实进程的创建时间在测试里无法构造**——想验证「一个开了 3 小时、
// 目录 mtime 是 2 小时前的会话必须保留」这条分支，只能直接喂时间戳。
// 这条分支正是 wechatdb 自己那份「超过 1 小时就删」实现会误删的场景。
func stillOwnedByLiveProcess(alive bool, procCreation int64, dirMod time.Time) bool {
	if !alive {
		return false
	}
	return procCreation <= dirMod.UnixNano()
}
