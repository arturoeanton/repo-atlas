package graph

import (
	"fmt"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/sdk"
)

// Store is a data store of the workspace (a database, a cache, a bucket)
// with who uses it: the «Datos» view of the topology, one row per store and
// not per engine.
type Store struct {
	ID    string `json:"id"`   // the topology node
	Kind  string `json:"kind"` // postgres, mongodb, s3…
	Label string `json:"label"`
	// Name is the name the configuration or the code gives it ("" when
	// neither does: it is then «the PostgreSQL of <repo>»).
	Name   string      `json:"name,omitempty"`
	Users  []StoreUser `json:"users"`
	Shared bool        `json:"shared,omitempty"`
}

// StoreUser is a repo that uses a store, and how.
type StoreUser struct {
	Repo     string         `json:"repo"`
	Access   string         `json:"access"` // lee | escribe | lee y escribe | usa
	Reads    []string       `json:"reads,omitempty"`
	Writes   []string       `json:"writes,omitempty"`
	Evidence model.Evidence `json:"evidence"`
}

// Rules of the findings about shared data.
const (
	RuleSharedStore = "shared-database"
	RuleSharedTable = "shared-table"
)

// Stores lists the data stores the repos' code reaches, with their users.
func Stores(repos []model.RepoResult) []Store {
	byID := map[string]*Store{}
	users := map[string]*StoreUser{}
	var order []string
	for _, r := range repos {
		storeOf := StoreResolver(r)
		for _, o := range r.Outbounds {
			if o.Kind != model.OutDB || o.DB == "" || o.DB == "db" || sdk.CatOf(o.DB) == sdk.CatQueue {
				continue
			}
			id := storeOf(o)
			s := byID[id]
			if s == nil {
				name := StoreName(r, o.DB)
				if _, n, ok := strings.Cut(strings.TrimPrefix(id, "infra:"), "/"); ok && !strings.HasPrefix(n, "@") {
					name = n
				}
				s = &Store{ID: id, Kind: o.DB, Label: InfraLabel(o.DB), Name: name}
				byID[id] = s
				order = append(order, id)
			}
			k := id + "|" + r.Repo.Name
			u := users[k]
			if u == nil {
				u = &StoreUser{Repo: r.Repo.Name, Evidence: o.Evidence}
				users[k] = u
			}
			switch o.Access {
			case "write":
				if len(o.Tables) == 0 {
					u.Writes = appendUniq(u.Writes, "")
				}
				for _, t := range o.Tables {
					u.Writes = appendUniq(u.Writes, t)
				}
			case "read":
				if len(o.Tables) == 0 {
					u.Reads = appendUniq(u.Reads, "")
				}
				for _, t := range o.Tables {
					u.Reads = appendUniq(u.Reads, t)
				}
			}
		}
	}
	sort.Strings(order)
	out := make([]Store, 0, len(order))
	for _, id := range order {
		s := byID[id]
		for _, r := range repos {
			u := users[id+"|"+r.Repo.Name]
			if u == nil {
				continue
			}
			rd, wr := len(u.Reads) > 0, len(u.Writes) > 0
			switch {
			case rd && wr:
				u.Access = "lee y escribe"
			case wr:
				u.Access = "escribe"
			case rd:
				u.Access = "lee"
			default:
				u.Access = "usa"
			}
			u.Reads, u.Writes = named(u.Reads), named(u.Writes)
			s.Users = append(s.Users, *u)
		}
		s.Shared = len(s.Users) > 1
		out = append(out, *s)
	}
	return out
}

// named drops the "" that marks an access with no table known, sorted.
func named(ts []string) []string {
	var out []string
	for _, t := range ts {
		if t != "" {
			out = append(out, t)
		}
	}
	sort.Strings(out)
	return out
}

func storeTitle(s Store) string {
	if s.Name != "" {
		return "«" + s.Name + "» (" + s.Label + ")"
	}
	return s.Label
}

// SharedData reports what the code shows about data shared between
// services, which an architecture review wants to see:
//
//   - a store several repos use (the same database name in their
//     configuration): one finding per store;
//   - a table a repo reads and never writes while another repo of the
//     workspace writes it, each with its own database of the same engine:
//     the reader depends on the writer's data (it shares the database, or
//     reads a copy of it).
func SharedData(repos []model.RepoResult, stores []Store) []model.Finding {
	var out []model.Finding
	for _, s := range stores {
		if !s.Shared {
			continue
		}
		var names []string
		for _, u := range s.Users {
			names = append(names, u.Repo+" ("+u.Access+")")
		}
		for _, u := range s.Users {
			out = append(out, model.Finding{
				ID: RuleSharedStore + ":" + s.ID + ":" + u.Repo, Repo: u.Repo, Rule: RuleSharedStore, Severity: model.SevMedium, NodeID: s.ID,
				Title:    fmt.Sprintf("Base compartida %s: la usan %s", storeTitle(s), strings.Join(names, ", ")),
				Evidence: u.Evidence,
			})
		}
	}
	// table -> engine -> repo -> access
	type use struct {
		reads, writes bool
		store         string
		ev            model.Evidence
	}
	tables := map[string]map[string]*use{}
	for _, r := range repos {
		storeOf := StoreResolver(r)
		for _, o := range r.Outbounds {
			if o.Kind != model.OutDB || sdk.CatOf(o.DB) != sdk.CatSQL {
				continue
			}
			for _, t := range o.Tables {
				k := o.DB + "|" + strings.ToLower(t)
				if tables[k] == nil {
					tables[k] = map[string]*use{}
				}
				u := tables[k][r.Repo.Name]
				if u == nil {
					u = &use{store: storeOf(o)}
					tables[k][r.Repo.Name] = u
				}
				if o.Access == "write" {
					u.writes = true
				} else {
					u.reads = true
					if u.ev.Path == "" {
						u.ev = o.Evidence
					}
				}
			}
		}
	}
	keys := make([]string, 0, len(tables))
	for k := range tables {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		byRepo := tables[k]
		if len(byRepo) < 2 {
			continue
		}
		kind, table, _ := strings.Cut(k, "|")
		var writers []string
		for _, r := range repos {
			if u := byRepo[r.Repo.Name]; u != nil && u.writes {
				writers = append(writers, r.Repo.Name)
			}
		}
		if len(writers) == 0 {
			continue
		}
		for _, r := range repos {
			u := byRepo[r.Repo.Name]
			if u == nil || u.writes || !u.reads {
				continue
			}
			same := false // already one shared store: reported above
			for _, w := range writers {
				same = same || byRepo[w].store == u.store
			}
			if same {
				continue
			}
			out = append(out, model.Finding{
				ID: RuleSharedTable + ":" + kind + ":" + table + ":" + r.Repo.Name, Repo: r.Repo.Name, Rule: RuleSharedTable, Severity: model.SevMedium, NodeID: u.store,
				Title: fmt.Sprintf("%s lee la tabla «%s» y nunca la escribe; la escribe %s: depende de sus datos (comparte la base o lee una copia)",
					r.Repo.Name, table, strings.Join(writers, ", ")),
				Evidence: u.ev,
			})
		}
	}
	return out
}
