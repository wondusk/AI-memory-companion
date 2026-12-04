package wechatdb

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha512"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/klauspost/compress/zstd"
	"golang.org/x/crypto/pbkdf2"
)

// encryptPage 是 decryptPage 的逆：把明文页按 SQLCipher4 规则加密（用于测试构造真实加密库）。
func encryptPage(encKey, plain []byte, pgno int, iv []byte) []byte {
	out := make([]byte, pageSize)
	if pgno == 1 {
		// page1：前 16 字节是 salt（明文），其余到 reserve 区用 salt 之外内容加密。
		copy(out[:saltSize], plain[:saltSize])
		block, _ := aes.NewCipher(encKey)
		mode := cipher.NewCBCEncrypter(block, iv)
		// 明文 [saltSize : pageSize-reserve]，密文写回同位置。
		mode.CryptBlocks(out[saltSize:pageSize-reserveSz], plain[saltSize:pageSize-reserveSz])
	} else {
		block, _ := aes.NewCipher(encKey)
		mode := cipher.NewCBCEncrypter(block, iv)
		mode.CryptBlocks(out[:pageSize-reserveSz], plain[:pageSize-reserveSz])
	}
	copy(out[pageSize-reserveSz:pageSize-reserveSz+ivSize], iv)
	// 计算 HMAC-SHA512 写入末尾 64 字节（page1 用 salt 派生，其他页 salt 由调用方约定）。
	return out
}

// sqlcipher4HMAC 生成 page1 的 HMAC（salt 来自明文页前 16 字节）。
func sqlcipher4HMAC(encKey, page1 []byte) []byte {
	salt := page1[:saltSize]
	macSalt := make([]byte, len(salt))
	for i, b := range salt {
		macSalt[i] = b ^ 0x3a
	}
	macKey := pbkdf2.Key(encKey, macSalt, 2, keySize, sha512.New)
	mac := hmac.New(sha512.New, macKey)
	mac.Write(page1[saltSize : pageSize-reserveSz+ivSize])
	mac.Write([]byte{1, 0, 0, 0})
	return mac.Sum(nil)
}

