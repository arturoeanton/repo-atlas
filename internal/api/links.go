package api

import (
	"encoding/json"

	"github.com/gofiber/fiber/v3"

	"github.com/arturoeanton/repo-atlas/internal/analysis/flows"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

type linkReq struct {
	From   string `json:"from"`
	Client string `json:"client"`
	To     string `json:"to"` // "" removes the link
	// Entry is the entry of To the calls arrive at («POST /data/{name}»),
	// "" when the person does not say.
	Entry string `json:"entry"`
}

// setLink declares where a package client of a repo sends its calls (PUT
// /workspaces/:ws/links). Only the owner of the workspace can: the edge is
// shown to everyone who sees it, marked as declared by that person. Both
// repos must be visible to the user and the client must be in the analysis.
func (s *Server) setLink(c fiber.Ctx) error {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return err
	}
	u := user(c)
	if w.WS.IsDemo || !w.WS.OwnerID.Valid || w.WS.OwnerID.Int64 != u.ID {
		return fail(fiber.StatusForbidden, "solo el dueño del workspace puede declarar conexiones")
	}
	var req linkReq
	if err := json.Unmarshal(c.Body(), &req); err != nil || req.From == "" || req.Client == "" || len(req.Client) > 256 {
		return fail(fiber.StatusBadRequest, "pedido inválido")
	}
	if !w.Allowed[req.From] || (req.To != "" && (!w.Allowed[req.To] || req.To == req.From)) {
		return fail(fiber.StatusBadRequest, "repo desconocido")
	}
	found := false
	for _, r := range w.Loaded.Result.Repos {
		if r.Repo.Name == req.From && hasClient(r, req.Client) {
			found = true
		}
	}
	if !found {
		return fail(fiber.StatusBadRequest, "el análisis no tiene ese cliente")
	}
	if req.Entry != "" && !hasEntry(w.Loaded.Result.Repos, req.To, req.Entry) {
		return fail(fiber.StatusBadRequest, "ese servicio no tiene esa entrada")
	}
	var err error
	if req.To == "" {
		err = s.Store.DeleteWorkspaceLink(c.Context(), w.WS.ID, req.From, req.Client)
	} else {
		err = s.Store.SetWorkspaceLink(c.Context(), w.WS.ID, req.From, req.Client, req.To, req.Entry, u.ID)
	}
	if err != nil {
		return err
	}
	return c.JSON(fiber.Map{"ok": true})
}

// hasEntry reports whether a repo of the analysis has an entry with code
// named so («POST /data/{name}», as the sequences name it).
func hasEntry(repos []model.RepoResult, repo, entry string) bool {
	for _, r := range repos {
		if r.Repo.Name != repo {
			continue
		}
		for _, e := range r.Entries {
			if e.HandlerFunc != "" && flows.Trigger(e) == entry {
				return true
			}
		}
	}
	return false
}
