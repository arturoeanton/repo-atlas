package c4

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/graph"
)

var idRe = regexp.MustCompile(`[^A-Za-z0-9]+`)

// ident turns an element id into an identifier both DSLs accept.
func ident(id string) string {
	s := strings.Trim(idRe.ReplaceAllString(id, "_"), "_")
	if s == "" || s[0] >= '0' && s[0] <= '9' {
		s = "e_" + s
	}
	return s
}

func quote(s string) string {
	return `"` + strings.NewReplacer(`"`, `'`, "\n", " ", "\r", " ").Replace(s) + `"`
}

func relText(r Rel) string {
	if r.Declared {
		// in every export too: it is not something the code shows
		if r.Label != "" {
			return r.Label + " (declarada)"
		}
		return "declarada"
	}
	if r.Label != "" {
		return r.Label
	}
	if r.Async {
		return "publica"
	}
	return "usa"
}

// Structurizr renders the model as a Structurizr DSL workspace: one software
// system with its containers and components, the people and the external
// systems, and the three views.
func (m Model) Structurizr() string {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	sys := ident("sys_" + m.Name)
	w("workspace %s %s {", quote(m.Name), quote("Modelo C4 generado por RepoAtlas a partir del código"))
	w("    !identifiers hierarchical")
	w("")
	w("    model {")
	path := map[string]string{} // element id -> DSL identifier
	for _, e := range m.Elements {
		switch e.Kind {
		case Person:
			path[e.ID] = ident(e.ID)
			w("        %s = person %s %s", ident(e.ID), quote(e.Name), quote(e.Desc))
		case External:
			path[e.ID] = ident(e.ID)
			w("        %s = softwareSystem %s %s {", ident(e.ID), quote(e.Name), quote(e.Desc))
			w("            tags \"External\"")
			w("        }")
		}
	}
	w("        %s = softwareSystem %s {", sys, quote(m.Name))
	for _, e := range m.Elements {
		tag := ""
		switch e.Kind {
		case Container:
		case Store:
			tag = "Database"
		case Queue:
			tag = "Queue"
		default:
			continue
		}
		id := ident(e.ID)
		path[e.ID] = sys + "." + id
		w("            %s = container %s %s %s {", id, quote(e.Name), quote(e.Desc), quote(e.Tech))
		if tag != "" {
			w("                tags %s", quote(tag))
		}
		for _, c := range m.Components[e.ID] {
			path[c.ID] = sys + "." + id + "." + ident(c.ID)
			w("                %s = component %s %s %s", ident(c.ID), quote(c.Name), quote(c.Desc), quote(c.Tech))
		}
		w("            }")
	}
	w("        }")
	w("")
	rel := func(r Rel) {
		f, t := path[r.From], path[r.To]
		if f == "" || t == "" {
			return
		}
		w("        %s -> %s %s %s", f, t, quote(relText(r)), quote(r.Tech))
	}
	for _, r := range m.Rels {
		rel(r)
	}
	for _, c := range m.Containers() {
		for _, r := range m.CompRels[c.ID] {
			rel(r)
		}
	}
	w("    }")
	w("")
	w("    views {")
	w("        systemContext %s \"Contexto\" {", sys)
	w("            include *")
	w("            autoLayout lr")
	w("        }")
	w("        container %s \"Contenedores\" {", sys)
	w("            include *")
	w("            autoLayout lr")
	w("        }")
	for _, c := range m.Containers() {
		if len(m.Components[c.ID]) == 0 {
			continue
		}
		w("        component %s %s {", path[c.ID], quote("Componentes_"+ident(c.ID)))
		w("            include *")
		w("            autoLayout lr")
		w("        }")
	}
	w("        styles {")
	w("            element \"Person\" {")
	w("                shape Person")
	w("            }")
	w("            element \"Database\" {")
	w("                shape Cylinder")
	w("            }")
	w("            element \"Queue\" {")
	w("                shape Pipe")
	w("            }")
	w("            element \"External\" {")
	w("                background #999999")
	w("            }")
	w("        }")
	w("    }")
	w("}")
	return b.String()
}

// Level names of the Mermaid export and the views.
const (
	LevelContext    = "context"
	LevelContainers = "containers"
	LevelComponents = "components"
)

