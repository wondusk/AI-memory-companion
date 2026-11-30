package logging

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestTailReturnsLastLines(t *testing.T) {
	Init(filepath.Join(t.TempDir(), "app.log"))
	defer Close()

	Info("first line")
	Info("second %d", 2)

	lines := Tail(1)
	if len(lines) != 1 {
		t.Fatalf("Tail(1) = %d lines", len(lines))
	}
	if !strings.Contains(lines[0], "second 2") || !strings.Contains(lines[0], "[INFO]") {
		t.Fatalf("Tail(1) = %q", lines[0])
	}

	all := Tail(10)
	if len(all) != 2 {
		t.Fatalf("Tail(10) = %d lines, want 2", len(all))
	}
	if empty := Tail(5); len(empty) != 2 {
		t.Fatalf("unexpected: %v", empty)
	}
}
