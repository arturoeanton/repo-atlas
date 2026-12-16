package ai

import (
	"strings"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/people"
	"github.com/arturoeanton/repo-atlas/internal/analysis/pipeline"
)

func peopleWorkspace() *Workspace {
	res := &pipeline.WorkspaceResult{
		Repos: []model.RepoResult{{Repo: model.RepoRef{Name: "billing"}, Entries: []model.Entry{{Method: "POST", Route: "/charges", Evidence: model.Evidence{Path: "api/charge.go", Line: 2}}}}},
		Sources: map[string]map[string][]byte{"billing": {"api/charge.go": []byte("package api\nfunc Charge() {}\n")},
			"secret": {"x.go": []byte("x")}},
		People: people.Workspace{Repos: []people.Repo{
			{Repo: "billing", Available: true, Window: people.Window{Commits: 10, Limit: 500},
				Contributors: []people.Person{{ID: "p1", Name: "Ana Pérez", Login: "anap"}, {ID: "p2", Name: "Juan Gómez"}},
				Files: []people.File{{Path: "api/charge.go", Experts: []people.Expert{{ID: "p1", Share: 0.7, LastTouch: "2026-11-01"}, {ID: "p2", Share: 0.3}},
					DeclaredOwners: []string{"@acme/pagos"}, Last: &people.CommitRef{SHA: "abcdef1234567", Subject: "Idempotencia en cobros", Author: "p2", Date: "2026-11-20"}}},
				Areas:        []people.Area{{Path: "api", Experts: []people.Expert{{ID: "p1", Share: 1}}}},
				Blame:        []people.FileBlame{{Path: "api/charge.go", Ranges: [][3]int32{{1, 1, -1}, {2, 2, 0}}}},
				BlameCommits: []people.CommitRef{{SHA: "abcdef1234567", Subject: "Primera versión de cobros", Author: "p1", Date: "2026-10-01"}}},
			{Repo: "secret", Available: true, Contributors: []people.Person{{ID: "p9", Name: "Oculta"}}, Areas: []people.Area{{Path: "x"}}},
		}},
	}
	return &Workspace{Slug: "acme", Result: res, Allowed: map[string]bool{"billing": true}}
}

func TestWhoKnows(t *testing.T) {
	tl := &Tools{W: peopleWorkspace()}
	out, _ := tl.Run("who_knows", []byte(`{"target":"POST /charges"}`))
	for _, want := range []string{"[billing/api/charge.go:2]", "Ana Pérez (@anap) 70 %", "@acme/pagos", "Quién lo trajo (línea 2): Ana Pérez (@anap)", "Primera versión de cobros", "no una auditoría"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	out, _ = tl.Run("who_knows", []byte(`{"target":"billing/api/charge.go:1"}`))
	if !strings.Contains(out, "anterior al historial analizado") {
		t.Fatalf("pre-window line:\n%s", out)
	}
	// A repo the user cannot see is never resolved.
	out, _ = tl.Run("who_knows", []byte(`{"target":"x.go","repo":"secret"}`))
	if strings.Contains(out, "Oculta") {
		t.Fatalf("leaked a hidden repo:\n%s", out)
	}
	found := false
	for _, d := range ToolDefs {
		found = found || d.Name == "who_knows"
	}
	if !found {
		t.Fatal("who_knows not registered")
	}
}
