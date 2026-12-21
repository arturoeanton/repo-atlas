package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/arturoeanton/repo-atlas/internal/ai"
	"github.com/arturoeanton/repo-atlas/internal/analysis/datamodel"
	"github.com/arturoeanton/repo-atlas/internal/analysis/flows"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/pipeline"
	"github.com/arturoeanton/repo-atlas/internal/graph"
	"github.com/arturoeanton/repo-atlas/internal/metrics"
	"github.com/arturoeanton/repo-atlas/internal/redact"
	"github.com/arturoeanton/repo-atlas/internal/report"
	"github.com/arturoeanton/repo-atlas/internal/report/pdf"
)

// PDFUnavailableMessage is returned (503) when no Chrome/Chromium is installed.
const PDFUnavailableMessage = "Instalá Chromium o definí CHROME_PATH; mientras tanto usá Imprimir → Guardar como PDF sobre el informe HTML"

// reportDiagrams adapts the view exporters (export.go, export_er.go) to the report.
type reportDiagrams struct{}

func (reportDiagrams) Topology(t graph.Topology) report.Diagram {
	d := topologyDiagram(t)
	return report.Diagram{SVG: SVG(d), Mermaid: Mermaid(d)}
}

func (reportDiagrams) Sequence(f flows.Flow) report.Diagram {
	d := Diagram{Title: f.Name, Seq: &f}
	return report.Diagram{SVG: SVG(d), Mermaid: Mermaid(d)}
}

func (reportDiagrams) States(sm model.StateMachine) report.Diagram {
	d := statesDiagram(sm)
	return report.Diagram{SVG: SVG(d), Mermaid: Mermaid(d)}
}

func (reportDiagrams) ER(dm datamodel.DataModel) report.Diagram {
	d := Diagram{Title: "Modelo de datos", ER: &dm}
	return report.Diagram{SVG: SVG(d), Mermaid: Mermaid(d)}
}

// buildReport assembles the report from the stored analysis, restricted to
// the repos the user can see.
func (s *Server) buildReport(ctx context.Context, w *wsCtx) report.Report {
	res := w.Loaded.Result
	visible := func(repo string) bool { return w.Allowed[repo] }
	in := report.Input{
		Workspace:   w.WS.Slug,
		Name:        w.WS.Name,
		GeneratedAt: time.Now(),
		AnalyzedAt:  w.Loaded.Data.At,
		Version:     pipeline.Version,
		Theory:      res.Theory,
		DataModel:   s.mergedDataModel(ctx, w),
		Security:    res.Security.Filter(visible),
		Quality:     res.Quality.Filter(visible),
		People:      res.People.Filter(visible),
		Diagrams:    reportDiagrams{},
	}
	for _, r := range res.Repos {
		if visible(r.Repo.Name) {
			in.Repos = append(in.Repos, r)
		}
	}
	in.Topology = visibleTopology(res.Topology, visible)
	for _, f := range res.Flows {
		if allVisible(f.Repos, visible) {
			in.Flows = append(in.Flows, f)
		}
	}
	for _, u := range res.UseCases {
		if u.Repo == "" || visible(u.Repo) {
			in.UseCases = append(in.UseCases, u)
		}
	}
	in.Code = visibleCode(res.Code, visible)
	aw := w.aiWorkspace()
	in.RuleSentence = ai.RuleSentence(aw, res.Theory)
	if t := s.aiTheory(ctx, w); t != nil {
		in.AISentence, in.AIProvider = t.Sentence, t.Provider
		in.FlowNames = flowNames(t)
		in.UseCaseAI = map[string]report.UseCaseText{}
		for _, u := range t.UseCases {
			in.UseCaseAI[u.ID] = report.UseCaseText{Name: u.Name, Actor: u.Actor, Summary: u.Summary}
		}
	}
	rep := withSummarySection(report.Build(ctx, in), s.summarySection(ctx, w))
	// Secret-shaped values never reach the MD/HTML/PDF export: masked on the
	// model (raw text), before any escaping.
	redact.Strings(&rep)
	return rep
}

func allVisible(repos []string, visible func(string) bool) bool {
	for _, r := range repos {
		if !visible(r) {
			return false
		}
	}
	return true
}

// visibleTopology drops repo nodes the user cannot see and their edges.
func visibleTopology(t graph.Topology, visible func(string) bool) graph.Topology {
	out := graph.Topology{}
	keep := map[string]bool{}
	for _, n := range t.Nodes {
		if n.Kind == "infra" || n.Repo == "" || visible(n.Repo) {
			keep[n.ID] = true
			out.Nodes = append(out.Nodes, n)
		}
	}
	for _, e := range t.Edges {
		if keep[e.From] && keep[e.To] {
			out.Edges = append(out.Edges, e)
		}
	}
	for _, o := range t.Unmatched {
		if visible(o.Repo) {
			out.Unmatched = append(out.Unmatched, o)
		}
	}
	// Where the data is: each store with the users this reader may see. A
	// finding about shared data names every repo that shares it, so it is
	// kept only when all of them are visible.
	whole := map[string]bool{}
	for _, st := range t.Stores {
		kept := st
		kept.Users = nil
		for _, u := range st.Users {
			if visible(u.Repo) {
				kept.Users = append(kept.Users, u)
			}
		}
		if len(kept.Users) == 0 {
			continue
		}
		whole[st.ID] = len(kept.Users) == len(st.Users)
		kept.Shared = len(kept.Users) > 1
		out.Stores = append(out.Stores, kept)
	}
	all := true
	for _, n := range t.Nodes {
		if n.Kind != "infra" && n.Repo != "" && !visible(n.Repo) {
			all = false
		}
	}
	for _, f := range t.DataFindings {
		if visible(f.Repo) && (all || whole[f.NodeID]) {
			out.DataFindings = append(out.DataFindings, f)
		}
	}
	return out
}

