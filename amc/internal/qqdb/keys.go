package qqdb

// 本文件是「直接内置」里风险最高的一段：OpenProcess 读取运行中的 QQ.exe 内存，
// 扫描 32 字节高熵候选，用每页 HMAC 校验挑出真正的数据库密钥。
// 只读、不注入、不联网；密钥仅在内存中使用，不落盘。

import (
	"crypto/aes"
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	procVMRead     = 0x0010
	procQueryInfo  = 0x0400
	memCommit      = 0x1000
	maxRegionBytes = 500 * 1024 * 1024
)

var readableProtect = map[uint32]bool{
	0x02: true, 0x04: true, 0x08: true, 0x10: true,
	0x20: true, 0x40: true, 0x80: true,
}

type processInfo struct{ pid uint32 }
type memRegion struct {
	base uintptr
	size uintptr
}

// findQQPIDs 找 QQ.exe / QQNT 相关进程。
func findQQPIDs() []processInfo {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snap)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snap, &entry); err != nil {
		return nil
	}
	var out []processInfo
	for {
		name := windows.UTF16ToString(entry.ExeFile[:])
		low := toLower(name)
		if low == "qq.exe" || low == "qqnt.exe" {
			out = append(out, processInfo{pid: entry.ProcessID})
		}
		if err := windows.Process32Next(snap, &entry); err != nil {
			break
		}
	}
	return out
}

func toLower(s string) string {
	b := []byte(s)
	for i := range b {
		if b[i] >= 'A' && b[i] <= 'Z' {
			b[i] += 'a' - 'A'
		}
	}
	return string(b)
}

func enumRegions(h windows.Handle) []memRegion {
	var regions []memRegion
	var addr uintptr
	for addr < 0x7FFFFFFFFFFF {
		var mbi windows.MemoryBasicInformation
		if err := windows.VirtualQueryEx(h, addr, &mbi, unsafe.Sizeof(mbi)); err != nil {
			break
		}
		base := mbi.BaseAddress
		size := uintptr(mbi.RegionSize)
		if size == 0 {
			break
		}
		if mbi.State == memCommit && readableProtect[mbi.Protect] && size < maxRegionBytes {
			regions = append(regions, memRegion{base: base, size: size})
		}
		next := base + size
		if next <= addr {
			break
		}
		addr = next
	}
	return regions
}

func readMemory(h windows.Handle, base, size uintptr) []byte {
	if size == 0 || size > maxRegionBytes {
		return nil
	}
	buf := make([]byte, size)
	var n uintptr
	if err := windows.ReadProcessMemory(h, base, &buf[0], size, &n); err != nil {
		return nil
	}
	if n == 0 {
		return nil
	}
	return buf[:n]
}

// highEntropy 判断 32 字节是否像密钥：去重字节数多。
func highEntropy(b []byte) bool {
	if len(b) != keySize {
		return false
	}
	uniq := map[byte]struct{}{}
	for _, x := range b {
		uniq[x] = struct{}{}
	}
	return len(uniq) >= 15
}

// extractDBKey 在 QQ 进程内存中搜索能解开 page1 的 32 字节密钥。
func extractDBKey(dbPath string) (string, []string, error) {
	info, err := readPage1(dbPath)
	if err != nil {
		return "", nil, err
	}
	var details []string
	pids := findQQPIDs()
	if len(pids) == 0 {
		return "", details, errors.New("未发现运行中的 QQ（QQ.exe），请先打开并登录 QQ")
	}
	details = append(details, fmt.Sprintf("发现 %d 个 QQ 进程", len(pids)))
	details = append(details, "page1 salt="+hexEncode(info[:saltSize]))

	for _, pi := range pids {
		h, err := windows.OpenProcess(procVMRead|procQueryInfo, false, pi.pid)
		if err != nil {
			details = append(details, fmt.Sprintf("PID=%d 打开失败：%v", pi.pid, err))
			continue
		}
		regions := enumRegions(h)
		details = append(details, fmt.Sprintf("PID=%d 可读区=%d", pi.pid, len(regions)))
		if key, ok := scanForKey(h, regions, info); ok {
			windows.CloseHandle(h)
			details = append(details, "已定位密钥")
			return key, details, nil
		}
		windows.CloseHandle(h)
	}
	return "", details, errors.New("未能从 QQ 内存中提取到可用的数据库密钥（QQ 版本可能不受支持）")
}

// readPage1 读取剥离 1024 头后的第一页（含 salt 与 HMAC）。
func readPage1(dbPath string) ([]byte, error) {
	f, err := openFileRead(dbPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	page1 := make([]byte, pageSize)
	if _, err := f.ReadAt(page1, int64(headerSz)); err != nil {
		return nil, err
	}
	return page1, nil
}

// quickCheck 用廉价 AES 单块解密 page1 的头部，判断候选密钥解出的明文是否
// 以合法 SQLite 文件头特征开头（page size=4096 → 0x10 0x00，读写版本 1/1）。
// 这一步不派生 MAC 密钥，命中率约 1/2^32，可把昂贵 HMAC 校验的调用量降到极低。
func quickCheck(encKey, page1 []byte) bool {
	block, err := aes.NewCipher(encKey)
	if err != nil {
		return false
	}
	iv := page1[pageSize-reserveSz : pageSize-reserveSz+ivSize]
	var ct, pt [16]byte
	copy(ct[:], page1[saltSize:saltSize+16])
	block.Decrypt(pt[:], ct[:])
	for i := 0; i < 16; i++ {
		pt[i] ^= iv[i]
	}
	// 解出的正是明文页 offset 16 起的头：首字段是页大小 4096（大端 0x10 0x00）。
	// 读写版本不固定为 1/1——WAL 模式下解密后是 2/2，只校验页大小即可。
	return pt[0] == 0x10 && pt[1] == 0x00
}

// scanForKey 在可读内存里滑窗找 32 字节候选：用 quickCheck（4 字节判据）廉价筛，命中再做 HMAC。
// 不先做高熵过滤——那需要在热循环里分配 map，是主要性能瓶颈；quickCheck 误报率已足够低。
func scanForKey(h windows.Handle, regions []memRegion, page1 []byte) (string, bool) {
	try := func(i int, data []byte) (string, bool) {
		cand := data[i : i+keySize]
		if !quickCheck(cand, page1) {
			return "", false
		}
		if verifyKey(cand, page1) {
			return hexEncode(cand), true
		}
		return "", false
	}
	for _, r := range regions {
		data := readMemory(h, r.base, r.size)
		if data == nil {
			continue
		}
		for i := 0; i+keySize <= len(data); i += 8 {
			if k, ok := try(i, data); ok {
				return k, true
			}
		}
		for i := 0; i+keySize <= len(data); i++ {
			if i%8 == 0 {
				continue
			}
			if k, ok := try(i, data); ok {
				return k, true
			}
		}
	}
	return "", false
}
