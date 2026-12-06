// Package qqdb 原生读取 Windows NTQQ 本地聊天库（nt_msg.db）。
//
// 高风险说明：QQ NT 的 nt_msg.db = 1024 字节明文头 + SQLCipher 库，密钥由运行中的
// QQ 进程持有。本包会 OpenProcess 读取 QQ.exe 内存找出 32 字节数据库密钥，再剥离
// 头部、逐页解密到本机临时目录供离线查询。它只读、不注入、不联网、不改 QQ 库；
// 解密副本在本次操作结束即删除，密钥仅在内存使用、不落盘。所有对外入口都必须显式
// 标注高风险并由用户二次确认。
package qqdb

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"os"
	"strings"

	"golang.org/x/crypto/pbkdf2"
)

// 与微信不同：QQ 使用 SQLCipher 3 风格参数。
const (
	headerSz  = 1024 // 自定义明文头长度
	pageSize  = 4096
	keySize   = 32
	saltSize  = 16
	ivSize    = 16
	hmacSz    = 20 // 默认 HMAC_SHA1 截断 20 字节
	reserveSz = 48 // 默认每页末尾保留：16 IV + 20 HMAC + 12 padding
	kdfIter   = 4000
	sqliteHdr = "SQLite format 3\x00"
)

// cipherParams 描述一种 SQLCipher 页参数组合。QQNT 不同版本可能更换 HMAC 算法或
// 每页保留长度（进而改变 IV 位置），硬编码一套会在升级后整库报“密钥不匹配”。
type cipherParams struct {
	name    string
	macHash func() hash.Hash // 派生 MAC 密钥的 KDF 哈希（迭代 2 次）
	hmac    func() hash.Hash // 页 HMAC 算法
	hmacSz  int
	reserve int
}

// candidateParams 按命中概率排序；默认一组与历史 QQNT 一致。
var candidateParams = []cipherParams{
	{"SQLCipher3-HMAC-SHA1", sha512.New, sha1.New, 20, 48},
	{"HMAC-SHA1/SHA1-KDF", sha1.New, sha1.New, 20, 48},
	{"HMAC-SHA256", sha512.New, sha256.New, 32, 48},
	{"HMAC-SHA512", sha512.New, sha512.New, 64, 80},
}

// candidateReserves 返回去重后的 reserve 长度，供扫描热路径的廉价预筛使用。
func candidateReserves() []int {
	seen := map[int]bool{}
	out := make([]int, 0, len(candidateParams))
	for _, p := range candidateParams {
		if !seen[p.reserve] {
			seen[p.reserve] = true
			out = append(out, p.reserve)
		}
	}
	return out
}

// matchParams 用 page1 的 HMAC 判定 encKey 属于哪套页参数。
func matchParams(encKey, page1 []byte) (cipherParams, bool) {
	if len(encKey) != keySize || len(page1) < pageSize {
		return cipherParams{}, false
	}
	salt := page1[:saltSize]
	var pgno [4]byte
	binary.LittleEndian.PutUint32(pgno[:], 1)
	for _, p := range candidateParams {
		usable := pageSize - p.reserve
		if usable-ivSize <= saltSize {
			continue
		}
		macSalt := make([]byte, len(salt))
		for i, b := range salt {
			macSalt[i] = b ^ 0x3a
		}
		macKey := pbkdf2.Key(encKey, macSalt, 2, keySize, p.macHash)
		mac := hmac.New(p.hmac, macKey)
		mac.Write(page1[saltSize : usable+ivSize])
		mac.Write(pgno[:])
		sum := mac.Sum(nil)[:p.hmacSz]
		// QQ 实际布局：IV 后紧随 HMAC，页尾余 padding；也兼容 HMAC 落在页尾的写法。
		if hmac.Equal(sum, page1[usable+ivSize:usable+ivSize+p.hmacSz]) {
			return p, true
		}
		if hmac.Equal(sum, page1[pageSize-p.hmacSz:pageSize]) {
			return p, true
		}
	}
	return cipherParams{}, false
}

// verifyKey 校验 32 字节 encKey 能否解开 page1（任一候选参数命中即可）。
func verifyKey(encKey, page1 []byte) bool {
	_, ok := matchParams(encKey, page1)
	return ok
}

