package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/arturoeanton/repo-atlas/internal/c4"
	"github.com/arturoeanton/repo-atlas/internal/graph"
	"github.com/arturoeanton/repo-atlas/internal/store"
)

// c4Views is the C4 model of a workspace, each level drawn as a graph.
type c4Views struct {
	Context    graph.Topology            `json:"context"`
	Containers graph.Topology            `json:"containers"`
	Components map[string]graph.Topology `json:"components"`
	// List names the containers that have components, for the picker.
	List []c4Container `json:"list"`
	// Edits are the corrections made by hand that this reader sees applied.
	Edits   []c4.Edit `json:"edits"`
	CanEdit bool      `json:"can_edit"`
}

// c4Model is the C4 model of the workspace as this reader may see it, with
// the corrections made by hand laid over it.
func (s *Server) c4Model(ctx context.Context, name string, wsID int64, l *Loaded) (c4.Model, []c4.Edit, error) {
	m := c4.Build(name, l.Result.Repos, l.Result.Topology, l.Result.Flows)
	stored, err := s.Store.C4Edits(ctx, wsID)
	if err != nil {
		return m, nil, err
	}
	edits := make([]c4.Edit, 0, len(stored))
	for _, e := range stored {
		ed := c4.Edit{Kind: e.Kind, Target: e.Target, To: e.To, Text: e.Text, By: e.By}
		// only those whose elements this reader has
		if !m.Has(ed.Target) || ed.Kind == c4.EditRel && !m.Has(ed.To) {
			continue
		}
		edits = append(edits, ed)
	}
	m.Apply(edits)
	return m, edits, nil
}

type c4EditReq struct {
	Kind   string `json:"kind"`
	Target string `json:"target"`
	To     string `json:"to"`
	Text   string `json:"text"`
	Remove bool   `json:"remove"`
}

// setC4Edit stores a correction of the C4 model (PUT /workspaces/:ws/c4/edits):
// the name of an element, or a relation the code does not show. Only the
// owner of the workspace can; everyone who sees the model sees it marked
// as made by hand.
func (s *Server) setC4Edit(c fiber.Ctx) error {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return err
	}
	u := user(c)
	if w.WS.IsDemo || !w.WS.OwnerID.Valid || w.WS.OwnerID.Int64 != u.ID {
		return fail(fiber.StatusForbidden, "solo el dueño del workspace puede corregir el modelo")
	}
	var req c4EditReq
	if err := json.Unmarshal(c.Body(), &req); err != nil || req.Target == "" || len(req.Target) > 512 || len(req.To) > 512 {
		return fail(fiber.StatusBadRequest, "pedido inválido")
	}
	req.Text = strings.TrimSpace(req.Text)
	if len(req.Text) > 120 || strings.ContainsAny(req.Text, "\n\r\t") {
		return fail(fiber.StatusBadRequest, "el texto admite hasta 120 caracteres en una línea")
	}
	m := c4.Build(w.WS.Name, w.Loaded.Result.Repos, w.Loaded.Result.Topology, w.Loaded.Result.Flows)
	switch req.Kind {
	case c4.EditName:
		req.To = ""
		if !m.Has(req.Target) {
			return fail(fiber.StatusBadRequest, "el modelo no tiene ese elemento")
		}
		if !req.Remove && req.Text == "" {
			return fail(fiber.StatusBadRequest, "falta el nombre")
		}
	case c4.EditRel:
		if !m.HasTop(req.Target) || !m.HasTop(req.To) || req.Target == req.To {
			return fail(fiber.StatusBadRequest, "la relación une dos elementos distintos del nivel de contenedores")
		}
	default:
		return fail(fiber.StatusBadRequest, "tipo de corrección desconocido")
	}
	var err error
	if req.Remove {
		err = s.Store.DeleteC4Edit(c.Context(), w.WS.ID, req.Kind, req.Target, req.To)
	} else {
		err = s.Store.SetC4Edit(c.Context(), w.WS.ID, store.C4Edit{Kind: req.Kind, Target: req.Target, To: req.To, Text: req.Text}, u.ID)
	}
	if err != nil {
		return err
	}
	return c.JSON(fiber.Map{"ok": true})
}

type c4Container struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Components int    `json:"components"`
}

// c4 serves the three C4 levels of the workspace.
func (s *Server) c4(c fiber.Ctx) error {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return err
	}
	m, edits, err := s.c4Model(c.Context(), w.WS.Name, w.WS.ID, w.Loaded)
	if err != nil {
		return err
	}
	u := user(c)
	out := c4Views{Context: m.Context().Graph(), Containers: m.ContainersView().Graph(), Components: map[string]graph.Topology{}, List: []c4Container{},
		Edits: edits, CanEdit: !w.WS.IsDemo && w.WS.OwnerID.Valid && w.WS.OwnerID.Int64 == u.ID}
	for _, ct := range m.Containers() {
		if n := len(m.Components[ct.ID]); n > 0 {
			out.Components[ct.ID] = m.ComponentsOf(ct.ID).Graph()
			out.List = append(out.List, c4Container{ID: ct.ID, Name: ct.Name, Components: n})
		}
	}
	return c.JSON(out)
}

// c4Export writes the model as Structurizr DSL or as a Mermaid C4 diagram of
// one level.
func c4Export(c fiber.Ctx, m c4.Model, slug, format string) error {
	switch format {
	case "structurizr", "dsl":
		c.Set("Content-Type", "text/plain; charset=utf-8")
		c.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="c4-%s.dsl"`, slugify(slug)))
		return c.SendString(m.Structurizr())
	case "mermaid":
		level, container := c.Query("level", c4.LevelContainers), c.Query("container")
		if level == c4.LevelComponents {
			if _, ok := m.Element(container); !ok || len(m.Components[container]) == 0 {
				return fail(fiber.StatusNotFound, "el contenedor no existe o no tiene componentes")
			}
		}
		c.Set("Content-Type", "text/plain; charset=utf-8")
		c.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="c4-%s-%s.mmd"`, level, slugify(slug)))
		return c.SendString(m.Mermaid(level, container))
	case "svg":
		// The level as it is drawn on screen (the PNG is rasterized from it
		// in the browser).
		level, container := c.Query("level", c4.LevelContainers), c.Query("container")
		var v c4.View
		title := "C4 · Contenedores"
		switch level {
		case c4.LevelContext:
			v, title = m.Context(), "C4 · Contexto del sistema"
		case c4.LevelComponents:
			el, ok := m.Element(container)
			if !ok || len(m.Components[container]) == 0 {
				return fail(fiber.StatusNotFound, "el contenedor no existe o no tiene componentes")
			}
			v, title = m.ComponentsOf(container), "C4 · Componentes de "+el.Name
		default:
			level, v = c4.LevelContainers, m.ContainersView()
		}
		d := topologyDiagram(v.Graph())
		d.Title = title
		c.Set("Content-Type", "image/svg+xml")
		c.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="c4-%s-%s.svg"`, level, slugify(slug)))
		return c.SendString(SVG(d))
	}
	return fail(fiber.StatusBadRequest, "formato no soportado: usa format=structurizr, format=mermaid o format=svg")
}
