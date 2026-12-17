// Package c4 turns the analysis into a C4 model: the system context, its
// containers and the components of each container. Every element and
// relation comes from what the other stages read in the code: the
// deployable units of each repo, the stores and brokers it reaches, the
// external systems it calls, and the components the sequence flows cross.
package c4

import (
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/flows"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/sdk"
	"github.com/arturoeanton/repo-atlas/internal/graph"
)

// Element kinds.
const (
	Person    = "person"
	System    = "system"
	External  = "external"
	Container = "container"
	Store     = "store"
	Queue     = "queue"
	Component = "component"
)

// UnreachedNote is what a component no analyzed flow crosses says of itself.
const UnreachedNote = "ningún flujo analizado lo cruza"

// Element is a box of a C4 diagram.
type Element struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Tech   string `json:"tech,omitempty"`
	Desc   string `json:"desc,omitempty"`
	Repo   string `json:"repo,omitempty"`
	Parent string `json:"parent,omitempty"` // the container of a component
	// Unreached marks a component of the code no analyzed flow crosses: it
	// is there, but no entry point was followed into it.
	Unreached bool `json:"unreached,omitempty"`
	// CodeName is the name the code gives an element a person renamed, and
	// EditedBy who renamed it.
	CodeName string `json:"code_name,omitempty"`
	EditedBy string `json:"edited_by,omitempty"`
	// Node is the topology node the element comes from (repo:…, infra:…, ext:…).
	Node     string           `json:"node,omitempty"`
	Evidence []model.Evidence `json:"evidence,omitempty"`
}

// Rel is an arrow between two elements.
type Rel struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Label string `json:"label"`
	Tech  string `json:"tech,omitempty"`
	Async bool   `json:"async,omitempty"`
	// Declared marks a relation a person added: the code does not show it.
	Declared   bool             `json:"declared,omitempty"`
	DeclaredBy string           `json:"declared_by,omitempty"`
	Evidence   []model.Evidence `json:"evidence,omitempty"`
}

// Model is the C4 model of a workspace.
type Model struct {
	Name string `json:"name"`
	// Elements of the container level: people, containers, stores, queues
	// and external systems.
	Elements []Element `json:"elements"`
	Rels     []Rel     `json:"rels"`
	// Components and their relations, per container.
	Components map[string][]Element `json:"components"`
	CompRels   map[string][]Rel     `json:"comp_rels"`
}

const (
	personID = "person:user"
	systemID = "system"
	maxComps = 40
)

type builder struct {
	m      Model
	have   map[string]bool
	relIx  map[string]int
	units  map[string][]unit // repo -> containers
	byRepo map[string]model.RepoResult
}

type unit struct {
	id, dir string
	weight  int
	dep     model.Deployable
}

func (b *builder) add(e Element) {
	if !b.have[e.ID] {
		b.have[e.ID] = true
		b.m.Elements = append(b.m.Elements, e)
	}
}

func addRel(rels *[]Rel, ix map[string]int, r Rel) {
	if r.From == r.To || r.From == "" || r.To == "" {
		return
	}
	k := r.From + "\x00" + r.To + "\x00" + r.Tech
	if i, ok := ix[k]; ok {
		x := &(*rels)[i]
		x.Label = joinLabel(x.Label, r.Label)
		if len(x.Evidence) < 3 {
			x.Evidence = append(x.Evidence, r.Evidence...)
		}
		return
	}
	ix[k] = len(*rels)
	*rels = append(*rels, r)
}

// joinLabel adds what a relation does to what it already says, grouping by
// verb: «publica A, B; consume C».
func joinLabel(have, add string) string {
	if add == "" || have == add {
		return have
	}
	if have == "" {
		return add
	}
	verb, rest, hasVerb := strings.Cut(add, " ")
	groups := strings.Split(have, "; ")
	for i, g := range groups {
		gv, grest, ok := strings.Cut(g, " ")
		if !hasVerb || !ok || gv != verb || (verb != "publica" && verb != "consume") {
			if g == add {
				return have
			}
			continue
		}
		items := strings.Split(grest, ", ")
		for _, it := range items {
			if it == rest {
				return have
			}
		}
		if len(items) >= 4 {
			if items[len(items)-1] != "…" {
				groups[i] = g + ", …"
			}
			return strings.Join(groups, "; ")
		}
		groups[i] = g + ", " + rest
		return strings.Join(groups, "; ")
	}
	if hasVerb && (verb == "publica" || verb == "consume") {
		return have + "; " + add
	}
	if strings.Count(have, ",") >= 2 {
		if strings.HasSuffix(have, "…") {
			return have
		}
		return have + ", …"
	}
	return have + ", " + add
}

