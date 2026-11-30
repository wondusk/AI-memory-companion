package assets

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSafeJoinBlocksTraversal(t *testing.T) {
	dest := t.TempDir()
	cases := []struct {
		name string
		ok   bool
	}{
		{"am/final.mdl", true},
		{"conf\\mfcc.conf", true},
		{"../evil.dll", false},
		{"..\\evil.dll", false},
		{filepath.Join("..", "..", "evil.dll"), false},
	}
	for _, c := range cases {
		if _, ok := safeJoin(dest, c.name); ok != c.ok {
			t.Fatalf("safeJoin(%q) ok=%v, want %v", c.name, ok, c.ok)
		}
	}
}

func TestModelAvailableRejectsIncompleteModel(t *testing.T) {
	root := t.TempDir()
	t.Setenv("AMC_HOME", root)

	dir := VoskModelDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if ModelAvailable() {
		t.Fatal("空目录不能被当成可用模型")
	}

	// 只写一半关键文件：仍不可用
	for _, name := range modelRequiredFiles[:2] {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if ModelAvailable() {
		t.Fatal("关键文件不全时不能当成可用模型")
	}

	// 补齐关键文件：兼容旧版本模型，并自动补写 marker
	for _, name := range modelRequiredFiles {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if !ModelAvailable() {
		t.Fatal("关键文件齐全的旧模型应可用")
	}
	if !fileExists(filepath.Join(dir, modelMarker)) {
		t.Fatal("旧模型应被补写 marker")
	}
}

func TestSwapDirKeepsOldModelWhenReplaceFails(t *testing.T) {
	root := t.TempDir()
	dst := filepath.Join(root, "vosk-model-small-cn-0.22")
	if err := os.MkdirAll(filepath.Join(dst, "am"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dst, "am", "final.mdl"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := swapDir(filepath.Join(root, "does-not-exist"), dst, dst+".old"); err == nil {
		t.Fatal("src 不存在时应返回错误")
	}
	if _, err := os.Stat(filepath.Join(dst, "am", "final.mdl")); err != nil {
		t.Fatal("替换失败后旧模型必须还在：", err)
	}

	// 正常替换：新目录生效，旧内容不再存在
	src := filepath.Join(root, "new-model")
	if err := os.MkdirAll(filepath.Join(src, "am"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "am", "final.mdl"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := swapDir(src, dst, dst+".old"); err != nil {
		t.Fatalf("正常替换失败：%v", err)
	}
	if dirExists(dst + ".old") {
		t.Fatal("替换成功后备份目录应被清理")
	}
}
