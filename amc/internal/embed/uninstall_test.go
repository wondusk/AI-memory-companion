package embed

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUninstallRemovesRuntimeAndModel(t *testing.T) {
	t.Setenv("AMC_HOME", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())

	if err := os.MkdirAll(RuntimeDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(RuntimeDir(), "llama-server.exe"), []byte("exe"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(ModelPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ModelPath(), []byte("GGUF"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := AssetsSize(); got == 0 {
		t.Fatal("expected non-zero asset size before uninstall")
	}

	if err := Uninstall(); err != nil {
		t.Fatalf("uninstall: %v", err)
	}
	for _, path := range []string{RuntimeDir(), ModelPath()} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("expected %s removed, got err=%v", path, err)
		}
	}
	if got := AssetsSize(); got != 0 {
		t.Fatalf("expected zero size after uninstall, got %d", got)
	}
}

func TestUninstallIsIdempotent(t *testing.T) {
	t.Setenv("AMC_HOME", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())
	if err := Uninstall(); err != nil {
		t.Fatalf("second uninstall should be a no-op: %v", err)
	}
}