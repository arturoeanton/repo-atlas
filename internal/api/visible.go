package api

import (
	"container/list"
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"

	"github.com/arturoeanton/repo-atlas/internal/analysis/codemetrics"
	"github.com/arturoeanton/repo-atlas/internal/analysis/flows"
	"github.com/arturoeanton/repo-atlas/internal/analysis/importance"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/people"
	"github.com/arturoeanton/repo-atlas/internal/analysis/pipeline"
	"github.com/arturoeanton/repo-atlas/internal/analysis/summary"
	"github.com/arturoeanton/repo-atlas/internal/graph"
	"github.com/arturoeanton/repo-atlas/internal/metrics"
	"github.com/arturoeanton/repo-atlas/internal/store"
	"github.com/arturoeanton/repo-atlas/internal/store/db"
)

// visibleResult loads the latest analysis of ws restricted to the repos u
// can see right now (granted or demo). Every workspace view (topology,
// flows, use cases, state machines, theory, metrics, data model, security,
// quality, summary, people, report, exports, AI) reads through it, so a repo
// whose access was revoked on GitHub disappears from all of them at once,
// without waiting for a new analysis. Returns nil when never analyzed.
func (s *Server) visibleResult(ctx context.Context, u db.User, ws db.Workspace) (*Loaded, map[string]bool, error) {
	l, err := s.Loader.Latest(ctx, ws.ID)
	if err != nil || l == nil {
		return l, map[string]bool{}, err
	}
	// One query for every repo of the result (was one per repo). A failed
	// query fails the request: never fall back to "everything visible".
	ids := make([]int64, 0, len(l.Data.Repos))
	for _, rv := range l.Data.Repos {
		ids = append(ids, rv.RepoID)
	}
	rows, err := s.Store.Pool.Query(ctx, `SELECT r.id FROM repos r WHERE r.id = ANY($2::bigint[])
		AND (r.is_demo OR EXISTS (SELECT 1 FROM user_repos ur WHERE ur.repo_id = r.id AND ur.user_id = $1))`, u.ID, ids)
	if err != nil {
		return nil, nil, err
	}
	seen := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, nil, err
		}
		seen[id] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	allowed := map[string]bool{}
	for _, rv := range l.Data.Repos {
		if seen[rv.RepoID] {
			allowed[rv.Name] = true
		}
	}
	links, err := s.Store.WorkspaceLinks(ctx, ws.ID)
	if err != nil {
		return nil, nil, err
	}
	return restrictLinked(l, allowed, links), allowed, nil
}

// views caches restricted results by result id and hidden repo set: users
// with the same visibility share a view; a revocation changes the set, so
// the key, and the old view is never served to them again. LRU bounded by
// maxViews; the views of a result are dropped when the loader evicts it
// (a newer analysis of the workspace, memory budget).
var views = struct {
	sync.Mutex
	m   map[string]*list.Element // of *viewEntry
	lru *list.List
}{m: map[string]*list.Element{}, lru: list.New()}

type viewEntry struct {
	key string
	id  int64
	v   *Loaded
}

const maxViews = 16

func getView(key string) *Loaded {
	views.Lock()
	defer views.Unlock()
	if e, ok := views.m[key]; ok {
		views.lru.MoveToFront(e)
		return e.Value.(*viewEntry).v
	}
	return nil
}

func putView(key string, id int64, v *Loaded) *Loaded {
	views.Lock()
	defer views.Unlock()
	if e, ok := views.m[key]; ok { // built concurrently: keep the first
		return e.Value.(*viewEntry).v
	}
	views.m[key] = views.lru.PushFront(&viewEntry{key: key, id: id, v: v})
	for views.lru.Len() > maxViews {
		e := views.lru.Back()
		delete(views.m, views.lru.Remove(e).(*viewEntry).key)
	}
	return v
}

// purgeViews drops the cached views of the given results.
func purgeViews(ids []int64) {
	if len(ids) == 0 {
		return
	}
	drop := map[int64]bool{}
	for _, id := range ids {
		drop[id] = true
	}
	views.Lock()
	defer views.Unlock()
	for e := views.lru.Front(); e != nil; {
		next := e.Next()
		if ve := e.Value.(*viewEntry); drop[ve.id] {
			delete(views.m, ve.key)
			views.lru.Remove(e)
		}
		e = next
	}
}

// restrictLoaded returns l when every repo is allowed; otherwise a copy
// rebuilt as if the hidden repos had never been part of the workspace:
// per-repo results, sources, delivery data and people are filtered, and the
// cross-repo views (topology, flows, use cases, theory, code health,
// summaries) are recomputed from the visible repos, so nothing derived from
// a hidden repo (an edge, a flow step, a key file, a name) survives. Data
// model and inspections are filtered by repo.
func restrictLoaded(l *Loaded, allowed map[string]bool) *Loaded {
	return restrictLinked(l, allowed, nil)
}

