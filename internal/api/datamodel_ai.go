package api

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/arturoeanton/repo-atlas/internal/ai"
	"github.com/arturoeanton/repo-atlas/internal/analysis/datamodel"
)

// dataModelAITimeout leaves room for agy (2–3 min on large prompts).
const dataModelAITimeout = 3 * time.Minute

// mergedDataModel is the data model with the cached AI completion applied,
// restricted to the repos the user can see.
func (s *Server) mergedDataModel(ctx context.Context, w *wsCtx) datamodel.DataModel {
	dm := ai.MergedDataModel(ctx, s.Agent.Cache, &ai.Workspace{Result: w.Loaded.Result})
	return dm.Filter(func(repo string) bool { return w.Allowed[repo] })
}

// dataModelAI completes the data model with AI (POST …/data-model/ai) and
// returns the merged model. 503 without a provider, 409 with nothing to complete.
func (s *Server) dataModelAI(c fiber.Ctx) error {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(c.Context(), dataModelAITimeout)
	defer cancel()
	res := w.Loaded.Result
	if _, err := s.bg.shared(ctx, aiKey("datamodel", w.Loaded.ResultID, w.Allowed), dataModelAITimeout, func(ctx context.Context) (any, error) {
		return ai.CompleteDataModel(ctx, s.AI, s.Agent.Cache, &ai.Workspace{Result: res})
	}); err != nil {
		if errors.Is(err, ai.ErrNothingToComplete) {
			return fail(fiber.StatusConflict, err.Error())
		}
		return aiFailure("no se pudo completar el modelo de datos", err)
	}
	return c.JSON(s.mergedDataModel(c.Context(), w))
}

// pregenerateDataModel completes the data model after an analysis when the
// deterministic coverage asks for it and a provider is available (best-effort).
func (s *Server) pregenerateDataModel(ctx context.Context, l *Loaded) {
	cov := l.Result.DataModel.Coverage
	if cov == nil || !cov.NeedsAI {
		return
	}
	if st := s.AI.Status(ctx); !st.Enabled {
		return
	}
	if _, err := s.bg.shared(ctx, aiKey("datamodel", l.ResultID, allRepos(l)), dataModelAITimeout, func(ctx context.Context) (any, error) {
		return ai.CompleteDataModel(ctx, s.AI, s.Agent.Cache, &ai.Workspace{Result: l.Result})
	}); err != nil {
		slog.Info("modelo de datos por IA no generado", "err", err)
	}
}
