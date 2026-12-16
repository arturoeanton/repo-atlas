package pipeline

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/analysis/inspect"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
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
			fmt.Println("O", o.Kind, o.Method, o.DB, o.Host, o.Route, o.Evidence.Path, o.Evidence.Line)
		}
	}
	fmt.Println("flows", len(ws.Flows))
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
	for _, f := range ws.Flows {
		fmt.Println("F", f.Method, f.Route, f.Handler, f.Confidence)
		layer := map[string]string{}
		for _, p := range f.Participants {
			layer[p.ID] = p.Layer
		}
		for _, s := range f.Steps {
			fmt.Printf("   %s [%s] -> %s [%s] : %s (%s)\n", s.From, layer[s.From], s.To, layer[s.To], s.Label, s.Confidence)
		}
	}
}
