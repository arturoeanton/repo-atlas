// Package graph builds the cross-repo topology (stage 4) and answers graph
// queries (neighbors, consumers of a topic or contract, paths).
package graph

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/sdk"
)

// Node is a repo, an infrastructure component or an external system.
type Node struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"` // repo | infra | external
	Label    string   `json:"label"`
	Repo     string   `json:"repo,omitempty"`
	RepoID   int64    `json:"repo_id,omitempty"`
	Lang     string   `json:"lang,omitempty"`
	Runtime  string   `json:"runtime,omitempty"`
	Subtitle string   `json:"subtitle"`
	RepoKind string   `json:"repo_kind,omitempty"`
	Owners   []string `json:"owners,omitempty"`
	Inputs   []string `json:"inputs"`
	Outputs  []string `json:"outputs"`
	Topics   []string `json:"topics,omitempty"`
	// InfraKind is the kind of an infra node (postgres, kafka, s3…).
	InfraKind string `json:"infra_kind,omitempty"`
	// Units are the programs a repo builds and runs, when it has several
	// (an API and a worker): the containers of a C4 diagram.
	Units    []Unit           `json:"units,omitempty"`
	Evidence []model.Evidence `json:"evidence"`
	Findings []model.Finding  `json:"findings"`
}

// Unit is a deployable unit of a repo, as the topology shows it.
type Unit struct {
	Name     string         `json:"name"`
	Kind     string         `json:"kind"`
	Label    string         `json:"label"`   // «Servicio», «Worker»…
	Dir      string         `json:"dir"`     // "" is the repo's root
	Runs     string         `json:"runs"`    // what declares it runnable
	Exposes  string         `json:"exposes"` // «139 HTTP · 1 tarea»
	Uses     []string       `json:"uses,omitempty"`
	Evidence model.Evidence `json:"evidence"`
}

var unitLabel = map[string]string{model.UnitService: "Servicio", model.UnitWorker: "Worker", model.UnitWeb: "Aplicación web",
	model.UnitCLI: "Herramienta", model.UnitApp: "Programa"}

// Units describes the deployable units of a repo for display. A repo that
// builds a single program has none to tell apart.
func Units(r model.RepoResult) []Unit {
	if len(r.Units) < 2 {
		return nil
	}
	out := make([]Unit, 0, len(r.Units))
	for _, u := range r.Units {
		var parts []string
		for _, k := range []struct{ kind, one string }{{model.EntryHTTP, "HTTP"}, {model.EntryGRPC, "gRPC"}, {model.EntryConsumer, "consumidor"}, {model.EntryCron, "cron"}, {model.EntryJob, "tarea"}} {
			if n := u.Entries[k.kind]; n > 0 {
				parts = append(parts, fmt.Sprintf("%d %s", n, k.one))
			}
		}
		x := Unit{Name: u.Name, Kind: u.Kind, Label: unitLabel[u.Kind], Dir: u.Dir, Runs: u.Runs, Exposes: strings.Join(parts, " · "), Evidence: u.Evidence}
		for _, k := range u.Uses {
			x.Uses = append(x.Uses, sdk.Label(k))
		}
		out = append(out, x)
	}
	return out
}

// Edge kinds.
const (
	EdgeSync  = "sync"
	EdgeAsync = "async"
	EdgeDep   = "dep"
)

// Edge connects two nodes with evidence.
type Edge struct {
	ID         string           `json:"id"`
	From       string           `json:"from"`
	To         string           `json:"to"`
	Kind       string           `json:"kind"`
	Protocol   string           `json:"protocol"`
	Label      string           `json:"label"`
	Topics     []string         `json:"topics,omitempty"`
	Routes     []string         `json:"routes,omitempty"`
	Confidence string           `json:"confidence"`
	Evidence   []model.Evidence `json:"evidence"`
	// Notes say what the confidence rests on when it is not the code alone
	// («dirección tomada del valor por defecto de ORDERS_URL»).
	Notes []string `json:"notes,omitempty"`
}

