package c4

import (
	"strings"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/flows"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/graph"
)

func TestRolesOf(t *testing.T) {
	str := func(v string) model.Arg { return model.Arg{Kind: "string", Value: v} }
	for _, c := range []struct {
		a    model.Annotation
		want string
	}{
		{model.Annotation{Name: "Authorize", Args: []model.Arg{{Key: "Policy", Kind: "string", Value: "CanPay"}, {Key: "Roles", Kind: "string", Value: "Admin, Ops"}}}, "Admin,Ops"},
		{model.Annotation{Name: "Authorize", Args: []model.Arg{str("CanPay")}}, ""}, // a policy, not a role
		{model.Annotation{Name: "RolesAllowed", Args: []model.Arg{{Kind: "list", Value: `{"ADMIN", "AUDIT"}`}}}, "ADMIN,AUDIT"},
		{model.Annotation{Name: "Secured", Args: []model.Arg{str("ROLE_ADMIN")}}, "ADMIN"},
		{model.Annotation{Name: "PreAuthorize", Args: []model.Arg{str("hasAnyRole('ADMIN','OPS') and #id == principal.id")}}, "ADMIN,OPS"},
		{model.Annotation{Name: "PreAuthorize", Args: []model.Arg{str("isAuthenticated()")}}, ""},
		{model.Annotation{Name: "Roles", Args: []model.Arg{str("admin"), {Kind: "ident", Value: "Role.Editor"}, {Kind: "ident", Value: "config.name"}}}, "admin,Editor"},
		{model.Annotation{Name: "Get", Args: []model.Arg{str("admin")}}, ""},
	} {
		if got := strings.Join(rolesOf(c.a), ","); got != c.want {
			t.Errorf("%s %+v: %q, want %q", c.a.Name, c.a.Args, got, c.want)
		}
	}
}

// The people of the model are the roles the code asks for, and whoever
// calls a webhook is a system outside it.
func TestPeopleFromRolesAndWebhooks(t *testing.T) {
	api := model.RepoResult{Repo: model.RepoRef{Name: "api"},
		Entries: []model.Entry{
			{Kind: model.EntryHTTP, Method: "GET", Route: "/orders", Evidence: ev("Orders.cs")},
			{Kind: model.EntryHTTP, Method: "POST", Route: "/webhooks/payments", Evidence: model.Evidence{Repo: "api", Path: "Hooks.cs", Line: 9}},
		},
		Facts: model.Facts{Annotations: []model.Annotation{
			{Name: "Authorize", Path: "Orders.cs", Line: 4, Args: []model.Arg{{Key: "Roles", Kind: "string", Value: "Admin"}}},
			{Name: "Authorize", Path: "Admin.cs", Line: 7, Args: []model.Arg{{Key: "Roles", Kind: "string", Value: "Admin,Auditor"}}},
			{Name: "Authorize", Path: "tests/AdminTests.cs", Line: 3, Args: []model.Arg{{Key: "Roles", Kind: "string", Value: "Fake"}}},
		}, Calls: []model.Call{{Name: "HasRole", Path: "Audit.cs", Line: 12, Args: []model.Arg{{Kind: "string", Value: "auditor"}, {Kind: "ident", Value: "role"}}}}}}
	topo := graph.Topology{Nodes: []graph.Node{{ID: "repo:api", Kind: "repo", Label: "api", Repo: "api"}}}
	m := Build("Shop", []model.RepoResult{api}, topo, []flows.Flow{})
	var els, rels []string
	for _, e := range m.Elements {
		if e.Kind == Person || e.Kind == External {
			els = append(els, e.Kind+" "+e.Name+" · "+e.Desc)
		}
	}
	for _, r := range m.Rels {
		rels = append(rels, r.From+" -> "+r.To+" ["+r.Label+"]")
	}
	wantEls := "person Admin · Rol que el código exige en 2 lugares|person Auditor · Rol que el código exige en 2 lugares|person Usuario · Persona o cliente que usa el sistema|external Emisor de webhooks · Sistema externo que notifica a api"
	if got := strings.Join(els, "|"); got != wantEls {
		t.Errorf("elements:\n %s\nwant\n %s", got, wantEls)
	}
	wantRels := "person:user -> c:api [usa]|person:role:admin -> c:api [usa con el rol Admin]|person:role:auditor -> c:api [usa con el rol Auditor]|ext:webhook:c:api -> c:api [POST /webhooks/payments]"
	if got := strings.Join(rels, "|"); got != wantRels {
		t.Errorf("relations:\n %s\nwant\n %s", got, wantRels)
	}
	// the context view keeps them around the system
	ctx := m.Context()
	n := 0
	for _, e := range ctx.Elements {
		if e.Kind == Person || e.Kind == External {
			n++
		}
	}
	if n != 4 {
		t.Errorf("context: %d people and external systems, want 4", n)
	}
}

