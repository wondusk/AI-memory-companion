package privacy

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCleanStaleDumps(t *testing.T) {
	dir := t.TempDir()
	dead := filepath.Join(dir, fmt.Sprintf("amc-qqdump-%d-abc", 999999999))
	live := filepath.Join(dir, fmt.Sprintf("amc-wxdump-%d-abc", os.Getpid()))
	legacyNew := filepath.Join(dir, "amc-qqdump-123456789")
	legacyOld := filepath.Join(dir, "amc-wxdump-oldname")
	other := filepath.Join(dir, "unrelated-dir")
	for _, p := range []string{dead, live, legacyNew, legacyOld, other} {
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(legacyOld, old, old); err != nil {
		t.Fatal(err)
	}

	n := CleanStaleDumpsIn(dir, "amc-qqdump-", "amc-wxdump-")
	if n != 2 {
		t.Fatalf("removed=%d, want 2", n)
	}
	for _, p := range []string{dead, legacyOld} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("%s should be removed", p)
		}
	}
	for _, p := range []string{live, legacyNew, other} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("%s should be kept: %v", p, err)
		}
	}
}