// Mermaid renders one level as a Mermaid C4 diagram. For the components
// level, container is the id of the container to open.
func (m Model) Mermaid(level, container string) string {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	rel := func(r Rel) {
		w("    Rel(%s, %s, %s, %s)", ident(r.From), ident(r.To), quote(relText(r)), quote(r.Tech))
	}
	box := func(e Element, indent string) {
		switch e.Kind {
		case Person:
			w("%sPerson(%s, %s, %s)", indent, ident(e.ID), quote(e.Name), quote(e.Desc))
		case External:
			w("%sSystem_Ext(%s, %s, %s)", indent, ident(e.ID), quote(e.Name), quote(e.Desc))
		case Container:
			w("%sContainer(%s, %s, %s, %s)", indent, ident(e.ID), quote(e.Name), quote(e.Tech), quote(e.Desc))
		case Store:
			w("%sContainerDb(%s, %s, %s, %s)", indent, ident(e.ID), quote(e.Name), quote(e.Tech), quote(e.Desc))
		case Queue:
			w("%sContainerQueue(%s, %s, %s, %s)", indent, ident(e.ID), quote(e.Name), quote(e.Tech), quote(e.Desc))
		case Component:
			w("%sComponent(%s, %s, %s, %s)", indent, ident(e.ID), quote(e.Name), quote(e.Tech), quote(e.Desc))
		}
	}
	switch level {
	case LevelContext:
		v := m.Context()
		w("C4Context")
		w("    title Contexto · %s", m.Name)
		for _, e := range v.Elements {
			if e.Kind == System {
				w("    System(%s, %s, %s)", ident(e.ID), quote(e.Name), quote(e.Desc))
			} else {
				box(e, "    ")
			}
		}
		for _, r := range v.Rels {
			rel(r)
		}
	case LevelComponents:
		v := m.ComponentsOf(container)
		c, _ := m.Element(container)
		w("C4Component")
		w("    title Componentes · %s", c.Name)
		w("    Container_Boundary(%s, %s) {", ident(container), quote(c.Name))
		for _, e := range v.Elements {
			if e.Kind == Component {
				box(e, "        ")
			}
		}
		w("    }")
		for _, e := range v.Elements {
			if e.Kind != Component {
				box(e, "    ")
			}
		}
		for _, r := range v.Rels {
			rel(r)
		}
	default:
		w("C4Container")
		w("    title Contenedores · %s", m.Name)
		for _, e := range m.Elements {
			if e.Kind == Person || e.Kind == External {
				box(e, "    ")
			}
		}
		w("    System_Boundary(%s, %s) {", ident("sys_"+m.Name), quote(m.Name))
		for _, e := range m.Elements {
			if e.Kind == Container || e.Kind == Store || e.Kind == Queue {
				box(e, "        ")
			}
		}
		w("    }")
		for _, r := range m.Rels {
			rel(r)
		}
	}
	return b.String()
}

// View is one level of the model: its boxes and arrows.
type View struct {
	Elements []Element
	Rels     []Rel
}

// Context is level 1: the system as one box, the people and the external
// systems around it.
func (m Model) Context() View {
	v := View{}
	inside := map[string]bool{}
	nc, ns := 0, 0
	for _, e := range m.Elements {
		switch e.Kind {
		case Container:
			inside[e.ID] = true
			nc++
		case Store, Queue:
			inside[e.ID] = true
			ns++
		}
	}
	for _, e := range m.Elements {
		if e.Kind == Person {
			v.Elements = append(v.Elements, e)
		}
	}
	v.Elements = append(v.Elements, Element{ID: systemID, Kind: System, Name: m.Name,
		Desc: fmt.Sprintf("%d contenedores, %d almacenes y colas", nc, ns)})
	for _, e := range m.Elements {
		if e.Kind == External {
			v.Elements = append(v.Elements, e)
		}
	}
	ix := map[string]int{}
	for _, r := range m.Rels {
		f, t := r.From, r.To
		if inside[f] {
			f = systemID
		}
		if inside[t] {
			t = systemID
		}
		r.From, r.To = f, t
		addRel(&v.Rels, ix, r)
	}
	return v
}

// ContainersView is level 2.
func (m Model) ContainersView() View { return View{Elements: m.Elements, Rels: m.Rels} }

