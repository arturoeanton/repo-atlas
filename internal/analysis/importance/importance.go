// Package importance is stage 9: it ranks files by
// normalize(dependents) + normalize(churn_90d) + 1.5 × in_critical_flow, and
// derives the deterministic part of the "theory of the system" (critical
// flow, reading path, implicit decisions, concepts and owners).
package importance

import (
	"fmt"
	"math"
	"path"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/flows"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/graph"
)

// KeyFile is a ranked file.
type KeyFile struct {
	Repo       string  `json:"repo"`
	Path       string  `json:"path"`
	Lines      int     `json:"lines"`
	Role       string  `json:"role"`
	Dependents int     `json:"dependents"`
	Churn90    *int    `json:"churn_90d"`
	InCritical bool    `json:"in_critical"`
	Score      float64 `json:"score"`
}

// Decision is an implicit design decision found by rules.
type Decision struct {
	ID       string           `json:"id"`
	Title    string           `json:"title"`
	Detail   string           `json:"detail"`
	Severity string           `json:"severity"` // info | atencion | riesgo
	Evidence []model.Evidence `json:"evidence"`
}

// Concept is a domain concept with the file that defines it.
type Concept struct {
	Name     string         `json:"name"`
	Kind     string         `json:"kind"`
	Evidence model.Evidence `json:"evidence"`
}

// Owner groups repos by CODEOWNERS team.
type Owner struct {
	Team  string   `json:"team"`
	Repos []string `json:"repos"`
}

// ReadingItem is a file in the recommended reading path.
type ReadingItem struct {
	Repo    string `json:"repo"`
	Path    string `json:"path"`
	Role    string `json:"role"`
	Minutes int    `json:"minutes"`
	Lines   int    `json:"lines"`
}

// Theory is the deterministic base of the Theory view.
type Theory struct {
	CriticalFlowID string              `json:"critical_flow_id,omitempty"`
	CriticalChain  []flows.Participant `json:"critical_chain"`
	CriticalShare  *int                `json:"critical_share_pct"`
	KeyFiles       []KeyFile           `json:"key_files"`
	ReadingPath    []ReadingItem       `json:"reading_path"`
	Decisions      []Decision          `json:"decisions"`
	Concepts       []Concept           `json:"concepts"`
	Owners         []Owner             `json:"owners"`
	Repos          int                 `json:"repos"`
	// RepoKeyFiles is the per-repo ranking (top RepoKeyFilesMax), used by
	// the «Resumen» card; not stored with the theory.
	RepoKeyFiles map[string][]KeyFile `json:"-"`
}

// RepoKeyFilesMax caps Theory.RepoKeyFiles per repo.
const RepoKeyFilesMax = 8

var generic = map[string]bool{
	"main": true, "init": true, "get": true, "set": true, "new": true, "run": true, "start": true, "close": true,
	"string": true, "error": true, "handler": true, "index": true, "default": true, "test": true, "build": true,
	"create": true, "update": true, "delete": true, "save": true, "load": true, "execute": true, "handle": true,
}