func techOf(r model.RepoResult) string {
	parts := []string{}
	if r.Inventory.Runtime != "" {
		parts = append(parts, r.Inventory.Runtime)
	} else if l := graph.PrimaryLang(r); l != "" {
		parts = append(parts, l)
	}
	if len(r.Inventory.Frameworks) > 0 {
		parts = append(parts, r.Inventory.Frameworks[0])
	}
	return strings.Join(parts, ", ")
}

var unitDesc = map[string]string{model.UnitService: "Servicio", model.UnitWorker: "Worker", model.UnitWeb: "Aplicación web", model.UnitApp: "Programa"}

// containerOf is the container of a repo that holds a file: the unit whose
// directory contains it, else the repo's main unit.
func (b *builder) containerOf(repo, file string) string {
	us := b.units[repo]
	if len(us) == 0 {
		return ""
	}
	best := -1
	for i, u := range us {
		if u.dir != "" && file != "" && (file == u.dir || strings.HasPrefix(file, u.dir+"/")) && (best < 0 || len(u.dir) > len(us[best].dir)) {
			best = i
		}
	}
	if best >= 0 {
		return us[best].id
	}
	main := 0
	for i, u := range us {
		if u.weight > us[main].weight {
			main = i
		}
	}
	return us[main].id
}

