package secret

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestProtectUnprotectRoundTrip(t *testing.T) {
	token := "sk-abcdef0123456789abcdef"
	cipher, err := Protect([]byte(token))
	if err != nil {
		t.Fatalf("Protect: %v", err)
	}
	if strings.Contains(string(cipher), token) {
		t.Fatal("密文不应包含明文")
	}
	plain, err := Unprotect(cipher)
	if err != nil {
		t.Fatalf("Unprotect: %v", err)
	}
	if string(plain) != token {
		t.Fatalf("解密结果不一致: %q", plain)
	}
}

func TestSaveLoadRemove(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret.bin")
	got, ok, err := Load(path)
	if err != nil || ok || got != "" {
		t.Fatalf("文件不存在时应返回空: %q %v %v", got, ok, err)
	}
	if err := Save(path, "sk-test-123456"); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if !Exists(path) {
		t.Fatal("保存后文件应存在")
	}
	// Windows 上权限由 ACL 决定（继承目录），POSIX 模式位无意义，只在非 Windows 上检查
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(path); err == nil && info.Mode().Perm()&0o077 != 0 {
			t.Fatalf("文件权限过宽: %v", info.Mode().Perm())
		}
	}
	got, ok, err = Load(path)
	if err != nil || !ok || got != "sk-test-123456" {
		t.Fatalf("Load 结果异常: %q %v %v", got, ok, err)
	}
	if err := Remove(path); err != nil {
		t.Fatal(err)
	}
	if Exists(path) {
		t.Fatal("删除后文件不应存在")
	}
}

func TestUnprotectRejectsGarbage(t *testing.T) {
	if _, err := Unprotect([]byte("not-a-real-cipher")); err == nil {
		t.Fatal("乱码密文应解密失败")
	}
}
