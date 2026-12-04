package wechatdb

// 本文件是「直接内置」读取链里风险最高的一段：
//   - 用 OpenProcess(PROCESS_VM_READ|PROCESS_QUERY_INFORMATION) 打开正在运行的 Weixin.exe；
//   - 用 VirtualQueryEx 枚举可读内存区，ReadProcessMemory 扫描里面出现的 x'<hex>' 密钥；
//   - 再对 Config.Cipher 数据块做固定 XOR 还原后取候选密钥。
//
// 它只读、不注入、不改进程、不联网。密钥仅在内存中使用，绝不落盘；解密副本查询完即删。
// 每次调用必须先由用户在高风险确认弹窗中明确同意。

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modpsapi                 = windows.NewLazySystemDLL("psapi.dll")
	procGetProcessMemoryInfo = modpsapi.NewProc("GetProcessMemoryInfo")
)

type processMemoryCounters struct {
	Size                       uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
}

// workingSet 返回进程工作集大小，用于优先扫描主进程。拿不到时返回 0。
func workingSet(pid uint32) uintptr {
	h, err := windows.OpenProcess(0x1000|0x0400, false, pid)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(h)
	var mc processMemoryCounters
	mc.Size = uint32(unsafe.Sizeof(mc))
	r, _, _ := procGetProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&mc)), uintptr(mc.Size))
	if r == 0 {
		return 0
	}
	return mc.WorkingSetSize
}

const (
	procVMRead     = 0x0010
	procQueryInfo  = 0x0400
	memCommit      = 0x1000
	maxRegionBytes = 500 * 1024 * 1024
	cfgBlobMax     = 1024
)

var readableProtect = map[uint32]bool{
	0x02: true, 0x04: true, 0x08: true, 0x10: true,
	0x20: true, 0x40: true, 0x80: true,
}

var configCipherName = []byte("com.Tencent.WCDB.Config.Cipher")

var configXORMask = mustHex("d2c7442458020000004889442450488b450048844c2448488944254048584c24")

// dbFileInfo 描述一个待解开密钥的加密库。
type dbFileInfo struct {
	rel   string
	path  string
	salt  string
	page1 []byte
	size  int64
}

// processInfo 是命中的微信进程。
type processInfo struct {
	pid uint32
}

func mustHex(s string) []byte {
	b, err := hexDecode(s)
	if err != nil {
		panic("wechatdb: 非法内置 mask")
	}
	return b
}

// findWechatPIDs 通过工具帮助快照找 Weixin.exe，按内存占用降序返回。
func findWechatPIDs() []processInfo {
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
		name := strings.ToLower(windows.UTF16ToString(entry.ExeFile[:]))
		if name == "weixin.exe" || name == "wechat.exe" {
			out = append(out, processInfo{pid: entry.ProcessID})
		}
		if err := windows.Process32Next(snap, &entry); err != nil {
			break
		}
	}
	// 主进程通常持有全部密钥：按工作集从大到小扫，命中后尽早停止。
	ws := make(map[uint32]uintptr, len(out))
	for _, p := range out {
		ws[p.pid] = workingSet(p.pid)
	}
	sort.SliceStable(out, func(i, j int) bool { return ws[out[i].pid] > ws[out[j].pid] })
	return out
}

