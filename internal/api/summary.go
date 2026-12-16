package api

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/arturoeanton/repo-atlas/internal/ai"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/summary"
	"github.com/arturoeanton/repo-atlas/internal/report"
)

// «Resumen»: GET /api/workspaces/:ws/summary lists, per visible repo, the
// deterministic card and the AI summary (status ready | pending |
// unavailable); POST …/summary/:repo/generate (re)generates it in the
// background. AI summaries are generated one at a time (agy is slow and
// shared), after each analysis and on demand.

const (
	summaryTimeout    = 5 * time.Minute
	summaryRetryAfter = 15 * time.Minute // a failed generation is not retried automatically before this
)

// Summary statuses.
const (
	summaryReady       = "ready"
	summaryPending     = "pending"
	summaryUnavailable = "unavailable"
)

type summaryJob struct {
	key   string
	w     *ai.Workspace
	card  summary.Card
	force bool
}

// summaryQueue runs AI summaries sequentially (zero value ready to use).
type summaryQueue struct {
	mu      sync.Mutex
	pending map[string]bool
	failed  map[string]time.Time
	jobs    []summaryJob
	running bool
}

func summaryJobKey(c summary.Card) string { return c.Repo + "@" + c.CommitSHA }

// enqueue adds a job unless the same summary is already pending.
func (q *summaryQueue) enqueue(s *Server, j summaryJob) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.pending == nil {
		q.pending, q.failed = map[string]bool{}, map[string]time.Time{}
	}
	if q.pending[j.key] {
		return
	}
	q.pending[j.key] = true
	delete(q.failed, j.key)
	q.jobs = append(q.jobs, j)
	if !q.running {
		q.running = true
		// On the background pool: cancelled and awaited by Server.Close.
		if !s.bg.spawn("summaries", func(ctx context.Context) { q.run(ctx, s) }) {
			q.running = false
			q.jobs = nil
			delete(q.pending, j.key)
		}
	}
}

func (q *summaryQueue) run(base context.Context, s *Server) {
	for {
		q.mu.Lock()
		if len(q.jobs) == 0 || base.Err() != nil {
			for _, j := range q.jobs {
				delete(q.pending, j.key)
			}
			q.jobs = nil
			q.running = false
			q.mu.Unlock()
			return
		}
		j := q.jobs[0]
		q.jobs = q.jobs[1:]
		q.mu.Unlock()
		ctx, cancel := context.WithTimeout(base, summaryTimeout)
		_, err := ai.GenerateSummary(ctx, s.AI, s.Agent.Cache, j.w, j.card, j.force)
		cancel()
		q.mu.Lock()
		delete(q.pending, j.key)
		if err != nil {
			q.failed[j.key] = time.Now()
			slog.Info("resumen por IA no generado", "repo", j.card.Repo, "err", err)
		}
		q.mu.Unlock()
	}
}

// state reports whether a summary is pending or failed recently.
func (q *summaryQueue) state(key string) (pending, failed bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.pending == nil {
		return false, false
	}
	at, ok := q.failed[key]
	return q.pending[key], ok && time.Since(at) < summaryRetryAfter
}

type summaryRow struct {
	Repo   string        `json:"repo"`
	Card   summary.Card  `json:"card"`
	AI     *ai.SummaryAI `json:"ai"`
	Status string        `json:"status"`
	Note   string        `json:"note,omitempty"`
}

// visibleCard hides dependencies on repos the user cannot see.
func visibleCard(c summary.Card, allowed map[string]bool) summary.Card {
	deps := []summary.Dep{}
	for _, d := range c.DependsOn {
		if d.Kind == "repo" && !allowed[d.Name] {
			continue
		}
		deps = append(deps, d)
	}
	c.DependsOn = deps
	return c
}

func (s *Server) summaryList(c fiber.Ctx) error {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return err
	}
	st, known := s.AI.Cached()
	all := &ai.Workspace{Result: w.Loaded.Result} // generation is shared by every user
	out := []summaryRow{}
	for _, card := range ai.SummaryCards(all) {
		if !w.Allowed[card.Repo] {
			continue
		}
		row := summaryRow{Repo: card.Repo, Card: visibleCard(card, w.Allowed)}
		row.AI = ai.LoadSummary(c.Context(), s.Agent.Cache, card.Repo, card.CommitSHA)
		pending, failed := s.summaries.state(summaryJobKey(card))
		switch {
		case pending:
			row.Status = summaryPending
		case row.AI != nil:
			row.Status = summaryReady
		case failed:
			row.Status, row.Note = summaryUnavailable, "La IA no pudo redactar el resumen; se muestra el resumen determinista."
		case known && !st.Enabled:
			row.Status, row.Note = summaryUnavailable, "IA desactivada: se muestra el resumen determinista."
		default:
			// Analyses that predate the view (or whose pregeneration was lost
			// with a restart): generate in the background.
			s.summaries.enqueue(s, summaryJob{key: summaryJobKey(card), w: all, card: card})
			row.Status = summaryPending
		}
		out = append(out, row)
	}
	return c.JSON(out)
}

