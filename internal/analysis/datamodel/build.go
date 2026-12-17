package datamodel

import (
	"fmt"
	"github.com/arturoeanton/repo-atlas/internal/analysis/sqlexplain"
	"regexp"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/detect"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/sdk"
	"github.com/arturoeanton/repo-atlas/internal/graph"
)

var sqlKinds = map[string]bool{"postgres": true, "mysql": true, "sqlserver": true, "sqlite": true, "mongodb": true, "oracle": true, "mariadb": true}

// tableStore reports whether a store holds tables or collections (a
// relational or document database), not a cache, a bucket or an index.
func tableStore(kind string) bool {
	c := sdk.CatOf(kind)
	return c == sdk.CatSQL || c == sdk.CatDoc || c == ""
}

// repoDBKind names the database a repo talks to: the SQL edges of the
// topology, then its db outbounds, its infra references and ORM config.
func repoDBKind(r model.RepoResult, rd RepoData, topo graph.Topology) string {
	count := map[string]int{}
	from := graph.RepoNodeID(r.Repo.Name)
	for _, e := range topo.Edges {
		if e.From == from && e.Kind == graph.EdgeSync && strings.HasPrefix(e.To, "infra:") && tableStore(graph.InfraKind(e.To)) {
			count[graph.InfraKind(e.To)] += len(e.Evidence) + 1
		}
	}
	for _, o := range r.Outbounds {
		if o.Kind == model.OutDB && o.DB != "" && tableStore(o.DB) {
			count[o.DB]++
		}
	}
	best, n := "", 0
	for k, c := range count {
		if k != "db" && (c > n || c == n && k < best) {
			best, n = k, c
		}
	}
	if best != "" {
		return best
	}
	for _, i := range r.Config.Infra {
		if sqlKinds[i.Kind] {
			return i.Kind
		}
	}
	if rd.Hint != "" {
		return rd.Hint
	}
	// Driver packages declared by the manifest (pg, mysql2, mongoose…).
	for _, d := range r.Config.Dependencies {
		if k := detect.DriverKind(d.Name); sqlKinds[k] {
			return k
		}
	}
	// SQL handed to a data gateway runs on the gateway's database: follow
	// the repo's HTTP/gRPC edges to the one service that has SQL edges.
	if len(r.DBVia) > 0 {
		if k := viaDBKind(from, topo); k != "" {
			return k
		}
	}
	return "db"
}

// viaDBKind is the single SQL database reached through the repos «from»
// calls (one hop): "" when there is none or more than one.
func viaDBKind(from string, topo graph.Topology) string {
	kinds := map[string]bool{}
	for _, e := range topo.Edges {
		if e.From != from || !strings.HasPrefix(e.To, "repo:") {
			continue
		}
		for _, g := range topo.Edges {
			if g.From == e.To && g.Kind == graph.EdgeSync && strings.HasPrefix(g.To, "infra:") && tableStore(graph.InfraKind(g.To)) {
				kinds[graph.InfraKind(g.To)] = true
			}
		}
	}
	if len(kinds) != 1 {
		return ""
	}
	for k := range kinds {
		if k != "db" {
			return k
		}
	}
	return ""
}

type tableAcc struct {
	t       *Table
	cols    map[string]*colAcc
	order   []string
	pkKnown bool
	defEv   []model.Evidence
	qEv     []model.Evidence
}

type colAcc struct {
	c                 Column
	ev                model.Evidence
	fkTable, fkColumn string // resolved table id + column
	relKind, conf     string
	card              string
	fromSQL           bool
}

// safeRepo extracts one repo: an odd file that trips the extractor loses
// that repo's tables, never the whole workspace's.
func safeRepo(r model.RepoResult, src map[string][]byte) (rd RepoData, err string) {
	defer func() {
		if p := recover(); p != nil {
			rd, err = RepoData{Repo: r.Repo.Name}, fmt.Sprintf("modelo de datos: error interno (%v); faltan sus tablas", p)
		}
	}()
	return Repo(r, src), ""
}