type memRegion struct {
	base uintptr
	size uintptr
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
		// 与 WAB 一致：只看 MEM_COMMIT 且 Protect 精确落在可读集合。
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

// readChunked 按 CHUNK 分段读一个区；单段失败时退化为更小分段，尽量不漏读大区里可读的页。
// 只读、不改进程。返回累计读到的字节（已去重叠），供扫描使用。
const readChunk = 1 << 20

func readChunked(h windows.Handle, base, size uintptr, sink func(data []byte)) int {
	if size == 0 || size > maxRegionBytes {
		return 0
	}
	read := 0
	var off uintptr
	for off < size {
		cur := uintptr(readChunk)
		if size-off < cur {
			cur = size - off
		}
		data := readMemory(h, base+off, cur)
		if data != nil {
			sink(data)
			read += len(data)
		} else if cur > 4096 {
			// 整段失败：用 4KB 粒度重试，尽量捞回可读页。
			for p := uintptr(0); p < cur; p += 4096 {
				psz := uintptr(4096)
				if cur-p < psz {
					psz = cur - p
				}
				if pd := readMemory(h, base+off+p, psz); pd != nil {
					sink(pd)
					read += len(pd)
				}
			}
		}
		off += cur
	}
	return read
}

func probable32ByteKey(buf []byte) bool {
	if len(buf) != keySize {
		return false
	}
	var seen [4]uint64
	n := 0
	for _, b := range buf {
		mask := uint64(1) << (b & 63)
		if seen[b>>6]&mask == 0 {
			seen[b>>6] |= mask
			n++
			if n >= 15 {
				return true
			}
		}
	}
	return false
}

func xorRepeat(data, mask []byte) []byte {
	out := make([]byte, len(data))
	for i := range data {
		out[i] = data[i] ^ mask[i%len(mask)]
	}
	return out
}

// extractConfigCipherCandidates 对 Config.Cipher 数据块 XOR 还原后，找 x'<hex>' 候选密钥。
func extractConfigCipherCandidates(blob []byte) [][2]string {
	if len(blob) == 0 || len(blob) > cfgBlobMax {
		return nil
	}
	decoded := string(xorRepeat(blob, configXORMask))
	var out [][2]string
	seen := map[string]bool{}
	for i := 0; i+3 < len(decoded); i++ {
		if !(decoded[i] == 'x' || decoded[i] == 'X') || decoded[i+1] != '\'' {
			continue
		}
		end := i + 2
		for end < len(decoded) && isHexDigit(decoded[end]) {
			end++
		}
		if end >= len(decoded) || decoded[end] != '\'' {
			i = end
			continue
		}
		run := strings.ToLower(decoded[i+2 : end])
		if len(run) < 64 {
			i = end
			continue
		}
		starts := []int{0}
		if len(run) > 96 {
			for s := 0; s+64 <= len(run); s += 32 {
				starts = append(starts, s)
			}
			starts = append(starts, len(run)-64)
		}
		for _, st := range starts {
			if st < 0 || st+64 > len(run) {
				continue
			}
			encHex := run[st : st+64]
			key, err := hexDecode(encHex)
			if err != nil || !probable32ByteKey(key) {
				continue
			}
			salt := ""
			if st+96 <= len(run) {
				salt = run[st+64 : st+96]
			}
			k := encHex + ":" + salt
			if seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, [2]string{encHex, salt})
		}
		i = end
	}
	return out
}

