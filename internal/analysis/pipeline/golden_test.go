package pipeline

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/analysis/inspect"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/summary"
)

var update = flag.Bool("update", false, "rewrite golden files")

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, _ := os.Getwd()
	return filepath.Join(wd, "..", "..", "..")
}

func runTestdata(t *testing.T) *WorkspaceResult {
	t.Helper()
	root := repoRoot(t)
	dirs, err := filepath.Glob(filepath.Join(root, "testdata", "repos", "*"))
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no testdata repos: %v", err)
	}
	sort.Strings(dirs)
	var ins []RepoInput
	for i, d := range dirs {
		name := filepath.Base(d)
		ins = append(ins, RepoInput{Ref: model.RepoRef{ID: int64(i + 1), Name: name, FullName: "acme/" + name}, Dir: d})
	}
	ws, err := Run(context.Background(), ins, Options{Now: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return ws
}

func golden(t *testing.T, name string, v any) {
	t.Helper()
	got, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(repoRoot(t), "testdata", "golden", name+".json")
	if *update {
		if err := os.WriteFile(path, append(got, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("missing golden %s (run go test ./internal/analysis/pipeline -update): %v", name, err)
	}
	if string(want) != string(got)+"\n" {
		t.Errorf("%s differs from golden. Got:\n%s", name, got)
	}
}

func loc(e model.Evidence) string { return fmt.Sprintf("%s/%s:%d", e.Repo, e.Path, e.Line) }

func TestGolden(t *testing.T) {
	ws := runTestdata(t)

	t.Run("entries", func(t *testing.T) {
		var out []string
		for _, r := range ws.Repos {
			for _, e := range r.Entries {
				out = append(out, strings.Join(strings.Fields(fmt.Sprintf("%s %s %s %s %s %s %s %s -> %s @ %s", e.Repo, e.Kind, e.Method, e.Route, e.Service, e.RPC, e.Topic, e.Schedule, e.Handler, loc(e.Evidence))), " "))
			}
		}
		golden(t, "entries", out)
	})
	t.Run("outbounds", func(t *testing.T) {
		var out []string
		for _, r := range ws.Repos {
			for _, o := range r.Outbounds {
				tables := ""
				if len(o.Tables) > 0 {
					tables = o.Access + ":" + strings.Join(o.Tables, ",")
				}
				out = append(out, strings.Join(strings.Fields(fmt.Sprintf("%s %s %s %s%s %s %s %s %s %s @ %s", o.Repo, o.Kind, o.Method, o.Host, o.Route, o.Service, o.RPC, o.Topic, o.DB, tables, loc(o.Evidence))), " "))
			}
		}
		golden(t, "outbounds", out)
	})
	t.Run("edges", func(t *testing.T) {
		var out []string
		for _, e := range ws.Topology.Edges {
			out = append(out, fmt.Sprintf("%s -> %s %s %s %q %s %v %v", e.From, e.To, e.Kind, e.Protocol, e.Label, e.Confidence, e.Routes, e.Topics))
		}
		golden(t, "edges", out)
	})
	t.Run("flows", func(t *testing.T) {
		var out []string
		for _, f := range ws.Flows {
			out = append(out, fmt.Sprintf("FLOW %s %q critical=%v", f.ID, f.Trigger, f.Critical))
			for _, s := range f.Steps {
				out = append(out, fmt.Sprintf("  %d %s %s -> %s %q @ %s", s.N, s.Kind, s.From, s.To, s.Label, loc(s.Evidence)))
			}
		}
		golden(t, "flows", out)
	})
	t.Run("state_machines", func(t *testing.T) {
		var out []string
		for _, r := range ws.Repos {
			for _, sm := range r.StateMachines {
				out = append(out, "SM "+sm.ID)
				for _, s := range sm.States {
					out = append(out, fmt.Sprintf("  state %s initial=%v final=%v tested=%v", s.Name, s.Initial, s.Final, s.Tested))
				}
				for _, tr := range sm.Transitions {
					out = append(out, fmt.Sprintf("  %s -> %s by %s dominant=%v @ %s", tr.From, tr.To, tr.Trigger, tr.Dominant, loc(tr.Evidence)))
				}
				for _, a := range sm.Alerts {
					out = append(out, fmt.Sprintf("  alert %s %s", a.Severity, a.Title))
				}
			}
		}
		golden(t, "state_machines", out)
	})
	t.Run("metrics", func(t *testing.T) {
		var out []string
		for _, r := range ws.Code.Repos {
			f := func(p *float64) string {
				if p == nil {
					return "—"
				}
				return fmt.Sprint(*p)
			}
			out = append(out, fmt.Sprintf("%s lang=%s loc=%d cc=%s dup=%s cov=%s fan=%d/%d health=%d", r.Repo, r.Lang, r.LOC, f(r.AvgComplexity), f(r.DuplicationPct), f(r.Coverage), r.FanIn, r.FanOut, r.Health))
		}
		golden(t, "metrics", out)
	})
	t.Run("monorepo", func(t *testing.T) {
		var out []string
		for _, r := range ws.Repos {
			if r.Monorepo == nil {
				continue
			}
			out = append(out, fmt.Sprintf("tools %v", r.Monorepo.Tools))
			for _, p := range r.Monorepo.Packages {
				out = append(out, fmt.Sprintf("pkg %s %s %s %q", p.ID, p.Name, p.Layer, p.Framework))
			}
			for _, e := range r.Monorepo.Edges {
				out = append(out, fmt.Sprintf("edge %s -> %s declared=%v imported=%v violation=%v", e.From, e.To, e.Declared, e.Imported, e.Violation))
			}
			out = append(out, fmt.Sprintf("orphans %v cycles %v", r.Monorepo.Orphans, r.Monorepo.Cycles))
		}
		golden(t, "monorepo", out)
	})
	t.Run("datamodel", func(t *testing.T) {
		dm := ws.DataModel
		var out []string
		for _, d := range dm.Databases {
			out = append(out, fmt.Sprintf("DB %s %s repos=%v tables=%d", d.ID, d.Label, d.Repos, d.Tables))
		}
		for _, tb := range dm.Tables {
			out = append(out, fmt.Sprintf("TABLE %s entity=%q sources=%v defined=%v readers=%v writers=%v @ %s", tb.ID, tb.Entity, tb.Sources, tb.DefinedIn, tb.Readers, tb.Writers, loc(tb.Evidence[0])))
			for _, c := range tb.Columns {
				fk := ""
				if c.FK != nil {
					fk = " fk=" + c.FK.Table + "." + c.FK.Column
				}
				out = append(out, fmt.Sprintf("  %s %q pk=%v null=%v unique=%v%s sensitive=%q", c.Name, c.Type, c.PK, c.Nullable, c.Unique, fk, c.Sensitive))
			}
		}
		for _, r := range dm.Relations {
			out = append(out, fmt.Sprintf("REL %s %s %s %s @ %s", r.ID, r.Kind, r.Cardinality, r.Confidence, loc(r.Evidence)))
		}
		for _, q := range dm.Queries {
			out = append(out, fmt.Sprintf("QUERY %s %s %s %s %v %q fn=%s @ %s", q.Repo, q.Access, q.Op, q.ORM, q.TableIDs, q.SQL, q.Function, loc(q.Evidence)))
		}
		for _, x := range dm.Sensitive {
			out = append(out, fmt.Sprintf("SENS %s %s %s.%s %s @ %s", x.Severity, x.Rule, x.TableID, x.Column, x.Title, loc(x.Evidence)))
		}
		golden(t, "datamodel", out)
	})
	inspection := func(name string, in inspect.Inspection) {
		t.Run(name, func(t *testing.T) {
			sc := "null"
			if in.Summary.Score != nil {
				sc = fmt.Sprint(*in.Summary.Score)
			}
			out := []string{fmt.Sprintf("SUMMARY total=%d alto=%d medio=%d bajo=%d score=%s", in.Summary.Total, in.Summary.Alto, in.Summary.Medio, in.Summary.Bajo, sc)}
			for _, c := range in.Summary.ByCategory {
				out = append(out, fmt.Sprintf("CAT %s %d", c.ID, c.Count))
			}
			for _, f := range in.Findings {
				entry := ""
				if f.Entry != "" {
					entry = " entry=" + f.Entry
				}
				out = append(out, fmt.Sprintf("%s %s %s/%s %s fn=%s%s @ %s | %s", f.Severity, f.Confidence, f.Category, f.Rule, f.Title, f.Function, entry, loc(f.Evidence), f.Evidence.Snippet))
			}
			for _, p := range in.AttackSurface.PublicEntries {
				out = append(out, fmt.Sprintf("ENTRY %s %s auth=%s @ %s", p.Repo, p.Trigger, p.Auth, loc(p.Evidence)))
			}
			for _, p := range in.AttackSurface.Unauthenticated {
				out = append(out, fmt.Sprintf("UNAUTH %s %s @ %s", p.Repo, p.Trigger, loc(p.Evidence)))
			}
			for _, p := range in.AttackSurface.Secrets {
				out = append(out, fmt.Sprintf("SECRET %s %s @ %s", p.Repo, p.Kind, loc(p.Evidence)))
			}
			golden(t, name, out)
		})
	}
	inspection("security", ws.Security)
	inspection("quality", ws.Quality)
	t.Run("findings", func(t *testing.T) {
		var out []string
		for _, r := range ws.Repos {
			for _, f := range r.Findings {
				out = append(out, fmt.Sprintf("%s %s %s @ %s", f.Severity, f.Rule, f.Title, loc(f.Evidence)))
			}
		}
		golden(t, "findings", out)
	})
	t.Run("summary", func(t *testing.T) {
		// The «Resumen» cards as text: kind, stack, deterministic summary.
		var out []string
		for _, c := range ws.Summaries {
			out = append(out, fmt.Sprintf("%s [%s] %s", c.Repo, c.Kind, c.Text.Tech))
			out = append(out, "  "+c.Text.Headline.Text)
			for _, x := range append(append(c.Text.WhatItDoes, c.Text.HowItWorks...), c.Text.Capabilities...) {
				out = append(out, "  - "+x.Text)
			}
			for _, d := range c.DependsOn {
				out = append(out, fmt.Sprintf("  dep %s %s @ %s", d.Kind, d.Name, loc(d.Evidence)))
			}
			for _, r := range c.StartReading {
				out = append(out, fmt.Sprintf("  read %s:%d %s", r.Path, r.Line, r.Why))
			}
		}
		golden(t, "summary", out)
	})
}

// Every sentence of the deterministic summary cites code that exists.
func TestSummaryCitationsExist(t *testing.T) {
	ws := runTestdata(t)
	if len(ws.Summaries) != len(ws.Repos) {
		t.Fatalf("%d cards for %d repos", len(ws.Summaries), len(ws.Repos))
	}
	for _, c := range ws.Summaries {
		all := append(append(append([]summary.Sentence{c.Text.Headline}, c.Text.WhatItDoes...), c.Text.HowItWorks...), c.Text.Capabilities...)
		for _, s := range all {
			if !s.Verified || len(s.Citations) == 0 {
				t.Errorf("%s: sentence without citation: %q", c.Repo, s.Text)
			}
			for _, x := range s.Citations {
				src, ok := ws.Sources[x.Repo][x.Path]
				if !ok || x.LineStart > strings.Count(string(src), "\n")+1 {
					t.Errorf("%s: citation %s/%s:%d does not exist", c.Repo, x.Repo, x.Path, x.LineStart)
				}
			}
		}
	}
}

// Inspections never return secret values and always carry evidence.
func TestInspectionsHaveEvidenceAndNoSecrets(t *testing.T) {
	ws := runTestdata(t)
	for _, in := range []inspect.Inspection{ws.Security, ws.Quality} {
		if len(in.Findings) < 3 {
			t.Errorf("%s: only %d findings", in.Kind, len(in.Findings))
		}
		for _, f := range in.Findings {
			if f.Evidence.Path == "" || f.Evidence.Line == 0 || f.Evidence.Repo == "" {
				t.Errorf("%s without evidence", f.ID)
			}
		}
		b, _ := json.Marshal(in)
		if strings.Contains(string(b), "AKIA2DEMOFAKE7Q4X9ZB") {
			t.Errorf("%s returns a secret value", in.Kind)
		}
	}
}

// The analysis must never invent edges: every edge needs evidence.
func TestEveryEdgeHasEvidence(t *testing.T) {
	ws := runTestdata(t)
	for _, e := range ws.Topology.Edges {
		if len(e.Evidence) == 0 {
			t.Errorf("edge %s has no evidence", e.ID)
		}
	}
	for _, f := range ws.Flows {
		for _, s := range f.Steps {
			if s.Evidence.Path == "" {
				t.Errorf("flow %s step %d has no evidence", f.ID, s.N)
			}
		}
	}
}

func TestCriticalFlowCrossesFourRepos(t *testing.T) {
	ws := runTestdata(t)
	for _, f := range ws.Flows {
		if f.Critical {
			if f.Trigger != "POST /v1/invoices" || len(f.Repos) != 4 {
				t.Fatalf("critical flow = %s with repos %v", f.Trigger, f.Repos)
			}
			return
		}
	}
	t.Fatal("no critical flow")
}
