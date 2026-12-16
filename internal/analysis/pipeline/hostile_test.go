package pipeline

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/testutil/hostile"
)

// The whole pipeline over a hostile checkout: it must finish within budget
// (no FIFO blocking, no 200 MB read, no alias-bomb expansion, no quadratic
// scan), read nothing outside the checkout, keep only storable paths and
// content, and run nothing from the repo.
func TestPipelineHostileRepo(t *testing.T) {
	r := hostile.Build(t)
	done := make(chan struct{})
	var ws *WorkspaceResult
	var err error
	start := time.Now()
	go func() {
		defer close(done)
		ws, err = Run(context.Background(), []RepoInput{{Ref: model.RepoRef{ID: 1, Name: "evil", FullName: "x/evil"}, Dir: r.Dir}},
			Options{Now: time.Now(), MaxCommits: 10, Budget: time.Minute}, nil)
	}()
	select {
	case <-done:
	case <-time.After(90 * time.Second):
		t.Fatal("pipeline did not finish within budget (blocked on a FIFO or a pathological file?)")
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("hostile repo analyzed in %s; degraded: %v", time.Since(start).Round(time.Millisecond), ws.Degraded)
	if _, err := os.Stat(r.Marker); err == nil {
		t.Fatal("a hook or program of the repo was executed")
	}
	src := ws.Sources["evil"]
	if _, ok := src["main.go"]; !ok {
		t.Fatal("legit file missing: the analysis gave up too much")
	}
	for p, b := range src {
		if strings.HasPrefix(p, "/") || strings.Contains("/"+p+"/", "/../") || !utf8.ValidString(p) || strings.ContainsAny(p, "\x00\n") {
			t.Errorf("unsafe stored path %q", p)
		}
		if !utf8.Valid(b) || strings.ContainsRune(string(b), 0) {
			t.Errorf("unstorable content in %s", p)
		}
		for _, bad := range []string{"passwd.go", "secret.go", "huge.go", "fifo.go", "nul.go", "web/app.js", "application.yml", "docker-compose.yml"} {
			if p == bad {
				t.Errorf("%s must not be read", p)
			}
		}
		if strings.HasPrefix(p, "up/") || strings.HasPrefix(p, "linkdir/") || strings.HasPrefix(p, "src/rel/") {
			t.Errorf("followed a symlinked dir: %s", p)
		}
	}
	if _, ok := src["latin1.go"]; !ok {
		t.Error("invalid UTF-8 source should be kept (sanitized), not dropped")
	}
	out, _ := json.Marshal(ws)
	all := string(out)
	for _, leak := range []string{hostile.Secret, "root:", "/etc/passwd:"} {
		if strings.Contains(all, leak) {
			t.Fatalf("result contains %q read from outside the repo", leak)
		}
	}
	for p, b := range src {
		if strings.Contains(string(b), hostile.Secret) {
			t.Fatalf("source %s has the outside secret", p)
		}
	}
	// Skipping a minified bundle is an expected exclusion (inventory.Notes),
	// not a degradation: it must not show "Análisis parcial".
	if len(ws.Degraded["inventory"]) != 0 {
		t.Errorf("minified files must not mark inventory as partial: %v", ws.Degraded["inventory"])
	}
}

// Parsing runs out of budget gracefully: remaining files are skipped and
// reported, the analysis still returns.
func TestExtractAllBudget(t *testing.T) {
	src := map[string][]byte{}
	for i := 0; i < 50; i++ {
		src[filepath.Join("p", string(rune('a'+i%26))+strings.Repeat("x", i)+".go")] = []byte("package p\nfunc F() {}\n")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, notes := extractAll(ctx, src)
	if len(notes) == 0 {
		t.Fatal("an exhausted budget must be reported")
	}
}

// A panic in a stage becomes a note, not a crash.
func TestGuardRecovers(t *testing.T) {
	var notes []string
	guard(&notes, "x", func() { panic("boom") })
	if len(notes) != 1 || !strings.Contains(notes[0], "boom") {
		t.Fatal(notes)
	}
}
