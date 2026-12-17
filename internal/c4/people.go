package c4

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/symbols"
)

// maxRoles bounds the people drawn from the roles of the code.
const maxRoles = 8

var (
	// annotations whose arguments are role names
	roleAnnRe = regexp.MustCompile(`^(?:Authorize|RolesAllowed|Secured|Roles|HasRoles?|RequireRoles?|PreAuthorize|PostAuthorize)$`)
	// «hasRole('ADMIN')», «hasAnyRole("A", "B")» of a Spring expression
	hasRoleRe = regexp.MustCompile(`has(?:Any)?Role\(([^)]*)\)`)
	roleRe    = regexp.MustCompile(`^[A-Za-z][\w-]{1,39}$`)
	// a route other systems call to notify
	webhookRe = regexp.MustCompile(`(?i)(?:^|/)(?:webhooks?|ipn)(?:/|$)`)
)

// rolesOf are the role names an annotation asks for, as the code writes
// them: [Authorize(Roles = "Admin,Ops")], @RolesAllowed({"ADMIN"}),
// @Secured("ROLE_ADMIN"), @PreAuthorize("hasRole('ADMIN')"),
// @Roles(Role.Admin).
func rolesOf(a model.Annotation) []string {
	if !roleAnnRe.MatchString(a.Name) {
		return nil
	}
	var out []string
	add := func(s string) {
		s = strings.TrimPrefix(strings.Trim(strings.TrimSpace(s), `"'{}[] `), "ROLE_")
		if roleRe.MatchString(s) {
			out = append(out, s)
		}
	}
	for _, x := range a.Args {
		switch {
		case a.Name == "Authorize":
			// only its named «Roles»: the first argument is a policy
			if x.Key == "Roles" && x.Kind == "string" {
				for _, r := range strings.Split(x.Value, ",") {
					add(r)
				}
			}
		case a.Name == "PreAuthorize" || a.Name == "PostAuthorize":
			for _, m := range hasRoleRe.FindAllStringSubmatch(x.Value, -1) {
				for _, r := range strings.Split(m[1], ",") {
					add(r)
				}
			}
		case x.Kind == "string":
			add(x.Value)
		case x.Kind == "list":
			for _, r := range strings.Split(x.Value, ",") {
				add(r)
			}
		case x.Kind == "ident":
			// Role.Admin: the member of an enum of roles
			if i := strings.LastIndex(x.Value, "."); i > 0 && strings.Contains(strings.ToLower(x.Value[:i]), "role") {
				add(x.Value[i+1:])
			}
		}
	}
	return out
}

// a call that checks the role of whoever is calling
var roleCallRe = regexp.MustCompile(`^(?i:(?:require|has|need|with|check|allow)_?(?:any_?)?roles?)$`)

// roleIdent is the role a constant names: Role.Admin, core.RoleDoctor,
// RoleAdmin, ROLE_ADMIN. Any other identifier is a variable, not a role.
func roleIdent(v string) string {
	last := v
	if i := strings.LastIndex(v, "."); i >= 0 {
		last = v[i+1:]
		if strings.Contains(strings.ToLower(v[:i]), "role") && !strings.HasPrefix(last, "Role") {
			return last
		}
	}
	for _, pre := range []string{"ROLE_", "Role"} {
		if r := strings.TrimPrefix(last, pre); r != last && r != "" && (pre == "ROLE_" || r[0] >= 'A' && r[0] <= 'Z') {
			return r
		}
	}
	return ""
}

// callRoles are the roles a call asks for: RequireRole(core.RoleDoctor),
// id.HasRole(RoleAdmin, RoleAuditor), requireRole("admin").
func callRoles(c model.Call) []string {
	if !roleCallRe.MatchString(c.Name) {
		return nil
	}
	var out []string
	for _, x := range c.Args {
		r := ""
		switch x.Kind {
		case "string":
			r = strings.TrimPrefix(strings.TrimSpace(x.Value), "ROLE_")
		case "ident":
			r = roleIdent(x.Value)
		}
		if roleRe.MatchString(r) {
			out = append(out, r)
		}
	}
	return out
}