// restrictLinked is restrictLoaded plus the links people declared in the
// workspace (where a package client goes): a link applies when both repos
// are visible and the client is still in the analysis; then the view is
// rebuilt with the edge, so topology, flows, reports and the agent all see it.
func restrictLinked(l *Loaded, allowed map[string]bool, all []store.WorkspaceLink) *Loaded {
	var links []store.WorkspaceLink
	for _, k := range all {
		if !allowed[k.FromRepo] || !allowed[k.ToRepo] || k.FromRepo == k.ToRepo {
			continue
		}
		for _, r := range l.Result.Repos {
			if r.Repo.Name == k.FromRepo && hasClient(r, k.ClientType) {
				links = append(links, k)
				break
			}
		}
	}
	var hidden []string
	for _, rv := range l.Data.Repos {
		if !allowed[rv.Name] {
			hidden = append(hidden, rv.Name)
		}
	}
	for _, r := range l.Result.Repos {
		if !allowed[r.Repo.Name] && !contains(hidden, r.Repo.Name) {
			hidden = append(hidden, r.Repo.Name)
		}
	}
	if len(hidden) == 0 && len(links) == 0 {
		return l
	}
	sort.Strings(hidden)
	key := fmt.Sprintf("%d|%s", l.ResultID, strings.Join(hidden, "\x00"))
	for _, k := range links {
		key += "|" + k.FromRepo + "\x00" + k.ClientType + "\x00" + k.ToRepo + "\x00" + k.By
	}
	if v := getView(key); v != nil {
		return v
	}
	return putView(key, l.ResultID, buildView(l, allowed, links))
}

func hasClient(r model.RepoResult, typ string) bool {
	for _, c := range r.Clients {
		if c.Type == typ {
			return true
		}
	}
	return false
}

// withLinks returns r with its clients' targets set from the declared links
// and without stored suggestions (recomputed from the visible repos only).
func withLinks(r model.RepoResult, links []store.WorkspaceLink) model.RepoResult {
	if len(r.Clients) == 0 {
		return r
	}
	cs := make([]model.ExternalClient, len(r.Clients))
	for i, c := range r.Clients {
		c.Suggest, c.Target, c.TargetBy, c.LearnedFrom, c.TargetEntry = nil, "", "", "", ""
		for _, k := range links {
			if k.FromRepo == r.Repo.Name && k.ClientType == c.Type {
				c.Target, c.TargetBy, c.TargetEntry = k.ToRepo, k.By, k.ToEntry
			}
		}
		cs[i] = c
	}
	r.Clients = cs
	return r
}