// Build ranks the files of a workspace and assembles the theory base.
func Build(repos []model.RepoResult, topo graph.Topology, fl []flows.Flow) Theory {
	th := Theory{Repos: len(repos)}
	type fileKey struct{ repo, path string }
	defs := map[fileKey][]string{}
	protoNames := map[fileKey][]string{}
	lines := map[fileKey]int{}
	refsByFile := map[fileKey]map[string]bool{}
	for _, r := range repos {
		for _, f := range r.Files {
			if !f.Test {
				lines[fileKey{r.Repo.Name, f.Path}] = f.Lines
			}
		}
		for _, f := range r.Facts.Functions {
			if f.Test || len(f.Name) < 4 || generic[strings.ToLower(f.Name)] {
				continue
			}
			k := fileKey{r.Repo.Name, f.Path}
			defs[k] = append(defs[k], f.Name)
		}
		for _, c := range r.Facts.Classes {
			k := fileKey{r.Repo.Name, c.Path}
			defs[k] = append(defs[k], c.Name)
		}
		for _, e := range r.Facts.Enums {
			k := fileKey{r.Repo.Name, e.Path}
			defs[k] = append(defs[k], e.Name)
		}
		for _, p := range r.Facts.Protos {
			k := fileKey{r.Repo.Name, p.Path}
			for _, s := range p.Services {
				protoNames[k] = append(protoNames[k], s.Name)
			}
			protoNames[k] = append(protoNames[k], p.Messages...)
		}
		addRef := func(k fileKey, tok string) {
			if refsByFile[k] == nil {
				refsByFile[k] = map[string]bool{}
			}
			refsByFile[k][strings.ToLower(tok)] = true
		}
		for _, c := range r.Facts.Calls {
			k := fileKey{r.Repo.Name, c.Path}
			addRef(k, c.Name)
			for _, seg := range strings.FieldsFunc(c.Callee, func(r rune) bool { return r == '.' || r == '(' || r == ')' || r == ' ' }) {
				addRef(k, seg)
			}
		}
		for _, im := range r.Facts.Imports {
			k := fileKey{r.Repo.Name, im.Path}
			for _, seg := range strings.FieldsFunc(im.Module, func(r rune) bool { return r == '.' || r == '/' }) {
				addRef(k, seg)
			}
		}
		for _, c := range r.Facts.Classes {
			k := fileKey{r.Repo.Name, c.Path}
			for _, b := range c.Bases {
				for _, seg := range strings.Split(b, ".") {
					addRef(k, seg)
				}
			}
		}
		for _, a := range r.Facts.Annotations {
			for _, x := range a.Args {
				for _, seg := range strings.Split(x.Value, ".") {
					addRef(fileKey{r.Repo.Name, a.Path}, seg)
				}
			}
		}
	}
	// Inverted index: token -> files that reference it.
	refIndex := map[string][]fileKey{}
	for k, toks := range refsByFile {
		for t := range toks {
			refIndex[t] = append(refIndex[t], k)
		}
	}
	dependents := map[fileKey]int{}
	for k, names := range defs {
		set := map[fileKey]bool{}
		for _, n := range names {
			for _, other := range refIndex[strings.ToLower(n)] {
				if other != k && other.repo == k.repo {
					set[other] = true
				}
			}
		}
		dependents[k] = len(set)
	}
	for k, names := range protoNames {
		set := map[fileKey]bool{}
		for tok, files := range refIndex {
			for _, n := range names {
				if len(n) >= 4 && strings.Contains(tok, strings.ToLower(n)) {
					for _, f := range files {
						set[f] = true
					}
					break
				}
			}
		}
		dependents[k] = len(set)
		lines[k] = max(lines[k], 1)
	}

	// Critical flow files.
	critical := map[fileKey]bool{}
	var crit *flows.Flow
	for i := range fl {
		if fl[i].Critical {
			crit = &fl[i]
		}
	}
	funcPath := map[string]fileKey{}
	for _, r := range repos {
		for _, f := range r.Facts.Functions {
			funcPath[f.ID] = fileKey{r.Repo.Name, f.Path}
		}
	}
	var critOrder []fileKey
	addCrit := func(k fileKey) {
		if k.path == "" || critical[k] {
			return
		}
		critical[k] = true
		critOrder = append(critOrder, k)
	}
	if crit != nil {
		th.CriticalFlowID = crit.ID
		th.CriticalChain = crit.Participants
		// Contracts used by the flow go first in reading order.
		for _, s := range crit.Steps {
			if strings.HasSuffix(s.Label, "· gRPC") {
				for k, names := range protoNames {
					for _, n := range names {
						if strings.HasPrefix(s.Label, n+" ") || containsRPC(repos, k, strings.TrimSuffix(s.Label, " · gRPC")) {
							addCrit(k)
						}
					}
				}
			}
		}
		for _, s := range crit.Steps {
			if s.Kind == flows.StepReturn {
				continue
			}
			addCrit(fileKey{s.Evidence.Repo, s.Evidence.Path})
			for _, id := range crit.Functions[s.To] {
				addCrit(funcPath[id])
			}
		}
		// Share of the other flows that reuse pieces of the critical flow.
		if len(fl) > 1 {
			core := map[string]bool{}
			for _, p := range crit.Participants {
				core[p.ID] = true
			}
			shared := 0
			for _, f := range fl {
				if f.ID == crit.ID {
					continue
				}
				n := 0
				for _, p := range f.Participants {
					if core[p.ID] {
						n++
					}
				}
				if n >= 2 {
					shared++
				}
			}
			pct := int(math.Round(float64(shared) * 100 / float64(len(fl)-1)))
			th.CriticalShare = &pct
		}
	}

	churn := func(k fileKey) *int {
		for _, r := range repos {
			if r.Repo.Name == k.repo && r.Git.Available {
				n := r.Git.Churn90[k.path]
				return &n
			}
		}
		return nil
	}
	maxDep, maxChurn := 1, 1
	for k := range lines {
		if dependents[k] > maxDep {
			maxDep = dependents[k]
		}
		if c := churn(k); c != nil && *c > maxChurn {
			maxChurn = *c
		}
	}
	roles := roleIndex(repos)
	var all []KeyFile
	for k, n := range lines {
		kf := KeyFile{Repo: k.repo, Path: k.path, Lines: n, Dependents: dependents[k], Churn90: churn(k), InCritical: critical[k], Role: roles[k.repo+"|"+k.path]}
		c := 0
		if kf.Churn90 != nil {
			c = *kf.Churn90
		}
		score := float64(kf.Dependents)/float64(maxDep) + float64(c)/float64(maxChurn)
		if kf.InCritical {
			score += 1.5
		}
		kf.Score = math.Round(score*100) / 100
		if kf.Role == "" {
			kf.Role = fmt.Sprintf("Usado por %d archivos", kf.Dependents)
		}
		if kf.Score > 0 {
			all = append(all, kf)
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Score != all[j].Score {
			return all[i].Score > all[j].Score
		}
		return all[i].Repo+all[i].Path < all[j].Repo+all[j].Path
	})
	th.RepoKeyFiles = map[string][]KeyFile{}
	for _, kf := range all {
		if len(th.RepoKeyFiles[kf.Repo]) < RepoKeyFilesMax {
			th.RepoKeyFiles[kf.Repo] = append(th.RepoKeyFiles[kf.Repo], kf)
		}
	}
	if len(all) > 15 {
		all = all[:15]
	}
	th.KeyFiles = all

	// Reading path: critical flow files in flow order (≈ 40 lines per minute).
	for _, k := range critOrder {
		if len(th.ReadingPath) >= 7 {
			break
		}
		n := lines[k]
		role := roles[k.repo+"|"+k.path]
		if role == "" {
			role = fmt.Sprintf("Usado por %d archivos", dependents[k])
		}
		th.ReadingPath = append(th.ReadingPath, ReadingItem{Repo: k.repo, Path: k.path, Lines: n, Role: role, Minutes: max(1, int(math.Ceil(float64(n)/40)))})
	}

	th.Decisions = decisions(repos, topo)
	th.Concepts = concepts(repos)
	th.Owners = owners(repos)
	// Empty lists, never null: the UI renders them directly.
	if th.CriticalChain == nil {
		th.CriticalChain = []flows.Participant{}
	}
	if th.KeyFiles == nil {
		th.KeyFiles = []KeyFile{}
	}
	if th.ReadingPath == nil {
		th.ReadingPath = []ReadingItem{}
	}
	if th.Decisions == nil {
		th.Decisions = []Decision{}
	}
	if th.Concepts == nil {
		th.Concepts = []Concept{}
	}
	if th.Owners == nil {
		th.Owners = []Owner{}
	}
	return th
}

