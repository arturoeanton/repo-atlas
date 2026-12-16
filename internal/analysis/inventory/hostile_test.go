package inventory

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/arturoeanton/repo-atlas/internal/testutil/hostile"
)

// Run over a hostile checkout: a FIFO must not block it (os.ReadFile on a
// FIFO waits forever), symlinks are not followed, the 200 MB sparse file is
// skipped by size, NUL files are binary, invalid UTF-8 is sanitized, bad
// names and 100-deep dirs are skipped, minified/pathological code is not
// parsed and the reason is reported.
func TestRunHostile(t *testing.T) {
	r := hostile.Build(t)
	type out struct {
		res Result
		err error
	}
	ch := make(chan out, 1)
	go func() {
		res, err := Run(r.Dir)
		ch <- out{res, err}
	}()
	var o out
	select {
	case o = <-ch:
	case <-time.After(30 * time.Second):
		t.Fatal("inventory blocked (FIFO?)")
	}
	if o.err != nil {
		t.Fatal(o.err)
	}
	for p, b := range o.res.Sources {
		if !utf8.ValidString(p) || strings.ContainsAny(p, "\x00\n") || strings.HasPrefix(p, "/") || strings.Contains(p, "..") {
			t.Errorf("unsafe path %q", p)
		}
		if !utf8.Valid(b) || strings.ContainsRune(string(b), 0) {
			t.Errorf("unsafe content in %s", p)
		}
		if strings.Contains(string(b), hostile.Secret) || strings.Contains(string(b), "root:") {
			t.Errorf("%s has content from outside the repo", p)
		}
		if strings.Count(p, "/") > MaxDepth {
			t.Errorf("too deep: %s", p)
		}
	}
	for _, bad := range []string{"passwd.go", "secret.go", "fifo.go", "huge.go", "nul.go", "web/app.js", "nest/lines.js", "application.yml", "docker-compose.yml"} {
		if _, ok := o.res.Sources[bad]; ok {
			t.Errorf("%s must not be read", bad)
		}
	}
	for _, f := range o.res.Files {
		if strings.HasPrefix(f.Path, "up/") || strings.HasPrefix(f.Path, "linkdir/") || strings.HasPrefix(f.Path, "src/rel/") {
			t.Errorf("followed a symlinked dir: %s", f.Path)
		}
	}
	if b, ok := o.res.Sources["latin1.go"]; !ok || !strings.Contains(string(b), "�") {
		t.Error("invalid UTF-8 must be kept, sanitized")
	}
	if _, ok := o.res.Sources["main.go"]; !ok {
		t.Error("legit file missing")
	}
	if len(o.res.Skipped)+len(o.res.Notes) == 0 {
		t.Error("skipped files must be reported")
	}
}

// ReadFile goes through os.Root: a path through a symlinked directory that
// points outside the root is refused.
func TestReadFileStaysInside(t *testing.T) {
	base := t.TempDir()
	root, outside := filepath.Join(base, "r"), filepath.Join(base, "o")
	_ = os.MkdirAll(root, 0o755)
	_ = os.MkdirAll(outside, 0o755)
	_ = os.WriteFile(filepath.Join(outside, "s.go"), []byte(hostile.Secret), 0o644)
	if err := os.Symlink(outside, filepath.Join(root, "l")); err != nil {
		t.Fatal(err)
	}
	rt, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close() //nolint:errcheck // test
	if b, ok := ReadFile(rt, "l/s.go"); ok {
		t.Fatalf("read outside the root: %q", b)
	}
	if _, ok := ReadFile(rt, "../o/s.go"); ok {
		t.Fatal("read ../")
	}
}

func TestSafeNameAndGenerated(t *testing.T) {
	for _, n := range []string{"a\x00b", "a\nb", "bad\xff", "", strings.Repeat("a", 300), "\x1b[31m"} {
		if SafeName(n) {
			t.Errorf("%q should be unsafe", n)
		}
	}
	if !SafeName("señal.go") {
		t.Error("UTF-8 names are fine")
	}
	for _, n := range []string{"app.min.js", "x.bundle.js", "a.js.map", "s.min.css"} {
		if !Generated(n) {
			t.Errorf("%s is generated", n)
		}
	}
	if Generated("main.js") {
		t.Error("main.js is not generated")
	}
}
