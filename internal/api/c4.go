package api

import (
	"fmt"

	"github.com/gofiber/fiber/v3"

	"github.com/arturoeanton/repo-atlas/internal/c4"
	"github.com/arturoeanton/repo-atlas/internal/graph"
)

// c4Views is the C4 model of a workspace, each level drawn as a graph.
type c4Views struct {
	Context    graph.Topology            `json:"context"`
	Containers graph.Topology            `json:"containers"`
	Components map[string]graph.Topology `json:"components"`
	// List names the containers that have components, for the picker.
	List []c4Container `json:"list"`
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
	r := w.Loaded.Result
	m := c4.Build(w.WS.Name, r.Repos, r.Topology, r.Flows)
	out := c4Views{Context: m.Context().Graph(), Containers: m.ContainersView().Graph(), Components: map[string]graph.Topology{}, List: []c4Container{}}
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