func TestCallRoles(t *testing.T) {
	id := func(v string) model.Arg { return model.Arg{Kind: "ident", Value: v} }
	for _, c := range []struct {
		c    model.Call
		want string
	}{
		{model.Call{Name: "RequireRole", Args: []model.Arg{id("core.RoleDoctor")}}, "Doctor"},
		{model.Call{Name: "HasRole", Args: []model.Arg{id("RoleAdmin"), id("RoleDBSupervisor")}}, "Admin,DBSupervisor"},
		{model.Call{Name: "requireRole", Args: []model.Arg{{Kind: "string", Value: "admin"}, id("Role.Editor")}}, "admin,Editor"},
		{model.Call{Name: "require_roles", Args: []model.Arg{id("ROLE_OPS")}}, "OPS"},
		{model.Call{Name: "RequireRole", Args: []model.Arg{id("role"), id("roles"), id("u.Role")}}, ""}, // variables
		{model.Call{Name: "GetRole", Args: []model.Arg{{Kind: "string", Value: "admin"}}}, ""},
	} {
		if got := strings.Join(callRoles(c.c), ","); got != c.want {
			t.Errorf("%s %+v: %q, want %q", c.c.Name, c.c.Args, got, c.want)
		}
	}
}

// A correction made by hand never passes for something the code shows.
func TestApplyEdits(t *testing.T) {
	m := Model{Name: "Shop",
		Elements:   []Element{{ID: "c:a", Kind: Container, Name: "a"}, {ID: "c:b", Kind: Container, Name: "b"}},
		Components: map[string][]Element{"c:a": {{ID: "cmp:a:Svc", Kind: Component, Name: "Svc", Parent: "c:a"}}},
	}
	m.Apply([]Edit{
		{Kind: EditName, Target: "c:a", Text: " Pedidos ", By: "ana"},
		{Kind: EditName, Target: "cmp:a:Svc", Text: "Servicio de pedidos"},
		{Kind: EditName, Target: "c:b", Text: "b"},    // the same name: nothing to say
		{Kind: EditName, Target: "c:gone", Text: "X"}, // not in the model
		{Kind: EditRel, Target: "c:a", To: "c:b", Text: "factura", By: "ana"},
		{Kind: EditRel, Target: "c:a", To: "c:gone", Text: "x"},
		{Kind: EditRel, Target: "c:a", To: "c:a", Text: "x"},
		{Kind: EditRel, Target: "cmp:a:Svc", To: "c:b", Text: "x"}, // only between the container level
	})
	if e := m.Elements[0]; e.Name != "Pedidos" || e.CodeName != "a" || e.EditedBy != "ana" {
		t.Errorf("renamed container: %+v", e)
	}
	if e := m.Elements[1]; e.CodeName != "" {
		t.Errorf("unchanged name marked as edited: %+v", e)
	}
	if e := m.Components["c:a"][0]; e.Name != "Servicio de pedidos" || e.CodeName != "Svc" {
		t.Errorf("renamed component: %+v", e)
	}
	if len(m.Rels) != 1 || !m.Rels[0].Declared || m.Rels[0].DeclaredBy != "ana" {
		t.Fatalf("relations: %+v", m.Rels)
	}
	g := m.ContainersView().Graph()
	if n := g.Nodes[0]; n.Label != "Pedidos" || !strings.Contains(n.Subtitle, "renombrado por ana · en el código: a") {
		t.Errorf("node: %s | %s", n.Label, n.Subtitle)
	}
	if e := g.Edges[0]; e.Confidence != model.ConfDeclared || e.Label != "factura (declarada)" || len(e.Notes) != 1 || !strings.Contains(e.Notes[0], "declarada por ana") {
		t.Errorf("edge: %+v", e)
	}
	if dsl := m.Structurizr(); !strings.Contains(dsl, "factura (declarada)") || !strings.Contains(dsl, "Pedidos") {
		t.Errorf("Structurizr without the edits")
	}
}

// The subtitle of a box does not repeat what it already says.
func TestSubtitleWithoutRepeats(t *testing.T) {
	v := View{Elements: []Element{
		{ID: "c:web", Kind: Container, Name: "web", Tech: "TypeScript, React", Desc: "TypeScript"},
		{ID: "c:api", Kind: Container, Name: "api", Tech: "Go 1.23, chi · Go", Desc: "6 rutas"},
	}}
	g := v.Graph()
	if got := g.Nodes[0].Subtitle + "|" + g.Nodes[1].Subtitle; got != "TypeScript, React|Go 1.23, chi · 6 rutas" {
		t.Errorf("subtitles: %s", got)
	}
}
