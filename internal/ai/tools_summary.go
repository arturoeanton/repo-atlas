package ai

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/analysis/summary"
)

// SummaryCards returns the «Resumen» cards of the analysis, building them
// from the stored results when the analysis predates the view.
func SummaryCards(w *Workspace) []summary.Card {
	if len(w.Result.Summaries) == len(w.Result.Repos) {
		return w.Result.Summaries
	}
	return summary.BuildAll(w.Result.Repos, w.Result.Sources, w.Result.DataModel, w.Result.Topology, w.Result.Theory)
}

// repoSummary is get_repo_summary: the AI summary when cached, else the
// deterministic one, plus the card facts with citations.
func (t *Tools) repoSummary(repo string) (string, string) {
	var parts []string
	n := 0
	for _, c := range SummaryCards(t.W) {
		if t.W.Allowed != nil && !t.W.Allowed[c.Repo] || repo != "" && !strings.EqualFold(c.Repo, repo) {
			continue
		}
		n++
		text, prov := &c.Text, "resumen determinista (sin IA)"
		if t.Cache != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			if s := LoadSummary(ctx, t.Cache, c.Repo, c.CommitSHA); s != nil {
				text, prov = &s.Text, fmt.Sprintf("redactado con IA (%s), %.0f %% de frases verificadas", s.Provider, s.VerifiedRatio*100)
			}
			cancel()
		}
		var b strings.Builder
		b.WriteString(summary.Markdown(c, text, prov))
		if len(c.Run) > 0 {
			b.WriteString("Cómo se ejecuta:\n")
			for _, f := range c.Run {
				fmt.Fprintf(&b, "- %s %s %s\n", f.Label, f.Detail, cite(f.Evidence))
			}
		}
		if len(c.DependsOn) > 0 {
			b.WriteString("Dependencias:\n")
			for _, d := range c.DependsOn {
				if d.Kind == "repo" && t.W.Allowed != nil && !t.W.Allowed[d.Name] {
					continue
				}
				fmt.Fprintf(&b, "- %s (%s) %s\n", d.Name, d.Kind, cite(d.Evidence))
			}
		}
		parts = append(parts, b.String())
	}
	if n == 0 {
		if repo != "" {
			return "no encuentro el repo " + repo + " en el análisis", "get_repo_summary · sin datos"
		}
		return "no hay repos visibles en el análisis", "get_repo_summary · sin datos"
	}
	label := "get_repo_summary · " + orDefault(repo, fmt.Sprintf("%d repos", n))
	return strings.Join(parts, "\n---\n"), label
}