// Build makes the C4 model of a workspace.
func Build(name string, repos []model.RepoResult, topo graph.Topology, fl []flows.Flow) Model {
	b := &builder{m: Model{Name: name, Components: map[string][]Element{}, CompRels: map[string][]Rel{}}, have: map[string]bool{},
		relIx: map[string]int{}, units: map[string][]unit{}, byRepo: map[string]model.RepoResult{}}
	nodes := map[string]graph.Node{}
	for _, n := range topo.Nodes {
		nodes[n.ID] = n
	}
	// Containers: the deployable units of each repo, or the repo itself.
	for _, r := range repos {
		b.byRepo[r.Repo.Name] = r
		node := graph.RepoNodeID(r.Repo.Name)
		if _, ok := nodes[node]; !ok {
			continue
		}
		if r.Type.Kind == model.KindLibrary && len(r.Entries) == 0 {
			continue // contracts, a shared library: code, not something that runs
		}
		var us []model.Deployable
		for _, u := range r.Units {
			if u.Kind != model.UnitCLI {
				us = append(us, u)
			}
		}
		tech := techOf(r)
		if len(us) < 2 {
			id := "c:" + r.Repo.Name
			desc := nodes[node].Subtitle
			b.units[r.Repo.Name] = []unit{{id: id}}
			b.add(Element{ID: id, Kind: Container, Name: r.Repo.Name, Tech: tech, Desc: desc, Repo: r.Repo.Name, Node: node, Evidence: firstEv(nodes[node].Evidence)})
			continue
		}
		for _, u := range us {
			id := "c:" + r.Repo.Name + "/" + u.Name
			w := 0
			for _, n := range u.Entries {
				w += n
			}
			b.units[r.Repo.Name] = append(b.units[r.Repo.Name], unit{id: id, dir: u.Dir, weight: w, dep: u})
			t := tech
			if u.Lang != "" && !strings.Contains(strings.ToLower(tech), strings.ToLower(u.Lang)) && u.Lang != "csharp" && u.Lang != "go" {
				t = u.Lang
			}
			b.add(Element{ID: id, Kind: Container, Name: u.Name, Tech: t, Desc: unitDesc[u.Kind] + " de " + r.Repo.Name, Repo: r.Repo.Name, Node: node, Evidence: []model.Evidence{u.Evidence}})
		}
	}
	// Stores, queues and external systems.
	for _, n := range topo.Nodes {
		switch n.Kind {
		case "infra":
			kind := Store
			if sdk.CatOf(n.InfraKind) == sdk.CatQueue {
				kind = Queue
			}
			name, desc := n.Label, ""
			if _, nm, ok := strings.Cut(strings.TrimPrefix(n.ID, "infra:"), "/"); ok && !strings.HasPrefix(nm, "@") {
				name = nm
			} else if ok {
				desc = "de " + strings.TrimPrefix(nm, "@")
			}
			b.add(Element{ID: n.ID, Kind: kind, Name: name, Tech: n.Label, Desc: desc, Node: n.ID})
		case "external":
			b.add(Element{ID: n.ID, Kind: External, Name: n.Label, Desc: "Sistema externo", Node: n.ID})
		}
	}
	// Relations. A repo of several programs is read outbound by outbound, so
	// each relation leaves from the program whose code makes it; the rest
	// comes from the topology's edges.
	incoming := map[string]bool{}
	entryAt := map[string]model.Entry{}
	for _, r := range repos {
		for _, e := range r.Entries {
			entryAt[e.ID] = e
		}
	}
	multi := func(repo string) bool { return len(b.units[repo]) >= 2 }
	covered := map[string]bool{} // fromRepo|toRepo with relations read from the code
	for _, r := range repos {
		if len(b.units[r.Repo.Name]) > 0 {
			b.codeRels(r, topo, entryAt, incoming, covered, multi)
		}
	}
	for _, e := range topo.Edges {
		if e.Kind == graph.EdgeDep {
			continue // a code dependency is not a runtime relation
		}
		fromRepo, toRepo := nodes[e.From].Repo, nodes[e.To].Repo
		switch {
		case fromRepo != "" && toRepo == "" && covered[fromRepo+"|"+e.To]:
			continue // its stores, brokers and external systems: read from the code
		case nodes[e.From].Kind == "infra" && toRepo != "" && covered[toRepo+"|"+e.From]:
			continue // its consumers: read from the code
		case fromRepo != "" && toRepo != "" && covered[fromRepo+"|"+toRepo]:
			continue
		}
		file := ""
		if len(e.Evidence) > 0 {
			file = e.Evidence[0].Path
		}
		from, to := e.From, e.To
		if fromRepo != "" {
			from = b.containerOf(fromRepo, file)
		}
		if toRepo != "" {
			to = b.containerOf(toRepo, "")
			if nodes[e.From].Kind == "infra" {
				to = b.containerOf(toRepo, file) // the consumer's own file
			}
		}
		label, async := e.Label, e.Kind == graph.EdgeAsync
		if nodes[e.From].Kind == "infra" {
			// «broker → consumer» reads better as the consumer's action
			from, to, label = to, from, "consume "+e.Label
		} else if fromRepo != "" && toRepo != "" {
			incoming[to] = true
		}
		addRel(&b.m.Rels, b.relIx, Rel{From: from, To: to, Label: label, Tech: e.Protocol, Async: async, Evidence: firstEv(e.Evidence)})
	}
	// The person: whoever uses the web applications; without one, the
	// services that expose HTTP and nobody in the workspace calls.
	var faces []string
	for _, r := range repos {
		for _, u := range r.Units {
			if (u.Kind == model.UnitWeb || u.UI) && b.have["c:"+r.Repo.Name+"/"+u.Name] {
				faces = append(faces, "c:"+r.Repo.Name+"/"+u.Name)
			}
		}
		if r.Type.Kind == model.KindFrontend && b.have["c:"+r.Repo.Name] {
			faces = append(faces, "c:"+r.Repo.Name)
		}
	}
	if len(faces) == 0 {
		for _, r := range repos {
			httpN := 0
			for _, e := range r.Entries {
				if e.Kind == model.EntryHTTP {
					httpN++
				}
			}
			if id := b.containerOf(r.Repo.Name, ""); httpN > 0 && id != "" && !incoming[id] {
				faces = append(faces, id)
			}
		}
	}
	if len(faces) > 0 {
		b.m.Elements = append([]Element{{ID: personID, Kind: Person, Name: "Usuario", Desc: "Persona o cliente que usa el sistema"}}, b.m.Elements...)
		for _, f := range faces {
			addRel(&b.m.Rels, b.relIx, Rel{From: personID, To: f, Label: "usa", Tech: "HTTPS"})
		}
	}
	b.people(repos)
	// A store or broker no container reaches is not drawn (the repo-level
	// node of a repo whose programs each have their own database).
	reached := map[string]bool{}
	for _, r := range b.m.Rels {
		reached[r.From], reached[r.To] = true, true
	}
	kept := b.m.Elements[:0]
	for _, e := range b.m.Elements {
		if (e.Kind == Store || e.Kind == Queue) && !reached[e.ID] {
			continue
		}
		kept = append(kept, e)
	}
	b.m.Elements = kept
	b.components(fl, repos)
	return b.m
}