// decryptPageWith 按给定参数解密单页，只返回前 pageSize-reserve 字节明文。
func decryptPageWith(p cipherParams, encKey, page []byte, pgno int) ([]byte, error) {
	reserveSz := p.reserve
	if len(page) < pageSize {
		return nil, errors.New("页数据不足 4096 字节")
	}
	iv := page[pageSize-reserveSz : pageSize-reserveSz+ivSize]
	block, err := aes.NewCipher(encKey)
	if err != nil {
		return nil, err
	}
	out := make([]byte, pageSize)
	mode := cipher.NewCBCDecrypter(block, iv)

	var src []byte
	var dstOff int
	if pgno == 1 {
		copy(out, []byte(sqliteHdr))
		src = page[saltSize : pageSize-reserveSz]
		dstOff = len("SQLite format 3\x00")
	} else {
		src = page[:pageSize-reserveSz]
		dstOff = 0
	}
	mode.CryptBlocks(out[dstOff:], src)
	// SQLite 头声明每页保留 80 字节，但 QQ 实际只留 48；按实测补零到页尾以免页尾脏数据。
	for i := pageSize - reserveSz; i < pageSize; i++ {
		out[i] = 0
	}
	return out, nil
}

// decryptResult 汇报一次解密的结果，便于调用方提示坏页与命中的参数组合。
type decryptResult struct {
	OK         bool
	Params     string
	TotalPages int
	BadPages   int
}

// decryptDatabase 剥离 headerSz 头，逐页解密到 outPath，并在存在 -wal 时补写有效帧。
// 任一页 HMAC 校验失败不会整体失败：该页写零并计入坏页，仍可读出其余数据。
func decryptDatabase(dbPath, outPath string, encKeyHex string) (bool, error) {
	res, err := decryptDatabaseReport(dbPath, outPath, encKeyHex)
	return res.OK, err
}

// decryptDatabaseReport 与 decryptDatabase 相同，额外返回命中参数、总页数与坏页数。
func decryptDatabaseReport(dbPath, outPath string, encKeyHex string) (decryptResult, error) {
	var res decryptResult
	encKey, err := hexDecode(encKeyHex)
	if err != nil || len(encKey) != keySize {
		return res, fmt.Errorf("密钥格式非法")
	}
	info, err := os.Stat(dbPath)
	if err != nil {
		return res, err
	}
	if info.Size() < headerSz+pageSize {
		return res, errors.New("数据库文件过小")
	}
	totalPages := int((info.Size() - headerSz) / pageSize)
	res.TotalPages = totalPages

	in, err := os.Open(dbPath)
	if err != nil {
		return res, err
	}
	defer in.Close()

	page1 := make([]byte, pageSize)
	if _, err := in.ReadAt(page1, headerSz); err != nil {
		return res, err
	}
	params, ok := matchParams(encKey, page1)
	if !ok {
		return res, fmt.Errorf("密钥不匹配：%s（已尝试 %d 种 SQLCipher 参数；若 QQ 刚升级，可能是页参数变化）",
			baseName(dbPath), len(candidateParams))
	}
	res.Params = params.name

	if err := os.MkdirAll(dirOf(outPath), 0o700); err != nil {
		return res, err
	}
	out, err := os.OpenFile(outPath, os.O_CREATE|os.O_TRUNC|os.O_RDWR, 0o600)
	if err != nil {
		return res, err
	}
	defer out.Close()

	page := make([]byte, pageSize)
	zero := make([]byte, pageSize)
	for pgno := 1; pgno <= totalPages; pgno++ {
		if _, err := in.ReadAt(page, int64(headerSz+(pgno-1)*pageSize)); err != nil {
			return res, err
		}
		if pgno > 1 && !pageMACValid(params, encKey, page1[:saltSize], page, pgno) {
			res.BadPages++
			if _, err := out.WriteAt(zero, int64(pgno-1)*pageSize); err != nil {
				return res, err
			}
			continue
		}
		dec, err := decryptPageWith(params, encKey, page, pgno)
		if err != nil {
			return res, err
		}
		if _, err := out.WriteAt(dec, int64(pgno-1)*pageSize); err != nil {
			return res, err
		}
	}

	// WAL 帧结构与微信不同：头 32 字节、每帧 24 字节头 + 4096 页数据。
	if _, statErr := os.Stat(dbPath + "-wal"); statErr == nil {
		_ = decryptWAL(dbPath+"-wal", out, encKey, params)
	}
	res.OK = true
	return res, nil
}