// learnLinks applies a correction to the repos nobody corrected: when every
// declaration of a client type in the workspace names the same repo, the
// other repos that use that client (of the same package) and whose target
// neither a person nor the code gives go there too. It is marked as
// learned, with the repo and the person it comes from, and a declaration
// for that repo replaces it.
func learnLinks(repos []model.RepoResult, links []store.WorkspaceLink, allowed map[string]bool) {
	type lesson struct {
		to, from, by, pkg, entry string
		clash                    bool
	}
	pkgOf := map[string]string{} // repo|type -> package
	for _, r := range repos {
		for _, c := range r.Clients {
			pkgOf[r.Repo.Name+"|"+c.Type] = c.Package
		}
	}
	learned := map[string]*lesson{}
	for _, k := range links {
		pkg, used := pkgOf[k.FromRepo+"|"+k.ClientType]
		if !used || !allowed[k.ToRepo] {
			continue // a link of a repo or to a repo this user does not see
		}
		l := learned[k.ClientType]
		switch {
		case l == nil:
			learned[k.ClientType] = &lesson{to: k.ToRepo, from: k.FromRepo, by: k.By, pkg: pkg, entry: k.ToEntry}
		case l.to != k.ToRepo:
			l.clash = true // people sent it to different repos: nothing to learn
		case l.entry == "":
			l.entry = k.ToEntry
		case k.ToEntry != "" && k.ToEntry != l.entry:
			l.entry = "-" // they agree on the repo, not on the entry
		}
	}
	for i := range repos {
		r := &repos[i]
		var cs []model.ExternalClient
		for j, c := range r.Clients {
			l := learned[c.Type]
			if l == nil || l.clash || l.to == r.Repo.Name || l.pkg != "" && c.Package != "" && l.pkg != c.Package {
				continue
			}
			entry := l.entry
			if entry == "-" {
				entry = ""
			}
			if c.Target != "" && (c.Target != l.to || c.TargetEntry != "" || entry == "") {
				continue // its own target, or nothing to add to it
			}
			if cs == nil {
				cs = append([]model.ExternalClient(nil), r.Clients...)
			}
			if c.Target == "" {
				cs[j].Target, cs[j].TargetBy, cs[j].Suggest = l.to, l.by, nil
			}
			// The code (or a person) already gave the repo: the entry is
			// what is learned.
			cs[j].TargetEntry, cs[j].LearnedFrom = entry, l.from
		}
		if cs != nil {
			r.Clients = cs
		}
	}
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

func buildView(l *Loaded, allowed map[string]bool, links []store.WorkspaceLink) *Loaded {
	visible := func(repo string) bool { return allowed[repo] }
	src := l.Result
	res := &pipeline.WorkspaceResult{Sources: map[string]map[string][]byte{}}
	for _, r := range src.Repos {
		if visible(r.Repo.Name) {
			res.Repos = append(res.Repos, withLinks(r, links))
			res.Sources[r.Repo.Name] = src.Sources[r.Repo.Name]
		}
	}
	// Filtered as stored (per-repo data).
	res.DataModel = src.DataModel.Filter(visible)
	res.Security = src.Security.Filter(visible)
	res.Quality = src.Quality.Filter(visible)
	res.People.Repos = []people.Repo{}
	for _, p := range src.People.Repos {
		if visible(p.Repo) {
			res.People.Repos = append(res.People.Repos, p)
		}
	}
	for stage, notes := range src.Degraded {
		for _, n := range notes {
			if hiddenNote(n, allowed, src.Repos) {
				continue
			}
			if res.Degraded == nil {
				res.Degraded = map[string][]string{}
			}
			res.Degraded[stage] = append(res.Degraded[stage], n)
		}
	}
	// Recomputed from the visible repos (cross-repo views), as the
	// pipeline does after the per-repo stages. A stage that panics leaves
	// its view empty: the view fails closed, never falls back to the
	// unfiltered result.
	step := func(what string, f func()) {
		defer func() {
			if r := recover(); r != nil {
				slog.Warn("vista filtrada incompleta", "stage", what, "panic", r)
			}
		}()
		f()
	}
	step("grafo", func() {
		graph.SuggestTargets(res.Repos)
		learnLinks(res.Repos, links, allowed)
		res.Topology = graph.Build(res.Repos)
	})
	step("flujos", func() { res.Flows = flows.BuildWithSources(res.Repos, res.Topology, res.Sources) })
	step("casos de uso", func() { res.UseCases = flows.UseCases(res.Repos, res.Topology, res.Flows) })
	step("salud", func() {
		for i := range res.Repos {
			r := &res.Repos[i]
			in, out := map[string]bool{}, map[string]bool{}
			id := graph.RepoNodeID(r.Repo.Name)
			for _, e := range res.Topology.Edges {
				if e.To == id {
					in[e.From] = true
				}
				if e.From == id {
					out[e.To] = true
				}
			}
			r.Code.FanIn, r.Code.FanOut = len(in), len(out)
			all := append([]model.Finding{}, r.Findings...)
			for _, sm := range r.StateMachines {
				all = append(all, sm.Alerts...)
			}
			if r.Monorepo != nil {
				all = append(all, r.Monorepo.Findings...)
			}
			r.Code.Health, r.Code.HealthDetail = codemetrics.Health(r.Code, r.Git, all)
		}
		res.Code = metrics.BuildCodeHealth(res.Repos)
	})
	step("importancia", func() { res.Theory = importance.Build(res.Repos, res.Topology, res.Flows) })
	step("resumen", func() {
		res.Summaries = summary.BuildAll(res.Repos, res.Sources, res.DataModel, res.Topology, res.Theory)
	})
	if res.Flows == nil {
		res.Flows = []flows.Flow{}
	}
	if res.UseCases == nil {
		res.UseCases = []flows.UseCase{}
	}

	data := l.Data
	data.Repos = nil
	for _, rv := range l.Data.Repos {
		if visible(rv.Name) {
			data.Repos = append(data.Repos, rv)
		}
	}
	// The raw JSON of the full result must not be read from a view.
	data.Topology, data.Flows, data.UseCases, data.Theory, data.Code = nil, nil, nil, nil, nil
	data.DataModel, data.Security, data.Quality = nil, nil, nil
	data.Extra = nil
	if len(res.Degraded) > 0 {
		data.Extra = map[string]interface{}{"degraded": res.Degraded}
	}
	if l.Data.Delivery != nil {
		d := filterDelivery(*l.Data.Delivery, visible)
		data.Delivery = &d
	}
	return &Loaded{ResultID: l.ResultID, Data: data, Result: res}
}

// hiddenNote reports whether a degraded note is about a hidden repo (notes
// are prefixed "<repo>: …").
func hiddenNote(n string, allowed map[string]bool, repos []model.RepoResult) bool {
	for _, r := range repos {
		if !allowed[r.Repo.Name] && strings.Contains(n, r.Repo.Name) {
			return true
		}
	}
	return false
}

func filterDelivery(d metrics.DeliveryRaw, visible func(string) bool) metrics.DeliveryRaw {
	out := metrics.DeliveryRaw{FetchedAt: d.FetchedAt, Available: d.Available, Sources: map[string]string{}, Errors: map[string]string{}}
	for _, x := range d.Deploys {
		if visible(x.Repo) {
			out.Deploys = append(out.Deploys, x)
		}
	}
	for _, x := range d.PRs {
		if visible(x.Repo) {
			out.PRs = append(out.PRs, x)
		}
	}
	for _, x := range d.Incidents {
		if visible(x.Repo) {
			out.Incidents = append(out.Incidents, x)
		}
	}
	for k, v := range d.Sources {
		if visible(k) {
			out.Sources[k] = v
		}
	}
	for k, v := range d.Errors {
		if visible(k) {
			out.Errors[k] = v
		}
	}
	return out
}
