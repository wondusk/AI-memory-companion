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
			if processAlive(uint32(pid)) {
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

func processAlive(pid uint32) bool {
	h, err := windows.OpenProcess(procQueryLimited, false, pid)
	if err == nil {
		_ = windows.CloseHandle(h)
		return true
	}
	return errors.Is(err, windows.ERROR_ACCESS_DENIED)
}