// people adds who the code itself names: a person per role its entries
// ask for, and the systems that notify it through a webhook.
func (b *builder) people(repos []model.RepoResult) {
	type use struct {
		name string
		to   map[string]model.Evidence
		n    int
	}
	roles := map[string]*use{}
	note := func(repo, c, p string, line int, names []string) {
		for _, name := range names {
			// «DBSupervisor» and «db_supervisor» are one role
			k := strings.NewReplacer("_", "", "-", "").Replace(strings.ToLower(name))
			if roles[k] == nil {
				roles[k] = &use{name: name, to: map[string]model.Evidence{}}
			}
			u := roles[k]
			u.n++
			if _, ok := u.to[c]; !ok {
				u.to[c] = model.Evidence{Repo: repo, Path: p, Line: line}
			}
		}
	}
	for _, r := range repos {
		for _, a := range r.Facts.Annotations {
			if symbols.IsTestPath(a.Path) {
				continue
			}
			c := b.containerOf(r.Repo.Name, a.Path)
			if c == "" {
				continue
			}
			note(r.Repo.Name, c, a.Path, a.Line, rolesOf(a))
		}
		for _, cl := range r.Facts.Calls {
			if !roleCallRe.MatchString(cl.Name) || symbols.IsTestPath(cl.Path) {
				continue
			}
			if c := b.containerOf(r.Repo.Name, cl.Path); c != "" {
				note(r.Repo.Name, c, cl.Path, cl.Line, callRoles(cl))
			}
		}
	}
	keys := make([]string, 0, len(roles))
	for k := range roles {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if roles[keys[i]].n != roles[keys[j]].n {
			return roles[keys[i]].n > roles[keys[j]].n
		}
		return keys[i] < keys[j]
	})
	if len(keys) > maxRoles {
		keys = keys[:maxRoles]
	}
	var ppl []Element
	for _, k := range keys {
		u := roles[k]
		id := "person:role:" + k
		el := Element{ID: id, Kind: Person, Name: u.name, Desc: fmt.Sprintf("Rol que el código exige en %d lugares", u.n)}
		if u.n == 1 {
			el.Desc = "Rol que el código exige en 1 lugar"
		}
		cs := make([]string, 0, len(u.to))
		for c := range u.to {
			cs = append(cs, c)
		}
		sort.Strings(cs)
		for _, c := range cs {
			ev := u.to[c]
			el.Evidence = append(el.Evidence, ev)
			addRel(&b.m.Rels, b.relIx, Rel{From: id, To: c, Label: "usa con el rol " + u.name, Tech: "HTTPS", Evidence: []model.Evidence{ev}})
		}
		b.have[id] = true
		ppl = append(ppl, el)
	}
	b.m.Elements = append(ppl, b.m.Elements...)

	// Whoever calls a webhook is a system outside the workspace.
	for _, r := range repos {
		for _, e := range r.Entries {
			if e.Kind != model.EntryHTTP || !webhookRe.MatchString(e.Route) || symbols.IsTestPath(e.Evidence.Path) {
				continue
			}
			c := b.containerOf(r.Repo.Name, e.Evidence.Path)
			if c == "" {
				continue
			}
			id := "ext:webhook:" + c
			b.add(Element{ID: id, Kind: External, Name: "Emisor de webhooks", Desc: "Sistema externo que notifica a " + strings.TrimPrefix(c, "c:"),
				Evidence: []model.Evidence{e.Evidence}})
			addRel(&b.m.Rels, b.relIx, Rel{From: id, To: c, Label: strings.TrimSpace(e.Method + " " + e.Route), Tech: "HTTPS", Evidence: []model.Evidence{e.Evidence}})
		}
	}
}