func containsRPC(repos []model.RepoResult, k struct{ repo, path string }, rpc string) bool {
	for _, r := range repos {
		if r.Repo.Name != k.repo {
			continue
		}
		for _, p := range r.Facts.Protos {
			if p.Path != k.path {
				continue
			}
			for _, s := range p.Services {
				for _, x := range s.RPCs {
					if x.Name == rpc {
						return true
					}
				}
			}
		}
	}
	return false
}

func roleIndex(repos []model.RepoResult) map[string]string {
	roles := map[string]string{}
	set := func(repo, p, role string) {
		k := repo + "|" + p
		if roles[k] == "" {
			roles[k] = role
		}
	}
	for _, r := range repos {
		for _, e := range r.Entries {
			switch e.Kind {
			case model.EntryHTTP:
				set(r.Repo.Name, e.Evidence.Path, "Entrada HTTP: "+e.Method+" "+e.Route)
			case model.EntryGRPC:
				set(r.Repo.Name, e.Evidence.Path, "Implementa el servicio gRPC "+e.Service)
			case model.EntryConsumer:
				set(r.Repo.Name, e.Evidence.Path, "Consume "+e.Topic)
			case model.EntryCron:
				set(r.Repo.Name, e.Evidence.Path, "Tarea programada ("+e.Schedule+")")
			case model.EntryJob:
				set(r.Repo.Name, e.Evidence.Path, "Arranca solo: "+e.Schedule)
			}
		}
		for _, o := range r.Outbounds {
			switch o.Kind {
			case model.OutProduce:
				set(r.Repo.Name, o.Evidence.Path, "Publica "+o.Topic)
			case model.OutGRPC:
				if o.RPC != "" {
					set(r.Repo.Name, o.Evidence.Path, "Llama por gRPC a "+o.Service)
				}
			case model.OutHTTP:
				set(r.Repo.Name, o.Evidence.Path, "Cliente HTTP de "+o.Method+" "+o.Route)
			case model.OutDB:
				set(r.Repo.Name, o.Evidence.Path, "Accede a la base de datos")
			}
		}
		for _, p := range r.Facts.Protos {
			var svcs []string
			for _, s := range p.Services {
				svcs = append(svcs, s.Name)
			}
			set(r.Repo.Name, p.Path, "Contrato .proto: "+strings.Join(svcs, ", "))
		}
		for _, sm := range r.StateMachines {
			set(r.Repo.Name, sm.Evidence.Path, "Estados de "+sm.Entity)
			if sm.DominantFile != "" {
				set(r.Repo.Name, sm.DominantFile, "Transiciones de "+sm.Entity)
			}
		}
	}
	return roles
}

