package qqdb

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha512"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/crypto/pbkdf2"
)

// encryptPage 构造 QQ 格式的加密页（SQLCipher3：AES-256-CBC，reserve 48，HMAC-SHA1）。
// 返回整页 4096 字节：salt(仅第1页) + 密文 + IV(16) + HMAC(20) + 余下补零。
func encryptQQPage(encKey, plain []byte, pgno int, salt, iv []byte) []byte {
	out := make([]byte, pageSize)
	block, _ := aes.NewCipher(encKey)
	// 明文页布局：[0:saltSize)=salt, [saltSize:pageSize-reserve)=内容。
	body := plain[:pageSize-reserveSz]
	if pgno == 1 {
		copy(out[:saltSize], salt)
		mode := cipher.NewCBCEncrypter(block, iv)
		mode.CryptBlocks(out[saltSize:pageSize-reserveSz], body[saltSize:])
	} else {
		mode := cipher.NewCBCEncrypter(block, iv)
		mode.CryptBlocks(out[:pageSize-reserveSz], body[:pageSize-reserveSz])
	}
	copy(out[pageSize-reserveSz:pageSize-reserveSz+ivSize], iv)
	// HMAC-SHA1 over (ciphertext[16:(page-reserve)] + IV[16]) + page number(le)。
	// IV 位于 reserve 起始处，是 SQLCipher 的 HMAC 覆盖范围一部分。
	macKey := toMACKey(encKey, salt)
	mac := hmac.New(sha1.New, macKey)
	if pgno == 1 {
		mac.Write(out[saltSize : pageSize-reserveSz+ivSize])
	} else {
		mac.Write(out[:pageSize-reserveSz+ivSize])
	}
	mac.Write([]byte{byte(pgno), 0, 0, 0})
	// QQ 实际布局：IV(16) 后紧随 HMAC(20)，页尾余 12 字节 padding。
	hmacStart := pageSize - reserveSz + ivSize
	copy(out[hmacStart:hmacStart+hmacSz], mac.Sum(nil)[:hmacSz])
	return out
}

func toMACKey(encKey, salt []byte) []byte {
	ms := make([]byte, len(salt))
	for i, b := range salt {
		ms[i] = b ^ 0x3a
	}
	return pbkdf2.Key(encKey, ms, 2, keySize, sha512.New)
}

// buildQQDB 写一个 1024 头 + 1 页的合法加密库。
func buildQQDB(t *testing.T, dir string, key []byte) string {
	t.Helper()
	salt := bytes.Repeat([]byte{0x11}, saltSize)
	iv := bytes.Repeat([]byte{0x22}, ivSize)
	plain := make([]byte, pageSize)
	copy(plain, []byte(sqliteHdr))
	// 真实 SQLite 头：offset16=页大小(4096，大端 0x10 0x00)、18=写版本1、19=读版本1。
	plain[16] = 0x10
	plain[17] = 0x00
	plain[18] = 0x01
	plain[19] = 0x01
	copy(plain[saltSize+16:pageSize-reserveSz], bytes.Repeat([]byte{0x33}, pageSize-saltSize-reserveSz-16))

	hdr := make([]byte, headerSz)
	copy(hdr, []byte("SQLite header 3\x00"))
	copy(hdr[32:], []byte("QQ_NT DB"))
	enc := encryptQQPage(key, plain, 1, salt, iv)
	full := append(append([]byte{}, hdr...), enc...)
	p := filepath.Join(dir, "nt_msg.db")
	if err := os.WriteFile(p, full, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestVerifyAndDecryptQQ(t *testing.T) {
	dir := t.TempDir()
	key := bytes.Repeat([]byte{0x5A}, keySize)
	p := buildQQDB(t, dir, key)

	f, _ := os.Open(p)
	page1 := make([]byte, pageSize)
	f.ReadAt(page1, headerSz)
	f.Close()

	if !verifyKey(key, page1) {
		t.Fatal("正确密钥应通过 HMAC 校验")
	}
	if !quickCheck(key, page1) {
		t.Fatal("正确密钥应通过廉价预筛")
	}
	if quickCheck(bytes.Repeat([]byte{0}, keySize), page1) {
		t.Fatal("错误密钥不应通过预筛")
	}
	if verifyKey(bytes.Repeat([]byte{0}, keySize), page1) {
		t.Fatal("错误密钥不应通过")
	}

	out := filepath.Join(dir, "out.db")
	ok, err := decryptDatabase(p, out, hexEncode(key))
	if err != nil || !ok {
		t.Fatalf("解密失败: %v", err)
	}
	dec, _ := os.ReadFile(out)
	if !bytes.HasPrefix(dec, []byte(sqliteHdr)) {
		t.Fatalf("应还原 SQLite 头，得到 %q", dec[:16])
	}
}

func TestProtoText(t *testing.T) {
	// 构造一个嵌套 protobuf：字段 1 里再套字段 2 含中文文本。
	inner := encodeBytesField(2, []byte("明天下午三点评审"))
	mid := encodeBytesField(1, inner)
	content := textFromBody(mid)
	if content != "明天下午三点评审" {
		t.Fatalf("文本提取失败，得到 %q", content)
	}
	// 图片消息应判为 [图片]。
	img := encodeBytesField(45416, []byte{0x01})
	if got := textFromBody(img); got != "[图片]" {
		t.Fatalf("图片应返回占位，得到 %q", got)
	}
}

func encodeBytesField(field int, val []byte) []byte {
	key := appendVarint(nil, uint64(field<<3|2))
	key = appendVarint(key, uint64(len(val)))
	return append(key, val...)
}

func appendVarint(b []byte, v uint64) []byte {
	for v >= 0x80 {
		b = append(b, byte(v)|0x80)
		v >>= 7
	}
	return append(b, byte(v))
}

func TestQueryTableAndSessions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nt.db")
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	body := encodeBytesField(1, encodeBytesField(2, []byte("你好，测试消息")))
	stmts := []string{
		`CREATE TABLE c2c_msg_table ([40001] INTEGER, [40003] INTEGER, [40050] INTEGER, [40021] TEXT, [40033] TEXT, [40800] BLOB)`,
		`CREATE TABLE group_msg_table ([40001] INTEGER, [40003] INTEGER, [40050] INTEGER, [40021] TEXT, [40033] TEXT, [40800] BLOB)`,
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	db.Exec(`INSERT INTO c2c_msg_table VALUES (1,100,1733300000,'u_friend','u_friend',?)`, body)

	rows, err := queryTable(db, "c2c_msg_table", "u_friend", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || textFromBody(rows[0].body) != "你好，测试消息" {
		t.Fatalf("查询异常: %+v", rows)
	}

	sess, err := listSessions(db, 10)
	if err != nil || len(sess) != 1 || sess[0].Talker != "u_friend" {
		t.Fatalf("会话异常: %+v err=%v", sess, err)
	}
}
