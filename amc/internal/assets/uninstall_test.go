package assets

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRemoveVoskAssets(t *testing.T) {
	t.Setenv("AMC_HOME", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())

	if err := os.MkdirAll(filepath.Join(VoskModelDir(), "am"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(VoskModelDir(), "am", "final.mdl"), []byte("mdl"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(VoskRuntimeCacheDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(VoskRuntimeCacheDir(), VoskDLLName), []byte("dll"), 0o644); err != nil {
		t.Fatal(err)
	}
	if VoskModelSize() == 0 || VoskRuntimeCacheSize() == 0 {
		t.Fatal("expected non-zero sizes before removal")
	}

	if err := RemoveVoskModel(); err != nil {
		t.Fatalf("remove model: %v", err)
	}
	if err := RemoveVoskRuntimeCache(); err != nil {
		t.Fatalf("remove runtime cache: %v", err)
	}
	for _, dir := range []string{VoskModelDir(), VoskRuntimeCacheDir()} {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("expected %s removed, err=%v", dir, err)
		}
	}
}