// Build merges the per-repo extraction into the workspace data model.
func Build(repos []model.RepoResult, sources map[string]map[string][]byte, topo graph.Topology) DataModel {
	tables := map[string]*tableAcc{}
	var ids []string
	acc := func(kind, name string) *tableAcc {
		id := kind + ":" + strings.ToLower(name)
		if a, ok := tables[id]; ok {
			return a
		}
		a := &tableAcc{t: &Table{ID: id, Name: name, DB: graph.InfraNodeID(kind)}, cols: map[string]*colAcc{}}
		tables[id] = a
		ids = append(ids, id)
		return a
	}
	kinds := map[string]string{}
	kidx := map[string]kindIndex{}
	var datas []RepoData
	var notes []string
	for _, r := range repos {
		rd, err := safeRepo(r, sources[r.Repo.Name])
		if err != "" {
			notes = append(notes, r.Repo.Name+": "+err)
		}
		datas = append(datas, rd)
		kinds[r.Repo.Name] = repoDBKind(r, rd, topo)
		kidx[r.Repo.Name] = newKindIndex(r.Facts.Imports)
	}
	// Tables declared by DDL and ORM classes (DDL first: its types win).
	type pendingFK struct {
		a    *tableAcc
		col  string
		raw  *rawCol
		kind string
		rd   RepoData
	}
	var fks []pendingFK
	for _, ddlPass := range []bool{true, false} {
		for _, rd := range datas {
			for _, rt := range rd.Tables {
				if (rt.Source == "ddl") != ddlPass {
					continue
				}
				kind := kidx[rd.Repo].of(rt.Ev.Path, kinds[rd.Repo])
				if rt.Engine != "" {
					kind = rt.Engine
				}
				a := acc(kind, rt.Name)
				if a.t.Kind == "" {
					a.t.Kind = rt.Kind
				}
				a.t.Sources = addUniq(a.t.Sources, rt.Source)
				a.t.DefinedIn = addUniq(a.t.DefinedIn, rd.Repo)
				if a.t.Entity == "" && rt.Entity != "" {
					a.t.Entity = rt.Entity
				}
				if rt.PKKnown {
					a.pkKnown = true
				}
				a.defEv = append(a.defEv, rt.Ev)
				for _, rc := range rt.Columns {
					key := strings.ToLower(rc.Name)
					ca, ok := a.cols[key]
					if !ok {
						ca = &colAcc{c: Column{Name: rc.Name, Type: rc.Type, Nullable: rc.Nullable}, ev: rc.Ev}
						a.cols[key] = ca
						a.order = append(a.order, key)
					}
					if ca.c.Type == "" {
						ca.c.Type = rc.Type
					}
					ca.c.PK = ca.c.PK || rc.PK
					ca.c.Unique = ca.c.Unique || rc.Unique
					ca.c.Nullable = ca.c.Nullable && rc.Nullable
					if ca.c.PK {
						ca.c.Nullable = false
					}
					if ca.ev.Path == "" {
						ca.ev = rc.Ev
					}
					if rc.FKTable != "" || rc.FKEntity != "" {
						fks = append(fks, pendingFK{a: a, col: key, raw: rc, kind: kind, rd: rd})
					}
				}
			}
		}
	}
	tableName := func(rd RepoData, name string) string {
		if t, ok := rd.Entities[name]; ok {
			return t.Name
		}
		return name
	}
	pkOf := func(id string) string {
		if a, ok := tables[id]; ok {
			for _, k := range a.order {
				if a.cols[k].c.PK {
					return a.cols[k].c.Name
				}
			}
			if ca, ok := a.cols["id"]; ok {
				return ca.c.Name
			}
		}
		return "id"
	}
	for _, f := range fks {
		ca := f.a.cols[f.col]
		if ca.fkTable != "" && confRank(ca.conf) >= confRank(f.raw.Conf) {
			continue
		}
		target := f.raw.FKTable
		if target == "" {
			t, ok := f.rd.Entities[f.raw.FKEntity]
			if !ok {
				continue // the target class is not a mapped entity: no invention
			}
			target = t.Name
		}
		ca.fkTable = f.kind + ":" + strings.ToLower(target)
		if _, ok := tables[ca.fkTable]; !ok {
			a := acc(f.kind, target)
			a.t.Sources = addUniq(a.t.Sources, "sql")
		}
		ca.fkColumn, ca.relKind, ca.conf, ca.card = f.raw.FKColumn, f.raw.RelKind, f.raw.Conf, f.raw.Card
		if f.raw.Ev.Path != "" {
			ca.ev = f.raw.Ev
		}
	}
	// Queries.
	var dm DataModel
	var concat, unbounded []rawQuery
	for _, rd := range datas {
		for _, q := range rd.Queries {
			kind := kidx[rd.Repo].of(q.Evidence.Path, kinds[rd.Repo])
			if q.Engine != "" {
				kind = q.Engine
			}
			for _, n := range q.Names {
				a := acc(kind, tableName(rd, n))
				if len(a.t.Sources) == 0 {
					a.t.Sources = []string{"sql"}
				}
				q.TableIDs = addUniq(q.TableIDs, a.t.ID)
				if q.Access == "write" {
					a.t.Writers = addUniq(a.t.Writers, rd.Repo)
				} else {
					a.t.Readers = addUniq(a.t.Readers, rd.Repo)
				}
				if len(a.qEv) < 3 {
					a.qEv = append(a.qEv, q.Evidence)
				}
				if len(a.t.DefinedIn) == 0 {
					harvestColumns(a, q.SQL, q.Evidence)
				}
			}
			if q.TableIDs == nil {
				q.TableIDs = []string{}
			}
			if q.Concat != "" {
				concat = append(concat, q)
			}
			if q.Unbounded != "" {
				unbounded = append(unbounded, q)
			}
			q.Explain = nil
			if q.SQL != "" && !strings.HasSuffix(q.SQL, "…") {
				e := sqlexplain.Explain(q.SQL, sqlexplain.Options{Concat: q.Concat != ""})
				if e.Sentence != "" {
					q.Explain = &e
				}
			}
			dm.Queries = append(dm.Queries, q.Query)
		}
	}
	tenantWarnings(&dm, tables)
	// Inferred relations: <x>_id → table x / xs with an id column.
	for _, id := range ids {
		a := tables[id]
		kind := strings.SplitN(id, ":", 2)[0]
		for _, k := range a.order {
			ca := a.cols[k]
			if ca.fkTable != "" {
				continue
			}
			sn := strings.ToLower(snake(ca.c.Name))
			if !strings.HasSuffix(sn, "_id") || len(sn) <= 3 {
				continue
			}
			x := strings.TrimSuffix(sn, "_id")
			for _, cand := range []string{x, plural(x)} {
				tid := kind + ":" + cand
				t, ok := tables[tid]
				if !ok || tid == id {
					continue
				}
				if _, hasID := t.cols["id"]; !hasID {
					continue
				}
				ca.fkTable, ca.fkColumn, ca.relKind, ca.conf, ca.card = tid, "id", RelInferred, model.ConfLow, "N:1"
				break
			}
		}
	}
	// Materialize tables, columns and relations.
	sort.Strings(ids)
	relSeen := map[string]bool{}
	for _, id := range ids {
		a := tables[id]
		t := a.t
		for _, k := range a.order {
			ca := a.cols[k]
			c := ca.c
			if ca.fkTable != "" {
				col := ca.fkColumn
				if col == "" {
					col = pkOf(ca.fkTable)
				}
				c.FK = &FKRef{Table: ca.fkTable, Column: col}
				card := ca.card
				if card == "" {
					card = "N:1"
				}
				if c.Unique && card == "N:1" && !c.PK {
					card = "1:1"
				}
				rid := fmt.Sprintf("%s.%s->%s.%s", t.ID, c.Name, ca.fkTable, col)
				if !relSeen[rid] {
					relSeen[rid] = true
					dm.Relations = append(dm.Relations, Relation{ID: rid, From: t.ID, FromColumn: c.Name, To: ca.fkTable, ToColumn: col, Kind: ca.relKind, Cardinality: card, Confidence: ca.conf, Evidence: orEv(ca.ev, t)})
				}
			}
			t.Columns = append(t.Columns, c)
		}
		t.Evidence = dedupeEv(append(append([]model.Evidence{}, a.defEv...), a.qEv...), 6)
		if len(a.defEv) > 0 {
			t.Evidence = dedupeEv(a.defEv, 6)
		}
		sort.Strings(t.Readers)
		sort.Strings(t.Writers)
		sort.Strings(t.DefinedIn)
	}
	for _, id := range ids {
		dm.Tables = append(dm.Tables, *tables[id].t)
	}
	dm.Sensitive = sensitive(&dm, tables, concat, unbounded)
	var keySens []Sensitive
	dm.KeyPatterns, keySens = buildKeys(datas)
	dm.Sensitive = append(dm.Sensitive, keySens...)
	// Databases.
	byDB := map[string]*Database{}
	var dbIDs []string
	for _, t := range dm.Tables {
		d, ok := byDB[t.DB]
		if !ok {
			kind := strings.TrimPrefix(t.DB, "infra:")
			d = &Database{ID: t.DB, Kind: kind, Label: graph.InfraLabel(kind)}
			byDB[t.DB] = d
			dbIDs = append(dbIDs, t.DB)
		}
		d.Tables++
		for _, r := range append(append(append([]string{}, t.DefinedIn...), t.Readers...), t.Writers...) {
			d.Repos = addUniq(d.Repos, r)
		}
	}
	for _, k := range dm.KeyPatterns {
		d, ok := byDB["infra:redis"]
		if !ok {
			d = &Database{ID: "infra:redis", Kind: "redis", Label: graph.InfraLabel("redis")}
			byDB[d.ID] = d
			dbIDs = append(dbIDs, d.ID)
		}
		for _, r := range append(append([]string{}, k.Readers...), k.Writers...) {
			d.Repos = addUniq(d.Repos, r)
		}
	}
	sort.Strings(dbIDs)
	for _, id := range dbIDs {
		sort.Strings(byDB[id].Repos)
		dm.Databases = append(dm.Databases, *byDB[id])
	}
	sort.SliceStable(dm.Relations, func(i, j int) bool { return dm.Relations[i].ID < dm.Relations[j].ID })
	sort.SliceStable(dm.Queries, func(i, j int) bool {
		a, b := dm.Queries[i].Evidence, dm.Queries[j].Evidence
		if a.Repo != b.Repo {
			return a.Repo < b.Repo
		}
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.Line < b.Line
	})
	names := make([]string, 0, len(repos))
	for _, r := range repos {
		names = append(names, r.Repo.Name)
	}
	dm.Coverage = coverage(names, sources, &dm)
	dm.Normalize()
	dm.Notes = notes
	return dm
}