// buildEncryptedDB 构造一个含单页的合法 SQLCipher4 库文件，用于验证 decryptDatabase。
func buildEncryptedDB(t *testing.T, dir string, key []byte) string {
	t.Helper()
	// 明文 page1：SQLite 头 + salt + 任意数据。
	plain := make([]byte, pageSize)
	copy(plain, sqliteHeader)
	copy(plain[saltSize:], bytes.Repeat([]byte{0x11}, pageSize-saltSize-reserveSz))
	iv := bytes.Repeat([]byte{0x22}, ivSize)

	enc := encryptPage(key, plain, 1, iv)
	mac := sqlcipher4HMAC(key, enc)
	copy(enc[pageSize-hmacSize:], mac)

	path := filepath.Join(dir, "message_0.db")
	if err := os.WriteFile(path, enc, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestVerifyKeyAndDecryptRoundTrip(t *testing.T) {
	dir := t.TempDir()
	key := bytes.Repeat([]byte{0x5A}, keySize)
	dbPath := buildEncryptedDB(t, dir, key)

	page1, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if !verifyKey(key, page1) {
		t.Fatal("正确密钥应通过校验")
	}
	if verifyKey(bytes.Repeat([]byte{0x00}, keySize), page1) {
		t.Fatal("错误密钥不应通过校验")
	}

	out := filepath.Join(dir, "out.db")
	ok, err := decryptDatabase(dbPath, out, hexEncode(key))
	if err != nil || !ok {
		t.Fatalf("解密失败：%v", err)
	}
	dec, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(dec, sqliteHeader) {
		t.Fatalf("解密后应以 SQLite 头开始，实际 %q", dec[:16])
	}
	// 明文首段（salt 之后）应还原成功。
	if !bytes.Equal(dec[saltSize:pageSize-reserveSz], bytes.Repeat([]byte{0x11}, pageSize-saltSize-reserveSz)) {
		t.Fatal("解密正文与原始明文不一致")
	}
}

func TestDecryptRejectsBadKey(t *testing.T) {
	dir := t.TempDir()
	key := bytes.Repeat([]byte{0x5A}, keySize)
	dbPath := buildEncryptedDB(t, dir, key)
	bad := bytes.Repeat([]byte{0x01}, keySize)
	if _, err := decryptDatabase(dbPath, filepath.Join(dir, "bad.db"), hexEncode(bad)); err == nil {
		t.Fatal("错误密钥应报错")
	}
}

func TestDecodeContentZstd(t *testing.T) {
	enc, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	raw := enc.EncodeAll([]byte("混入 zstd 压缩的消息正文"), nil)
	if got := decodeContent(raw); got != "混入 zstd 压缩的消息正文" {
		t.Fatalf("zstd 解压失败，得到 %q", got)
	}
	if got := decodeContent([]byte("纯文本")); got != "纯文本" {
		t.Fatalf("普通文本应原样返回，得到 %q", got)
	}
}

func TestParseRowGroupAndSelf(t *testing.T) {
	// 群聊消息：content 以 "wxid_x:\n" 开头表示发送者。
	row := []any{
		int64(7), int64(1733300000), int64(1),
		[]byte("wxid_abc:\n明天下午三点评审"),
		nil, int64(0), []byte("wxid_abc"), nil,
	}
	m := parseRow(row, "123@chatroom")
	if m.Sender != "wxid_abc" || m.Content != "明天下午三点评审" {
		t.Fatalf("群消息解析异常：sender=%q content=%q", m.Sender, m.Content)
	}
	if !m.IsChatRoom {
		t.Fatal("应为群聊")
	}

	// 自己发的消息：status==2。
	row2 := []any{
		int64(8), int64(1733300001), int64(1),
		[]byte("收到"), nil, int64(2), []byte(""), nil,
	}
	m2 := parseRow(row2, "wxid_alice")
	if !m2.IsSelf || m2.Sender != "我" || m2.Content != "收到" {
		t.Fatalf("自己消息解析异常：%+v", m2)
	}
}

func TestParseRowMediaAndApp(t *testing.T) {
	row := []any{int64(9), int64(1733300002), int64(3), []byte("<img/>"), nil, int64(0), nil, nil}
	if m := parseRow(row, "wxid_a"); m.Content != "[图片]" {
		t.Fatalf("图片消息应显示占位标签，得到 %q", m.Content)
	}

	appXML := `<msg><appmsg><title>分享一篇文章</title><des>摘要在这里</des><type>5</type></appmsg></msg>`
	row2 := []any{int64(10), int64(1733300003), int64(49), []byte(appXML), nil, int64(0), nil, nil}
	m := parseRow(row2, "wxid_a")
	if m.Content == "" || m.Content == "[文件]" {
		t.Fatalf("appmsg 应解析出标题，得到 %q", m.Content)
	}
}

func TestQueryMessagesAndSessions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dec.db")
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	talker := "wxid_alice"
	table := "Msg_" + md5Hex(talker)
	stmts := []string{
		`CREATE TABLE ` + table + ` (sort_seq INTEGER, create_time INTEGER, local_type INTEGER, message_content BLOB, compress_content BLOB, status INTEGER, source TEXT, packed_info_data BLOB)`,
		`CREATE TABLE contact (username TEXT, local_type INTEGER, alias TEXT, remark TEXT, nick_name TEXT, small_head_url TEXT, big_head_url TEXT)`,
		`CREATE TABLE SessionTable (username TEXT, summary TEXT, last_timestamp INTEGER, unread_count INTEGER, is_hidden INTEGER, sort_timestamp INTEGER)`,
		`INSERT INTO contact VALUES ('wxid_alice',0,'','Alice','Alice','','')`,
		`INSERT INTO SessionTable VALUES ('wxid_alice','明天三点评审',1733300000,2,0,1733300000)`,
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("建表失败: %v", err)
		}
	}
	if _, err := db.Exec(`INSERT INTO ` + table + ` VALUES (1,1733300000,1,'明天下午三点评审',NULL,0,'',NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO ` + table + ` VALUES (2,1733300001,1,'收到',NULL,2,'',NULL)`); err != nil {
		t.Fatal(err)
	}

	msgs, err := queryMessages(db, talker, "", 50, 0, false, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 2 || msgs[0].Content != "明天下午三点评审" {
		t.Fatalf("消息查询异常：%+v", msgs)
	}

	names, _ := loadContacts(db)
	sess, err := loadSessions(db, names, "", 10)
	if err != nil || len(sess) != 1 || sess[0].Nickname != "Alice" {
		t.Fatalf("会话查询异常：%+v err=%v", sess, err)
	}
}

func TestParseAppMessageRefer(t *testing.T) {
	raw := `<msg><appmsg><title>回复你</title><type>57</type><refermsg><displayname>Bob</displayname><content>原消息</content></refermsg></appmsg></msg>`
	content, refContent, refSender := parseAppMessage(raw)
	if refSender != "Bob" || refContent != "原消息" {
		t.Fatalf("引用解析异常：sender=%q content=%q", refSender, refContent)
	}
	if content == "" {
		t.Fatal("内容不应为空")
	}
}
