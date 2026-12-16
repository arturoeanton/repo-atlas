package api

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/arturoeanton/repo-atlas/internal/ai"
	"github.com/arturoeanton/repo-atlas/internal/analysis/datamodel"
	"github.com/arturoeanton/repo-atlas/internal/analysis/flows"
)

const sqlExplainTimeout = 2 * time.Minute

// visibleQuery finds a query of the data model the user can see.
func (s *Server) visibleQuery(ctx context.Context, w *wsCtx, id string) (datamodel.Query, bool) {
	if id == "" {
		return datamodel.Query{}, false
	}
	for _, q := range w.Loaded.Result.DataModel.Queries {
		if q.ID == id && w.Allowed[q.Repo] {
			return q, true
		}
	}
	return datamodel.Query{}, false
}

// sqlExplainStatus returns the cached AI explanation of a query
// (GET …/data-model/explain?q=<id>); «ai» is null when there is none.
func (s *Server) sqlExplainStatus(c fiber.Ctx) error {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return err
	}
	q, ok := s.visibleQuery(c.Context(), w, c.Query("q"))
	if !ok {
		return fail(fiber.StatusNotFound, "la consulta no existe")
	}
	out := fiber.Map{"id": q.ID, "complex": q.Explain != nil && q.Explain.Complex, "ai": nil}
	if x := ai.LoadSQLExplain(c.Context(), s.Agent.Cache, &ai.Workspace{Result: w.Loaded.Result}, q); x != nil {
		out["ai"] = x
	}
	return c.JSON(out)
}

// sqlExplain explains a complex query with AI (POST …/data-model/explain
// {"id": …, "regenerate": bool}); regenerate replaces the cached one. 409 for a simple query, 503 without a provider.
func (s *Server) sqlExplain(c fiber.Ctx) error {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return err
	}
	var body struct {
		ID         string `json:"id"`
		Regenerate bool   `json:"regenerate"`
	}
	if err := c.Bind().JSON(&body); err != nil {
		return fail(fiber.StatusBadRequest, "cuerpo inválido")
	}
	q, ok := s.visibleQuery(c.Context(), w, body.ID)
	if !ok {
		return fail(fiber.StatusNotFound, "la consulta no existe")
	}
	ctx, cancel := context.WithTimeout(c.Context(), sqlExplainTimeout)
	defer cancel()
	res := w.Loaded.Result
	x, err := s.bg.shared(ctx, aiKey(fmt.Sprintf("sql-explain:%s:%t", q.ID, body.Regenerate), w.Loaded.ResultID, w.Allowed), sqlExplainTimeout, func(ctx context.Context) (any, error) {
		return ai.ExplainSQL(ctx, s.AI, s.Agent.Cache, &ai.Workspace{Result: res}, q, body.Regenerate)
	})
	if err != nil {
		if errors.Is(err, ai.ErrSQLNotComplex) {
			return fail(fiber.StatusConflict, err.Error())
		}
		if errors.Is(err, ai.ErrSQLUnverified) {
			// The provider answered, but our check refused it: say why.
			return fail(fiber.StatusUnprocessableEntity, err.Error()+". Prueba «Regenerar».")
		}
		return aiFailure("no se pudo explicar la consulta", err)
	}
	return c.JSON(fiber.Map{"id": q.ID, "complex": true, "ai": x})
}

// stepQueries maps the database steps of a flow to the query on the same
// line, so the step panel can show what the SQL does.
func stepQueries(w *wsCtx, f flows.Flow) map[int]datamodel.Query {
	type at struct {
		repo, path string
		line       int
	}
	idx := map[at]datamodel.Query{}
	for _, q := range w.Loaded.Result.DataModel.Queries {
		if q.Explain != nil && w.Allowed[q.Repo] {
			idx[at{q.Evidence.Repo, q.Evidence.Path, q.Evidence.Line}] = q
		}
	}
	out := map[int]datamodel.Query{}
	for _, st := range f.Steps {
		if q, ok := idx[at{st.Evidence.Repo, st.Evidence.Path, st.Evidence.Line}]; ok {
			out[st.N] = q
		}
	}
	return out
}
