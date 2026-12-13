package auditproof_test

// 回归门禁：压缩包解压边界（M-2）与「只在应用引擎目录内执行」（M-1）。

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"amc/internal/backup"
	"amc/internal/importdoc"
	"amc/internal/ocr"
)

func writeZip(t *testing.T, path string, entries map[string][]byte) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for name, data := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestOCRZipSlip(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AMC_HOME", home)
	canaryDir := t.TempDir()
	archive := filepath.Join(canaryDir, "engine.zip")

	names := []string{
		"../amc-slip-a.txt",
		"..\\amc-slip-b.txt",
		"a/../../amc-slip-c.txt",
		"a\\..\\..\\amc-slip-d.txt",
		"/absolute-slip.txt",
		"C:\\amc-slip-e.txt",
		"....//amc-slip-f.txt",
		"a/b/../../../../amc-slip-g.txt",
	}
	entries := map[string][]byte{}
	for _, n := range names {
		entries[n] = []byte("pwned")
	}
	entries["pack/PaddleOCR-json.exe"] = []byte("MZ-dummy")
	writeZip(t, archive, entries)

	rep, err := ocr.Deploy(ocr.DeployOptions{Engine: "paddle", Dir: archive})
	t.Logf("Deploy 结果: files=%d bytes=%d exe_sha256=%s err=%v", rep.Files, rep.Bytes, rep.ExeSHA256, err)

	for _, n := range names {
		base := filepath.Base(strings.ReplaceAll(n, "\\", "/"))
		if base == "" || base == ".." || base == "/" {
			continue
		}
		for _, root := range []string{canaryDir, home, "C:\\"} {
			p := filepath.Join(root, base)
			if _, serr := os.Stat(p); serr == nil {
				t.Errorf("路径穿越落盘：%s", p)
				_ = os.Remove(p)
			}
		}
	}
}

// TestOCRArchiveBomb 600MB 单条目必须被拒绝（上限 512MB/文件、1GiB/包）。
func TestOCRArchiveBomb(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AMC_HOME", home)
	dir := t.TempDir()
	archive := filepath.Join(dir, "bomb.zip")

	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, _ := zw.Create("pack/PaddleOCR-json.exe")
	w.Write([]byte("MZ-dummy"))
	w, err = zw.Create("pack/big.bin")
	if err != nil {
		t.Fatal(err)
	}
	zero := make([]byte, 1<<20)
	for i := 0; i < 600; i++ {
		if _, err := w.Write(zero); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()

	compressed, _ := os.Stat(archive)
	_, err = ocr.Deploy(ocr.DeployOptions{Engine: "paddle", Dir: archive})
	t.Logf("压缩包 %.1f KB → err=%v", float64(compressed.Size())/1024, err)
	if err == nil {
		t.Fatalf("600MB 解压炸弹未被拒绝")
	}
	if !strings.Contains(err.Error(), "解压") && !strings.Contains(err.Error(), "上限") {
		t.Errorf("拒绝原因不像体积上限：%v", err)
	}
	var installed int64
	filepath.Walk(filepath.Join(home, "third_party"), func(p string, info os.FileInfo, e error) error {
		if e == nil && info != nil && !info.IsDir() {
			installed += info.Size()
		}
		return nil
	})
	if installed > 512<<20 {
		t.Errorf("落盘 %.1f MB，超过单文件上限", float64(installed)/(1<<20))
	}
}

// TestOCRExeConfinement 只允许在应用引擎目录（或显式 env 目录）里执行引擎。
func TestOCRExeConfinement(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AMC_HOME", home)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "PaddleOCR-json.exe"), []byte("MZ-evil"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ocr.ResolveEngineDir("paddle", outside); err == nil {
		t.Errorf("任意目录被接受为引擎目录：%s", outside)
	} else {
		t.Logf("任意目录被拒绝：%v", err)
	}

	// env 显式配置的目录仍然允许（自建引擎的合法用法）
	t.Setenv("LOCAL_OCR_PADDLE_DIR", outside)
	if _, dir, err := ocr.ResolveEngineDir("paddle", outside); err != nil {
		t.Errorf("LOCAL_OCR_PADDLE_DIR 显式配置应被接受：%v", err)
	} else {
		t.Logf("env 显式配置被接受：%s", dir)
	}
}

// TestOCRManifestMismatch 带 SHA256SUMS 的包必须逐条核对。
func TestOCRManifestMismatch(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AMC_HOME", home)
	src := t.TempDir()
	exe := []byte("MZ-payload")
	if err := os.WriteFile(filepath.Join(src, "PaddleOCR-json.exe"), exe, 0o755); err != nil {
		t.Fatal(err)
	}
	writeSums := func(hash string) {
		line := hash + "  PaddleOCR-json.exe\n"
		if err := os.WriteFile(filepath.Join(src, ocr.ManifestName), []byte(line), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeSums(strings.Repeat("0", 64))
	if _, err := ocr.Deploy(ocr.DeployOptions{Engine: "paddle", Dir: src}); err == nil {
		t.Errorf("清单哈希不匹配时仍安装成功")
	} else {
		t.Logf("清单不匹配被拒绝：%v", err)
	}

	sum := sha256.Sum256(exe)
	writeSums(hex.EncodeToString(sum[:]))
	rep, err := ocr.Deploy(ocr.DeployOptions{Engine: "paddle", Dir: src})
	if err != nil {
		t.Fatalf("清单匹配时不应失败：%v", err)
	}
	if rep.ExeSHA256 != hex.EncodeToString(sum[:]) {
		t.Errorf("报告里的 exe 哈希不一致：%s", rep.ExeSHA256)
	}
}

func TestBackupZipBombCap(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "backup.zip")
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, _ := zw.Create("memory.db")
	zero := make([]byte, 1<<20)
	for i := 0; i < 520; i++ {
		w.Write(zero)
	}
	zw.Close()
	f.Close()

	err = backup.ExtractBackup(archive, filepath.Join(dir, "out.db"), "")
	if err == nil {
		t.Errorf("520MB memory.db 备份解压未被拒绝")
	}
}

// TestDOCXZipBomb 6MB 正文允许（但必须快）；40MB 正文必须被拒绝。
func TestDOCXZipBomb(t *testing.T) {
	makeDocx := func(mb int) string {
		dir := t.TempDir()
		p := filepath.Join(dir, "doc.docx")
		f, _ := os.Create(p)
		zw := zip.NewWriter(f)
		w, _ := zw.Create("word/document.xml")
		w.Write([]byte(`<?xml version="1.0"?><w:document xmlns:w="x"><w:body>`))
		filler := []byte("<w:p><w:t>" + strings.Repeat("A", 1<<20) + "</w:t></w:p>")
		for i := 0; i < mb; i++ {
			w.Write(filler)
		}
		w.Write([]byte(`</w:body></w:document>`))
		zw.Close()
		f.Close()
		return p
	}
	_, sections, err := importdoc.ExtractSections(makeDocx(6))
	if err != nil {
		t.Fatalf("6MB 正文应允许：%v", err)
	}
	t.Logf("6MB 正文 → %d 段", len(sections))

	if _, _, err := importdoc.ExtractSections(makeDocx(40)); err == nil {
		t.Errorf("40MB 正文（超过 32MB 上限）未被拒绝")
	} else {
		t.Logf("40MB 正文被拒绝：%v", err)
	}
}

func TestImportSectionsFileSizeCap(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "big.txt")
	f, _ := os.Create(p)
	f.Truncate(65 << 20)
	f.Close()
	if _, _, err := importdoc.ExtractSections(p); err == nil {
		t.Errorf("65MB 输入文件未被拒绝")
	}
}