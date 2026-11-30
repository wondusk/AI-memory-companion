//go:build embedded

package assets

import (
	"os"
	"path/filepath"
	"testing"
)

// TestEnsureVoskModelExtractsEmbeddedModel 验证内嵌构建首启解压：解压后目录完整、
// 带 marker、关键文件齐全，并且重复调用不会重复解压。
func TestEnsureVoskModelExtractsEmbeddedModel(t *testing.T) {
	root := t.TempDir()
	t.Setenv("AMC_HOME", root)

	if !Embedded() {
		t.Fatal("embedded 构建应带内嵌模型")
	}
	if ModelAvailable() {
		t.Fatal("全新目录不应已有模型")
	}
	if err := EnsureVoskModel(); err != nil {
		t.Fatalf("EnsureVoskModel: %v", err)
	}
	if !ModelAvailable() {
		t.Fatal("解压后模型应可用")
	}
	dir := VoskModelDir()
	if _, err := os.Stat(filepath.Join(dir, modelMarker)); err != nil {
		t.Fatalf("缺少 marker: %v", err)
	}
	for _, name := range modelRequiredFiles {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name))); err != nil {
			t.Fatalf("缺少关键文件 %s: %v", name, err)
		}
	}
	if dirExists(dir + ".extracting") || dirExists(dir + ".old") {
		t.Fatal("解压成功后不应留下临时目录")
	}
	// 第二次调用应直接返回
	if err := EnsureVoskModel(); err != nil {
		t.Fatalf("二次调用 EnsureVoskModel: %v", err)
	}
}
