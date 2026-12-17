package api

import (
	"encoding/json"

	"github.com/gofiber/fiber/v3"

	"github.com/arturoeanton/repo-atlas/internal/analysis/coverage"
)

// coverageReq hands the line coverage of a repo to a workspace: a report
// in one of the standard formats, or the percentage itself. Neither one
// removes what was handed before.
type coverageReq struct {
	Repo   string   `json:"repo"`
	Name   string   `json:"name"`   // file name of the report (helps tell the format)
	Report string   `json:"report"` // the report's text
	Pct    *float64 `json:"pct"`
}

// setCoverage stores the coverage of a repo for the metrics view. The
// report is parsed and dropped: only the figure is kept.
func (s *Server) setCoverage(c fiber.Ctx) error {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return err
	}
	u := user(c)
	if w.WS.IsDemo || !w.WS.OwnerID.Valid || w.WS.OwnerID.Int64 != u.ID {
		return fail(fiber.StatusForbidden, "solo el dueño del workspace puede cargar informes de cobertura")
	}
	var req coverageReq
	if err := json.Unmarshal(c.Body(), &req); err != nil || req.Repo == "" || len(req.Name) > 256 {
		return fail(fiber.StatusBadRequest, "pedido inválido")
	}
	if !w.Allowed[req.Repo] {
		return fail(fiber.StatusBadRequest, "repo desconocido")
	}
	switch {
	case req.Report != "":
		v := coverage.Parse(req.Name, []byte(req.Report))
		if v == nil {
			return fail(fiber.StatusUnprocessableEntity, "no es un informe de cobertura reconocido; formatos: "+coverage.Formats)
		}
		if err := s.Store.SetCoverageReport(c.Context(), w.WS.ID, req.Repo, *v, req.Name, u.ID); err != nil {
			return err
		}
		return c.JSON(fiber.Map{"repo": req.Repo, "coverage": *v})
	case req.Pct != nil:
		if *req.Pct < 0 || *req.Pct > 100 {
			return fail(fiber.StatusBadRequest, "la cobertura es un porcentaje entre 0 y 100")
		}
		if err := s.Store.SetCoverageReport(c.Context(), w.WS.ID, req.Repo, *req.Pct, "porcentaje", u.ID); err != nil {
			return err
		}
		return c.JSON(fiber.Map{"repo": req.Repo, "coverage": *req.Pct})
	}
	if err := s.Store.DeleteCoverageReport(c.Context(), w.WS.ID, req.Repo); err != nil {
		return err
	}
	return c.JSON(fiber.Map{"repo": req.Repo, "coverage": nil})
}
