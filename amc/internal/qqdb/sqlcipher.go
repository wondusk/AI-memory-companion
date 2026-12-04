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
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"fmt"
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
	hmacSz    = 20 // HMAC_SHA1 截断 20 字节
	reserveSz = 48 // 每页末尾保留：16 IV + 20 HMAC + 12 padding
	kdfIter   = 4000
	sqliteHdr = "SQLite format 3\x00"
)

// deriveKey 按 QQ 的 SQLCipher3 配方派生 32 字节主密钥：PBKDF2-HMAC-SHA512，4000 轮。
func deriveKey(passphrase, salt []byte) []byte {
	return pbkdf2.Key(passphrase, salt, kdfIter, keySize, sha512.New)
}

// verifyKey 校验 32 字节 encKey 能否解开 page1（HMAC-SHA1）。
// HMAC 覆盖「密文 + 本页 IV」+ 页号。QQ 的 reserve=48 里有 12 字节 padding，
// HMAC 可能在页尾，也可能紧随 IV（页尾-padding 处），两种位置都试。
func verifyKey(encKey, page1 []byte) bool {
	if len(encKey) != keySize || len(page1) < pageSize {
		return false
	}
	salt := page1[:saltSize]
	macKey := deriveMACKey(encKey, salt)
	hmacData := page1[saltSize : pageSize-reserveSz+ivSize]
	mac := hmac.New(sha1.New, macKey)
	mac.Write(hmacData)
	var pgno [4]byte
	binary.LittleEndian.PutUint32(pgno[:], 1)
	mac.Write(pgno[:])
	sum := mac.Sum(nil)[:hmacSz]
	if hmac.Equal(sum, page1[pageSize-hmacSz:pageSize]) {
		return true
	}
	// 紧随 IV 的位置：IV 之后紧接 HMAC（padding 在页尾）。
	hmacStart := pageSize - reserveSz + ivSize
	hmacEnd := hmacStart + hmacSz
	if hmacEnd > pageSize {
		return false
	}
	return hmac.Equal(sum, page1[hmacStart:hmacEnd])
}

// decryptPage 解密单页（pgno==1 时写回 SQLite 头）。只返回前 pageSize-reserve 字节明文。
func decryptPage(encKey, page []byte, pgno int) ([]byte, error) {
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

// decryptDatabase 剥离 headerSz 头，逐页解密到 outPath，并在存在 -wal 时补写有效帧。
func decryptDatabase(dbPath, outPath string, encKeyHex string) (bool, error) {
	encKey, err := hexDecode(encKeyHex)
	if err != nil || len(encKey) != keySize {
		return false, fmt.Errorf("密钥格式非法")
	}
	info, err := os.Stat(dbPath)
	if err != nil {
		return false, err
	}
	if info.Size() < headerSz+pageSize {
		return false, errors.New("数据库文件过小")
	}
	totalPages := int((info.Size() - headerSz) / pageSize)

	in, err := os.Open(dbPath)
	if err != nil {
		return false, err
	}
	defer in.Close()

	page1 := make([]byte, pageSize)
	if _, err := in.ReadAt(page1, headerSz); err != nil {
		return false, err
	}
	if !verifyKey(encKey, page1) {
		return false, fmt.Errorf("密钥不匹配：%s", baseName(dbPath))
	}

	if err := os.MkdirAll(dirOf(outPath), 0o700); err != nil {
		return false, err
	}
	out, err := os.OpenFile(outPath, os.O_CREATE|os.O_TRUNC|os.O_RDWR, 0o600)
	if err != nil {
		return false, err
	}
	defer out.Close()

	page := make([]byte, pageSize)
	for pgno := 1; pgno <= totalPages; pgno++ {
		if _, err := in.ReadAt(page, int64(headerSz+(pgno-1)*pageSize)); err != nil {
			return false, err
		}
		dec, err := decryptPage(encKey, page, pgno)
		if err != nil {
			return false, err
		}
		if _, err := out.WriteAt(dec, int64(pgno-1)*pageSize); err != nil {
			return false, err
		}
	}

	// WAL 帧结构与微信不同：头 32 字节、每帧 24 字节头 + 4096 页数据。
	if _, statErr := os.Stat(dbPath + "-wal"); statErr == nil {
		_ = decryptWAL(dbPath+"-wal", out, encKey)
	}
	return true, nil
}

// decryptWAL 解密 WAL 帧并覆盖到解密后库的对应页。帧结构见 QQ NT。
func decryptWAL(walPath string, out *os.File, encKey []byte) error {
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
		dec, err := decryptPage(encKey, ep, int(pgno))
		if err != nil {
			continue
		}
		_, _ = out.WriteAt(dec, int64(pgno-1)*pageSize)
	}
	return nil
}

// ---- 小工具（避免与 wechatdb 重名）----

func deriveMACKey(encKey, salt []byte) []byte {
	macSalt := make([]byte, len(salt))
	for i, b := range salt {
		macSalt[i] = b ^ 0x3a
	}
	return pbkdf2.Key(encKey, macSalt, 2, keySize, sha512.New)
}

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