func orEv(e model.Evidence, t *Table) model.Evidence {
	if e.Path == "" && len(t.Evidence) > 0 {
		return t.Evidence[0]
	}
	return e
}

func dedupeEv(evs []model.Evidence, n int) []model.Evidence {
	seen := map[string]bool{}
	out := []model.Evidence{}
	for _, e := range evs {
		k := fmt.Sprintf("%s/%s:%d", e.Repo, e.Path, e.Line)
		if e.Path == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, e)
		if len(out) == n {
			break
		}
	}
	return out
}

func confRank(c string) int {
	switch c {
	case model.ConfHigh:
		return 3
	case model.ConfMedium:
		return 2
	case model.ConfLow:
		return 1
	}
	return 0
}

var insertColsRe = regexp.MustCompile(`(?i)\bINSERT\s+(?:IGNORE\s+)?INTO\s+[\w."\x60\[\]]+\s*\(([^)]*)\)`)

// harvestColumns adds the columns named by an INSERT column list to a table
// that no DDL or ORM declares (only seen in queries).
func harvestColumns(a *tableAcc, sql string, ev model.Evidence) {
	m := insertColsRe.FindStringSubmatch(sql)
	if m == nil {
		return
	}
	for _, n := range identList(m[1]) {
		k := strings.ToLower(n)
		if _, ok := a.cols[k]; ok {
			continue
		}
		a.cols[k] = &colAcc{c: Column{Name: n, Nullable: true}, ev: ev, fromSQL: true}
		a.order = append(a.order, k)
	}
}

