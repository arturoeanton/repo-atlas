package jobs

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Postgres rejects \u0000 in jsonb: a NUL in a commit subject or a string
// literal used to fail the whole save of the analysis.
func TestJSONBSafe(t *testing.T) {
	b, _ := json.Marshal(map[string]string{"subject": "bad\x00subj", "lit": `C:\u0000path`})
	got := string(JSONBSafe(b))
	if strings.Contains(strings.ReplaceAll(got, `\\u0000`, ""), `\u0000`) {
		t.Fatalf("NUL escape left: %s", got)
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(got), &m); err != nil {
		t.Fatalf("invalid JSON after sanitizing: %v (%s)", err, got)
	}
	if m["subject"] != "badsubj" || m["lit"] != `C:\u0000path` {
		t.Fatalf("got %q", m)
	}
}

func TestStorablePath(t *testing.T) {
	for _, p := range []string{"main.go", "src/a/b.ts", "señal.go"} {
		if !StorablePath(p) {
			t.Errorf("%q should be storable", p)
		}
	}
	for _, p := range []string{"", "/etc/passwd", "../x", "a/../../x", "a/..", "a\x00b", "a\nb", "bad\xff", "\x1b[2J"} {
		if StorablePath(p) {
			t.Errorf("%q must not be stored", p)
		}
	}
}

// Job dirs live under a dedicated 0700 root, are 0700 themselves, and stale
// ones (a crashed worker never ran its deferred RemoveAll) are swept at
// startup without touching recent ones or foreign files.
func TestJobDirsAndStaleCleanup(t *testing.T) {
	base := t.TempDir()
	dir, err := JobDir(base)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(base, tmpRootName), dir} {
		fi, err := os.Stat(p)
		if err != nil || fi.Mode().Perm() != 0o700 {
			t.Fatalf("%s: mode %v, %v", p, fi.Mode(), err)
		}
	}
	old, _ := JobDir(base)
	_ = os.WriteFile(filepath.Join(old, "x"), []byte("x"), 0o600)
	past := time.Now().Add(-5 * time.Hour)
	_ = os.Chtimes(old, past, past)
	foreign := filepath.Join(base, tmpRootName, "keep-me")
	_ = os.WriteFile(foreign, nil, 0o600)
	_ = os.Chtimes(foreign, past, past)
	if n := CleanStaleJobDirs(base, 3*time.Hour); n != 1 {
		t.Fatalf("removed %d, want 1", n)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("stale dir kept")
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatal("recent dir removed")
	}
	if _, err := os.Stat(foreign); err != nil {
		t.Fatal("foreign file removed")
	}
}

// A symlink planted where the root should be (shared /tmp) is refused.
func TestJobDirRefusesSymlinkRoot(t *testing.T) {
	base := t.TempDir()
	if err := os.Symlink(t.TempDir(), filepath.Join(base, tmpRootName)); err != nil {
		t.Fatal(err)
	}
	if _, err := JobDir(base); err == nil {
		t.Fatal("symlinked root accepted")
	}
}
