package jobs

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/analysis/gitlog"
	"github.com/arturoeanton/repo-atlas/internal/analysis/people"
	"github.com/arturoeanton/repo-atlas/internal/gitexec"
)

// The scripted demo history ends exactly in the files of testdata, is
// deterministic for a given week and has several fictional authors.
func TestDemoHistory(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	src, _ := filepath.Abs("../../testdata/repos/billing-service")
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	a, err := DemoHistory(context.Background(), src, filepath.Join(t.TempDir(), "a"), now)
	if err != nil {
		t.Fatal(err)
	}
	b, err := DemoHistory(context.Background(), src, filepath.Join(t.TempDir(), "b"), now.Add(48*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	ha, hb := gitlog.HeadSHA(context.Background(), a), gitlog.HeadSHA(context.Background(), b)
	if ha == "" || ha != hb {
		t.Fatalf("not deterministic within a week: %s vs %s", ha, hb)
	}
	// HEAD has exactly the demo files.
	out, err := gitexec.Output(gitexec.Command(context.Background(), "", "-C", a, "status", "--porcelain"), 1<<20)
	if err != nil || len(out) != 0 {
		t.Fatalf("worktree differs from HEAD: %v %s", err, out)
	}
	_ = filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(src, p)
		got, _ := gitexec.Output(gitexec.Command(context.Background(), "", "-C", a, "show", "HEAD:"+filepath.ToSlash(rel)), 8<<20)
		want, _ := os.ReadFile(p)
		if string(got) != string(want) {
			t.Errorf("%s differs at HEAD", rel)
		}
		return nil
	})
	st := gitlog.Read(context.Background(), a, now, 500)
	if !st.Available || st.Commits < 5 {
		t.Fatalf("history: %+v", st)
	}
	r := people.Analyze(context.Background(), people.Input{Repo: "billing-service", Dir: a, Sources: map[string][]byte{}}, people.Options{Now: now})
	if !r.Available || len(r.Contributors) < 2 {
		t.Fatalf("people: %+v", r.Contributors)
	}
	for _, c := range r.Contributors {
		if c.AvatarURL != "" {
			t.Fatalf("a fictional author got an avatar: %+v", c)
		}
	}
}
