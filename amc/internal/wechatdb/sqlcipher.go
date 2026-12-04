// Package wechatdb 原生读取 Windows PC 微信 4.x 本地聊天库。
//
// 高风险说明：它为「读取并分析聊天记录」提供底层能力，会 OpenProcess 读取正在
// 运行的 Weixin.exe 内存以提取 SQLCipher 密钥，再把 db_storage 下的加密库逐页
// 解密到本机临时目录供离线查询。它不注入、不联网、不写回微信库；解密副本在本
// 次操作结束后由调用方删除。所有对外入口都必须在界面显式标注高风险并由用户确认。
package wechatdb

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

	"golang.org/x/crypto/pbkdf2"
)

const (
	pageSize   = 4096
	keySize    = 32
	saltSize   = 16
	ivSize     = 16
	hmacSize   = 64
	reserveSz  = 80
	walHdrSize = 32
	walFrameHd = 24
)

var sqliteHeader = []byte("SQLite format 3\x00")

// deriveMacKey 派生 SQLCipher 4 的 HMAC 密钥（salt 异或 0x3a 后 PBKDF2-SHA512 迭代 2 次）。
func deriveMacKey(encKey, salt []byte) []byte {
	macSalt := make([]byte, len(salt))
	for i, b := range salt {
		macSalt[i] = b ^ 0x3a
	}
	return pbkdf2.Key(encKey, macSalt, 2, keySize, sha512.New)
}

// verifyKey 校验 32 字节 encKey 能否解开 page1（SQLCipher4 HMAC-SHA512 优先，回退 SQLCipher3 SHA1）。
func verifyKey(encKey, page1 []byte) bool {
	if len(encKey) != keySize || len(page1) < pageSize {
		return false
	}
	salt := page1[:saltSize]

	macKey := deriveMacKey(encKey, salt)
	hmacData := page1[saltSize : pageSize-reserveSz+ivSize]
	stored := page1[pageSize-hmacSize : pageSize]
	mac := hmac.New(sha512.New, macKey)
	mac.Write(hmacData)
	var pgno [4]byte
	binary.LittleEndian.PutUint32(pgno[:], 1)
	mac.Write(pgno[:])
	if hmac.Equal(mac.Sum(nil), stored) {
		return true
	}

	// SQLCipher 3 回退：PBKDF2-SHA1 64000 次，HMAC-SHA1 截断 20 字节。
	macSalt := make([]byte, len(salt))
	for i, b := range salt {
		macSalt[i] = b ^ 0x3a
	}
	legacy := pbkdf2.Key(encKey, macSalt, 64000, keySize, sha1.New)
	lmac := hmac.New(sha1.New, legacy)
	lmac.Write(page1[saltSize : pageSize-32])
	lmac.Write(pgno[:])
	return hmac.Equal(lmac.Sum(nil)[:20], page1[pageSize-32:pageSize-12])
}

// decryptPage 解密单页。pgno==1 时写回 SQLite 头、跳过 salt。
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
		copy(out, sqliteHeader)
		src = page[saltSize : pageSize-reserveSz]
		dstOff = saltSize
	} else {
		src = page[:pageSize-reserveSz]
		dstOff = 0
	}
	mode.CryptBlocks(out[dstOff:], src)
	return out, nil
}

// decryptDatabase 把单个 SQLCipher 库逐页解密到 outPath，并在存在 -wal 时补写最新帧。
func decryptDatabase(dbPath, outPath, encKeyHex string) (bool, error) {
	encKey, err := hexDecode(encKeyHex)
	if err != nil || len(encKey) != keySize {
		return false, fmt.Errorf("密钥格式非法")
	}
	info, err := os.Stat(dbPath)
	if err != nil {
		return false, err
	}
	if info.Size() < pageSize {
		return false, errors.New("数据库文件过小")
	}
	totalPages := int(info.Size() / pageSize)

	in, err := os.Open(dbPath)
	if err != nil {
		return false, err
	}
	defer in.Close()

	page1 := make([]byte, pageSize)
	if _, err := in.ReadAt(page1, 0); err != nil {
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
		if _, err := in.ReadAt(page, int64(pgno-1)*pageSize); err != nil {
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

	// 未 checkpoint 的 WAL 帧里常有最新消息，补写以便立即可见。
	if _, statErr := os.Stat(dbPath + "-wal"); statErr == nil {
		_ = decryptWAL(dbPath+"-wal", out, encKey)
	}
	return true, nil
}

// decryptWAL 解密 WAL 帧并覆盖到解密后库的对应页；失败不致命。
func decryptWAL(walPath string, out *os.File, encKey []byte) error {
	info, err := os.Stat(walPath)
	if err != nil {
		return err
	}
	if info.Size() <= walHdrSize {
		return nil
	}
	wf, err := os.Open(walPath)
	if err != nil {
		return err
	}
	defer wf.Close()

	hdr := make([]byte, walHdrSize)
	if _, err := wf.ReadAt(hdr, 0); err != nil {
		return err
	}
	salt1 := binary.BigEndian.Uint32(hdr[16:20])
	salt2 := binary.BigEndian.Uint32(hdr[20:24])

	frameSize := int64(walFrameHd + pageSize)
	fh := make([]byte, walFrameHd)
	ep := make([]byte, pageSize)
	for off := int64(walHdrSize); off+frameSize <= info.Size(); off += frameSize {
		if _, err := wf.ReadAt(fh, off); err != nil {
			break
		}
		if _, err := wf.ReadAt(ep, off+walFrameHd); err != nil {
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

func baseName(p string) string {
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == '\\' || p[i] == '/' {
			return p[i+1:]
		}
	}
	return p
}

func dirOf(p string) string {
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == '\\' || p[i] == '/' {
			return p[:i]
		}
	}
	return "."
}
