package ocr

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInstalledEnginesAndUninstall(t *testing.T) {
	t.Setenv("AMC_HOME", t.TempDir())

	rapidDir := filepath.Join(EnginesDir(), "rapid")
	paddleDir := filepath.Join(EnginesDir(), "paddle")
	for _, dir := range []string{rapidDir, paddleDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(rapidDir, "RapidOCR-json.exe"), []byte("exe"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(paddleDir, "model.dat"), []byte("model"), 0o644); err != nil {
		t.Fatal(err)
	}

	engines := EngineAssets()
	if len(engines) != 2 {
		t.Fatalf("expected 2 engines, got %d", len(engines))
	}
	if e := engines[0]; e.Engine != "rapid" || !e.Installed || !e.Ready || e.Bytes == 0 {
		t.Fatalf("unexpected rapid status: %+v", e)
	}
	if e := engines[1]; e.Engine != "paddle" || !e.Installed || e.Ready {
		t.Fatalf("unexpected paddle status: %+v", e)
	}

	if err := UninstallEngine("rapid"); err != nil {
		t.Fatalf("uninstall rapid: %v", err)
	}
	if _, err := os.Stat(rapidDir); !os.IsNotExist(err) {
		t.Fatalf("rapid dir should be removed, err=%v", err)
	}
	if _, err := os.Stat(paddleDir); err != nil {
		t.Fatalf("paddle dir should remain: %v", err)
	}
}

func TestUninstallEngineRejectsUnknownName(t *testing.T) {
	t.Setenv("AMC_HOME", t.TempDir())
	if err := UninstallEngine("../../etc"); err == nil {
		t.Fatal("expected error for unknown engine name")
	}
}
