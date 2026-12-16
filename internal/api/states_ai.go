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

const statesAITimeout = 3 * time.Minute

// machinesOf is every visible repo's machines with the cached AI completion.
func (s *Server) machinesOf(ctx context.Context, w *wsCtx) []struct {
	Repo string
	Lang string
	M    model.StateMachine
} {
	merged := ai.MergedMachines(ctx, s.Agent.Cache, &ai.Workspace{Result: w.Loaded.Result})
	var out []struct {
		Repo string
		Lang string
		M    model.StateMachine
	}
	for _, r := range w.Loaded.Result.Repos {
		for _, sm := range merged[r.Repo.Name] {
			out = append(out, struct {
				Repo string
				Lang string
				M    model.StateMachine
			}{r.Repo.Name, langOf(r), sm})
		}
	}
	return out
}

// statesAIStatus says what the AI could still complete (GET …/state-machines/ai).
func (s *Server) statesAIStatus(c fiber.Ctx) error {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return err
	}
	aw := &ai.Workspace{Result: w.Loaded.Result}
	gaps := ai.StateGaps(aw)
	files := map[string]bool{}
	dynamic := 0
	var sample []fiber.Map
	for _, g := range gaps {
		files[g.Repo+"/"+g.Path] = true
		if len(sample) < 5 {
			sample = append(sample, fiber.Map{"repo": g.Repo, "path": g.Path, "line": max(1, g.From), "why": g.Why})
		}
	}
	for _, r := range w.Loaded.Result.Repos {
		for _, sm := range r.StateMachines {
			dynamic += len(sm.Dynamic)
		}
	}
	out := fiber.Map{"gap_files": len(files), "dynamic": dynamic, "gaps": sample}
	if p := ai.LoadStatesAI(c.Context(), s.Agent.Cache, aw); p != nil {
		added := 0
		for _, m := range p.Machines {
			added += len(m.Transitions)
		}
		out["ai"] = fiber.Map{"provider": p.Provider, "model": p.Model, "generated_at": p.GeneratedAt, "added": added, "rejected": p.Rejected}
	}
	return c.JSON(out)
}

// statesAI completes the state machines with AI (POST …/state-machines/ai).
// 503 without a provider, 409 with nothing to complete.
func (s *Server) statesAI(c fiber.Ctx) error {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(c.Context(), statesAITimeout)
	defer cancel()
	res := w.Loaded.Result
	if _, err := s.bg.shared(ctx, aiKey("states", w.Loaded.ResultID, w.Allowed), statesAITimeout, func(ctx context.Context) (any, error) {
		return ai.CompleteStates(ctx, s.AI, s.Agent.Cache, &ai.Workspace{Result: res})
	}); err != nil {
		if errors.Is(err, ai.ErrNoStateGaps) {
			return fail(fiber.StatusConflict, err.Error())
		}
		return aiFailure("no se pudieron completar las máquinas de estado", err)
	}
	return s.statesAIStatus(c)
}

// pregenerateStates completes the state machines after an analysis when the
// code has state writes no machine explains (best-effort).
func (s *Server) pregenerateStates(ctx context.Context, l *Loaded) {
	if len(ai.StateGaps(&ai.Workspace{Result: l.Result})) == 0 {
		return
	}
	if st := s.AI.Status(ctx); !st.Enabled {
		return
	}
	if _, err := s.bg.shared(ctx, aiKey("states", l.ResultID, allRepos(l)), statesAITimeout, func(ctx context.Context) (any, error) {
		return ai.CompleteStates(ctx, s.AI, s.Agent.Cache, &ai.Workspace{Result: l.Result})
	}); err != nil {
		slog.Info("máquinas de estado por IA no generadas", "err", err)
	}
}
