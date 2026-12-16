package api

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/arturoeanton/repo-atlas/internal/ai"
	"github.com/arturoeanton/repo-atlas/internal/analysis/inspect"
)

// security serves the «Seguridad» inspection restricted to the visible repos
// (see docs/INSPECTIONS_CONTRACT.md).
func (s *Server) security(c fiber.Ctx) error {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return err
	}
	return c.JSON(w.Loaded.Result.Security.Filter(func(repo string) bool { return w.Allowed[repo] }))
}

// quality serves the «Calidad» inspection restricted to the visible repos.
func (s *Server) quality(c fiber.Ctx) error {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return err
	}
	return c.JSON(w.Loaded.Result.Quality.Filter(func(repo string) bool { return w.Allowed[repo] }))
}

// findingFix asks the AI for a fix suggestion. It never writes to the repo:
// the patch is only returned for the user to copy.
func (s *Server) findingFix(c fiber.Ctx) error {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return err
	}
	var body struct {
		ID string `json:"id"`
	}
	if err := c.Bind().Body(&body); err != nil || strings.TrimSpace(body.ID) == "" || len(body.ID) > 512 {
		return fail(fiber.StatusBadRequest, "falta el id del hallazgo")
	}
	visible := func(repo string) bool { return w.Allowed[repo] }
	res := w.Loaded.Result
	f, ok := res.Security.Filter(visible).Find(body.ID)
	if !ok {
		f, ok = res.Quality.Filter(visible).Find(body.ID)
	}
	if !ok {
		return fail(fiber.StatusNotFound, "el hallazgo no existe")
	}
	sha := ""
	for _, r := range res.Repos {
		if r.Repo.Name == f.Repo {
			sha = r.CommitSHA
		}
	}
	// agy can take one or two minutes.
	ctx, cancel := context.WithTimeout(c.Context(), 4*time.Minute)
	defer cancel()
	fix, err := ai.GenerateFix(ctx, s.AI, s.Agent.Cache, w.aiWorkspace(), f, sha)
	if err != nil {
		if errors.Is(err, ai.ErrDisabled) {
			return fail(fiber.StatusServiceUnavailable, "la sugerencia de arreglo necesita IA: "+err.Error())
		}
		return aiFailure("no se pudo generar la sugerencia", err)
	}
	return c.JSON(fix)
}

// inspectionMarkdown renders an inspection as a Markdown report.
func inspectionMarkdown(workspace string, in inspect.Inspection) string {
	var b strings.Builder
	title := "Seguridad"
	if in.Kind == inspect.KindQuality {
		title = "Calidad"
	}
	sc := "—"
	if in.Summary.Score != nil {
		sc = fmt.Sprintf("%d/100", *in.Summary.Score)
	}
	fmt.Fprintf(&b, "# %s · %s\n\nInspección estática de RepoAtlas (sintáctica: cada hallazgo indica su confianza).\n\n", title, workspace)
	fmt.Fprintf(&b, "**Puntaje:** %s · **Hallazgos:** %d (alto %d, medio %d, bajo %d)\n\n", sc, in.Summary.Total, in.Summary.Alto, in.Summary.Medio, in.Summary.Bajo)
	if len(in.Summary.ByCategory) > 0 {
		b.WriteString("| Categoría | Hallazgos |\n|---|---|\n")
		for _, c := range in.Summary.ByCategory {
			fmt.Fprintf(&b, "| %s | %d |\n", c.Label, c.Count)
		}
		b.WriteString("\n")
	}
	labels := map[string]string{}
	for _, c := range in.Categories {
		labels[c.ID] = c.Label
	}
	b.WriteString("## Hallazgos\n\n")
	for _, f := range in.Findings {
		fmt.Fprintf(&b, "### [%s] %s\n\n", strings.ToUpper(f.Severity), mdEscape(f.Title))
		fmt.Fprintf(&b, "- **Regla:** `%s` · %s · confianza %s", f.Rule, labels[f.Category], f.Confidence)
		if f.CWE != "" {
			fmt.Fprintf(&b, " · %s", f.CWE)
		}
		if f.OWASP != "" {
			fmt.Fprintf(&b, " · %s", f.OWASP)
		}
		fmt.Fprintf(&b, "\n- **Dónde:** `%s/%s:%d`", f.Evidence.Repo, f.Evidence.Path, f.Evidence.Line)
		if f.Function != "" {
			fmt.Fprintf(&b, " (%s)", f.Function)
		}
		if f.Entry != "" {
			fmt.Fprintf(&b, " · entrada `%s`", f.Entry)
		}
		b.WriteString("\n")
		if f.Evidence.Snippet != "" {
			fmt.Fprintf(&b, "- **Código:** `%s`\n", strings.ReplaceAll(f.Evidence.Snippet, "`", "'"))
		}
		fmt.Fprintf(&b, "\n%s\n\n", f.Description)
		if f.Attack != "" {
			fmt.Fprintf(&b, "**Escenario de ataque:** %s\n\n", f.Attack)
		}
		fmt.Fprintf(&b, "**Arreglo sugerido:** %s\n\n", f.FixHint)
	}
	if in.Kind == inspect.KindSecurity {
		a := in.AttackSurface
		b.WriteString("## Superficie de ataque\n\n| Repo | Entrada | Autenticación | Evidencia |\n|---|---|---|---|\n")
		pub := append(a.PublicEntries[:0:0], a.PublicEntries...)
		sort.SliceStable(pub, func(i, j int) bool { return pub[i].Repo < pub[j].Repo })
		for _, p := range pub {
			fmt.Fprintf(&b, "| %s | `%s` | %s | `%s:%d` |\n", p.Repo, p.Trigger, p.Auth, p.Evidence.Path, p.Evidence.Line)
		}
		if len(a.Secrets) > 0 {
			b.WriteString("\n### Secretos (el valor nunca se muestra)\n\n")
			for _, s := range a.Secrets {
				fmt.Fprintf(&b, "- %s en `%s/%s:%d`\n", s.Kind, s.Repo, s.Evidence.Path, s.Evidence.Line)
			}
		}
	}
	return b.String()
}

func mdEscape(s string) string { return strings.NewReplacer("<", "&lt;", ">", "&gt;").Replace(s) }