func (s *Server) summaryGenerate(c fiber.Ctx) error {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return err
	}
	repo := param(c, "repo")
	if !w.Allowed[repo] {
		return fail(fiber.StatusNotFound, "el repo no está en este workspace")
	}
	all := &ai.Workspace{Result: w.Loaded.Result}
	for _, card := range ai.SummaryCards(all) {
		if card.Repo != repo {
			continue
		}
		if st := s.AI.Status(c.Context()); !st.Enabled {
			return aiFailure("no se pudo generar el resumen", ai.ErrDisabled)
		}
		s.summaries.enqueue(s, summaryJob{key: summaryJobKey(card), w: all, card: card, force: true})
		return c.Status(fiber.StatusAccepted).JSON(fiber.Map{"repo": repo, "status": summaryPending})
	}
	return fail(fiber.StatusNotFound, "el repo no está en este workspace")
}

// pregenerateSummaries queues the AI summary of every repo of a new
// analysis (best-effort, non-blocking, one at a time).
func (s *Server) pregenerateSummaries(ctx context.Context, l *Loaded) {
	if st := s.AI.Status(ctx); !st.Enabled {
		return
	}
	all := &ai.Workspace{Result: l.Result}
	for _, card := range ai.SummaryCards(all) {
		if ai.LoadSummary(ctx, s.Agent.Cache, card.Repo, card.CommitSHA) == nil {
			s.summaries.enqueue(s, summaryJob{key: summaryJobKey(card), w: all, card: card})
		}
	}
}

// summarySection is the «Qué hace cada repo» section of the report: the AI
// summary when cached (else the deterministic one) of every visible repo.
func (s *Server) summarySection(ctx context.Context, w *wsCtx) report.Section {
	sec := report.Section{ID: "repos-resumen", Title: "Qué hace cada repo", Lead: "Resumen de cada repositorio en menos de media carilla, con citas al código."}
	for _, card := range ai.SummaryCards(&ai.Workspace{Result: w.Loaded.Result}) {
		if !w.Allowed[card.Repo] {
			continue
		}
		card = visibleCard(card, w.Allowed)
		text, prov := &card.Text, "Resumen determinista (sin IA)"
		if a := ai.LoadSummary(ctx, s.Agent.Cache, card.Repo, card.CommitSHA); a != nil {
			text, prov = &a.Text, fmt.Sprintf("Redactado con IA · %s · %.0f %% de frases verificadas", a.Provider, a.VerifiedRatio*100)
		}
		sec.Blocks = append(sec.Blocks, report.Block{Kind: report.KindHeading, Level: 3, Text: card.Repo, Tag: card.KindLabel})
		sec.Blocks = append(sec.Blocks, report.Block{Kind: report.KindPara, Text: plainSentence(text.Headline)})
		var what []string
		for _, x := range text.WhatItDoes {
			what = append(what, plainSentence(x))
		}
		if len(what) > 0 {
			sec.Blocks = append(sec.Blocks, report.Block{Kind: report.KindPara, Text: strings.Join(what, " ")})
		}
		var items []report.Item
		for _, x := range append(append([]summary.Sentence{}, text.HowItWorks...), text.Capabilities...) {
			items = append(items, sentenceItem(x))
		}
		if len(items) > 0 {
			sec.Blocks = append(sec.Blocks, report.Block{Kind: report.KindList, Items: items})
		}
		if text.Tech != "" {
			sec.Blocks = append(sec.Blocks, report.Block{Kind: report.KindPara, Tag: "Tecnología", Text: text.Tech})
		}
		var reading []report.Item
		for _, r := range text.StartReading {
			reading = append(reading, report.Item{Text: r.Why, Cite: report.Cite(model.Evidence{Repo: card.Repo, Path: r.Path, Line: r.Line})})
		}
		if len(reading) > 0 {
			sec.Blocks = append(sec.Blocks, report.Block{Kind: report.KindHeading, Level: 4, Text: "Por dónde empezar a leer"}, report.Block{Kind: report.KindList, Items: reading})
		}
		sec.Blocks = append(sec.Blocks, report.Block{Kind: report.KindPara, Tone: "muted", Text: prov})
	}
	if len(sec.Blocks) == 0 {
		sec.Empty = "No hay repos visibles en este análisis."
	}
	return sec
}

// plainSentence drops the citation markers (the report cites per item).
func plainSentence(x summary.Sentence) string {
	t := strings.Join(strings.Fields(summary.CiteRe.ReplaceAllString(x.Text, "")), " ")
	t = strings.ReplaceAll(strings.ReplaceAll(t, " .", "."), " ,", ",")
	if !x.Verified && t != "" {
		t += " (no verificado)"
	}
	return t
}

func sentenceItem(x summary.Sentence) report.Item {
	it := report.Item{Text: plainSentence(x)}
	if len(x.Citations) > 0 {
		c := x.Citations[0]
		it.Cite = report.Cite(model.Evidence{Repo: c.Repo, Path: c.Path, Line: c.LineStart})
	}
	return it
}

// withSummarySection places «Qué hace cada repo» right after the executive
// summary of the report.
func withSummarySection(r report.Report, sec report.Section) report.Report {
	for i, x := range r.Sections {
		if x.ID == "resumen" {
			r.Sections = append(r.Sections[:i+1], append([]report.Section{sec}, r.Sections[i+1:]...)...)
			return r
		}
	}
	r.Sections = append([]report.Section{sec}, r.Sections...)
	return r
}
