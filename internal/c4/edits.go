package c4

import "strings"

// Kinds of edit.
const (
	EditName = "name"
	EditRel  = "rel"
)

// Edit is a correction a person made to the model: the name of an element,
// or a relation between two elements that the code cannot show.
type Edit struct {
	Kind   string `json:"kind"`
	Target string `json:"target"`
	To     string `json:"to,omitempty"`
	Text   string `json:"text"`
	By     string `json:"by,omitempty"`
}

// Apply lays the edits over what the analysis read. Nothing is replaced
// silently: a renamed element keeps the name the code gives it, and a
// declared relation says who declared it. An edit of an element the model
// does not have (a repo that left the workspace, or that this reader may
// not see) is left out.
func (m *Model) Apply(edits []Edit) {
	if len(edits) == 0 {
		return
	}
	level := map[string]bool{}
	for _, e := range m.Elements {
		level[e.ID] = true
	}
	rename := func(e *Element, ed Edit) {
		if name := strings.TrimSpace(ed.Text); name != "" && name != e.Name {
			e.CodeName, e.Name, e.EditedBy = e.Name, name, ed.By
		}
	}
	for _, ed := range edits {
		switch ed.Kind {
		case EditName:
			for i := range m.Elements {
				if m.Elements[i].ID == ed.Target {
					rename(&m.Elements[i], ed)
				}
			}
			for c := range m.Components {
				for i := range m.Components[c] {
					if m.Components[c][i].ID == ed.Target {
						rename(&m.Components[c][i], ed)
					}
				}
			}
		case EditRel:
			if !level[ed.Target] || !level[ed.To] || ed.Target == ed.To {
				continue
			}
			m.Rels = append(m.Rels, Rel{From: ed.Target, To: ed.To, Label: strings.TrimSpace(ed.Text), Declared: true, DeclaredBy: ed.By})
		}
	}
}

// declaredNote is what a declared relation says of itself.
func declaredNote(r Rel) string {
	if r.DeclaredBy != "" {
		return "declarada por " + r.DeclaredBy + ": el código no la muestra"
	}
	return "declarada a mano: el código no la muestra"
}

// HasTop reports whether the container level has the element.
func (m Model) HasTop(id string) bool {
	_, ok := m.Element(id)
	return ok
}

// Has reports whether the model has the element, at any level.
func (m Model) Has(id string) bool {
	if m.HasTop(id) {
		return true
	}
	for _, cs := range m.Components {
		for _, c := range cs {
			if c.ID == id {
				return true
			}
		}
	}
	return false
}
