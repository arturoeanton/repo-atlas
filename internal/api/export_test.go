package api

import (
	"context"

	"github.com/arturoeanton/repo-atlas/internal/ai"
)

// CurrentAIForTest exposes currentAI to the external tests.
func (s *Server) CurrentAIForTest(ctx context.Context) (ai.Config, string, *ai.Settings, ai.Keys, error) {
	return s.currentAI(ctx)
}