// tenantColumns: in a multi-tenant schema (at least 3 tables share a
// tenant_id-like column) the tables that have it, by lower-case name.
var tenantCols = []string{"tenant_id", "tenantid", "organization_id", "org_id", "account_id", "workspace_id"}

func tenantColumns(tables map[string]*tableAcc) map[string]string {
	count := map[string]int{}
	for _, a := range tables {
		for _, c := range tenantCols {
			if a.cols[c] != nil {
				count[c]++
			}
		}
	}
	best := ""
	for _, c := range tenantCols {
		if count[c] >= 3 && (best == "" || count[c] > count[best]) {
			best = c
		}
	}
	out := map[string]string{}
	if best == "" {
		return out
	}
	for _, a := range tables {
		// The tenants table itself is keyed by id.
		if a.cols[best] != nil {
			out[strings.ToLower(a.t.Name)] = best
		}
	}
	return out
}

// tenantWarnings re-explains, with the tenant column known, the queries of
// tables that have it: a read or write that never mentions it is flagged.
func tenantWarnings(dm *DataModel, tables map[string]*tableAcc) {
	tc := tenantColumns(tables)
	if len(tc) == 0 {
		return
	}
	for i := range dm.Queries {
		q := &dm.Queries[i]
		if q.Explain == nil || len(q.Explain.Tables) == 0 || tc[q.Explain.Tables[0]] == "" {
			continue
		}
		concat := false
		for _, w := range q.Explain.Warnings {
			concat = concat || w.Rule == "sql-concat"
		}
		e := sqlexplain.Explain(q.SQL, sqlexplain.Options{TenantColumn: tc, Concat: concat})
		q.Explain = &e
	}
}
