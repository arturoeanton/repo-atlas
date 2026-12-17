// Package c4 turns the analysis into a C4 model: the system context, its
// containers and the components of each container. Every element and
// relation comes from what the other stages read in the code: the
// deployable units of each repo, the stores and brokers it reaches, the
// external systems it calls, and the components the sequence flows cross.
package c4

import (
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

// Element is a box of a C4 diagram.
type Element struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Tech   string `json:"tech,omitempty"`
	Desc   string `json:"desc,omitempty"`
	Repo   string `json:"repo,omitempty"`
	Parent string `json:"parent,omitempty"` // the container of a component
	// Node is the topology node the element comes from (repo:…, infra:…, ext:…).
	Node     string           `json:"node,omitempty"`
	Evidence []model.Evidence `json:"evidence,omitempty"`
}

// Rel is an arrow between two elements.
type Rel struct {
	From     string           `json:"from"`
	To       string           `json:"to"`
	Label    string           `json:"label"`
	Tech     string           `json:"tech,omitempty"`
	Async    bool             `json:"async,omitempty"`
	Evidence []model.Evidence `json:"evidence,omitempty"`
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
		if r.Label != "" && !strings.Contains(x.Label, r.Label) && strings.Count(x.Label, ",") < 2 {
			x.Label += ", " + r.Label
		}
		if len(x.Evidence) < 3 {
			x.Evidence = append(x.Evidence, r.Evidence...)
		}
		return
	}
	ix[k] = len(*rels)
	*rels = append(*rels, r)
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
			b.units[r.Repo.Name] = append(b.units[r.Repo.Name], unit{id: id, dir: u.Dir, weight: w})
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
	// Relations, from the topology's edges.
	incoming := map[string]bool{}
	for _, e := range topo.Edges {
		if e.Kind == graph.EdgeDep {
			continue // a code dependency is not a runtime relation
		}
		file := ""
		if len(e.Evidence) > 0 {
			file = e.Evidence[0].Path
		}
		from, to := e.From, e.To
		if r := nodes[e.From].Repo; r != "" {
			from = b.containerOf(r, file)
		}
		if r := nodes[e.To].Repo; r != "" {
			to = b.containerOf(r, "")
			if nodes[e.From].Kind == "infra" {
				to = b.containerOf(r, file) // the consumer's own file
			}
		}
		label, async := e.Label, e.Kind == graph.EdgeAsync
		if nodes[e.From].Kind == "infra" {
			// «broker → consumer» reads better as the consumer's action
			from, to, label = to, from, "consume "+e.Label
		} else if nodes[e.From].Repo != "" && nodes[e.To].Repo != "" {
			incoming[to] = true
		}
		addRel(&b.m.Rels, b.relIx, Rel{From: from, To: to, Label: label, Tech: e.Protocol, Async: async, Evidence: firstEv(e.Evidence)})
	}
	// Calls between the units of one repo (its web app calling its API): the
	// topology draws repos, so these are read from the matched calls.
	entryAt := map[string]model.Entry{}
	for _, r := range repos {
		for _, e := range r.Entries {
			entryAt[e.ID] = e
		}
	}
	for _, r := range repos {
		if len(b.units[r.Repo.Name]) < 2 {
			continue
		}
		for _, o := range r.Outbounds {
			targets := topo.Links[o.ID]
			if len(targets) == 0 && o.Kind == model.OutHTTP && o.System == "" && o.Route != "" && (o.Host == "" || strings.HasPrefix(o.Host, "localhost")) {
				// «fetch("/api/items")» of the web app is a route of the API
				// next to it: same route, same method.
				key := model.RouteKey(o.Route)
				for _, e := range r.Entries {
					if e.Kind == model.EntryHTTP && strings.Trim(key, "/") != "" && model.RouteKey(e.Route) == key && (o.Method == "" || strings.EqualFold(o.Method, e.Method)) {
						targets = append(targets, e.ID)
					}
				}
			}
			for _, eid := range targets {
				e, ok := entryAt[eid]
				if !ok || e.Repo != r.Repo.Name {
					continue
				}
				from, to := b.containerOf(r.Repo.Name, o.Evidence.Path), b.containerOf(r.Repo.Name, e.Evidence.Path)
				if from == to {
					continue
				}
				tech := "HTTP"
				if o.Kind == model.OutGRPC {
					tech = "gRPC"
				}
				incoming[to] = true
				addRel(&b.m.Rels, b.relIx, Rel{From: from, To: to, Label: strings.TrimSpace(e.Method + " " + e.Route), Tech: tech, Evidence: []model.Evidence{o.Evidence}})
			}
		}
	}
	// The person: whoever uses the web applications; without one, the
	// services that expose HTTP and nobody in the workspace calls.
	var faces []string
	for _, r := range repos {
		for _, u := range r.Units {
			if u.Kind == model.UnitWeb && b.have["c:"+r.Repo.Name+"/"+u.Name] {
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
	b.components(fl)
	return b.m
}

func firstEv(evs []model.Evidence) []model.Evidence {
	if len(evs) > 2 {
		return evs[:2]
	}
	return evs
}

// components reads the components of each container from the sequence
// flows: the classes and files a request crosses, and the calls among them.
func (b *builder) components(fl []flows.Flow) {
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
			if s.Kind == flows.StepReturn || !keep[s.From] {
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
