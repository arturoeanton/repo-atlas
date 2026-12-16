// Package graph builds the cross-repo topology (stage 4) and answers graph
// queries (neighbors, consumers of a topic or contract, paths).
package graph

import (
	"fmt"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// Node is a repo, an infrastructure component or an external system.
type Node struct {
	ID       string           `json:"id"`
	Kind     string           `json:"kind"` // repo | infra
	Label    string           `json:"label"`
	Repo     string           `json:"repo,omitempty"`
	RepoID   int64            `json:"repo_id,omitempty"`
	Lang     string           `json:"lang,omitempty"`
	Runtime  string           `json:"runtime,omitempty"`
	Subtitle string           `json:"subtitle"`
	RepoKind string           `json:"repo_kind,omitempty"`
	Owners   []string         `json:"owners,omitempty"`
	Inputs   []string         `json:"inputs"`
	Outputs  []string         `json:"outputs"`
	Topics   []string         `json:"topics,omitempty"`
	Evidence []model.Evidence `json:"evidence"`
	Findings []model.Finding  `json:"findings"`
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
}

// RepoNodeID returns the node id of a repo.
func RepoNodeID(name string) string { return "repo:" + name }

// InfraNodeID returns the node id of an infra component.
func InfraNodeID(kind string) string { return "infra:" + kind }

var infraLabel = map[string]string{
	"kafka": "Kafka", "postgres": "PostgreSQL", "mysql": "MySQL", "mongodb": "MongoDB", "redis": "Redis",
	"rabbitmq": "RabbitMQ", "sqs": "SQS", "jms": "JMS", "db": "Base de datos", "sqlserver": "SQL Server",
	"nats": "NATS", "sns": "SNS", "servicebus": "Azure Service Bus", "celery": "Celery", "bullmq": "BullMQ",
	"sqlite": "SQLite", "oracle": "Oracle", "mariadb": "MariaDB", "couchbase": "Couchbase", "cassandra": "Cassandra",
	"dynamodb": "DynamoDB", "elasticsearch": "Elasticsearch", "bolt": "BoltDB", "badger": "Badger",
}

// InfraLabel returns the display name of an infra kind.
func InfraLabel(k string) string {
	if l, ok := infraLabel[k]; ok {
		return l
	}
	return k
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
	topicsBy := map[string]map[string]bool{}

	for _, r := range repos {
		from := RepoNodeID(r.Repo.Name)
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
						if len(matched) > 0 {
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
					continue
				}
				e := addEdge(from, RepoNodeID(target), EdgeSync, "HTTP", "HTTP", conf, o.Evidence)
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
				topicsBy[o.Broker][o.Topic] = true
				e := addEdge(from, infra, EdgeAsync, InfraLabel(o.Broker), "publica", model.ConfHigh, o.Evidence)
				if !contains(e.Topics, o.Topic) {
					e.Topics = append(e.Topics, o.Topic)
				}
				t.Links[o.ID] = append(t.Links[o.ID], t.Consumers[o.Broker+"|"+o.Topic]...)
			case model.OutDB:
				infraUsed[o.DB] = true
				e := addEdge(from, InfraNodeID(o.DB), EdgeSync, "SQL", sqlLabel(o.DB), confFor(o.Resolved), o.Evidence)
				addTables(e, o, sqlLabel(o.DB))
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
	dbNames := map[string]map[string]bool{}
	for _, r := range repos {
		for _, i := range r.Config.Infra {
			if i.Database != "" {
				if dbNames[i.Kind] == nil {
					dbNames[i.Kind] = map[string]bool{}
				}
				dbNames[i.Kind][i.Database] = true
			}
		}
	}
	for _, r := range repos {
		n := Node{ID: RepoNodeID(r.Repo.Name), Kind: "repo", Label: r.Repo.Name, Repo: r.Repo.Name, RepoID: r.Repo.ID,
			Lang: PrimaryLang(r), Runtime: r.Inventory.Runtime, Subtitle: subtitle(r), RepoKind: r.Type.Kind}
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
		n := Node{ID: InfraNodeID(k), Kind: "infra", Label: InfraLabel(k)}
		if ts := topicsBy[k]; len(ts) > 0 {
			for x := range ts {
				n.Topics = append(n.Topics, x)
			}
			sort.Strings(n.Topics)
			n.Subtitle = plural(len(ts), "tópico", "tópicos")
		} else if dbs := dbNames[k]; len(dbs) > 0 {
			n.Subtitle = plural(len(dbs), "base de datos", "bases de datos")
		} else {
			n.Subtitle = "infraestructura"
		}
		t.Nodes = append(t.Nodes, n)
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
				if e.Kind == EdgeAsync {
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

func sqlLabel(db string) string {
	if db == "mongodb" || db == "redis" {
		return InfraLabel(db)
	}
	return "SQL"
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