// containersOf lists the containers a file is part of: the unit whose
// directory holds it, else every unit made of that code (a project several
// programs reference), else the repo's main unit.
func (b *builder) containersOf(repo, file string) []string {
	us := b.units[repo]
	if len(us) < 2 || file == "" {
		if id := b.containerOf(repo, file); id != "" {
			return []string{id}
		}
		return nil
	}
	best := -1
	for i, u := range us {
		if u.dir != "" && (file == u.dir || strings.HasPrefix(file, u.dir+"/")) && (best < 0 || len(u.dir) > len(us[best].dir)) {
			best = i
		}
	}
	if best >= 0 {
		return []string{us[best].id}
	}
	var out []string
	for _, u := range us {
		if u.dep.Owns(file) {
			out = append(out, u.id)
		}
	}
	if len(out) == 0 {
		out = []string{b.containerOf(repo, file)}
	}
	return out
}

// codeRels reads the relations of a repo's containers from its outbounds
// and consumers: which program reaches which store, broker, external system
// or other program.
func (b *builder) codeRels(r model.RepoResult, topo graph.Topology, entryAt map[string]model.Entry, incoming, covered map[string]bool, multi func(string) bool) {
	repo := r.Repo.Name
	own := multi(repo)
	hosts := b.declaredHosts(r)
	storeOf := graph.StoreResolver(r)
	type dbKey struct{ from, to string }
	tables := map[dbKey][]string{}
	dbEv := map[dbKey]model.Evidence{}
	var dbOrder []dbKey
	rel := func(o model.Outbound, to, label, tech string, async bool) {
		for _, from := range b.containersOf(repo, o.Evidence.Path) {
			if from != to {
				covered[repo+"|"+to] = true
				addRel(&b.m.Rels, b.relIx, Rel{From: from, To: to, Label: label, Tech: tech, Async: async, Evidence: []model.Evidence{o.Evidence}})
			}
		}
	}
	for _, o := range r.Outbounds {
		switch o.Kind {
		case model.OutDB:
			if to := storeOf(o); own && b.have[to] {
				for _, from := range b.containersOf(repo, o.Evidence.Path) {
					k := dbKey{from, to}
					if _, ok := dbEv[k]; !ok {
						dbEv[k] = o.Evidence
						dbOrder = append(dbOrder, k)
					}
					for _, t := range o.Tables {
						if !contains(tables[k], t) {
							tables[k] = append(tables[k], t)
						}
					}
				}
			}
		case model.OutProduce:
			if to := graph.InfraNodeID(o.Broker); own && b.have[to] {
				rel(o, to, strings.TrimSpace("publica "+o.Topic), graph.InfraLabel(o.Broker), true)
			}
		case model.OutHTTP, model.OutGRPC:
			tech := "HTTP"
			if o.Kind == model.OutGRPC {
				tech = "gRPC"
			}
			done := false
			// «http://shipping:8080»: the name the deployment files give the
			// program in src/shipping.
			if to := hosts[hostKey(o.Host)]; own && to != "" && o.Host != "" {
				label := strings.TrimSpace(o.Method + " " + o.Route)
				if o.Kind == model.OutGRPC {
					label = ""
					if o.RPC != "" {
						label = o.Service + "." + o.RPC
					}
				}
				if label == "/" || label == o.Method+" /" {
					label = ""
				}
				incoming[to] = true
				rel(o, to, label, tech, false)
				continue
			}
			targets := topo.Links[o.ID]
			if own && len(targets) == 0 && o.Kind == model.OutHTTP && o.System == "" && o.Route != "" && (o.Host == "" || strings.HasPrefix(o.Host, "localhost")) {
				// «fetch("/api/items")» of the web app is a route of the API
				// next to it: same route, same method.
				key := model.RouteKey(o.Route)
				for _, e := range r.Entries {
					if e.Kind == model.EntryHTTP && strings.Trim(key, "/") != "" && model.RouteKey(e.Route) == key && (o.Method == "" || strings.EqualFold(o.Method, e.Method)) {
						targets = append(targets, e.ID)
					}
				}
			}
			if own && len(targets) == 0 && o.Kind == model.OutGRPC && o.Service != "" {
				// A gRPC client of a service another unit of the repo implements.
				for _, e := range r.Entries {
					if e.Kind == model.EntryGRPC && e.Service == o.Service && (o.RPC == "" || strings.EqualFold(o.RPC, e.RPC)) {
						targets = append(targets, e.ID)
					}
				}
			}
			for _, eid := range targets {
				e, ok := entryAt[eid]
				if !ok || (e.Repo != repo && !own && !multi(e.Repo)) {
					continue // between repos of one program each: the topology's edge says it
				}
				to := b.containerOf(e.Repo, e.Evidence.Path)
				if to == "" {
					continue
				}
				label := strings.TrimSpace(e.Method + " " + e.Route)
				if o.Kind == model.OutGRPC {
					label = ""
					if o.RPC != "" {
						label = e.Service + "." + e.RPC
					}
				}
				for _, from := range b.containersOf(repo, o.Evidence.Path) {
					if from == to {
						continue
					}
					done = true
					incoming[to] = true
					covered[repo+"|"+e.Repo] = true
					addRel(&b.m.Rels, b.relIx, Rel{From: from, To: to, Label: label, Tech: tech, Evidence: []model.Evidence{o.Evidence}})
				}
			}
			if !done && own && len(targets) == 0 {
				if id, _, ok := graph.External(o); ok && b.have[id] {
					proto, what := "HTTP", strings.TrimSpace(o.Method+" "+o.Route)
					if o.System != "" {
						proto, what = "API", o.Op
					}
					if what == "/" || what == o.Method+" /" {
						what = ""
					}
					rel(o, id, what, proto, false)
				}
			}
		}
	}
	// Code several programs share (an outbox, a base repository) runs against
	// the database of each: when a program has one named store of that kind,
	// that is where its unnamed access goes.
	named := map[string][]string{} // container|kind -> named stores
	for _, k := range dbOrder {
		if _, n, ok := strings.Cut(strings.TrimPrefix(k.to, "infra:"), "/"); ok && !strings.HasPrefix(n, "@") {
			nk := k.from + "|" + graph.InfraKind(k.to)
			if !contains(named[nk], k.to) {
				named[nk] = append(named[nk], k.to)
			}
		}
	}
	var order2 []dbKey
	for _, k := range dbOrder {
		if _, n, ok := strings.Cut(strings.TrimPrefix(k.to, "infra:"), "/"); ok && strings.HasPrefix(n, "@") {
			if ns := named[k.from+"|"+graph.InfraKind(k.to)]; len(ns) == 1 {
				t := dbKey{k.from, ns[0]}
				for _, x := range tables[k] {
					if !contains(tables[t], x) {
						tables[t] = append(tables[t], x)
					}
				}
				covered[repo+"|"+k.to] = true
				continue
			}
		}
		order2 = append(order2, k)
	}
	dbOrder = order2
	for _, k := range dbOrder {
		covered[repo+"|"+k.to] = true
		kind := graph.InfraKind(k.to)
		label := graph.StoreProtocol(kind)
		if ts := tables[k]; len(ts) > 0 {
			n := min(len(ts), 3)
			label += " · " + strings.Join(ts[:n], ", ")
			if len(ts) > n {
				label += fmt.Sprintf(", +%d", len(ts)-n)
			}
		}
		addRel(&b.m.Rels, b.relIx, Rel{From: k.from, To: k.to, Label: label, Tech: graph.StoreProtocol(kind), Evidence: []model.Evidence{dbEv[k]}})
	}
	if !own {
		return
	}
	for _, e := range r.Entries {
		if e.Kind != model.EntryConsumer || e.Broker == "" {
			continue
		}
		if to := graph.InfraNodeID(e.Broker); b.have[to] {
			for _, from := range b.containersOf(repo, e.Evidence.Path) {
				covered[repo+"|"+to] = true
				addRel(&b.m.Rels, b.relIx, Rel{From: from, To: to, Label: strings.TrimSpace("consume " + e.Topic), Tech: graph.InfraLabel(e.Broker), Async: true, Evidence: []model.Evidence{e.Evidence}})
			}
		}
	}
}