// ComponentsOf is level 3 for one container: its components and the
// elements outside it they reach.
func (m Model) ComponentsOf(container string) View {
	v := View{Elements: append([]Element(nil), m.Components[container]...), Rels: m.CompRels[container]}
	seen := map[string]bool{}
	for _, e := range v.Elements {
		seen[e.ID] = true
	}
	var outside []string
	for _, r := range v.Rels {
		if !seen[r.To] {
			seen[r.To] = true
			outside = append(outside, r.To)
		}
	}
	sort.Strings(outside)
	for _, id := range outside {
		if e, ok := m.Element(id); ok {
			v.Elements = append(v.Elements, e)
		}
	}
	return v
}

// Graph draws a view with the topology's own shapes, so the map can show any
// level: containers and components as services, stores and queues as
// infrastructure, people and external systems as external.
func (v View) Graph() graph.Topology {
	t := graph.Topology{Nodes: []graph.Node{}, Edges: []graph.Edge{}}
	label := map[string]string{}
	for _, e := range v.Elements {
		label[e.ID] = e.Name
	}
	for _, e := range v.Elements {
		n := graph.Node{ID: e.ID, Label: e.Name, Repo: e.Repo, Inputs: []string{}, Outputs: []string{}, Evidence: e.Evidence, Findings: []model.Finding{}}
		sub := []string{}
		switch e.Kind {
		case Person:
			n.Kind, sub = "external", []string{"Persona"}
		case External:
			n.Kind, sub = "external", []string{"Sistema externo"}
		case Store, Queue:
			n.Kind = "infra"
			if e.Tech != e.Name {
				sub = append(sub, e.Tech)
			}
			if e.Desc != "" {
				sub = append(sub, e.Desc)
			} else if e.Kind == Store {
				sub = append(sub, "almacén")
			} else {
				sub = append(sub, "cola")
			}
		case System:
			n.Kind, sub = "repo", []string{"Sistema", e.Desc}
		case Component:
			n.Kind, sub = "repo", []string{e.Tech, e.Desc}
		default:
			n.Kind, sub = "repo", []string{e.Tech, e.Desc}
		}
		if e.CodeName != "" {
			by := "renombrado a mano"
			if e.EditedBy != "" {
				by = "renombrado por " + e.EditedBy
			}
			sub = append(sub, by+" · en el código: "+e.CodeName)
		}
		var parts []string
		var pieces []string
		for _, s := range sub {
			pieces = append(pieces, strings.Split(s, " · ")...)
		}
		for _, s := range pieces {
			if s != "" && !contains(parts, s) && !said(parts, s) {
				parts = append(parts, s)
			}
		}
		n.Subtitle = strings.Join(parts, " · ")
		if n.Evidence == nil {
			n.Evidence = []model.Evidence{}
		}
		t.Nodes = append(t.Nodes, n)
	}
	node := map[string]*graph.Node{}
	for i := range t.Nodes {
		node[t.Nodes[i].ID] = &t.Nodes[i]
	}
	for i, r := range v.Rels {
		if node[r.From] == nil || node[r.To] == nil {
			continue
		}
		kind := graph.EdgeSync
		if r.Async {
			kind = graph.EdgeAsync
		}
		ev := r.Evidence
		if ev == nil {
			ev = []model.Evidence{}
		}
		edge := graph.Edge{ID: fmt.Sprintf("c4-%d", i), From: r.From, To: r.To, Kind: kind, Protocol: r.Tech, Label: relText(r), Confidence: model.ConfHigh, Evidence: ev}
		if r.Declared {
			edge.Confidence, edge.Notes = model.ConfDeclared, []string{declaredNote(r)}
		}
		t.Edges = append(t.Edges, edge)
		verb := relText(r)
		node[r.From].Outputs = append(node[r.From].Outputs, verb+" → "+label[r.To])
		node[r.To].Inputs = append(node[r.To].Inputs, label[r.From]+": "+verb)
	}
	return t
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

// said reports whether every word of s is already in the parts: after
// «TypeScript, React», «TypeScript» and «React» add nothing.
func said(parts []string, s string) bool {
	have := map[string]bool{}
	for _, p := range parts {
		for _, w := range strings.FieldsFunc(strings.ToLower(p), func(r rune) bool { return r == ' ' || r == ',' }) {
			have[w] = true
		}
	}
	ws := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return r == ' ' || r == ',' })
	for _, w := range ws {
		if !have[w] {
			return false
		}
	}
	return len(ws) > 0
}
