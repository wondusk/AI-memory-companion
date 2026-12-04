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
	// 转发聊天记录 / 卡片消息不应把 XML/JSON 当正文。
	if got := textFromBody(encodeBytesField(1, []byte(`<?xml version="1.0"?><msg serviceID="35" action="viewMultiMsg">`))); got != "[聊天记录]" {
		t.Fatalf("聊天记录应返回占位，得到 %q", got)
	}
	if got := textFromBody(encodeBytesField(1, []byte(`{"app":"com.tencent.template.public","prompt":"x"}`))); got != "[卡片消息]" {
		t.Fatalf("卡片消息应返回占位，得到 %q", got)
	}
	if got := textFromBody(encodeBytesField(1, []byte(`{"align":"center","items":[{"jp":"https://zb.vip.qq.com/nudgeaction"}]}`))); got != "[戳一戳]" {
		t.Fatalf("互动消息应返回占位，得到 %q", got)
	}
	// 16 位 hex 是资源名/元数据，不能当正文。
	if got := textFromBody(encodeBytesField(1, []byte("73ce36ac220c99cc"))); got != "" {
		t.Fatalf("16 位 hex 不应当正文，得到 %q", got)
	}
	// 商城表情的文本占位。
	if got := textFromBody(encodeBytesField(1, []byte("/汪汪"))); got != "[表情]" {
		t.Fatalf("表情占位应识别，得到 %q", got)
	}
	// 资源路径与 UUID 附件 ID 不是正文。
	if got := textFromBody(encodeBytesField(1, []byte("/gchatpic_new/1/2-3/720?term=255"))); got != "" {
		t.Fatalf("图片路径不应作为正文，得到 %q", got)
	}
	if got := textFromBody(encodeBytesField(1, []byte("/4876498b-cda0-4f05-8912-3378494de93a"))); got != "" {
		t.Fatalf("UUID 不应作为正文，得到 %q", got)
	}
}

// varint（如消息 ID）不能被当成文本返回。
func TestVarintIsNotText(t *testing.T) {
	buf := appendVarint(nil, uint64(40020)<<3|0) // field 40020, wire 0
	buf = appendVarint(buf, 7715347004643448210)
	if got := textFromBody(buf); got != "" {
		t.Fatalf("varint 被当成了文本：%q", got)
	}
	// 真正的文本字段（wire 2）仍能取到。
	text := append(appendVarint(nil, uint64(40800)<<3|2), byte(len("hello!")))
	text = append(text, []byte("hello!")...)
	if got := textFromBody(text); got != "hello!" {
		t.Fatalf("正常文本应保留，得到 %q", got)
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
		`CREATE TABLE c2c_msg_table ([40001] INTEGER, [40003] INTEGER, [40050] INTEGER, [40021] TEXT, [40033] TEXT, [40093] TEXT, [40800] BLOB)`,
		`CREATE TABLE group_msg_table ([40001] INTEGER, [40003] INTEGER, [40050] INTEGER, [40021] TEXT, [40033] TEXT, [40093] TEXT, [40800] BLOB)`,
		`CREATE TABLE profile_info_v6 ([1000] TEXT, [1002] INTEGER, [20002] TEXT, [20009] TEXT)`,
		`CREATE TABLE group_detail_info_ver1 ([60001] INTEGER, [60007] TEXT, [60026] TEXT)`,
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	// talker 用 uin，能通过个人资料映射到备注名。
	if _, err := db.Exec(`INSERT INTO c2c_msg_table VALUES (1,100,1733300000,'123456','123456','发送者昵称',?)`, body); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO group_msg_table VALUES (2,101,1733300100,'999','888','群友昵称',?)`, body); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO profile_info_v6 VALUES ('u_friend',123456,'好友昵称','好友备注')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO group_detail_info_ver1 VALUES (999,'群名称','群备注')`); err != nil {
		t.Fatal(err)
	}

	book := &nameBook{byUID: map[string]string{}, byUIN: map[string]string{}, groups: map[string]string{}}
	loadFriends(db, book)
	loadGroups(db, book)

	rows, err := queryTable(db, "c2c_msg_table", "123456", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || textFromBody(rows[0].body) != "你好，测试消息" {
		t.Fatalf("查询异常: %+v", rows)
	}
	if rows[0].sendNick != "发送者昵称" {
		t.Fatalf("应读到 40093 发送者昵称，得到 %q", rows[0].sendNick)
	}

	sess, err := listSessions(db, 10, book)
	if err != nil || len(sess) != 2 {
		t.Fatalf("会话异常: %+v err=%v", sess, err)
	}
	titles := map[string]string{}
	for _, s := range sess {
		titles[s.Talker] = s.Title
	}
	if titles["123456"] != "好友备注" {
		t.Fatalf("私聊标题应为备注名，得到 %q", titles["123456"])
	}
	if titles["999"] != "群备注" {
		t.Fatalf("群聊标题应为群备注，得到 %q", titles["999"])
	}

	// 无映射时应回退到 talker。
	sess2, _ := listSessions(db, 10, nil)
	for _, s := range sess2 {
		if s.Title != s.Talker {
			t.Fatalf("无昵称映射应回退 talker，得到 %q", s.Title)
		}
	}
}