// Topology is the workspace graph plus the links used to build flows.
type Topology struct {
	Nodes     []Node              `json:"nodes"`
	Edges     []Edge              `json:"edges"`
	Links     map[string][]string `json:"links"`     // outbound ID -> entry IDs
	Consumers map[string][]string `json:"consumers"` // broker|topic -> consumer entry IDs
	Unmatched []model.Outbound    `json:"unmatched"` // outbounds with no target in the workspace
	// Clients are the package clients the repos call (C#, Roslyn): an edge
	// exists only for the ones a person confirmed.
	Clients []Client `json:"clients"`
	// Stores are the data stores with who uses each (the «Datos» view), and
	// DataFindings what the code shows about data shared between services.
	Stores       []Store         `json:"stores"`
	DataFindings []model.Finding `json:"data_findings"`
}

// RepoNodeID returns the node id of a repo.
func RepoNodeID(name string) string { return "repo:" + name }

// InfraNodeID returns the node id of an infra component.
func InfraNodeID(kind string) string { return "infra:" + kind }

// InfraLabel returns the display name of an infra kind.
func InfraLabel(k string) string { return sdk.Label(k) }

// StoreProtocol is the protocol of an edge to a data store: SQL for the
// relational engines, the store's own name for the rest (Redis, S3…).
func StoreProtocol(kind string) string {
	if c := sdk.CatOf(kind); c == sdk.CatSQL || c == "" {
		return "SQL"
	}
	return sdk.Label(kind)
}

// InfraKind is the kind of an infra node id: «infra:postgres/billing» →
// postgres, «infra:kafka» → kafka.
func InfraKind(id string) string {
	k := strings.TrimPrefix(id, "infra:")
	if i := strings.IndexByte(k, '/'); i >= 0 {
		k = k[:i]
	}
	return k
}

// Names that say nothing about which database it is: every project's
// compose file calls it «postgres» or «app».
var genericDBNames = map[string]bool{
	"postgres": true, "app": true, "db": true, "database": true, "test": true, "dev": true, "mydb": true, "main": true, "public": true,
	"default": true, "mysql": true, "root": true, "master": true, "data": true, "local": true, "example": true, "sample": true, "demo": true,
}

// StoreName is the name of the database of that kind a repo's configuration
// declares (connection strings, compose), when it declares exactly one.
func StoreName(r model.RepoResult, kind string) string {
	name := ""
	for _, i := range r.Config.Infra {
		if i.Kind != kind || i.Database == "" {
			continue
		}
		n := strings.ToLower(i.Database)
		if name != "" && name != n {
			return ""
		}
		name = n
	}
	if name == "" {
		// No configuration names it: the name the code itself gives
		// (client.Database("shop"), Bucket: "invoices"), when it gives one.
		for _, o := range r.Outbounds {
			if o.Kind != model.OutDB || o.DB != kind || o.Store == "" {
				continue
			}
			n := strings.ToLower(o.Store)
			if name != "" && name != n {
				return ""
			}
			name = n
		}
	}
	if genericDBNames[name] {
		return ""
	}
	return name
}

// StoreNodeID is the node of a repo's data store. Each service has its own
// database, cache or bucket unless the configuration says otherwise: two
// repos share a node only when both declare the same database name. That is
// what makes a shared database visible, instead of drawing every PostgreSQL
// of the workspace as one.
func StoreNodeID(r model.RepoResult, kind string) string {
	if n := StoreName(r, kind); n != "" {
		return InfraNodeID(kind) + "/" + n
	}
	return InfraNodeID(kind) + "/@" + r.Repo.Name
}

// StoreResolver returns the node of the store each db outbound of a repo
// reaches. A repo that holds several programs, each with its own database
// (the code names them: «catalogdb», «orderingdb»), gets a node per name;
// otherwise every outbound of a kind goes to the repo's one store.
func StoreResolver(r model.RepoResult) func(o model.Outbound) string {
	names := map[string]map[string]bool{} // kind -> names the code gives
	for _, o := range r.Outbounds {
		if o.Kind == model.OutDB && o.Store != "" && !genericDBNames[strings.ToLower(o.Store)] {
			if names[o.DB] == nil {
				names[o.DB] = map[string]bool{}
			}
			names[o.DB][strings.ToLower(o.Store)] = true
		}
	}
	byKind := map[string]string{}
	return func(o model.Outbound) string {
		if n := strings.ToLower(o.Store); len(names[o.DB]) >= 2 && names[o.DB][n] {
			return InfraNodeID(o.DB) + "/" + n
		}
		id, ok := byKind[o.DB]
		if !ok {
			id = StoreNodeID(r, o.DB)
			byKind[o.DB] = id
		}
		return id
	}
}

