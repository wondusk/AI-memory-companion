package backup_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"amc/internal/backup"
)

func TestEncryptDecryptRoundTrip(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "payload.bin")
	// 跨多个分块，验证分块边界。
	data := bytes.Repeat([]byte("记忆加密测试-payload-"), 8000)
	if err := os.WriteFile(src, data, 0o600); err != nil {
		t.Fatal(err)
	}
	enc := filepath.Join(dir, "payload.amcbackup")
	if _, err := backup.EncryptFile(src, enc, "correct horse"); err != nil {
		t.Fatalf("EncryptFile: %v", err)
	}
	ok, err := backup.IsEncryptedFile(enc)
	if err != nil || !ok {
		t.Fatalf("IsEncryptedFile = %v, %v", ok, err)
	}
	out := filepath.Join(dir, "out.bin")
	if err := backup.DecryptFile(enc, out, "correct horse"); err != nil {
		t.Fatalf("DecryptFile: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Fatalf("解密内容不一致：got %d 期望 %d", len(got), len(data))
	}
}

func TestDecryptWrongPassword(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(src, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	enc := filepath.Join(dir, "a.amcbackup")
	if _, err := backup.EncryptFile(src, enc, "right"); err != nil {
		t.Fatal(err)
	}
	err := backup.DecryptFile(filepath.Join(dir, "b.txt"), enc, "wrong")
	if err == nil {
		t.Fatal("错误口令应解密失败")
	}
	if _, statErr := os.Stat(filepath.Join(dir, "b.txt")); !os.IsNotExist(statErr) {
		t.Fatal("失败时不应留下半成品明文")
	}
}

func TestEncryptRejectsEmptyPassphrase(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a.txt")
	_ = os.WriteFile(src, []byte("x"), 0o600)
	if _, err := backup.EncryptFile(src, filepath.Join(dir, "a.amcbackup"), "  "); err == nil {
		t.Fatal("空口令应被拒绝")
	}
}

func TestPlainZipNotReportedEncrypted(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "plain.zip")
	if err := os.WriteFile(p, []byte("PK\x03\x04 not really"), 0o600); err != nil {
		t.Fatal(err)
	}
	ok, err := backup.IsEncryptedFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("普通 zip 不应被识别为加密备份")
	}
}