func decisions(repos []model.RepoResult, topo graph.Topology) []Decision {
	var out []Decision
	// Async decoupling through a broker.
	producers := map[string][]model.Outbound{}
	consumers := map[string][]model.Entry{}
	for _, r := range repos {
		for _, o := range r.Outbounds {
			if o.Kind == model.OutProduce {
				producers[o.Broker+"|"+o.Topic] = append(producers[o.Broker+"|"+o.Topic], o)
			}
		}
		for _, e := range r.Entries {
			if e.Kind == model.EntryConsumer {
				consumers[e.Broker+"|"+e.Topic] = append(consumers[e.Broker+"|"+e.Topic], e)
			}
		}
	}
	keys := make([]string, 0, len(producers))
	for k := range producers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		cs := consumers[k]
		ps := producers[k]
		if len(cs) == 0 {
			continue
		}
		broker, topic, _ := strings.Cut(k, "|")
		var names []string
		for _, c := range cs {
			if c.Repo != ps[0].Repo {
				names = append(names, c.Repo)
			}
		}
		if len(names) == 0 {
			continue
		}
		out = append(out, Decision{
			ID: "async-" + topic, Severity: "info",
			Title:    fmt.Sprintf("%s separa %s de %s", graph.InfraLabel(broker), ps[0].Repo, strings.Join(names, ", ")),
			Detail:   fmt.Sprintf("Consistencia eventual: tras publicar %s, %s procesa el evento más tarde; el estado puede verse desfasado entre servicios.", topic, strings.Join(names, ", ")),
			Evidence: []model.Evidence{ps[0].Evidence, cs[0].Evidence},
		})
	}
	// Shared, unversioned contracts.
	for _, r := range repos {
		for _, p := range r.Facts.Protos {
			if len(p.Services) == 0 && len(p.Messages) == 0 {
				continue
			}
			users := 0
			base := path.Base(p.Path)
			for _, other := range repos {
				if other.Repo.Name == r.Repo.Name {
					continue
				}
				uses := false
				for _, s := range p.Services {
					for _, e := range other.Entries {
						if e.Service == s.Name {
							uses = true
						}
					}
					for _, o := range other.Outbounds {
						if o.Service == s.Name {
							uses = true
						}
					}
				}
				for _, d := range other.Config.Dependencies {
					if strings.HasSuffix(d.Name, "/"+base) {
						uses = true
					}
				}
				if uses {
					users++
				}
			}
			if users < 2 {
				continue
			}
			sev, detail := "info", fmt.Sprintf("%s lo usan %d repos.", path.Base(p.Path), users)
			if !strings.Contains(p.Package, ".v") {
				sev = "atencion"
				detail = fmt.Sprintf("Cualquier cambio en %s afecta a %d repos; el paquete %s no tiene versión.", path.Base(p.Path), users, p.Package)
			}
			out = append(out, Decision{ID: "contract-" + p.Path, Severity: sev, Title: "Los .proto son la fuente de verdad", Detail: detail,
				Evidence: []model.Evidence{{Repo: r.Repo.Name, Path: p.Path}}})
		}
	}
	// Dual writes and consumers without DLQ, from findings.
	for _, r := range repos {
		for _, f := range r.Findings {
			switch f.Rule {
			case "dual-write":
				out = append(out, Decision{ID: "dual-" + f.ID, Severity: "riesgo", Title: "La BD y el broker no fallan a la vez",
					Detail: "Se escribe en la base de datos y luego se publica sin outbox; si la publicación falla, el evento se pierde.", Evidence: []model.Evidence{f.Evidence}})
			case "consumer-no-dlq":
				out = append(out, Decision{ID: "dlq-" + f.ID, Severity: "atencion", Title: "Los mensajes fallidos no tienen destino",
					Detail: f.Title, Evidence: []model.Evidence{f.Evidence}})
			}
		}
	}
	return mergeDecisions(out)
}