// ExternalNodeID is the node id of a system outside the workspace.
func ExternalNodeID(key string) string { return "ext:" + key }

var ipRe = regexp.MustCompile(`^[\d.:\[\]a-fA-F]+$`)

// External identifies the system outside the workspace an http outbound
// reaches: the one its SDK names (Stripe, SMTP) or a public host. A host
// inside the network (localhost, an IP, a bare service name) is not an
// external system: nothing in the code says what it is.
func External(o model.Outbound) (id, label string, ok bool) {
	if o.System != "" {
		return ExternalNodeID(o.System), sdk.Label(o.System), true
	}
	h := strings.ToLower(o.Host)
	if i := strings.LastIndexByte(h, ':'); i > 0 && !strings.Contains(h, "]") {
		h = h[:i]
	}
	if h == "" {
		// The address is a setting of the program («InventoryApi:BaseUrl»):
		// the service that setting names.
		if sec, ok := SettingService(o.BaseRef); ok {
			return ExternalNodeID("cfg:" + strings.ToLower(sec)), sec, true
		}
	}
	if h == "" || !strings.Contains(h, ".") || strings.ContainsAny(h, "{}$ ") || ipRe.MatchString(h) || h == "localhost" {
		return "", "", false
	}
	for _, suf := range []string{".local", ".internal", ".svc", ".cluster.local", ".localhost", ".test", ".example", ".lan", "example.com", "example.org"} {
		if strings.HasSuffix(h, suf) {
			return "", "", false
		}
	}
	if k := sdk.ByHost(h); k != "" {
		return ExternalNodeID(k), sdk.Label(k), true
	}
	return ExternalNodeID(h), h, true
}

var settingKeyRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*(?::[A-Za-z0-9_]+)+$`)

// SettingService returns the section of a settings key that holds the
// address of a service («InventoryApi:BaseUrl» → InventoryApi,
// «Services:Orders:Url» → Orders).
func SettingService(key string) (string, bool) {
	if !settingKeyRe.MatchString(key) {
		return "", false
	}
	p := strings.Split(key, ":")
	return p[len(p)-2], true
}

func routeMatch(entry, out string) bool {
	a := strings.Split(strings.Trim(entry, "/"), "/")
	b := strings.Split(strings.Trim(callRoute(out), "/"), "/")
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] && a[i] != "{}" && b[i] != "{}" {
			return false
		}
	}
	return true
}

// callRoute drops what a call glues after its last path segment: in
// «API + '/analyze' + (refresh ? '?refresh=true' : ”)» or «url + qs(params)»
// the tail is a query string, not part of the route ("/analyze{}" → "/analyze").
func callRoute(out string) string {
	i := strings.LastIndexByte(out, '/')
	if i < 0 {
		return out
	}
	last := out[i+1:]
	for strings.HasSuffix(last, "{}") && len(last) > 2 {
		last = strings.TrimSuffix(last, "{}")
	}
	return out[:i+1] + last
}

// literalShared tells whether a route and a call share a literal segment
// (other than "api"): «/{}» matches any one-segment call, which is not
// evidence that the call goes there.
func literalShared(entry, out string) bool {
	a := strings.Split(strings.Trim(entry, "/"), "/")
	b := strings.Split(strings.Trim(callRoute(out), "/"), "/")
	for i := range a {
		if i < len(b) && a[i] == b[i] && a[i] != "{}" && a[i] != "" && a[i] != "api" {
			return true
		}
	}
	return false
}

func methodMatch(entry, out string) bool {
	return entry == "ANY" || out == "" || entry == out
}

// PrimaryLang returns the main language of a repo (Protobuf only if alone).
func PrimaryLang(r model.RepoResult) string {
	for _, l := range r.Inventory.Languages {
		if l.Name != "Protobuf" && l.Name != "SQL" && l.Name != "Shell" {
			return l.Name
		}
	}
	if len(r.Inventory.Languages) > 0 {
		return r.Inventory.Languages[0].Name
	}
	return ""
}

func subtitle(r model.RepoResult) string {
	lang := PrimaryLang(r)
	httpN := 0
	for _, e := range r.Entries {
		if e.Kind == model.EntryHTTP {
			httpN++
		}
	}
	if lang == "Protobuf" {
		return fmt.Sprintf("Protobuf · %d .proto", len(r.Inventory.Protos))
	}
	if r.Type.Kind == model.KindMonorepo && r.Monorepo != nil {
		return fmt.Sprintf("Monorepo · %d paquetes", len(r.Monorepo.Packages))
	}
	detail := ""
	switch {
	case lang == "C#" && r.Inventory.Runtime != "":
		detail = r.Inventory.Runtime
	case lang == "Go" && httpN > 0:
		detail = fmt.Sprintf("%d rutas", httpN)
	default:
		for _, fw := range r.Inventory.Frameworks {
			if strings.HasPrefix(fw, "Spring Boot") {
				detail = "Spring"
				break
			}
			if fw != "Vite" && fw != "gRPC" {
				detail = fw
				break
			}
		}
	}
	if detail == "" && httpN > 0 {
		detail = fmt.Sprintf("%d rutas", httpN)
	}
	if detail == "" {
		return lang
	}
	return lang + " · " + detail
}

// Build computes the topology of a workspace.
func Build(repos []model.RepoResult) Topology {
	t := Topology{Links: map[string][]string{}, Consumers: map[string][]string{}}
	byName := map[string]*model.RepoResult{}
	hostOwner := map[string]string{}
	for i := range repos {
		r := &repos[i]
		byName[r.Repo.Name] = r
		hostOwner[r.Repo.Name] = r.Repo.Name
		for _, s := range r.Config.ServiceNames {
			hostOwner[s] = r.Repo.Name
		}
	}
	entryByID := map[string]model.Entry{}
	grpcByService := map[string][]model.Entry{}
	httpByRepo := map[string][]model.Entry{}
	for _, r := range repos {
		for _, e := range r.Entries {
			entryByID[e.ID] = e
			switch e.Kind {
			case model.EntryGRPC:
				grpcByService[e.Service] = append(grpcByService[e.Service], e)
			case model.EntryHTTP:
				httpByRepo[r.Repo.Name] = append(httpByRepo[r.Repo.Name], e)
			case model.EntryConsumer:
				k := e.Broker + "|" + e.Topic
				t.Consumers[k] = append(t.Consumers[k], e.ID)
			}
		}
	}

	type ek struct{ from, to, kind, proto string }
	edges := map[ek]*Edge{}
	var order []ek
	addEdge := func(from, to, kind, proto, label, conf string, ev model.Evidence) *Edge {
		k := ek{from, to, kind, proto}
		e, ok := edges[k]
		if !ok {
			e = &Edge{ID: fmt.Sprintf("%s->%s:%s", from, to, strings.ToLower(proto)), From: from, To: to, Kind: kind, Protocol: proto, Label: label, Confidence: conf}
			edges[k] = e
			order = append(order, k)
		}
		if confRank(conf) > confRank(e.Confidence) {
			e.Confidence = conf
		}
		if len(e.Evidence) < 6 && ev.Path != "" {
			dup := false
			for _, x := range e.Evidence {
				if x.Path == ev.Path && x.Line == ev.Line {
					dup = true
				}
			}
			if !dup {
				e.Evidence = append(e.Evidence, ev)
			}
		}
		return e
	}
	infraUsed := map[string]bool{}
	externals := map[string]string{}    // node id -> label
	externalSub := map[string]string{}  // node id -> what it is, when not a plain external system
	storeRepos := map[string][]string{} // store node id -> repos that use it
	topicsBy := map[string]map[string]bool{}

	for _, r := range repos {
		from := RepoNodeID(r.Repo.Name)
		storeOf := StoreResolver(r)
		for _, o := range r.Outbounds {
			switch o.Kind {
			case model.OutHTTP:
				target, conf := "", ""
				var matched []model.Entry
				if o.Host != "" {
					if owner, ok := hostOwner[o.Host]; ok && owner != r.Repo.Name {
						target = owner
						for _, e := range httpByRepo[owner] {
							if routeMatch(model.RouteKey(e.Route), model.RouteKey(o.Route)) && methodMatch(e.Method, o.Method) {
								matched = append(matched, e)
							}
						}
						conf = model.ConfMedium
						if len(matched) > 0 && o.HostFrom == "" {
							conf = model.ConfHigh
						}
					}
				} else if o.Route != "" && o.Route != "/" {
					// A call to one of the repo's own routes (its UI calling its
					// API) stays inside the repo: never an edge to another one.
					own := false
					for _, e := range httpByRepo[r.Repo.Name] {
						if routeMatch(model.RouteKey(e.Route), model.RouteKey(o.Route)) && methodMatch(e.Method, o.Method) {
							own = true
							break
						}
					}
					if own {
						continue
					}
					cands := map[string][]model.Entry{}
					for name, es := range httpByRepo {
						if name == r.Repo.Name {
							continue
						}
						for _, e := range es {
							if routeMatch(model.RouteKey(e.Route), model.RouteKey(o.Route)) && methodMatch(e.Method, o.Method) && literalShared(model.RouteKey(e.Route), model.RouteKey(o.Route)) {
								cands[name] = append(cands[name], e)
							}
						}
					}
					if len(cands) == 1 {
						for name, es := range cands {
							target, matched, conf = name, es, model.ConfLow
						}
					}
				}
				if target == "" {
					t.Unmatched = append(t.Unmatched, o)
					// A system outside the workspace (C4: external system).
					if id, label, ok := External(o); ok {
						externals[id] = label
						proto, what := "HTTP", strings.TrimSpace(o.Method+" "+o.Route)
						if o.System != "" {
							proto, what = "API", o.Op
							if o.System == "smtp" {
								proto = "SMTP"
							}
						}
						xc := confFor(o.Resolved)
						if o.HostFrom != "" {
							xc = model.ConfMedium
						}
						e := addEdge(from, id, EdgeSync, proto, proto, xc, o.Evidence)
						if _, cfg := SettingService(o.BaseRef); cfg && o.Host == "" && o.System == "" {
							if note := "dirección en la configuración: " + o.BaseRef; !contains(e.Notes, note) && len(e.Notes) < 4 {
								e.Notes = append(e.Notes, note)
							}
						}
						if note := "dirección tomada del " + o.HostFrom; o.HostFrom != "" && !contains(e.Notes, note) && len(e.Notes) < 4 {
							e.Notes = append(e.Notes, note)
						}
						if what != "" && len(e.Routes) < 12 && !contains(e.Routes, what) {
							e.Routes = append(e.Routes, what)
						}
					}
					continue
				}
				e := addEdge(from, RepoNodeID(target), EdgeSync, "HTTP", "HTTP", conf, o.Evidence)
				if o.HostFrom != "" && o.Host != "" {
					if note := "dirección tomada del " + o.HostFrom; !contains(e.Notes, note) && len(e.Notes) < 4 {
						e.Notes = append(e.Notes, note)
					}
				}
				for _, m := range matched {
					t.Links[o.ID] = append(t.Links[o.ID], m.ID)
					rt := m.Method + " " + m.Route
					if !contains(e.Routes, rt) {
						e.Routes = append(e.Routes, rt)
					}
				}
			case model.OutGRPC:
				targets := grpcByService[o.Service]
				var targetRepo string
				for _, te := range targets {
					if te.Repo == r.Repo.Name {
						continue
					}
					targetRepo = te.Repo
					if o.RPC != "" && strings.EqualFold(te.RPC, o.RPC) {
						t.Links[o.ID] = append(t.Links[o.ID], te.ID)
					}
				}
				if targetRepo == "" {
					t.Unmatched = append(t.Unmatched, o)
					// A service nobody in the workspace serves (its repo is not
					// here; the client is built from stubs of a package): the
					// call is in the code, so it is on the map, with what is
					// known of the other side — its name. One the repo serves
					// itself is a call between its own programs.
					if svc := lastSeg(o.Service); svc != "" && len(targets) == 0 {
						id := ExternalNodeID("grpc:" + strings.ToLower(svc))
						externals[id], externalSub[id] = svc, "servicio gRPC · sin código analizado en el workspace"
						e := addEdge(from, id, EdgeSync, "gRPC", "gRPC", model.ConfHigh, o.Evidence)
						if o.RPC != "" && len(e.Routes) < 12 && !contains(e.Routes, svc+"/"+o.RPC) {
							e.Routes = append(e.Routes, svc+"/"+o.RPC)
						}
					}
					continue
				}
				e := addEdge(from, RepoNodeID(targetRepo), EdgeSync, "gRPC", "gRPC", model.ConfHigh, o.Evidence)
				if o.RPC != "" && !contains(e.Routes, o.Service+"/"+o.RPC) {
					e.Routes = append(e.Routes, o.Service+"/"+o.RPC)
				}
			case model.OutProduce:
				infra := InfraNodeID(o.Broker)
				infraUsed[o.Broker] = true
				if topicsBy[o.Broker] == nil {
					topicsBy[o.Broker] = map[string]bool{}
				}
				e := addEdge(from, infra, EdgeAsync, InfraLabel(o.Broker), "publica", model.ConfHigh, o.Evidence)
				if o.Topic == "" {
					continue // the topic's name is not in the code
				}
				topicsBy[o.Broker][o.Topic] = true
				if !contains(e.Topics, o.Topic) {
					e.Topics = append(e.Topics, o.Topic)
				}
				t.Links[o.ID] = append(t.Links[o.ID], t.Consumers[o.Broker+"|"+o.Topic]...)
			case model.OutDB:
				sid := storeOf(o)
				infraUsed[strings.TrimPrefix(sid, "infra:")] = true
				storeRepos[sid] = appendUniq(storeRepos[sid], r.Repo.Name)
				proto := StoreProtocol(o.DB)
				e := addEdge(from, sid, EdgeSync, proto, proto, confFor(o.Resolved), o.Evidence)
				addTables(e, o, proto)
			}
		}
		for _, e := range r.Entries {
			if e.Kind != model.EntryConsumer {
				continue
			}
			infraUsed[e.Broker] = true
			if topicsBy[e.Broker] == nil {
				topicsBy[e.Broker] = map[string]bool{}
			}
			topicsBy[e.Broker][e.Topic] = true
			ed := addEdge(InfraNodeID(e.Broker), from, EdgeAsync, InfraLabel(e.Broker), e.Topic, model.ConfHigh, e.Evidence)
			if !contains(ed.Topics, e.Topic) {
				ed.Topics = append(ed.Topics, e.Topic)
				ed.Label = strings.Join(ed.Topics, ", ")
			}
		}
	}
	// Code dependencies between repos (contracts, shared libraries).
	for _, a := range repos {
		for _, b := range repos {
			if a.Repo.Name == b.Repo.Name {
				continue
			}
			for _, d := range a.Config.Dependencies {
				if dependsOn(d, b) {
					label := "importa"
					if len(b.Inventory.Protos) > 0 && b.Type.Kind == model.KindLibrary {
						label = "importa .proto"
					}
					addEdge(RepoNodeID(a.Repo.Name), RepoNodeID(b.Repo.Name), EdgeDep, "código", label, model.ConfHigh, d.Evidence)
				}
			}
		}
	}

	t.Clients = clientEdges(repos, byName, addEdge)
	configEdges(repos, byName, addEdge)

	for _, k := range order {
		t.Edges = append(t.Edges, *edges[k])
	}

	// Nodes
	for _, r := range repos {
		n := Node{ID: RepoNodeID(r.Repo.Name), Kind: "repo", Label: r.Repo.Name, Repo: r.Repo.Name, RepoID: r.Repo.ID,
			Lang: PrimaryLang(r), Runtime: r.Inventory.Runtime, Subtitle: subtitle(r), RepoKind: r.Type.Kind, Units: Units(r)}
		for _, o := range r.Inventory.CodeOwners {
			for _, ow := range o.Owners {
				if !contains(n.Owners, ow) {
					n.Owners = append(n.Owners, ow)
				}
			}
		}
		for _, e := range r.Entries {
			if len(n.Evidence) < 3 {
				n.Evidence = append(n.Evidence, e.Evidence)
			}
		}
		for _, o := range r.Outbounds {
			if o.Kind != model.OutDB && len(n.Evidence) < 5 {
				n.Evidence = append(n.Evidence, o.Evidence)
			}
		}
		for _, k := range r.Inventory.K8s {
			if len(n.Evidence) < 6 {
				n.Evidence = append(n.Evidence, model.Evidence{Repo: r.Repo.Name, Path: k})
			}
		}
		n.Findings = append(n.Findings, r.Findings...)
		for _, sm := range r.StateMachines {
			n.Findings = append(n.Findings, sm.Alerts...)
		}
		if r.Monorepo != nil {
			n.Findings = append(n.Findings, r.Monorepo.Findings...)
		}
		sortFindings(n.Findings)
		t.Nodes = append(t.Nodes, n)
	}
	infraKinds := make([]string, 0, len(infraUsed))
	for k := range infraUsed {
		infraKinds = append(infraKinds, k)
	}
	sort.Strings(infraKinds)
	for _, k := range infraKinds {
		kind := InfraKind(InfraNodeID(k))
		n := Node{ID: InfraNodeID(k), Kind: "infra", Label: InfraLabel(kind), InfraKind: kind}
		_, name, isStore := strings.Cut(k, "/")
		switch {
		case len(topicsBy[k]) > 0:
			for x := range topicsBy[k] {
				n.Topics = append(n.Topics, x)
			}
			sort.Strings(n.Topics)
			n.Subtitle = plural(len(n.Topics), "tópico", "tópicos")
		case isStore && !strings.HasPrefix(name, "@"):
			n.Subtitle = "«" + name + "»"
			if users := storeRepos[n.ID]; len(users) > 1 {
				n.Subtitle += " · compartida por " + fmt.Sprint(len(users)) + " servicios"
			}
		default:
			n.Subtitle = infraSubtitle[sdk.CatOf(kind)]
			if n.Subtitle == "" {
				n.Subtitle = "infraestructura"
			}
			if isStore && len(repos) > 1 {
				n.Subtitle += " de " + strings.TrimPrefix(name, "@")
			}
		}
		t.Nodes = append(t.Nodes, n)
	}
	extIDs := make([]string, 0, len(externals))
	for id := range externals {
		extIDs = append(extIDs, id)
	}
	sort.Strings(extIDs)
	for _, id := range extIDs {
		sub := "sistema externo"
		if externalSub[id] != "" {
			sub = externalSub[id]
		}
		t.Nodes = append(t.Nodes, Node{ID: id, Kind: "external", Label: externals[id], Subtitle: sub})
	}
	// Data stores and shared data: on the store and on each repo involved.
	t.Stores = Stores(repos)
	t.DataFindings = SharedData(repos, t.Stores)
	if t.Stores == nil {
		t.Stores = []Store{}
	}
	if t.DataFindings == nil {
		t.DataFindings = []model.Finding{}
	}
	for i := range t.Nodes {
		n := &t.Nodes[i]
		seen := map[string]bool{}
		for _, f := range t.DataFindings {
			if n.Kind == "repo" && f.Repo == n.Repo {
				n.Findings = append(n.Findings, f)
			} else if n.ID == f.NodeID && !seen[f.Title] {
				seen[f.Title] = true
				n.Findings = append(n.Findings, f)
			}
		}
	}
	// Inputs and outputs per node, in words.
	label := map[string]string{}
	for _, n := range t.Nodes {
		label[n.ID] = n.Label
	}
	for i := range t.Nodes {
		n := &t.Nodes[i]
		n.Inputs, n.Outputs = []string{}, []string{}
		if n.Evidence == nil {
			n.Evidence = []model.Evidence{}
		}
		if n.Findings == nil {
			n.Findings = []model.Finding{}
		}
		for _, e := range t.Edges {
			switch {
			case e.To == n.ID && e.Kind != EdgeDep:
				if e.Kind == EdgeAsync {
					n.Inputs = append(n.Inputs, fmt.Sprintf("%s · %s", e.Protocol, strings.Join(e.Topics, ", ")))
				} else {
					n.Inputs = append(n.Inputs, fmt.Sprintf("%s desde %s", e.Protocol, label[e.From]))
				}
			case e.From == n.ID && e.Kind != EdgeDep:
				if e.Kind == EdgeAsync && len(e.Topics) == 0 {
					n.Outputs = append(n.Outputs, "publica en "+label[e.To])
				} else if e.Kind == EdgeAsync {
					n.Outputs = append(n.Outputs, fmt.Sprintf("%s · %s", label[e.To], strings.Join(e.Topics, ", ")))
				} else {
					n.Outputs = append(n.Outputs, fmt.Sprintf("%s a %s", e.Protocol, label[e.To]))
				}
			}
		}
	}
	if t.Unmatched == nil {
		t.Unmatched = []model.Outbound{}
	}
	if t.Clients == nil {
		t.Clients = []Client{}
	}
	return t.Normalized()
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// addTables lists the tables a db edge touches ("escribe invoices") and
// names up to three of them in the label.
func addTables(e *Edge, o model.Outbound, base string) {
	verb := "usa"
	switch o.Access {
	case "write":
		verb = "escribe"
	case "read":
		verb = "lee"
	}
	var names []string
	for _, t := range o.Tables {
		if r := verb + " " + t; !contains(e.Routes, r) {
			e.Routes = append(e.Routes, r)
		}
	}
	for _, r := range e.Routes {
		if _, t, ok := strings.Cut(r, " "); ok && !contains(names, t) {
			names = append(names, t)
		}
	}
	if len(names) == 0 {
		return
	}
	if len(names) > 3 {
		names = append(names[:3], fmt.Sprintf("+%d", len(names)-3))
	}
	e.Label = base + " · " + strings.Join(names, ", ")
}

var infraSubtitle = map[string]string{
	sdk.CatSQL: "base de datos", sdk.CatDoc: "base de datos", sdk.CatKV: "caché / clave-valor", sdk.CatSearch: "buscador",
	sdk.CatStorage: "almacenamiento de archivos", sdk.CatQueue: "mensajería",
}

func confFor(resolved bool) string {
	if resolved {
		return model.ConfHigh
	}
	return model.ConfMedium
}

func confRank(c string) int {
	switch c {
	case model.ConfHigh:
		return 3
	case model.ConfMedium:
		return 2
	case model.ConfLow:
		return 1
	case model.ConfDeclared:
		return 4 // a person confirmed it: never replaced by an inference
	}
	return 0
}

func dependsOn(d model.Dependency, b model.RepoResult) bool {
	n := d.Name
	if b.Config.ModuleName != "" && (n == b.Config.ModuleName || strings.HasPrefix(n, b.Config.ModuleName+"/")) {
		return true
	}
	if strings.Contains(n, "../"+b.Repo.Name+"/") || n == b.Repo.Name {
		return true
	}
	return false
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

var sevRank = map[string]int{model.SevHigh: 3, model.SevMedium: 2, model.SevLow: 1}

func sortFindings(fs []model.Finding) {
	sort.SliceStable(fs, func(i, j int) bool { return sevRank[fs[i].Severity] > sevRank[fs[j].Severity] })
}

// Normalized replaces nil lists and maps with empty ones: a single repo with
// no connections has no edges, and clients iterate «edges», not «null».
func (t Topology) Normalized() Topology {
	if t.Nodes == nil {
		t.Nodes = []Node{}
	}
	if t.Edges == nil {
		t.Edges = []Edge{}
	}
	if t.Links == nil {
		t.Links = map[string][]string{}
	}
	if t.Consumers == nil {
		t.Consumers = map[string][]string{}
	}
	if t.Unmatched == nil {
		t.Unmatched = []model.Outbound{}
	}
	return t
}

func appendUniq(xs []string, s string) []string {
	if contains(xs, s) {
		return xs
	}
	return append(xs, s)
}

// lastSeg is the name of a gRPC service without its package: «acme.v1.Orders».
func lastSeg(s string) string {
	if i := strings.LastIndexByte(s, '.'); i >= 0 {
		return s[i+1:]
	}
	return s
}
