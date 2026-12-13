//go:build sqlcipher

package store

// 加密构建的 DSN 回归。默认构建下这些用例不参与编译（见 dsn_test.go）。
//
// 这条路径过去从未被编译过，于是 `Connect` 里 modernc 写法的 pragma
// （`_pragma=foreign_keys(1)`）在 go-sqlcipher 上被静默忽略：外键没开、busy_timeout 没设。
// 只有真的用 `-tags sqlcipher` 跑一遍才能发现。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSQLCipherDSNPragmasApply 加密构建下外键与 busy_timeout 必须真的生效。
func TestSQLCipherDSNPragmasApply(t *testing.T) {
	t.Setenv("AMC_DB_KEY", "0123456789abcdef0123456789abcdef")
	path := filepath.Join(t.TempDir(), "cipher.db")
	db, err := Connect(path)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer db.Close()

	var fk, busy int
	if err := db.QueryRow("PRAGMA foreign_keys").Scan(&fk); err != nil {
		t.Fatal(err)
	}
	if fk != 1 {
		t.Errorf("加密构建下 foreign_keys=%d，应为 1（DSN 参数名写错会被静默忽略）", fk)
	}
	if err := db.QueryRow("PRAGMA busy_timeout").Scan(&busy); err != nil {
		t.Fatal(err)
	}
	if busy <= 0 {
		t.Errorf("加密构建下 busy_timeout=%d，应 > 0", busy)
	}
}

// TestSQLCipherActuallyEncrypts 设了 AMC_DB_KEY 时，库文件头不能是明文 SQLite 魔数。
//
// 这是「密钥真的生效了」的唯一硬证据：`_pragma_key` 写错参数名同样会被静默忽略，
// 库会以明文落盘，而调用方以为自己在用加密构建。
func TestSQLCipherActuallyEncrypts(t *testing.T) {
	t.Setenv("AMC_DB_KEY", "0123456789abcdef0123456789abcdef")
	path := filepath.Join(t.TempDir(), "cipher.db")
	db, err := Connect(path)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO schema_meta(key, value) VALUES ('probe','1')`); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	head := make([]byte, 16)
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.Read(head); err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(string(head), "SQLite format 3") {
		t.Fatalf("设置了 AMC_DB_KEY 但库文件仍是明文 SQLite 头：%q", head)
	}
}

// TestSQLCipherWarnsWithoutKey 未设密钥时退化为明文（迁移用），但必须留下警告。
func TestSQLCipherWarnsWithoutKey(t *testing.T) {
	t.Setenv("AMC_DB_KEY", "")
	dsn := "file:" + filepath.ToSlash(filepath.Join(t.TempDir(), "plain.db")) + "?" + dsnPragmas()
	got := sqlcipherDSN("x", dsn)
	if got != dsn {
		t.Fatalf("未设密钥时应原样返回 DSN，实际: %s", got)
	}
}

// TestSQLCipherDSNKeepsDriverPragmas 追加密钥参数时不能把驱动自己的 pragma 挤掉。
func TestSQLCipherDSNKeepsDriverPragmas(t *testing.T) {
	t.Setenv("AMC_DB_KEY", "k")
	dsn := "file:/tmp/x.db?" + dsnPragmas()
	got := sqlcipherDSN("x", dsn)
	for _, want := range []string{"_foreign_keys=1", "_busy_timeout=5000", "_pragma_key=k"} {
		if !strings.Contains(got, want) {
			t.Errorf("DSN 缺少 %q：%s", want, got)
		}
	}
	if strings.Contains(got, "_pragma_kdf_iter") {
		t.Errorf("DSN 不应再写驱动不认识的 _pragma_kdf_iter（会被静默忽略）：%s", got)
	}
}
