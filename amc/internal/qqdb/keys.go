package qqdb

// 本文件是「直接内置」里风险最高的一段：OpenProcess 读取运行中的 QQ.exe 内存，
// 扫描 32 字节高熵候选，用每页 HMAC 校验挑出真正的数据库密钥。
// 只读、不注入、不联网；密钥仅在内存中使用，不落盘。

import (
	"crypto/aes"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	procVMRead     = 0x0010
	procQueryInfo  = 0x0400
	memCommit      = 0x1000
	memPrivate     = 0x20000
	maxRegionBytes = 500 * 1024 * 1024
	scanChunk      = 16 * 1024 * 1024
)

var readableProtect = map[uint32]bool{
	0x02: true, 0x04: true, 0x08: true, 0x10: true,
	0x20: true, 0x40: true, 0x80: true,
}

type processInfo struct{ pid uint32 }
type memRegion struct {
	base    uintptr
	size    uintptr
	private bool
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
			regions = append(regions, memRegion{base: base, size: size, private: mbi.Type == memPrivate})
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
	var seen [4]uint64
	n := 0
	for _, x := range b {
		mask := uint64(1) << (x & 63)
		if seen[x>>6]&mask == 0 {
			seen[x>>6] |= mask
			n++
			if n >= 15 {
				return true
			}
		}
	}
	return false
}

// keyTarget 是一个待取密钥的数据库（各自 salt 不同、密钥也不同）。
type keyTarget struct {
	file  string
	page1 []byte
	key   string
	found atomic.Bool
}

// extractDBKey 在 QQ 进程内存中搜索能解开 page1 的 32 字节密钥（单库）。
func extractDBKey(dbPath string) (string, []string, error) {
	keys, details, err := extractKeysFor([]string{dbPath})
	if err != nil {
		return "", details, err
	}
	return keys[baseName(dbPath)], details, nil
}

// extractKeysFor 一次扫描内存，同时为多个数据库匹配各自的密钥（按文件名返回）。
func extractKeysFor(paths []string) (map[string]string, []string, error) {
	var details []string
	var targets []*keyTarget
	for _, p := range paths {
		info, err := readPage1(p)
		if err != nil {
			details = append(details, fmt.Sprintf("%s 读取页头失败：%v", baseName(p), err))
			continue
		}
		targets = append(targets, &keyTarget{file: baseName(p), page1: info})
		details = append(details, fmt.Sprintf("%s salt=%s", baseName(p), hexEncode(info[:saltSize])))
	}
	if len(targets) == 0 {
		return nil, details, errors.New("没有可读取的数据库文件")
	}

	pids := findQQPIDs()
	if len(pids) == 0 {
		return nil, details, errors.New("未发现运行中的 QQ（QQ.exe），请先打开并登录 QQ")
	}
	details = append(details, fmt.Sprintf("发现 %d 个 QQ 进程", len(pids)))
	for _, pi := range pids {
		h, err := windows.OpenProcess(procVMRead|procQueryInfo, false, pi.pid)
		if err != nil {
			details = append(details, fmt.Sprintf("PID=%d 打开失败：%v", pi.pid, err))
			continue
		}
		regions := enumRegions(h)
		priv := privateRegions(regions)
		details = append(details, fmt.Sprintf("PID=%d 可读区=%d 私有区=%d", pi.pid, len(regions), len(priv)))
		// 密钥必然在堆上：先并行扫私有区的 8 字节对齐位置，绝大多数情况一遍命中；
		// 失败才做逐字节补齐，最后才退回全部可读区（含映射的 DLL 页面）。
		scanRegions(h, priv, 8, targets)
		if !allTargetsFound(targets) {
			scanRegions(h, priv, 1, targets)
		}
		if !allTargetsFound(targets) {
			scanRegions(h, regions, 8, targets)
		}
		if !allTargetsFound(targets) {
			scanRegions(h, regions, 1, targets)
		}
		windows.CloseHandle(h)
		if allTargetsFound(targets) {
			details = append(details, "已定位全部密钥")
			break
		}
	}

	keys := map[string]string{}
	var missing []string
	for _, t := range targets {
		if t.key != "" {
			keys[t.file] = t.key
		} else {
			missing = append(missing, t.file)
		}
	}
	if len(keys) == 0 {
		return nil, details, errors.New("未能从 QQ 内存中提取到可用的数据库密钥（QQ 版本可能不受支持）")
	}
	if len(missing) > 0 {
		details = append(details, "未取到密钥："+strings.Join(missing, "、"))
	}
	return keys, details, nil
}

func allTargetsFound(ts []*keyTarget) bool {
	for _, t := range ts {
		if !t.found.Load() {
			return false
		}
	}
	return true
}

func privateRegions(rs []memRegion) []memRegion {
	out := make([]memRegion, 0, len(rs))
	for _, r := range rs {
		if r.private {
			out = append(out, r)
		}
	}
	return out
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

// scanRegions 分块并行扫描给内存区，为多个数据库分别匹配 32 字节密钥。
// 每块向后再读一个候选长度，避免密钥跨块边界被漏掉。
func scanRegions(h windows.Handle, regions []memRegion, step int, targets []*keyTarget) {
	if len(regions) == 0 || allTargetsFound(targets) {
		return
	}
	workers := runtime.NumCPU()
	if workers > 8 {
		workers = 8
	}
	if workers < 1 {
		workers = 1
	}
	var stop atomic.Bool
	var mu sync.Mutex
	jobs := make(chan memRegion)
	var wg sync.WaitGroup

	try := func(cand []byte) {
		if !highEntropy(cand) {
			return
		}
		for _, t := range targets {
			if t.found.Load() {
				continue
			}
			if quickCheck(cand, t.page1) && verifyKey(cand, t.page1) {
				mu.Lock()
				if !t.found.Load() {
					t.key = hexEncode(cand)
					t.found.Store(true)
				}
				mu.Unlock()
			}
		}
	}

	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			for r := range jobs {
				if stop.Load() || allTargetsFound(targets) {
					stop.Store(true)
					continue // 继续取空 jobs，避免发送方阻塞
				}
				for off := uintptr(0); off < r.size; off += scanChunk {
					if stop.Load() {
						break
					}
					size := r.size - off
					overlap := uintptr(keySize)
					if size > scanChunk {
						size = scanChunk
					} else {
						overlap = 0
					}
					end := off + size + overlap
					if end > r.size {
						end = r.size
					}
					data := readMemory(h, r.base+off, end-off)
					if data == nil {
						continue
					}
					n := len(data) - keySize
					for i := 0; i <= n; i += step {
						try(data[i : i+keySize])
					}
				}
			}
		}()
	}
	for _, r := range regions {
		if stop.Load() {
			break
		}
		jobs <- r
	}
	close(jobs)
	wg.Wait()
}
