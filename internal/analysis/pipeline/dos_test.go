package pipeline

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// Files that pass the inventory filters (short lines, shallow raw nesting)
// but leave every call unclosed for the detectors: each match used to scan
// to the end of the file (quadratic, 5-14 s per 500 KB file before
// brackets.Close). The whole repo must now be analyzed quickly.
func TestDetectorsLinearOnUnclosedCalls(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("timing test: slow, and meaningless under -race")
	}
	fill := func(head, line string) string {
		var sb strings.Builder
		sb.WriteString(head)
		for sb.Len() < 480_000 {
			sb.WriteString(line)
		}
		return sb.String()
	}
	var funcs strings.Builder
	funcs.WriteString("package p\n")
	for i := 0; funcs.Len() < 480_000; i++ {
		fmt.Fprintf(&funcs, "func f%d() {}\n", i)
	}
	files := map[string]string{
		"go_const.go":  fill("package p\n", "const (')'\n"),
		"go_gofunc.go": fill("package p\nfunc F() {\n", "go func() {'}'\n"),
		"exec.go":      fill("package p\nfunc F() {\n", "exec.Command(\"sh\" + x, ')'\n"),
		"fetch.ts":     fill("", "fetch(`/api/${x}` + y, ')'\n"),
		"schema.sql":   fill("", "CREATE TABLE t (')'\n"),
		"query.go":     fill("package p\n", "db.Query(')'\n"),
		"model.py":     fill("class M(db.Model):\n", "    x = db.Column(')'\n"),
		"entity.ts":    fill("", "@Entity(')'\n"),
		"funcs.go":     funcs.String(),
		"Entity.cs":    fill("", "modelBuilder.Entity<X>(e => {')'}\n"),
		"Query.java":   fill("class A {\n", "@Query(\"SELECT a FROM T a\" + ')'\n"),
		"couch.go":     fill("package p\n", "func c() *gocb.Collection { return b.Scope(')'}\n"),
	}
	dir := t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now()
	ws, err := Run(context.Background(), []RepoInput{{Ref: model.RepoRef{ID: 1, Name: "x"}, Dir: dir}}, Options{Now: time.Now(), Budget: time.Minute}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(ws.Sources["x"]); n != len(files) {
		t.Fatalf("the files must reach the detectors (got %d of %d): %v", n, len(files), ws.Degraded)
	}
	if d := time.Since(start); d > 30*time.Second {
		t.Fatalf("analysis took %s: quadratic scanner?", d)
	} else {
		t.Logf("analyzed in %s", d.Round(time.Millisecond))
	}
}
