package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRootDirPrefersAMCHome(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AMC_HOME", dir)
	if got := RootDir(); got != dir {
		t.Fatalf("RootDir()=%q, want %q", got, dir)
	}
}

func TestDBPathUsesMemoryDB(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "custom.db")
	t.Setenv("MEMORY_DB", target)
	if got := DBPath(); got != target {
		t.Fatalf("DBPath()=%q, want %q", got, target)
	}
}

func TestBackupEnvPathUnderAppData(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("APPDATA", dir)
	got := BackupEnvPath()
	want := filepath.Join(dir, "AI-Memory-Companion", EnvFileName)
	if got != want {
		t.Fatalf("BackupEnvPath()=%q, want %q", got, want)
	}
	if err := os.MkdirAll(filepath.Dir(got), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(got, []byte("A=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}