// pageMACValid 校验第 pgno 页（pgno>1）的 HMAC。
func pageMACValid(p cipherParams, encKey, salt, page []byte, pgno int) bool {
	usable := pageSize - p.reserve
	if usable <= 0 || len(page) < pageSize {
		return false
	}
	macSalt := make([]byte, len(salt))
	for i, b := range salt {
		macSalt[i] = b ^ 0x3a
	}
	macKey := pbkdf2.Key(encKey, macSalt, 2, keySize, p.macHash)
	mac := hmac.New(p.hmac, macKey)
	mac.Write(page[:usable+ivSize])
	var pg [4]byte
	binary.LittleEndian.PutUint32(pg[:], uint32(pgno))
	mac.Write(pg[:])
	sum := mac.Sum(nil)[:p.hmacSz]
	return hmac.Equal(sum, page[usable+ivSize:usable+ivSize+p.hmacSz]) ||
		hmac.Equal(sum, page[pageSize-p.hmacSz:pageSize])
}

// decryptWAL 解密 WAL 帧并覆盖到解密后库的对应页。帧结构见 QQ NT。
func decryptWAL(walPath string, out *os.File, encKey []byte, params cipherParams) error {
	info, err := os.Stat(walPath)
	if err != nil {
		return err
	}
	const walHdr = 32
	const frameHdr = 24
	if info.Size() <= walHdr {
		return nil
	}
	wf, err := os.Open(walPath)
	if err != nil {
		return err
	}
	defer wf.Close()

	hdr := make([]byte, walHdr)
	if _, err := wf.ReadAt(hdr, 0); err != nil {
		return err
	}
	salt1 := binary.BigEndian.Uint32(hdr[16:20])
	salt2 := binary.BigEndian.Uint32(hdr[20:24])

	frameSize := int64(frameHdr + pageSize)
	fh := make([]byte, frameHdr)
	ep := make([]byte, pageSize)
	for off := int64(walHdr); off+frameSize <= info.Size(); off += frameSize {
		if _, err := wf.ReadAt(fh, off); err != nil {
			break
		}
		if _, err := wf.ReadAt(ep, off+frameHdr); err != nil {
			break
		}
		pgno := binary.BigEndian.Uint32(fh[0:4])
		if pgno == 0 || pgno > 2_000_000 {
			continue
		}
		if binary.BigEndian.Uint32(fh[8:12]) != salt1 || binary.BigEndian.Uint32(fh[12:16]) != salt2 {
			continue
		}
		dec, err := decryptPageWith(params, encKey, ep, int(pgno))
		if err != nil {
			continue
		}
		_, _ = out.WriteAt(dec, int64(pgno-1)*pageSize)
	}
	return nil
}

// ---- 小工具（避免与 wechatdb 重名）----

func hexDecode(s string) ([]byte, error) {
	if len(s)%2 != 0 {
		return nil, errors.New("hex 长度非法")
	}
	out := make([]byte, len(s)/2)
	for i := 0; i < len(out); i++ {
		hi, ok1 := hexVal(s[i*2])
		lo, ok2 := hexVal(s[i*2+1])
		if !ok1 || !ok2 {
			return nil, errors.New("hex 非法字符")
		}
		out[i] = hi<<4 | lo
	}
	return out, nil
}

func hexVal(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

func hexEncode(b []byte) string {
	const d = "0123456789abcdef"
	out := make([]byte, len(b)*2)
	for i, v := range b {
		out[i*2] = d[v>>4]
		out[i*2+1] = d[v&0x0f]
	}
	return string(out)
}

func baseName(p string) string {
	if i := strings.LastIndexAny(p, `\/`); i >= 0 {
		return p[i+1:]
	}
	return p
}

func dirOf(p string) string {
	if i := strings.LastIndexAny(p, `\/`); i >= 0 {
		return p[:i]
	}
	return "."
}