func mergeDecisions(ds []Decision) []Decision {
	var out []Decision
	idx := map[string]int{}
	for _, d := range ds {
		k := d.Title + "|" + d.Detail
		if i, ok := idx[k]; ok {
			out[i].Evidence = append(out[i].Evidence, d.Evidence...)
			continue
		}
		idx[k] = len(out)
		out = append(out, d)
	}
	return out
}

func concepts(repos []model.RepoResult) []Concept {
	var out []Concept
	seen := map[string]bool{}
	for _, r := range repos {
		for _, sm := range r.StateMachines {
			if !seen[sm.Entity] {
				seen[sm.Entity] = true
				out = append(out, Concept{Name: sm.Entity, Kind: "entidad con estados", Evidence: sm.Evidence})
			}
		}
	}
	for _, r := range repos {
		for _, p := range r.Facts.Protos {
			for _, s := range p.Services {
				if !seen[s.Name] {
					seen[s.Name] = true
					out = append(out, Concept{Name: s.Name, Kind: "servicio", Evidence: model.Evidence{Repo: r.Repo.Name, Path: p.Path, Line: s.Line}})
				}
			}
		}
	}
	if len(out) > 8 {
		out = out[:8]
	}
	return out
}

func owners(repos []model.RepoResult) []Owner {
	by := map[string][]string{}
	var order []string
	for _, r := range repos {
		seen := map[string]bool{}
		for _, o := range r.Inventory.CodeOwners {
			for _, t := range o.Owners {
				if seen[t] {
					continue
				}
				seen[t] = true
				if _, ok := by[t]; !ok {
					order = append(order, t)
				}
				by[t] = append(by[t], r.Repo.Name)
			}
		}
	}
	var out []Owner
	for _, t := range order {
		out = append(out, Owner{Team: t, Repos: by[t]})
	}
	return out
}
