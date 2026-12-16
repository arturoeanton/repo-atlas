package ai

import (
	"fmt"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/inspect"
)

// MaxInspectLines caps the findings listed by get_security_findings and
// get_quality_findings (worst first).
const MaxInspectLines = 40

func (t *Tools) visible() func(string) bool {
	return func(r string) bool { return t.W.Allowed == nil || t.W.Allowed[r] }
}

// inspection lists findings of one view with citations, filtered by repo,
// severity and category.
func (t *Tools) inspection(in inspect.Inspection, tool, repo, severity, category string) (string, string) {
	in = in.Filter(t.visible())
	var lines []string
	sc := "—"
	if in.Summary.Score != nil {
		sc = fmt.Sprint(*in.Summary.Score)
	}
	lines = append(lines, fmt.Sprintf("resumen: %d hallazgos (alto %d, medio %d, bajo %d), puntaje %s/100", in.Summary.Total, in.Summary.Alto, in.Summary.Medio, in.Summary.Bajo, sc))
	n, shown := 0, 0
	for _, f := range in.Findings {
		if repo != "" && !strings.EqualFold(f.Repo, repo) || severity != "" && !strings.EqualFold(f.Severity, severity) || category != "" && !strings.EqualFold(f.Category, category) && !strings.EqualFold(f.Rule, category) {
			continue
		}
		n++
		if shown >= MaxInspectLines {
			continue
		}
		shown++
		extra := ""
		if f.Entry != "" {
			extra += " entrada " + f.Entry
		}
		if f.CWE != "" {
			extra += " " + f.CWE
		}
		if f.Function != "" {
			extra += " en " + f.Function
		}
		lines = append(lines, fmt.Sprintf("[%s] %s/%s (confianza %s): %s%s %s — arreglo: %s", f.Severity, f.Category, f.Rule, f.Confidence, f.Title, extra, cite(f.Evidence), f.FixHint))
	}
	if n > shown {
		lines = append(lines, fmt.Sprintf("… y %d hallazgos más (filtra por repo, severity o category)", n-shown))
	}
	if in.Kind == inspect.KindSecurity && severity == "" && (category == "" || category == "auth" || category == "secrets") {
		for _, u := range in.AttackSurface.Unauthenticated {
			if repo == "" || strings.EqualFold(u.Repo, repo) {
				lines = append(lines, fmt.Sprintf("superficie: ruta sin autenticación %s en %s %s", u.Trigger, u.Repo, cite(u.Evidence)))
			}
		}
		for _, s := range in.AttackSurface.Secrets {
			if repo == "" || strings.EqualFold(s.Repo, repo) {
				lines = append(lines, fmt.Sprintf("superficie: secreto %s (valor oculto) en %s", s.Kind, cite(s.Evidence)))
			}
		}
	}
	label := tool
	for _, x := range []string{repo, severity, category} {
		if x != "" {
			label += " · " + x
		}
	}
	return strings.Join(lines, "\n"), fmt.Sprintf("%s · %d hallazgos", label, n)
}

func (t *Tools) securityFindings(repo, severity, category string) (string, string) {
	return t.inspection(t.W.Result.Security, "get_security_findings", repo, severity, category)
}

func (t *Tools) qualityFindings(repo, severity, category string) (string, string) {
	return t.inspection(t.W.Result.Quality, "get_quality_findings", repo, severity, category)
}