// hostKey is the name a URL's host has inside the deployment:
// «http://cart.default.svc.cluster.local:7070» → cart.
func hostKey(h string) string {
	h = strings.ToLower(strings.TrimSpace(h))
	if i := strings.Index(h, "://"); i >= 0 {
		h = h[i+3:]
	}
	if i := strings.IndexAny(h, ":/"); i >= 0 {
		h = h[:i]
	}
	if i := strings.Index(h, "."); i >= 0 && (strings.HasSuffix(h, ".local") || strings.Contains(h, ".svc")) {
		h = h[:i]
	}
	return h
}

// declaredHosts maps the names the repo's deployment files give its programs
// (compose services, Kubernetes workloads and Services, Aspire resources) to
// the containers built from their code.
func (b *builder) declaredHosts(r model.RepoResult) map[string]string {
	out := map[string]string{}
	us := b.units[r.Repo.Name]
	byDir := func(dir string) string {
		best := ""
		bestLen := -1
		for _, u := range us {
			// the unit is the declared directory, inside it, or holds it
			if u.dir == dir || strings.HasPrefix(u.dir, dir+"/") || (u.dir != "" && strings.HasPrefix(dir, u.dir+"/")) {
				if len(u.dir) > bestLen {
					best, bestLen = u.id, len(u.dir)
				}
			}
		}
		return best
	}
	norm := func(s string) string {
		return strings.Map(func(r rune) rune {
			if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
				return r
			}
			return -1
		}, strings.ToLower(s))
	}
	byName := map[string]string{}
	for _, u := range us {
		_, name, _ := strings.Cut(u.id, "/")
		byName[norm(name)] = u.id
		if u.dir != "" {
			byName[norm(path.Base(u.dir))] = u.id
		}
	}
	for _, d := range r.Config.Services {
		if d.Kind != "" {
			continue // infrastructure, not a program of the repo
		}
		id := ""
		if d.Dir != "" {
			id = byDir(d.Dir)
		}
		if id == "" {
			id = byName[norm(d.Name)]
		}
		if id == "" && d.Image != "" {
			img := d.Image
			if i := strings.LastIndex(img, "/"); i >= 0 {
				img = img[i+1:]
			}
			if i := strings.IndexAny(img, ":@"); i >= 0 {
				img = img[:i]
			}
			id = byName[norm(img)]
		}
		if id == "" {
			continue
		}
		out[strings.ToLower(d.Name)] = id
		for _, a := range d.Aliases {
			out[strings.ToLower(a)] = id
		}
	}
	return out
}