func visibleCode(c metrics.CodeHealth, visible func(string) bool) metrics.CodeHealth {
	out := c
	out.Repos, out.Hotspots = nil, nil
	for _, r := range c.Repos {
		if visible(r.Repo) {
			out.Repos = append(out.Repos, r)
		}
	}
	for _, h := range c.Hotspots {
		if visible(h.Repo) {
			out.Hotspots = append(out.Hotspots, h)
		}
	}
	return out
}

// pickSections keeps the sections whose ids ?sections= lists (comma-separated,
// in the report's own order); without the parameter, the whole report. The
// cover is always there. Unknown ids are ignored; none left is a 400.
func pickSections(c fiber.Ctx, rep report.Report) (report.Report, error) {
	q := strings.TrimSpace(c.Query("sections"))
	if q == "" {
		return rep, nil
	}
	want := map[string]bool{}
	for i, id := range strings.Split(q, ",") {
		if i >= maxListParam {
			break
		}
		want[strings.TrimSpace(id)] = true
	}
	kept := rep.Sections[:0:0]
	for _, sec := range rep.Sections {
		if want[sec.ID] {
			kept = append(kept, sec)
		}
	}
	if len(kept) == 0 {
		return rep, fail(fiber.StatusBadRequest, "elige al menos una sección del informe")
	}
	rep.Sections = kept
	return rep, nil
}

// reportFor builds the report and applies ?sections=.
func (s *Server) reportFor(c fiber.Ctx, w *wsCtx) (report.Report, error) {
	return pickSections(c, s.buildReport(c.Context(), w))
}

func reportFilename(slug, ext string) string {
	return fmt.Sprintf("repoatlas-%s-%s.%s", slugify(slug), time.Now().Format("2006-01-02"), ext)
}

// reportMarkdown: GET /api/workspaces/:ws/report.md
func (s *Server) reportMarkdown(c fiber.Ctx) error {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return err
	}
	rep, err := s.reportFor(c, w)
	if err != nil {
		return err
	}
	md := report.Markdown(rep)
	c.Set("Content-Type", "text/markdown; charset=utf-8")
	c.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, reportFilename(w.WS.Slug, "md")))
	c.Set("Cache-Control", "no-store")
	return c.SendString(md)
}

// reportHTML: GET /api/workspaces/:ws/report.html (self-contained, printable).
func (s *Server) reportHTML(c fiber.Ctx) error {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return err
	}
	rep, err := s.reportFor(c, w)
	if err != nil {
		return err
	}
	page := report.HTML(rep)
	c.Set("Content-Type", "text/html; charset=utf-8")
	c.Set("Content-Security-Policy", report.HTMLCSP)
	c.Set("X-Content-Type-Options", "nosniff")
	c.Set("Referrer-Policy", "no-referrer")
	c.Set("Cache-Control", "no-store")
	if c.Query("download") == "1" {
		c.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, reportFilename(w.WS.Slug, "html")))
	}
	return c.SendString(page)
}

// reportPDF: GET /api/workspaces/:ws/report.pdf (the HTML printed by headless Chrome).
func (s *Server) reportPDF(c fiber.Ctx) error {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return err
	}
	rep, err := s.reportFor(c, w)
	if err != nil {
		return err
	}
	r, err := pdf.Default()
	if err != nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "pdf_unavailable", "message": PDFUnavailableMessage})
	}
	buf, err := r.Render(c.Context(), report.HTML(rep), pdf.Options{Header: "RepoAtlas · Informe de análisis · " + rep.Meta.Name})
	if err != nil {
		// Never log the report itself: only the workspace and the error.
		slog.Warn("no se pudo generar el PDF del informe", "workspace", w.WS.Slug, "err", err)
		if errors.Is(err, pdf.ErrTooLarge) {
			return fail(fiber.StatusRequestEntityTooLarge, err.Error())
		}
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "pdf_failed", "message": "No se pudo generar el PDF. Probá de nuevo o usá Imprimir → Guardar como PDF sobre el informe HTML."})
	}
	c.Set("Content-Type", "application/pdf")
	c.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, reportFilename(w.WS.Slug, "pdf")))
	c.Set("Cache-Control", "no-store")
	return c.Send(buf)
}
