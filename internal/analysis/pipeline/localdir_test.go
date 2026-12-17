package pipeline

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/analysis/flows"
	"github.com/arturoeanton/repo-atlas/internal/analysis/inspect"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/c4"
)

// TestLocalDir analyzes RA_DIR (debug helper; skipped otherwise).
func TestLocalDir(t *testing.T) {
	d := os.Getenv("RA_DIR")
	if d == "" {
		t.Skip("RA_DIR not set")
	}
	name := filepath.Base(d)
	ws, err := Run(context.Background(), []RepoInput{{Ref: model.RepoRef{ID: 1, Name: name, FullName: "x/" + name}, Dir: d}}, Options{Now: time.Now()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range ws.Repos {
		fmt.Println("funcs", len(r.Facts.Functions), "calls", len(r.Facts.Calls), "imports", len(r.Facts.Imports), "entries", len(r.Entries), "outbounds", len(r.Outbounds))
		for _, e := range r.Entries {
			fmt.Println("E", e.Kind, e.Method, e.Route, e.Handler, e.Evidence.Path, e.Evidence.Line)
		}
		for _, o := range r.Outbounds {
			fmt.Println("O", o.Kind, o.Method, o.DB, o.Host, o.Route, o.Evidence.Path, o.Evidence.Line, "ref="+o.BaseRef, "svc="+o.Service+"."+o.RPC, "sys="+o.System, "topic="+o.Topic)
		}
	}
	// RA_GREP=text: the calls and classes whose text contains it (debug).
	if g := os.Getenv("RA_GREP"); g != "" {
		for _, r := range ws.Repos {
			for _, c := range r.Facts.Calls {
				if strings.Contains(c.Callee, g) {
					fmt.Printf("CALL %s name=%s new=%v %s:%d args=%v\n", c.Callee, c.Name, c.New, c.Path, c.Line, c.Args)
				}
			}
			for _, c := range r.Facts.Consts {
				if strings.Contains(c.Name, g) || strings.Contains(c.Path, g) {
					fmt.Printf("CONST %s = %q kind=%s %s:%d func=%s\n", c.Name, c.Value, c.Kind, c.Path, c.Line, c.Func)
				}
			}
			for _, c := range r.Facts.Classes {
				if strings.Contains(c.Name, g) || strings.Contains(strings.Join(c.Bases, ","), g) {
					fmt.Printf("CLASS %s bases=%v %s:%d\n", c.Name, c.Bases, c.Path, c.Line)
				}
			}
		}
	}
	fmt.Println("flows", len(ws.Flows))
	// RA_AUDIT=1: only the topology summary (outbounds grouped, edges).
	if os.Getenv("RA_AUDIT") != "" {
		for _, r := range ws.Repos {
			for _, u := range r.Units {
				fmt.Printf("AUD-UNIT %s dir=%q %s (%s) entries=%v uses=%v ui=%v\n", u.Name, u.Dir, u.Kind, u.Runs, u.Entries, u.Uses, u.UI)
			}
			grp := map[string]int{}
			for _, o := range r.Outbounds {
				grp[fmt.Sprintf("%s db=%s host=%s", o.Kind, o.DB, o.Host)]++
			}
			for k, n := range grp {
				fmt.Printf("AUD-O %s ×%d\n", k, n)
			}
			kinds := map[string]int{}
			for _, e := range r.Entries {
				kinds[e.Kind]++
			}
			fmt.Println("AUD-E", kinds, "type", r.Type.Kind)
		}
		for _, e := range ws.Topology.Edges {
			ev := ""
			if len(e.Evidence) > 0 {
				ev = fmt.Sprintf("%s:%d", e.Evidence[0].Path, e.Evidence[0].Line)
			}
			fmt.Printf("AUD-EDGE %s -> %s [%s/%s/%s] %s @ %s\n", e.From, e.To, e.Kind, e.Protocol, e.Confidence, e.Label, ev)
		}
		for _, n := range ws.Topology.Nodes {
			fmt.Printf("AUD-NODE %s %s %s\n", n.ID, n.Kind, n.Label)
		}
		with := 0
		for _, f := range ws.Flows {
			if flows.Body(f.Steps) > 1 {
				with++
			}
		}
		fmt.Println("AUD-FLOWS", len(ws.Flows), "with>1 step", with)
		// What a sequence shows leaving a repo and the topology does not draw.
		for _, u := range flows.Uncovered(ws.Topology, ws.Flows) {
			fmt.Println("AUD-INCOHERENT", u)
		}
		// The C4 containers: what talks to what once a repo is opened into
		// its deployables.
		m := c4.Build(name, ws.Repos, ws.Topology, ws.Flows)
		for _, r := range m.Rels {
			fmt.Printf("AUD-C4 %s -> %s [%s] %s\n", r.From, r.To, r.Tech, r.Label)
		}
		return
	}
	for _, r := range ws.Repos {
		fmt.Println("HEALTH", r.Repo.Name, r.Code.Health, r.Code.HealthDetail)
		for _, sm := range r.StateMachines {
			for _, a := range sm.Alerts {
				fmt.Printf("SM %s %s %s @ %s:%d %s\n", sm.Name, a.Severity, a.Rule, a.Evidence.Path, a.Evidence.Line, a.Title)
			}
		}
		for _, f := range r.Findings {
			fmt.Printf("RF %s %s @ %s:%d %s\n", f.Severity, f.Rule, f.Evidence.Path, f.Evidence.Line, f.Title)
		}
	}
	fmt.Println("DATAMODEL tables", len(ws.DataModel.Tables), "relations", len(ws.DataModel.Relations), "queries", len(ws.DataModel.Queries), "degraded", ws.Degraded)
	// RA_FINDINGS=1 also prints the Seguridad and Calidad findings (triage).
	if os.Getenv("RA_FINDINGS") != "" {
		for _, in := range []inspect.Inspection{ws.Security, ws.Quality} {
			sc := -1
			if in.Summary.Score != nil {
				sc = *in.Summary.Score
			}
			fmt.Printf("INSP %s score=%d total=%d alto=%d medio=%d bajo=%d\n", in.Kind, sc, in.Summary.Total, in.Summary.Alto, in.Summary.Medio, in.Summary.Bajo)
			for _, f := range in.Findings {
				fmt.Printf("IF %s %s %s %s @ %s:%d [%s] %s | %s\n", in.Kind, f.Severity, f.Confidence, f.Rule, f.Evidence.Path, f.Evidence.Line, f.Entry, f.Title, f.Evidence.Snippet)
			}
			for _, p := range in.AttackSurface.PublicEntries {
				fmt.Printf("IA %s auth=%s @ %s:%d\n", p.Trigger, p.Auth, p.Evidence.Path, p.Evidence.Line)
			}
		}
	}
	if os.Getenv("RA_FLOWS") == "" {
		return
	}
	// RA_FLOWS=short: for each flow that stops at its handler, the handler's
	// calls and outbounds (why nothing was followed).
	if os.Getenv("RA_FLOWS") == "short" {
		for _, f := range ws.Flows {
			if len(f.Steps) > 1 {
				continue
			}
			for _, r := range ws.Repos {
				for _, e := range r.Entries {
					if e.ID != f.EntryID {
						continue
					}
					fmt.Printf("SHORT %s %s %s handler=%q func=%q @ %s:%d\n", e.Kind, f.Method, f.Route, e.Handler, e.HandlerFunc, e.Evidence.Path, e.Evidence.Line)
					for _, c := range r.Facts.Calls {
						if e.HandlerFunc != "" && c.Func == e.HandlerFunc {
							fmt.Printf("      call %s @%d\n", c.Callee, c.Line)
						}
					}
					for _, o := range r.Outbounds {
						if e.HandlerFunc != "" && o.FromFunc == e.HandlerFunc {
							fmt.Printf("      out %s %s %s %s%s %v\n", o.Kind, o.Method, o.Host, o.Route, o.DB, o.Tables)
						}
					}
				}
			}
		}
		return
	}
	for _, f := range ws.Flows {
		fmt.Println("F", f.Method, f.Route, f.Handler, f.Confidence)
		layer := map[string]string{}
		for _, p := range f.Participants {
			layer[p.ID] = p.Layer
		}
		for _, s := range f.Steps {
			fmt.Printf("   %s [%s] -> %s [%s] : %s (%s) @ %s:%d\n", s.From, layer[s.From], s.To, layer[s.To], s.Label, s.Confidence, s.Evidence.Path, s.Evidence.Line)
		}
	}
}

// TestLocalWorkspace analyzes every subdirectory of RA_WS as one repo of a
// single workspace and prints the outbounds and the topology edges (debug
// helper; skipped otherwise):
//
//	RA_WS=/ruta/a/repos go test -count=1 -v -run TestLocalWorkspace ./internal/analysis/pipeline/
func TestLocalWorkspace(t *testing.T) {
	d := os.Getenv("RA_WS")
	if d == "" {
		t.Skip("RA_WS not set")
	}
	ents, err := os.ReadDir(d)
	if err != nil {
		t.Fatal(err)
	}
	var in []RepoInput
	for i, e := range ents {
		if e.IsDir() && e.Name()[0] != '.' {
			in = append(in, RepoInput{Ref: model.RepoRef{ID: int64(i + 1), Name: e.Name(), FullName: "x/" + e.Name()}, Dir: filepath.Join(d, e.Name())})
		}
	}
	ws, err := Run(context.Background(), in, Options{Now: time.Now()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range ws.Repos {
		fmt.Printf("== %s (%s)\n", r.Repo.Name, r.Type.Kind)
		for _, o := range r.Outbounds {
			fmt.Printf("  O %-5s %-14s db=%-10s host=%-14s route=%-18s tables=%v @ %s:%d\n", o.Kind, o.Method, o.DB, o.Host, o.Route, o.Tables, o.Evidence.Path, o.Evidence.Line)
		}
	}
	for _, r := range ws.Repos {
		for _, c := range r.Clients {
			fmt.Printf("CLIENT %s %s ns=%s pkg=%s calls=%d methods=%v target=%s\n", r.Repo.Name, c.Type, c.Namespace, c.Package, c.Calls, c.Methods, c.Target)
		}
	}
	for _, r := range ws.Repos {
		for k, v := range r.Config.Env {
			if strings.Contains(strings.ToLower(k), "gateway") || strings.Contains(strings.ToLower(k), "uri") {
				fmt.Printf("ENV %s %s=%s (%s)\n", r.Repo.Name, k, v, r.Config.EnvSource[k])
			}
		}
	}
	for stage, n := range ws.Degraded {
		fmt.Printf("DEGRADED %s %v\n", stage, n)
	}
	for _, e := range ws.Topology.Edges {
		fmt.Printf("EDGE %s -> %s [%s/%s] %s %v\n", e.From, e.To, e.Kind, e.Protocol, e.Label, e.Evidence)
	}
	if os.Getenv("RA_NOFLOWS") != "" {
		return
	}
	for _, f := range ws.Flows {
		fmt.Printf("FLOW %s %s (%s)\n", f.Method, f.Route, f.Repo)
		for _, st := range f.Steps {
			fmt.Printf("  %d %s -> %s [%s] %s\n", st.N, st.From, st.To, st.Kind, st.Label)
		}
	}
	for _, q := range ws.DataModel.Queries {
		fmt.Printf("QUERY %s %s %v @ %s:%d\n", q.Repo, q.Op, q.TableIDs, q.Evidence.Path, q.Evidence.Line)
	}
}