func isHexDigit(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

// findBytesInRegions 返回 needle 在各可读区出现的地址集合（按 2MB 分块带重叠读）。
func findBytesInRegions(h windows.Handle, regions []memRegion, needle []byte) map[uintptr]struct{} {
	addrs := map[uintptr]struct{}{}
	if len(needle) == 0 {
		return addrs
	}
	overlap := len(needle) - 1
	const chunk = 2 * 1024 * 1024
	for _, r := range regions {
		var off uintptr
		var tail []byte
		var tailBase uintptr
		for off < r.size {
			rem := r.size - off
			cur := uintptr(chunk)
			if rem < cur {
				cur = rem
			}
			chunkData := readMemory(h, r.base+off, cur)
			dataBase := r.base + off
			data := chunkData
			if len(tail) > 0 {
				dataBase = tailBase
				data = append(append([]byte{}, tail...), chunkData...)
			}
			if len(data) >= len(needle) {
				pos := 0
				for {
					p := bytes.Index(data[pos:], needle)
					if p < 0 {
						break
					}
					addrs[dataBase+uintptr(pos+p)] = struct{}{}
					pos += p + 1
				}
				if overlap > 0 && len(chunkData) > 0 {
					start := len(data) - overlap
					if start < 0 {
						start = 0
					}
					tail = append([]byte{}, data[start:]...)
					tailBase = dataBase + uintptr(start)
				} else {
					tail, tailBase = nil, r.base+off+cur
				}
			} else {
				tail, tailBase = nil, r.base+off+cur
			}
			off += cur
		}
	}
	return addrs
}

// scanConfigCipher 优先尝试微信 4.1+ 的 Config.Cipher 结构扫描。
func scanConfigCipher(h windows.Handle, regions []memRegion, saltToDBs map[string][]dbFileInfo, keyMap map[string]string, remaining map[string]bool) int {
	if len(remaining) == 0 {
		return 0
	}
	nameAddrs := findBytesInRegions(h, regions, configCipherName)
	if len(nameAddrs) == 0 {
		return 0
	}
	var patterns [][]byte
	for addr := range nameAddrs {
		p := make([]byte, 16)
		binary.LittleEndian.PutUint64(p[0:8], uint64(addr))
		binary.LittleEndian.PutUint64(p[8:16], uint64(len(configCipherName)))
		patterns = append(patterns, p)
	}
	seen := map[string]bool{}
	matched := 0
	for _, r := range regions {
		if len(remaining) == 0 {
			break
		}
		data := readMemory(h, r.base, r.size)
		if data == nil {
			continue
		}
		for _, pat := range patterns {
			pos := 0
			for len(remaining) > 0 {
				p := bytes.Index(data[pos:], pat)
				if p < 0 {
					break
				}
				qaddr := r.base + uintptr(pos+p)
				pos += p + 1
				if qaddr < 0x10 {
					continue
				}
				node := readMemory(h, qaddr-0x10, 0x50)
				if len(node) < 0x40 {
					continue
				}
				namePtr := uintptr(binary.LittleEndian.Uint64(node[0x10:0x18]))
				nameLen := binary.LittleEndian.Uint64(node[0x18:0x20])
				configPtr := uintptr(binary.LittleEndian.Uint64(node[0x28:0x30]))
				if _, ok := nameAddrs[namePtr]; !ok || nameLen != uint64(len(configCipherName)) {
					continue
				}
				if configPtr < 0x10000 || configPtr >= 0x0000800000000000 {
					continue
				}
				obj := readMemory(h, configPtr+0x88, 0x28)
				if len(obj) < 0x18 {
					continue
				}
				dataPtr := uintptr(binary.LittleEndian.Uint64(obj[0x08:0x10]))
				dataLen := binary.LittleEndian.Uint64(obj[0x10:0x18])
				if dataLen == 0 || dataLen > cfgBlobMax || dataPtr < 0x10000 || dataPtr >= 0x0000800000000000 {
					continue
				}
				blob := readMemory(h, dataPtr, uintptr(dataLen))
				if blob == nil || uint64(len(blob)) != dataLen {
					continue
				}
				for _, cand := range extractConfigCipherCandidates(blob) {
					encHex, saltHex := cand[0], cand[1]
					ck := encHex + ":" + saltHex
					if seen[ck] {
						continue
					}
					seen[ck] = true
					key, err := hexDecode(encHex)
					if err != nil {
						continue
					}
					targets := []string{}
					if saltHex != "" && remaining[saltHex] {
						targets = []string{saltHex}
					} else {
						for s := range remaining {
							targets = append(targets, s)
						}
					}
					for _, s := range targets {
						dbs := saltToDBs[s]
						if len(dbs) == 0 {
							continue
						}
						if verifyKey(key, dbs[0].page1) {
							keyMap[s] = encHex
							delete(remaining, s)
							matched++
							break
						}
					}
				}
			}
		}
	}
	return matched
}

// extractDBKeys 扫描微信进程内存，返回 salt→encKey(hex) 映射。keyHexOnly 仅内存使用，不落盘。
func extractDBKeys(dbDir string) (map[string]string, []string, error) {
	dbFiles, err := collectDBFiles(dbDir)
	if err != nil {
		return nil, nil, err
	}
	if len(dbFiles) == 0 {
		return nil, nil, errors.New("没有找到可解密的 .db 文件")
	}
	// 只找当前功能真正用到的库的密钥，减少需要命中的 salt 数与解密量。
	needed := dbFiles[:0]
	for _, db := range dbFiles {
		if neededDB(db.rel) {
			needed = append(needed, db)
		}
	}
	dbFiles = needed
	if len(dbFiles) == 0 {
		return nil, nil, errors.New("没有找到会话/联系人或消息数据库")
	}
	saltToDBs := map[string][]dbFileInfo{}
	for _, db := range dbFiles {
		saltToDBs[db.salt] = append(saltToDBs[db.salt], db)
	}
	var details []string
	details = append(details, fmt.Sprintf("发现 %d 个库、%d 个不同 salt", len(dbFiles), len(saltToDBs)))

	pids := findWechatPIDs()
	if len(pids) == 0 {
		return nil, details, errors.New("未发现运行中的微信（Weixin.exe），请先打开并登录微信")
	}

	keyMap := map[string]string{}
	remaining := map[string]bool{}
	for s := range saltToDBs {
		remaining[s] = true
	}

	for _, pi := range pids {
		if len(remaining) == 0 {
			break
		}
		details = append(details, fmt.Sprintf("扫描 PID=%d", pi.pid))
		h, err := windows.OpenProcess(procVMRead|procQueryInfo, false, pi.pid)
		if err != nil {
			details = append(details, "  打开进程失败："+err.Error())
			continue
		}
		regions := enumRegions(h)
		var totalMB uint64
		for _, r := range regions {
			totalMB += uint64(r.size) / 1048576
		}
		details = append(details, fmt.Sprintf("  %d 个可读区，约 %d MB", len(regions), totalMB))

		scanConfigCipher(h, regions, saltToDBs, keyMap, remaining)

		for i := 0; i < len(regions) && len(remaining) > 0; i++ {
			readChunked(h, regions[i].base, regions[i].size, func(data []byte) {
				tryRawHexScan(data, saltToDBs, keyMap, remaining)
			})
		}
		windows.CloseHandle(h)
	}

	if len(keyMap) == 0 {
		return nil, details, errors.New("未能从微信内存中提取到密钥（微信版本或加载方式可能不受支持）")
	}
	details = append(details, fmt.Sprintf("已获得 %d/%d 个 salt 的密钥", len(keyMap), len(saltToDBs)))
	return keyMap, details, nil
}

// tryRawHexScan 在内存块里扫 x'<64..192 hex>' 形式密钥（兼容较旧 4.0/4.1.9）。
func tryRawHexScan(data []byte, saltToDBs map[string][]dbFileInfo, keyMap map[string]string, remaining map[string]bool) {
	for i := 0; i+3 < len(data) && len(remaining) > 0; i++ {
		if !(data[i] == 'x' || data[i] == 'X') || data[i+1] != '\'' {
			continue
		}
		end := i + 2
		for end < len(data) && isHexDigit(data[end]) {
			end++
		}
		if end >= len(data) || data[end] != '\'' {
			i = end
			continue
		}
		run := strings.ToLower(string(data[i+2 : end]))
		tryKeyRun(run, saltToDBs, keyMap, remaining)
		i = end
	}
}

func tryKeyRun(run string, saltToDBs map[string][]dbFileInfo, keyMap map[string]string, remaining map[string]bool) {
	attempt := func(encHex, saltHex string) bool {
		if !remaining[saltHex] {
			return false
		}
		key, err := hexDecode(encHex)
		if err != nil {
			return false
		}
		dbs := saltToDBs[saltHex]
		if len(dbs) == 0 {
			return false
		}
		if verifyKey(key, dbs[0].page1) {
			keyMap[saltHex] = encHex
			delete(remaining, saltHex)
			return true
		}
		return false
	}

	switch n := len(run); {
	case n == 96:
		attempt(run[:64], run[64:])
	case n == 64:
		for salt := range remaining {
			if attempt(run, salt) {
				return
			}
		}
	case n > 96 && n%2 == 0:
		if n >= 96 {
			attempt(run[:64], run[n-32:])
		}
	}
}
