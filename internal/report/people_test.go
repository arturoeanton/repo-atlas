package report

import (
	"strings"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/people"
)

func TestPeopleSection(t *testing.T) {
	if s := peopleSection(Input{}); s.Empty == "" {
		t.Fatal("no people data must say why")
	}
	in := Input{People: people.Workspace{Repos: []people.Repo{{Repo: "billing", Available: true,
		Window:       people.Window{Commits: 500, Limit: 500, Since: "2025-03-14", Shallow: true},
		Contributors: []people.Person{{ID: "p1", Name: "Ana Pérez", Login: "anap"}},
		Areas:        []people.Area{{Path: "src", Experts: []people.Expert{{ID: "p1", Share: 0.62}}, DeclaredOwners: []string{"@acme/pagos"}, Recent: []people.CommitRef{{Date: "2026-11-30", Subject: "Idempotencia"}}}},
		Notes:        []people.Note{{Repo: "billing", Path: "src/a.go", Line: 3, Kind: "todo", Text: "conciliar", Author: "p1"}},
	}}}}
	s := peopleSection(in)
	var all strings.Builder
	for _, b := range s.Blocks {
		all.WriteString(b.Text)
		if b.Table != nil {
			for _, r := range b.Table.Rows {
				for _, c := range r {
					all.WriteString(c.Text + "|")
				}
			}
		}
	}
	for _, want := range []string{"últimos 500 commits", "Ana Pérez (@anap) 62 %", "@acme/pagos", "TODO: conciliar"} {
		if !strings.Contains(all.String(), want) {
			t.Fatalf("missing %q in %s", want, all.String())
		}
	}
}
