package monorepo

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// Manifest paths are attacker-controlled (go.work "use ./link", workspaces
// globs…). A symlinked parent dir used to pass the Lstat check on the last
// component and read outside the checkout; a FIFO used to block.
func TestReadInsideRefusesEscapes(t *testing.T) {
	base := t.TempDir()
	dir, outside := filepath.Join(base, "repo"), filepath.Join(base, "outside")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.MkdirAll(outside, 0o755)
	_ = os.WriteFile(filepath.Join(outside, "package.json"), []byte(`{"name":"secret"}`), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "ok.json"), []byte(`{}`), 0o644)
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "fifo.json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if b := readInside(dir, "link/package.json"); b != nil {
		t.Fatalf("read through a symlinked dir: %s", b)
	}
	done := make(chan []byte, 1)
	go func() { done <- readInside(dir, "fifo.json") }()
	select {
	case b := <-done:
		if b != nil {
			t.Fatal("FIFO read")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("blocked on a FIFO")
	}
	if b := readInside(dir, "ok.json"); string(b) != "{}" {
		t.Fatalf("regular file: %q", b)
	}
}
