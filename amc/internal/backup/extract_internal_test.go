package backup

// 内部测试：把「解压上限只信 zip 头部声明」这条依赖钉住。
//
// `extractDatabaseFromZip` 用 entry.UncompressedSize64 做 512 MB 上限，看起来像是
// 「信任了写包方自己填的字段」——M-2 在引擎包解压上确实因为不信任头部而改成按实际
// 写入量计。这里之所以可以只信头部，是因为 Go 的 archive/zip 会强制执行它：
// checksumReader.Read 在已读字节数超过声明值时直接返回 ErrFormat。
//
// 这个保证属于标准库，不属于本函数。下面的用例伪造一个「声明 1 KB、实际 4 MB」的
// memory.db 条目，断言解包**必然失败且不留文件**——将来若有人把这里换成别的 zip
// 读取方式，这条测试会立刻失败，提醒补上按实际写入量计的上限。

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// forgeDeclaredSize 把中央目录里 memory.db 的「解压后大小」改小。
//
// Go 的 zip.Writer 会用实际写入量覆盖 FileHeader 里填的大小，所以必须直接改字节：
// 中央目录头（PK\x01\x02）偏移 24 处是 4 字节小端的未压缩大小。
func forgeDeclaredSize(t *testing.T, path string, declared uint32) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	idx := bytes.Index(b, []byte{'P', 'K', 0x01, 0x02})
	if idx < 0 || idx+28 > len(b) {
		t.Fatalf("找不到中央目录头（%s）", path)
	}
	binary.LittleEndian.PutUint32(b[idx+24:idx+28], declared)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestExtractRejectsLyingHeader 伪造头部的包必须解不出来，且不在磁盘上留文件。
func TestExtractRejectsLyingHeader(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "evil.zip")

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("memory.db")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(bytes.Repeat([]byte("A"), 4<<20)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(zipPath, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	forgeDeclaredSize(t, zipPath, 1024)

	dest := filepath.Join(dir, "out.db")
	if err := extractDatabaseFromZip(zipPath, dest); err == nil {
		t.Fatal("伪造头部大小的包应解包失败（标准库按声明值封顶）")
	}
	if _, statErr := os.Stat(dest); !os.IsNotExist(statErr) {
		t.Fatalf("解包失败后不应留下半截文件（%v）", statErr)
	}
}

// TestExtractRejectsOversizedHeader 头部如实声明超限时走本函数自己的上限检查。
func TestExtractRejectsOversizedHeader(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "big.zip")

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("memory.db")
	if err != nil {
		t.Fatal(err)
	}
	// 4 MB 远小于 512 MB，但把中央目录里的声明值改成 1 GiB，模拟「超大库」。
	if _, err := w.Write(bytes.Repeat([]byte("A"), 4<<20)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(zipPath, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	forgeDeclaredSize(t, zipPath, 1<<30)

	err = extractDatabaseFromZip(zipPath, filepath.Join(dir, "out.db"))
	if err == nil {
		t.Fatal("声明超限的包应被拒绝")
	}
	if !strings.Contains(err.Error(), "解压后过大") {
		t.Fatalf("应命中本函数的上限检查，实际: %v", err)
	}
}
