package api

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/arturoeanton/repo-atlas/internal/ai"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

const urlsAITimeout = 3 * time.Minute

func outboundsByRepo(w *wsCtx) map[string][]model.Outbound {
	out := map[string][]model.Outbound{}
	for _, r := range w.Loaded.Result.Repos {
		out[r.Repo.Name] = r.Outbounds
	}
	return out
}

// urlsAIStatus: unresolved HTTP bases and the cached completion (GET …/flows/ai).
func (s *Server) urlsAIStatus(c fiber.Ctx) error {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return err
	}
	aw := &ai.Workspace{Result: w.Loaded.Result}
	gaps := ai.URLGaps(aw)
	calls := 0
	var sample []fiber.Map
	for _, g := range gaps {
		calls += len(g.Lines)
		if len(sample) < 5 {
			sample = append(sample, fiber.Map{"repo": g.Repo, "path": g.Path, "line": g.Lines[0], "why": "URL armada con `" + g.Base + "`"})
		}
	}
	out := fiber.Map{"gaps": len(gaps), "calls": calls, "sample": sample}
	if p := ai.LoadURLAI(c.Context(), s.Agent.Cache, aw); p != nil {
		out["ai"] = fiber.Map{"provider": p.Provider, "model": p.Model, "generated_at": p.GeneratedAt, "added": len(p.Targets), "rejected": p.Rejected}
	}
	return c.JSON(out)
}

// urlsAI resolves the dynamic URLs with AI (POST …/flows/ai).
func (s *Server) urlsAI(c fiber.Ctx) error {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(c.Context(), urlsAITimeout)
	defer cancel()
	res := w.Loaded.Result
	if _, err := s.bg.shared(ctx, aiKey("urls", w.Loaded.ResultID, w.Allowed), urlsAITimeout, func(ctx context.Context) (any, error) {
		return ai.CompleteURLs(ctx, s.AI, s.Agent.Cache, &ai.Workspace{Result: res})
	}); err != nil {
		if errors.Is(err, ai.ErrNoURLGaps) {
			return fail(fiber.StatusConflict, err.Error())
		}
		return aiFailure("no se pudieron resolver las URLs dinámicas", err)
	}
	return s.urlsAIStatus(c)
}

// pregenerateURLs resolves the dynamic URLs after an analysis (best-effort).
func (s *Server) pregenerateURLs(ctx context.Context, l *Loaded) {
	if len(ai.URLGaps(&ai.Workspace{Result: l.Result})) == 0 {
		return
	}
	if st := s.AI.Status(ctx); !st.Enabled {
		return
	}
	if _, err := s.bg.shared(ctx, aiKey("urls", l.ResultID, allRepos(l)), urlsAITimeout, func(ctx context.Context) (any, error) {
		return ai.CompleteURLs(ctx, s.AI, s.Agent.Cache, &ai.Workspace{Result: l.Result})
	}); err != nil {
		slog.Info("URLs dinámicas por IA no resueltas", "err", err)
	}
}