func firstEv(evs []model.Evidence) []model.Evidence {
	if len(evs) > 2 {
		return evs[:2]
	}
	return evs
}

// components reads the components of each container from the sequence
// flows: the classes and files a request crosses, and the calls among them.
func (b *builder) components(fl []flows.Flow, repos []model.RepoResult) {
	type acc struct {
		el   Element
		uses int
	}
	comps := map[string]map[string]*acc{} // container -> component id
	home := map[string]string{}           // component id -> container
	relIx := map[string]map[string]int{}
	for _, f := range fl {
		for _, p := range f.Participants {
			if !strings.HasPrefix(p.ID, "cmp:") || p.Repo == "" {
				continue
			}
			file := ""
			if p.Evidence != nil {
				file = p.Evidence.Path
			}
			c := b.containerOf(p.Repo, file)
			if c == "" {
				continue
			}
			if _, ok := home[p.ID]; !ok {
				home[p.ID] = c
			}
			c = home[p.ID]
			if comps[c] == nil {
				comps[c] = map[string]*acc{}
			}
			a := comps[c][p.ID]
			if a == nil {
				e := Element{ID: p.ID, Kind: Component, Name: p.Label, Tech: p.Layer, Repo: p.Repo, Parent: c}
				if p.Evidence != nil {
					e.Evidence = []model.Evidence{*p.Evidence}
					e.Desc = path.Base(p.Evidence.Path)
				}
				a = &acc{el: e}
				comps[c][p.ID] = a
			}
			a.uses++
		}
	}
	// A flow that crosses repos is told repo by repo: the component of each
	// of its steps is the one whose code makes the call.
	units := flows.NewUnitIndex(repos)
	stepFrom := func(s flows.Step) string {
		if !strings.HasPrefix(s.From, "repo:") || s.Evidence.Path == "" {
			return s.From
		}
		repo := strings.TrimPrefix(s.From, "repo:")
		u, ok := units.At(repo, s.Evidence.Path, s.Evidence.Line)
		if !ok {
			return s.From
		}
		c := b.containerOf(repo, u.Path)
		if c == "" {
			return s.From
		}
		if _, known := home[u.ID]; !known {
			home[u.ID] = c
		}
		c = home[u.ID]
		if comps[c] == nil {
			comps[c] = map[string]*acc{}
		}
		if comps[c][u.ID] == nil {
			comps[c][u.ID] = &acc{el: Element{ID: u.ID, Kind: Component, Name: u.Label, Tech: u.Layer, Repo: repo, Parent: c,
				Desc: path.Base(u.Path), Evidence: []model.Evidence{{Repo: repo, Path: u.Path, Line: u.Line}}}}
		}
		return u.ID
	}
	for _, f := range fl {
		for _, s := range f.Steps {
			if id := stepFrom(s); id != s.From && !flows.IsAnswer(s.Kind) {
				comps[home[id]][id].uses++
			}
		}
	}
	// The components of the code no flow crosses: the diagram shows what the
	// container is made of, not only what the followed requests touch. They
	// rank below every crossed one, the ones with more code first.
	for _, r := range repos {
		for _, u := range flows.Units(r) {
			if _, ok := home[u.ID]; ok {
				continue
			}
			c := b.containerOf(u.Repo, u.Path)
			if c == "" {
				continue
			}
			home[u.ID] = c
			if comps[c] == nil {
				comps[c] = map[string]*acc{}
			}
			comps[c][u.ID] = &acc{uses: -1000 + min(u.Funcs, 999), el: Element{ID: u.ID, Kind: Component, Name: u.Label, Tech: u.Layer, Repo: u.Repo, Parent: c,
				Desc: path.Base(u.Path) + " · " + UnreachedNote, Unreached: true, Evidence: []model.Evidence{{Repo: u.Repo, Path: u.Path, Line: u.Line}}}}
		}
	}
	keep := map[string]bool{}
	for c, m := range comps {
		list := make([]*acc, 0, len(m))
		for _, a := range m {
			list = append(list, a)
		}
		sort.Slice(list, func(i, j int) bool {
			if list[i].uses != list[j].uses {
				return list[i].uses > list[j].uses
			}
			return list[i].el.ID < list[j].el.ID
		})
		if len(list) > maxComps {
			list = list[:maxComps]
		}
		sort.Slice(list, func(i, j int) bool { return list[i].el.ID < list[j].el.ID })
		for _, a := range list {
			keep[a.el.ID] = true
			b.m.Components[c] = append(b.m.Components[c], a.el)
		}
		relIx[c] = map[string]int{}
	}
	for _, f := range fl {
		for _, s := range f.Steps {
			if flows.IsAnswer(s.Kind) {
				continue
			}
			s.From = stepFrom(s)
			if !keep[s.From] {
				continue
			}
			c := home[s.From]
			to := s.To
			switch {
			case keep[to] && home[to] == c:
			case keep[to]: // a component of another container: the container
				to = home[to]
			case strings.HasPrefix(to, "repo:"):
				to = b.containerOf(strings.TrimPrefix(to, "repo:"), "")
			case b.have[to]: // a store, a queue, an external system
			default:
				continue
			}
			rels := b.m.CompRels[c]
			addRel(&rels, relIx[c], Rel{From: s.From, To: to, Label: shortLabel(s.Label), Async: s.Kind == flows.StepEvent, Evidence: []model.Evidence{s.Evidence}})
			b.m.CompRels[c] = rels
		}
	}
}

func shortLabel(s string) string {
	if i := strings.LastIndex(s, "."); i >= 0 && strings.HasSuffix(s, "()") {
		s = s[i+1:]
	}
	if len(s) > 48 {
		s = s[:47] + "…"
	}
	return s
}

// Element returns the element with that id at the container level.
func (m Model) Element(id string) (Element, bool) {
	for _, e := range m.Elements {
		if e.ID == id {
			return e, true
		}
	}
	return Element{}, false
}

// Containers lists the containers that have components, in order.
func (m Model) Containers() []Element {
	var out []Element
	for _, e := range m.Elements {
		if e.Kind == Container {
			out = append(out, e)
		}
	}
	return out
}
