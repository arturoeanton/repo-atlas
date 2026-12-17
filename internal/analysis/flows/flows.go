// Package flows is stage 6: every entry (HTTP route, gRPC method, consumer,
// cron) gets a flow. From the handler it walks the calls (up to MaxDepth
// levels): internal calls between components of the repo, database access,
// events, calls to other repos through the graph links and to external APIs.
// Flows that stay in one repo use component lifelines (cmp:<repo>:<name>);
// flows that cross repos use the repo lifelines of the topology. It also
// derives the use-case catalog from the entries and flows.
package flows

import (
	"fmt"
	"net/http"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/gotypes"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/graph"
)

// MaxDepth is the maximum call depth followed from an entry.
const MaxDepth = 6

// MaxInternalSteps caps the internal call arrows of a flow (database, event
// and cross-repo arrows are always kept).
const MaxInternalSteps = 25

// maxAlternatives caps the implementations shown for an ambiguous dispatch.
const maxAlternatives = 3

// Step kinds.
const (
	StepCall   = "call"
	StepReturn = "return"
	StepEvent  = "event"
	// StepError is an error response of the entry: an alternative ending
	// of the flow, with the branch that leads to it.
	StepError = "error"
)

// maxExits caps the error endings shown in a flow.
const maxExits = 5

// IsAnswer reports whether a step goes back to the caller (the response or
// an error ending) instead of calling something.
func IsAnswer(kind string) bool { return kind == StepReturn || kind == StepError }

// Body counts the steps of a flow that do something: its error endings
// are not part of what it calls.
func Body(steps []Step) int {
	n := 0
	for _, s := range steps {
		if s.Kind != StepError {
			n++
		}
	}
	return n
}

// Participant is a lifeline of the sequence diagram. Kind is repo, infra,
// component (a class or file of a repo), ext (an API outside the workspace)
// or actor (who triggers the entry).
type Participant struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Kind     string `json:"kind"`
	Lang     string `json:"lang,omitempty"`
	Subtitle string `json:"subtitle,omitempty"`
	Repo     string `json:"repo,omitempty"`
	Layer    string `json:"layer,omitempty"`
	// AI: the target was resolved by AI from the cited line (URL dinámica).
	AI       bool            `json:"ai,omitempty"`
	Evidence *model.Evidence `json:"evidence,omitempty"`
	Note     string          `json:"note,omitempty"`
}

// Step is one arrow of the sequence diagram.
type Step struct {
	N          int            `json:"n"`
	From       string         `json:"from"`
	To         string         `json:"to"`
	Label      string         `json:"label"`
	Kind       string         `json:"kind"`
	Handler    string         `json:"handler,omitempty"`
	Confidence string         `json:"confidence"`
	Evidence   model.Evidence `json:"evidence"`
	// FromFn and ToFn are the functions at each end, when they are code of
	// the repo: the sequence can be read method by method.
	FromFn string `json:"from_fn,omitempty"`
	ToFn   string `json:"to_fn,omitempty"`
	// Client is the type of the package client the call is made through
	// (IRepositoryClient): where it arrives is what a person can correct.
	Client string `json:"client,omitempty"`
}

// Detail is a flow at the granularity of its components (classes), kept
// when Steps were collapsed to one lifeline per repo.
type Detail struct {
	Participants []Participant `json:"participants"`
	Steps        []Step        `json:"steps"`
}

// Flow is an ordered list of steps starting at an entry.
type Flow struct {
	ID           string              `json:"id"`
	Name         string              `json:"name"`
	DetectedName string              `json:"detected_name"`
	EntryID      string              `json:"entry_id"`
	Kind         string              `json:"kind"`
	Trigger      string              `json:"trigger"`
	Method       string              `json:"method,omitempty"`
	Route        string              `json:"route,omitempty"`
	Repo         string              `json:"repo,omitempty"`
	Framework    string              `json:"framework,omitempty"`
	Handler      string              `json:"handler,omitempty"`
	Group        string              `json:"group,omitempty"` // controller / class / file of the handler
	File         string              `json:"file,omitempty"`
	CrossRepo    bool                `json:"cross_repo"`
	Internal     bool                `json:"internal,omitempty"` // only called by other backend repos
	Repos        []string            `json:"repos"`
	Infra        []string            `json:"infra"`
	External     []string            `json:"external,omitempty"`
	Participants []Participant       `json:"participants"`
	Steps        []Step              `json:"steps"`
	Functions    map[string][]string `json:"functions"` // participant -> function IDs traversed
	Confidence   string              `json:"confidence"`
	Critical     bool                `json:"critical"`
	// Truncated: the flow had more internal calls than MaxInternalSteps;
	// the ones past the cap (and what they call) are not shown.
	Truncated bool `json:"truncated,omitempty"`
	// Detail: the same flow class by class, when it crosses repos (Steps is
	// then service by service).
	Detail *Detail `json:"detail,omitempty"`
}

type index struct {
	repos    map[string]*model.RepoResult
	funcs    map[string]map[string]model.Function
	byName   map[string]map[string][]model.Function
	calls    map[string]map[string][]model.Call
	outs     map[string]map[string][]model.Outbound // repo -> func|line -> outbounds
	entries  map[string]model.Entry
	topo     graph.Topology
	protoOut map[string]string // service/rpc -> output message
	nodeByID map[string]graph.Node
	internal map[string]bool // entry IDs reached from other backend repos
	callers  map[string][]model.Outbound
	edgeConf map[string]string
	src      map[string]map[string][]byte
	gotypes  map[string]*gotypes.Index
	oo       map[string]*ooTypes
	lines    map[string][]string                  // repo|path -> source lines (snippets)
	consumer map[string]bool                      // repo|component keys that handle a consumer entry (broker evidence)
	disp     map[string]map[string]model.Dispatch // repo -> func|line -> message handed to a dispatcher
	// clientCalls: repo -> func|line -> the call made through a package
	// client; clientTo: repo -> client type -> the repo it reaches.
	clientCalls map[string]map[string]model.ClientCall
	clientTo    map[string]map[string]string
	// clientEntry: repo -> client type -> the entry of the target a person
	// declared («POST /data/{name}»).
	clientEntry map[string]map[string]string
}

func buildIndex(repos []model.RepoResult, topo graph.Topology) *index {
	ix := &index{
		repos: map[string]*model.RepoResult{}, funcs: map[string]map[string]model.Function{}, byName: map[string]map[string][]model.Function{},
		calls: map[string]map[string][]model.Call{}, outs: map[string]map[string][]model.Outbound{}, entries: map[string]model.Entry{},
		topo: topo, protoOut: map[string]string{}, nodeByID: map[string]graph.Node{}, internal: map[string]bool{}, callers: map[string][]model.Outbound{},
		edgeConf: map[string]string{}, consumer: map[string]bool{}, lines: map[string][]string{}, src: map[string]map[string][]byte{}, gotypes: map[string]*gotypes.Index{}, oo: map[string]*ooTypes{},
	}
	for _, n := range topo.Nodes {
		ix.nodeByID[n.ID] = n
	}
	for _, e := range topo.Edges {
		ix.edgeConf[e.From+">"+e.To] = e.Confidence
	}
	outByID := map[string]model.Outbound{}
	for i := range repos {
		r := &repos[i]
		name := r.Repo.Name
		ix.repos[name] = r
		ix.funcs[name] = map[string]model.Function{}
		ix.byName[name] = map[string][]model.Function{}
		ix.calls[name] = map[string][]model.Call{}
		ix.outs[name] = map[string][]model.Outbound{}
		for _, f := range r.Facts.Functions {
			ix.funcs[name][f.ID] = f
			if !f.Test {
				ix.byName[name][strings.ToLower(f.Name)] = append(ix.byName[name][strings.ToLower(f.Name)], f)
			}
		}
		for _, c := range r.Facts.Calls {
			if c.Func != "" {
				ix.calls[name][c.Func] = append(ix.calls[name][c.Func], c)
			}
		}
		for _, dp := range r.Dispatches {
			if ix.disp == nil {
				ix.disp = map[string]map[string]model.Dispatch{}
			}
			if ix.disp[name] == nil {
				ix.disp[name] = map[string]model.Dispatch{}
			}
			ix.disp[name][fmt.Sprintf("%s|%d", dp.FromFunc, dp.Line)] = dp
		}
		for _, c := range r.Clients {
			if c.Target == "" || c.Target == name {
				continue
			}
			if ix.clientTo == nil {
				ix.clientTo, ix.clientCalls, ix.clientEntry = map[string]map[string]string{}, map[string]map[string]model.ClientCall{}, map[string]map[string]string{}
			}
			if ix.clientTo[name] == nil {
				ix.clientTo[name], ix.clientCalls[name], ix.clientEntry[name] = map[string]string{}, map[string]model.ClientCall{}, map[string]string{}
			}
			ix.clientTo[name][c.Type] = c.Target
			ix.clientEntry[name][c.Type] = c.TargetEntry
		}
		if ix.clientTo[name] != nil {
			for _, cc := range r.ClientCalls {
				ix.clientCalls[name][fmt.Sprintf("%s|%d", cc.FromFunc, cc.Evidence.Line)] = cc
			}
		}
		for _, o := range r.Outbounds {
			k := fmt.Sprintf("%s|%d", o.FromFunc, o.Evidence.Line)
			ix.outs[name][k] = append(ix.outs[name][k], o)
			outByID[o.ID] = o
		}
		for _, e := range r.Entries {
			ix.entries[e.ID] = e
		}
		for _, e := range r.Entries {
			if e.Kind == model.EntryConsumer {
				if f, ok := ix.funcs[name][e.HandlerFunc]; ok {
					ix.consumer[name+"|"+componentOf(name, f).key] = true
				}
			}
		}
		for _, p := range r.Facts.Protos {
			for _, s := range p.Services {
				for _, rpc := range s.RPCs {
					ix.protoOut[s.Name+"/"+strings.ToLower(rpc.Name)] = lastSeg(rpc.Output)
				}
			}
		}
	}
	for oid, targets := range topo.Links {
		o := outByID[oid]
		src := ix.repos[o.Repo]
		for _, t := range targets {
			if o.Kind == model.OutProduce {
				ix.internal[t] = true
				continue
			}
			if src != nil && src.Type.Kind == model.KindFrontend {
				ix.callers[t] = append(ix.callers[t], o)
			} else {
				ix.internal[t] = true
			}
		}
	}
	return ix
}

// withSources adds the sources used for typed dispatch and snippets.
func (ix *index) withSources(src map[string]map[string][]byte) {
	for name, r := range ix.repos {
		s := src[name]
		if s == nil {
			continue
		}
		ix.src[name] = s
		ix.gotypes[name] = gotypes.Build(s)
		ix.oo[name] = buildOOTypes(r, s)
	}
}

func lastSeg(s string) string {
	if i := strings.LastIndex(s, "."); i >= 0 {
		return s[i+1:]
	}
	return s
}

// node is an arrow of the call tree built by the walk. Internal arrows
// (calls between components of a repo) are pruned when nothing below them
// matters; the rest (database, events, other repos, external APIs) are kept.
type node struct {
	step     Step
	internal bool
	self     bool // a call inside one class
	forced   bool // kept even without significant children
	kids     []*node
}

type builder struct {
	ix        *index
	truncated bool // MaxInternalSteps left internal calls out
	steps     []Step
	root      *node
	cur       *node
	visited   map[string]bool
	pending   []model.Entry
	done      map[string]bool
	funcs     map[string][]string
	// full: the steps with the calls that stay inside a class (nil when there are none).
	full []Step
	// fnComp and fnName: the component and the name of the function being walked.
	fnComp, fnName string
	parts          map[string]Participant
	order          [][2]string // (participant, function) in traversal order
}

func newBuilder(ix *index) *builder {
	root := &node{}
	return &builder{ix: ix, root: root, cur: root, visited: map[string]bool{}, done: map[string]bool{}, funcs: map[string][]string{}, parts: map[string]Participant{}}
}

func (b *builder) fill(s Step) Step {
	if s.Confidence == "" {
		s.Confidence = model.ConfHigh
	}
	if s.Evidence.Snippet == "" && s.Evidence.Path != "" {
		s.Evidence.Snippet = b.ix.snippetAt(s.Evidence.Repo, s.Evidence.Path, s.Evidence.Line)
	}
	// The function being walked is at the end that is its component.
	if b.fnName != "" {
		if s.From == b.fnComp && s.FromFn == "" {
			s.FromFn = b.fnName
		}
		if s.To == b.fnComp && s.ToFn == "" {
			s.ToFn = b.fnName
		}
	}
	return s
}

// add appends a significant arrow.
func (b *builder) add(s Step) {
	b.cur.kids = append(b.cur.kids, &node{step: b.fill(s)})
}

// push opens an internal arrow; the walk below it hangs from it. It returns
// the previous parent, to restore with b.cur = prev.
func (b *builder) push(s Step, forced bool) *node {
	n := &node{step: b.fill(s), internal: true, forced: forced}
	b.cur.kids = append(b.cur.kids, n)
	prev := b.cur
	b.cur = n
	return prev
}

// flatten turns the call tree into the ordered steps: internal arrows
// survive when forced or when something significant hangs below them,
// deduplicated and capped at MaxInternalSteps.
func (b *builder) flatten() {
	memo := map[*node]bool{}
	var keep func(n *node) bool
	keep = func(n *node) bool {
		if v, ok := memo[n]; ok {
			return v
		}
		v := !n.internal || n.forced
		for _, k := range n.kids {
			if keep(k) {
				v = true
			}
		}
		memo[n] = v
		return v
	}
	seen := map[string]bool{}
	internal, selfs := 0, 0
	var emit func(n *node)
	emit = func(n *node) {
		for _, k := range n.kids {
			if k.self {
				// A call inside one class: not an arrow between classes, kept
				// for the method-by-method reading (outside the cap).
				if keep(k) {
					key := k.step.From + ">" + k.step.Label
					if !seen[key] && selfs < MaxInternalSteps {
						seen[key] = true
						selfs++
						b.steps = append(b.steps, k.step)
					}
					emit(k)
				}
				continue
			}
			if k.internal {
				if !keep(k) {
					continue
				}
				key := k.step.From + ">" + k.step.To + "|" + k.step.Label
				if !seen[key] {
					if internal >= MaxInternalSteps {
						// Over the cap the whole call is left out: emitting
						// what hangs below it would show arrows from a
						// component nobody called.
						b.truncated = true
						continue
					}
					seen[key] = true
					internal++
					b.steps = append(b.steps, k.step)
				}
			} else {
				b.steps = append(b.steps, k.step)
			}
			emit(k)
		}
	}
	b.steps = nil
	emit(b.root)
	// b.full keeps the calls inside a class; b.steps is class to class.
	b.full = b.steps
	b.steps = nil
	for _, s := range b.full {
		if s.From != s.To {
			b.steps = append(b.steps, s)
		}
	}
	if len(b.steps) == len(b.full) {
		b.full = nil
	}
}

// pushSelf opens a call that stays inside one class.
func (b *builder) pushSelf(s Step) *node {
	n := &node{step: b.fill(s), internal: true, self: true}
	b.cur.kids = append(b.cur.kids, n)
	prev := b.cur
	b.cur = n
	return prev
}

func (b *builder) mark(participant, funcID string) {
	for _, x := range b.funcs[participant] {
		if x == funcID {
			return
		}
	}
	b.funcs[participant] = append(b.funcs[participant], funcID)
	b.order = append(b.order, [2]string{participant, funcID})
}

// comp registers the component lifeline of a function and returns its id.
func (b *builder) comp(repo string, f model.Function) string {
	return b.addComp(componentOf(repo, f))
}

func (b *builder) addComp(c component) string {
	id := ComponentID(c.repo, c.key)
	if b.ix.consumer[c.repo+"|"+c.key] {
		c.layer = LayerConsumer
	}
	if _, ok := b.parts[id]; !ok {
		b.parts[id] = Participant{ID: id, Label: c.label, Kind: "component", Lang: c.lang, Subtitle: c.layer + " · " + c.repo, Repo: c.repo, Layer: c.layer}
	}
	return id
}

// entryComp is the lifeline of an entry's handler.
func (b *builder) entryComp(e model.Entry) string {
	if f, ok := b.ix.funcs[e.Repo][e.HandlerFunc]; ok {
		return b.comp(e.Repo, f)
	}
	lang := ""
	if n, ok := b.ix.nodeByID[graph.RepoNodeID(e.Repo)]; ok {
		lang = n.Lang
	}
	return b.addComp(fileComponent(e.Repo, e.Evidence.Path, lang))
}

// snippetAt returns a source line, splitting each file once per build.
func (ix *index) snippetAt(repo, p string, line int) string {
	k := repo + "|" + p
	ls, ok := ix.lines[k]
	if !ok {
		if src := ix.src[repo][p]; src != nil {
			ls = strings.Split(string(src), "\n")
		}
		ix.lines[k] = ls
	}
	if line <= 0 || line > len(ls) {
		return ""
	}
	s := strings.TrimSpace(ls[line-1])
	if len(s) > 160 {
		s = s[:160] + "…"
	}
	return s
}

// target is a resolved internal call.
type target struct {
	fn    model.Function
	conf  string
	iface string
}

// resolveCall resolves an internal call: typed dispatch first (Go types,
// field types and implementations), then the name heuristics.
func (b *builder) resolveCall(repo string, c model.Call, cur model.Function) []target {
	// The compiler's answer, when there is one, is final.
	if c.NotRepo {
		return nil
	}
	if c.Target != "" {
		if f, ok := b.ix.funcs[repo][c.Target]; ok && f.ID != cur.ID {
			return []target{{fn: f, conf: model.ConfHigh}}
		}
		return nil
	}
	if out := b.typedCall(repo, c, cur); len(out) > 0 {
		return out
	}
	if strings.HasSuffix(cur.Path, ".go") {
		// What the code declares decides before any name does: «uuid.New()»
		// is a function of an imported package and «r.pool.Exec()» a method
		// of an SDK value, never this repo's New or Exec.
		gt := b.ix.gotypes[repo]
		if parts := strings.Split(c.Callee, "."); len(parts) == 2 && !strings.ContainsAny(c.Callee, "()[]") {
			if dir, external, ok := gt.PackageOf(cur.Path, cur.Name, cur.Class, parts[0]); ok {
				if external {
					return nil
				}
				for _, f := range b.ix.byName[repo][strings.ToLower(c.Name)] {
					if f.Class == "" && f.Name == c.Name && path.Dir(f.Path) == dir && f.ID != cur.ID {
						return []target{{fn: f, conf: model.ConfHigh}}
					}
				}
				return nil
			}
		}
		if _, ok := gt.ExtType(cur.Path, cur.Name, cur.Class, c.Callee); ok {
			return nil
		}
	}
	id, score := b.resolveInternal(repo, c, cur)
	if id == "" {
		return nil
	}
	conf := model.ConfHigh
	if score < 3 {
		conf = model.ConfMedium
	}
	return []target{{fn: b.ix.funcs[repo][id], conf: conf}}
}

// implementedHere reports whether a call guessed as data access by its
// receiver's name ("s.repo.Save()", "userRepository.findById()") is
// implemented in the repo: by declared types, or by a module function of a
// file named like the receiver (JS/Python modules).
func (b *builder) implementedHere(repo string, c model.Call, cur model.Function) bool {
	if len(b.typedCall(repo, c, cur)) > 0 {
		return true
	}
	if strings.HasSuffix(cur.Path, ".go") {
		return false
	}
	id, _ := b.resolveInternal(repo, c, cur)
	return id != "" && b.ix.funcs[repo][id].Class == ""
}

// typedCall resolves a call through declared types only (Go types, field
// types and implementations).
func (b *builder) typedCall(repo string, c model.Call, cur model.Function) []target {
	var rs []gotypes.Target
	if strings.HasSuffix(cur.Path, ".go") {
		rs = b.ix.gotypes[repo].Resolve(cur.Path, cur.Name, cur.Class, c.Callee)
	} else {
		rs = b.ix.oo[repo].resolve(cur, c)
	}
	var out []target
	for _, r := range rs {
		for _, f := range b.ix.byName[repo][strings.ToLower(c.Name)] {
			if f.Class == r.Type && f.ID != cur.ID {
				out = append(out, target{fn: f, conf: r.Conf, iface: r.Iface})
				break
			}
		}
	}
	return out
}

func (b *builder) resolveInternal(repo string, c model.Call, cur model.Function) (string, int) {
	cands := b.ix.byName[repo][strings.ToLower(c.Name)]
	if len(cands) == 0 {
		return "", 0
	}
	recv := ""
	if i := strings.LastIndex(c.Callee, "."); i >= 0 {
		recv = c.Callee[:i]
		if j := strings.LastIndexAny(recv, ".)"); j >= 0 {
			recv = recv[j+1:]
		}
	}
	recv = strings.ToLower(strings.TrimPrefix(recv, "_"))
	best, bestScore, ties := "", -1, 0
	fam := langFamily(cur.Path)
	for _, f := range cands {
		// Names are case-sensitive (delete() is not Delete), and a call
		// stays in its language: Python's select() is not a React Select.
		if f.ID == cur.ID || f.Name != c.Name || langFamily(f.Path) != fam {
			continue
		}
		s := 0
		cls := strings.ToLower(f.Class)
		switch {
		case recv != "" && cls != "" && (cls == recv || strings.HasSuffix(cls, recv) || strings.HasPrefix(recv, strings.TrimSuffix(cls, "service")) && strings.Contains(recv, strings.TrimSuffix(cls, "service"))):
			s += 4
		case (recv == "" || recv == "this" || recv == "self" || recv == "s" || recv == "h") && f.Class == cur.Class:
			s += 3
		case recv != "" && cls == "" && plainName(recv) == plainName(strings.TrimSuffix(path.Base(f.Path), path.Ext(f.Path))):
			// «AdGateway.listAds()» is the listAds of Ad.gateway.ts, whoever
			// else has a function of that name.
			s++
		}
		if f.Path == cur.Path {
			s += 2
		}
		if s > bestScore {
			best, bestScore, ties = f.ID, s, 1
		} else if s == bestScore {
			ties++
		}
	}
	if best == "" {
		return "", 0
	}
	if bestScore <= 0 {
		// Without receiver, class or file evidence only free functions qualify.
		if ties > 1 || b.ix.funcs[repo][best].Class != "" {
			return "", 0
		}
		// obj.Delete() is a method of something else, not the free function
		// Delete; only pkg.Func / module.func (receiver = package or module
		// of the function) qualify.
		if recv != "" && recv != "this" && recv != "self" {
			bf := b.ix.funcs[repo][best]
			pkg := strings.ToLower(path.Base(path.Dir(bf.Path)))
			mod := strings.ToLower(strings.TrimSuffix(path.Base(bf.Path), path.Ext(bf.Path)))
			// «AdGateway.listAds()» of Ad.gateway.ts, «user_service.find()» of userService.js
			if recv != pkg && recv != mod && plainName(recv) != plainName(mod) {
				return "", 0
			}
		}
	}
	return best, bestScore
}

// callLabel names an internal arrow: "InvoiceService.create()" or "Create()".
func callLabel(f model.Function) string {
	if f.Class != "" {
		return f.Class + "." + f.Name + "()"
	}
	return f.Name + "()"
}

func (b *builder) walk(repo, funcID string, depth int) {
	if depth > MaxDepth || funcID == "" || b.visited[funcID] {
		return
	}
	b.visited[funcID] = true
	f, ok := b.ix.funcs[repo][funcID]
	if !ok {
		return
	}
	self := b.comp(repo, f)
	b.mark(self, funcID)
	prevComp, prevName := b.fnComp, b.fnName
	b.fnComp, b.fnName = self, f.Name
	defer func() { b.fnComp, b.fnName = prevComp, prevName }()
	selfRepo := graph.RepoNodeID(repo)
	calls := append([]model.Call(nil), b.ix.calls[repo][funcID]...)
	sort.SliceStable(calls, func(i, j int) bool { return calls[i].Line < calls[j].Line })
	dbSeen := map[string]bool{} // one step per distinct operation (SELECT users, INSERT orders…)
	seenLine := map[int]bool{}
	// connect(), begin(), SaveChangesAsync(): plumbing around the queries.
	// Shown only when the function has no access naming a table.
	tabled := false
	for _, c := range calls {
		for _, o := range b.ix.outs[repo][fmt.Sprintf("%s|%d", funcID, c.Line)] {
			tabled = tabled || o.Kind == model.OutDB && len(o.Tables) > 0
		}
	}
	clientSeen := map[string]bool{}
	for _, c := range calls {
		// A call through the client of another service's package: the repo
		// that client reaches (declared by a person or read from the code).
		if cc, ok := b.ix.clientCalls[repo][fmt.Sprintf("%s|%d", funcID, c.Line)]; ok && cc.Method == c.Name {
			if target := b.ix.clientTo[repo][cc.Type]; target != "" && b.ix.repos[target] != nil {
				label := cc.Type + "." + cc.Method + "()"
				if what := clientArg(c, calls); what != "" {
					label += " · " + what
				}
				if !clientSeen[label] {
					clientSeen[label] = true
					to := graph.RepoNodeID(target)
					conf := b.ix.edgeConf[selfRepo+">"+to]
					if te, ok := b.ix.entryNamed(target, b.ix.clientEntry[repo][cc.Type]); ok {
						// A person said which entry of the target receives
						// it: the flow goes on inside that repo.
						tc := b.entryComp(te)
						b.add(Step{From: self, To: tc, Label: label, Kind: StepCall, Handler: te.Handler, ToFn: te.Handler, Confidence: conf, Evidence: cc.Evidence, Client: cc.Type})
						b.walk(te.Repo, te.HandlerFunc, depth+1)
						b.add(Step{From: tc, To: self, Label: "respuesta", Kind: StepReturn, FromFn: te.Handler, Confidence: conf, Evidence: te.Evidence})
					} else {
						b.add(Step{From: self, To: to, Label: label, Kind: StepCall, Confidence: conf, Evidence: cc.Evidence, Client: cc.Type})
						b.add(Step{From: to, To: self, Label: "respuesta", Kind: StepReturn, Confidence: conf, Evidence: cc.Evidence})
					}
				}
				continue
			}
		}
		outs := b.ix.outs[repo][fmt.Sprintf("%s|%d", funcID, c.Line)]
		if len(outs) == 1 && outs[0].Kind == model.OutDB && outs[0].SQL == "" && len(outs[0].Tables) == 0 && strings.EqualFold(outs[0].Method, c.Name) && b.implementedHere(repo, c, f) {
			// "s.repo.Save()" named like data access but implemented in the
			// repo: follow the implementation (it shows the real query).
			outs = nil
		}
		if len(outs) > 0 {
			if seenLine[c.Line] {
				continue
			}
			seenLine[c.Line] = true
			for _, o := range outs {
				switch o.Kind {
				case model.OutHTTP, model.OutGRPC:
					targets := b.ix.topo.Links[o.ID]
					if len(targets) == 0 {
						targets = b.ix.siblingTargets(repo, f, o)
					}
					if len(targets) == 0 {
						if o.Kind == model.OutHTTP {
							b.external(self, o)
						} else if o.RPC != "" {
							b.externalGRPC(self, o)
						}
						continue
					}
					te := b.ix.entries[targets[0]]
					to := b.entryComp(te)
					label := te.Method + " " + te.Route
					ret := "respuesta"
					if o.Kind == model.OutGRPC {
						label = te.RPC + " · gRPC"
						if out := b.ix.protoOut[te.Service+"/"+strings.ToLower(te.RPC)]; out != "" {
							ret = out
						}
					} else if codes := b.ix.repos[te.Repo].StatusCodes[te.HandlerFunc]; len(codes) > 0 {
						ret = successLabel(codes)
					}
					conf := b.ix.edgeConf[selfRepo+">"+graph.RepoNodeID(te.Repo)]
					b.add(Step{From: self, To: to, Label: label, Kind: StepCall, Handler: te.Handler, ToFn: te.Handler, Confidence: conf, Evidence: o.Evidence})
					b.walk(te.Repo, te.HandlerFunc, depth+1)
					b.add(Step{From: to, To: self, Label: ret, Kind: StepReturn, FromFn: te.Handler, Confidence: conf, Evidence: te.Evidence})
				case model.OutProduce:
					topic := o.Topic
					if topic == "" {
						topic = "(nombre en configuración)"
					}
					b.add(Step{From: self, To: graph.InfraNodeID(o.Broker), Label: "publica " + topic, Kind: StepEvent, Evidence: o.Evidence})
					for _, cid := range b.ix.topo.Links[o.ID] {
						if !b.done[cid] {
							b.done[cid] = true
							b.pending = append(b.pending, b.ix.entries[cid])
						}
					}
				case model.OutDB:
					label := dbStepLabel(o)
					if dbSeen[label] || tabled && len(o.Tables) == 0 {
						continue
					}
					dbSeen[label] = true
					store := graph.InfraNodeID(o.DB)
					if rr := b.ix.repos[repo]; rr != nil {
						store = graph.StoreResolver(*rr)(o)
					}
					b.add(Step{From: self, To: store, Label: label, Kind: StepCall, Confidence: b.ix.edgeConf[selfRepo+">"+store], Evidence: o.Evidence})
				}
			}
			continue
		}
		if depth >= MaxDepth {
			continue
		}
		ev := model.Evidence{Repo: repo, Path: c.Path, Line: c.Line}
		if dp, ok := b.ix.disp[repo][fmt.Sprintf("%s|%d", funcID, c.Line)]; ok {
			// A message handed to a mediator: its type selects the handler.
			if seenLine[c.Line] {
				continue
			}
			seenLine[c.Line] = true
			for _, id := range dp.To {
				h, ok := b.ix.funcs[repo][id]
				if !ok || b.visited[id] {
					continue
				}
				to := b.comp(repo, h)
				prev := b.push(Step{From: self, To: to, Label: callLabel(h) + " · " + shortType(dp.Message), ToFn: h.Name, Kind: StepCall, Confidence: dp.Confidence, Evidence: ev}, true)
				b.walk(repo, id, depth+1)
				b.cur = prev
			}
			continue
		}
		ts := b.resolveCall(repo, c, f)
		if len(ts) == 0 {
			// «executor.submit(self.sync)», «items.map(toDTO)», «Thread(target=run)»:
			// a function of the repo handed to someone who calls it.
			b.callbacks(repo, c, f, self, depth, ev)
			b.cacheLoader(repo, c, f, self, depth, ev)
		}
		switch {
		case len(ts) == 1:
			t := ts[0]
			to := b.comp(repo, t.fn)
			// Through a port even «GetLimits()» is a step: the caller asks
			// another component, it does not read a field.
			if t.iface != "" && to != self && !trivialName(c.Name, t.fn) && !b.visited[t.fn.ID] {
				// Dispatch through an interface with one implementation (a
				// hexagonal port): caller → port → adapter.
				port := b.addComp(component{key: t.iface, label: t.iface, layer: LayerPort, repo: repo, lang: f.Lang})
				outer := b.push(Step{From: self, To: port, Label: t.iface + "." + c.Name + "()", Kind: StepCall, Confidence: t.conf, Evidence: ev}, true)
				b.push(Step{From: port, To: to, Label: callLabel(t.fn), ToFn: t.fn.Name, Kind: StepCall, Confidence: t.conf, Evidence: model.Evidence{Repo: repo, Path: t.fn.Path, Line: t.fn.Start}}, true)
				b.walk(repo, t.fn.ID, depth+1)
				b.cur = outer
			} else if to != self && !trivialTarget(c.Name, t.fn, len(b.ix.calls[repo][t.fn.ID])) && !b.visited[t.fn.ID] {
				// Calls made by the handler itself and calls to another
				// package/directory are always shown.
				prev := b.push(Step{From: self, To: to, Label: callLabel(t.fn), ToFn: t.fn.Name, Kind: StepCall, Confidence: t.conf, Evidence: ev}, (depth == 1 || path.Dir(t.fn.Path) != path.Dir(f.Path)) && !isConstructor(t.fn))
				b.walk(repo, t.fn.ID, depth+1)
				b.cur = prev
			} else if to == self && t.fn.ID != f.ID && !trivialTarget(c.Name, t.fn, len(b.ix.calls[repo][t.fn.ID])) && !b.visited[t.fn.ID] {
				prev := b.pushSelf(Step{From: self, To: self, Label: callLabel(t.fn), ToFn: t.fn.Name, Kind: StepCall, Confidence: t.conf, Evidence: ev})
				b.walk(repo, t.fn.ID, depth+1)
				b.cur = prev
			} else {
				b.walk(repo, t.fn.ID, depth+1)
			}
		case len(ts) > 1:
			// Several implementations of the interface: the port, then each
			// implementation as an alternative (confianza baja).
			port := b.addComp(component{key: ts[0].iface, label: ts[0].iface, layer: LayerPort, repo: repo, lang: f.Lang})
			outer := b.push(Step{From: self, To: port, Label: ts[0].iface + "." + c.Name + "()", Kind: StepCall, Confidence: model.ConfLow, Evidence: ev}, true)
			for i, t := range ts {
				if i >= maxAlternatives {
					break
				}
				to := b.comp(repo, t.fn)
				prev := b.push(Step{From: port, To: to, Label: "alt: " + callLabel(t.fn), ToFn: t.fn.Name, Kind: StepCall, Confidence: model.ConfLow, Evidence: model.Evidence{Repo: repo, Path: t.fn.Path, Line: t.fn.Start}}, true)
				b.walk(repo, t.fn.ID, depth+1)
				b.cur = prev
			}
			b.cur = outer
		}
	}
}

// unitOf is the program of a repo a file belongs to: the unit whose
// directory holds it ("" when the repo is one program, or none does).
func (ix *index) unitOf(repo, file string) string {
	r := ix.repos[repo]
	if r == nil || len(r.Units) < 2 {
		return ""
	}
	best := ""
	for _, u := range r.Units {
		if u.Dir != "" && strings.HasPrefix(file, u.Dir+"/") && len(u.Dir) > len(best) {
			best = u.Dir
		}
	}
	return best
}

// siblingTargets links a call to an entry of another program of the same
// repo (a monorepo of services): the gRPC method of the service it names,
// or the one HTTP route with that method and path. The topology links
// repos; inside one, the programs are told apart by their directories.
func (ix *index) siblingTargets(repo string, f model.Function, o model.Outbound) []string {
	from := ix.unitOf(repo, f.Path)
	r := ix.repos[repo]
	if from == "" || r == nil {
		return nil
	}
	var out []string
	for _, e := range r.Entries {
		to := ix.unitOf(repo, e.Evidence.Path)
		if to == "" || to == from {
			continue
		}
		switch {
		case o.Kind == model.OutGRPC && e.Kind == model.EntryGRPC:
			if o.RPC != "" && strings.EqualFold(e.RPC, o.RPC) && (e.Service == "" || o.Service == "" || strings.EqualFold(lastSeg(e.Service), lastSeg(o.Service))) {
				out = append(out, e.ID)
			}
		case o.Kind == model.OutHTTP && e.Kind == model.EntryHTTP:
			if o.Host != "" && o.System == "" && strings.Trim(o.RouteKey, "/") != "" && e.RouteKey == o.RouteKey && strings.EqualFold(e.Method, o.Method) {
				out = append(out, e.ID)
			}
		}
	}
	if len(out) != 1 {
		return nil // none, or several programs answer it: not decided here
	}
	return out
}

// langFamily groups the files a call can resolve between: one runtime.
func langFamily(p string) string {
	switch strings.ToLower(path.Ext(p)) {
	case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".mts", ".cts":
		return "js"
	case ".java", ".kt", ".kts":
		return "jvm"
	}
	return strings.ToLower(path.Ext(p))
}

// plainName drops the separators of a file or variable name.
func plainName(s string) string {
	return strings.NewReplacer(".", "", "-", "", "_", "").Replace(strings.ToLower(s))
}

// callbacks follows the functions of the repo a call receives as arguments:
// whoever receives one calls it (an executor, a thread, a collection
// method, a retry helper). The function must resolve by itself — a method
// of a typed receiver, or a function of the same file or class — and the
// name must not be a variable the caller assigned.
func (b *builder) callbacks(repo string, c model.Call, f model.Function, self string, depth int, ev model.Evidence) {
	for _, a := range c.Args {
		if a.Kind != "ident" || !callbackRe.MatchString(a.Value) {
			continue
		}
		name := lastSeg(a.Value)
		if len(b.ix.byName[repo][strings.ToLower(name)]) == 0 || b.assignedIn(repo, f.ID, a.Value) {
			continue
		}
		pc := model.Call{Path: c.Path, Line: c.Line, Func: c.Func, Callee: a.Value, Name: name}
		ts := b.resolveCall(repo, pc, f)
		if len(ts) != 1 || b.visited[ts[0].fn.ID] || ts[0].fn.Test || isConstructor(ts[0].fn) || trivialTarget(name, ts[0].fn, len(b.ix.calls[repo][ts[0].fn.ID])) {
			continue
		}
		t := ts[0]
		if to := b.comp(repo, t.fn); to != self {
			prev := b.push(Step{From: self, To: to, Label: callLabel(t.fn), ToFn: t.fn.Name, Kind: StepCall, Confidence: model.ConfMedium, Evidence: ev}, false)
			b.walk(repo, t.fn.ID, depth+1)
			b.cur = prev
		} else {
			b.walk(repo, t.fn.ID, depth+1)
		}
	}
}

// cacheLoader follows «cache.get(key)» on a loading cache (Guava,
// Caffeine) into the load() that fills it: the field is declared
// «LoadingCache<K, V>» and the repo has one CacheLoader<K, V>.
func (b *builder) cacheLoader(repo string, c model.Call, f model.Function, self string, depth int, ev model.Evidence) {
	oo := b.ix.oo[repo]
	if oo == nil || !cacheGets[c.Name] || langFamily(f.Path) != "jvm" {
		return
	}
	recv := strings.TrimPrefix(c.Callee, "this.")
	i := strings.LastIndex(recv, ".")
	if i <= 0 || strings.ContainsAny(recv[:i], ".()[]") {
		return
	}
	re := regexp.MustCompile(`LoadingCache<([^;={}()]+)>\s+` + regexp.QuoteMeta(recv[:i]) + `\b`)
	m := re.FindSubmatch(oo.src[f.Path])
	if m == nil {
		return
	}
	loader := "CacheLoader<" + noSpace(string(m[1])) + ">"
	var found []model.Function
	for _, lf := range b.ix.byName[repo]["load"] {
		if lf.Name == "load" && !lf.Test && strings.Contains(noSpace(string(oo.src[lf.Path])), loader) {
			found = append(found, lf)
		}
	}
	if len(found) != 1 || b.visited[found[0].ID] {
		return
	}
	lf := found[0]
	label := "load() · al faltar en la caché"
	if to := b.comp(repo, lf); to != self {
		// Shown even when the loader's own calls are not followed: on a
		// miss the value comes from there.
		prev := b.push(Step{From: self, To: to, Label: label, Kind: StepCall, Confidence: model.ConfMedium, Evidence: ev}, true)
		b.walk(repo, lf.ID, depth+1)
		b.cur = prev
	} else {
		b.walk(repo, lf.ID, depth+1)
	}
}

var cacheGets = map[string]bool{"get": true, "getUnchecked": true, "getAll": true, "refresh": true}

func noSpace(s string) string { return strings.Join(strings.Fields(s), "") }

var callbackRe = regexp.MustCompile(`^[A-Za-z_][\w]*(?:\.[A-Za-z_]\w*){0,2}$`)

// assignedIn reports whether a function assigns a variable of that name
// from a call (then the name is a value, not a function of the repo).
func (b *builder) assignedIn(repo, funcID, name string) bool {
	for _, c := range b.ix.calls[repo][funcID] {
		if c.Assign == name {
			return true
		}
	}
	return false
}

// shortType drops the type arguments of a message: «IdentifiedCommand<…>».
func shortType(t string) string {
	if i := strings.IndexByte(t, '<'); i > 0 {
		return t[:i] + "<…>"
	}
	return t
}

// externalGRPC records a call to a gRPC service no analyzed code implements
// (another language, another team's repo): the call is in the code, so it
// is in the sequence, with what is known of the other side — its name.
func (b *builder) externalGRPC(self string, o model.Outbound) {
	svc := lastSeg(o.Service)
	if svc == "" {
		return
	}
	id := "ext:grpc:" + strings.ToLower(svc)
	if _, ok := b.parts[id]; !ok {
		b.parts[id] = Participant{ID: id, Label: svc, Kind: "ext", Subtitle: "servicio gRPC · sin código analizado en el workspace"}
	}
	ret := "respuesta"
	if out := b.ix.protoOut[o.Service+"/"+strings.ToLower(o.RPC)]; out != "" {
		ret = out
	}
	b.add(Step{From: self, To: id, Label: o.RPC + " · gRPC", Kind: StepCall, Confidence: model.ConfHigh, Evidence: o.Evidence})
	b.add(Step{From: id, To: self, Label: ret, Kind: StepReturn, Confidence: model.ConfHigh, Evidence: o.Evidence})
}

// external records a call to an HTTP API outside the workspace.
func (b *builder) external(self string, o model.Outbound) {
	host, sub, conf := o.Host, "API externa", model.ConfHigh
	label := host
	if !o.Resolved {
		conf = model.ConfMedium
	}
	id := ""
	if xid, xlabel, ok := graph.External(o); ok {
		// The same node the topology draws (Stripe, api.acme.com).
		id, label = xid, xlabel
		if o.System != "" {
			sub = "sistema externo · SDK"
		} else if host == "" {
			sub = "dirección en la configuración · " + o.BaseRef
		} else if xlabel != host {
			sub = host
		}
	} else if host == "" || strings.ContainsAny(host, "{}$? ") {
		// The URL comes from a variable (base+"/api/tags", srv.URL): say so
		// instead of showing the variable name as if it were a host.
		host, sub, conf = o.BaseRef, "URL en `"+o.BaseRef+"` · sin resolver", model.ConfLow
		label = "API externa (URL dinámica)"
		if host == "" || strings.ContainsAny(host, "{}$? ") {
			// Not even a name to show: the address is computed at run time.
			host, sub, id = "", "dirección calculada en ejecución · sin resolver", dynamicID
		}
	} else {
		// A name of the network («shipping», an IP): a service that is not
		// among the repos analysed, not a system outside the organisation.
		sub = "servicio de la red · fuera del análisis"
	}
	if id == "" {
		if host == "" {
			return
		}
		id = ExternalID(host)
	}
	if label == "" {
		label = "API externa (URL dinámica)"
	}
	if _, ok := b.parts[id]; !ok {
		b.parts[id] = Participant{ID: id, Label: label, Kind: "ext", Subtitle: sub}
	}
	call := o.Op + "()"
	if o.System == "" {
		route := o.Route
		if route == "" {
			route = "/"
		}
		call = o.Method + " " + route
	}
	b.add(Step{From: self, To: id, Label: call, Kind: StepCall, Confidence: conf, Evidence: o.Evidence})
	b.add(Step{From: id, To: self, Label: "respuesta", Kind: StepReturn, Confidence: conf, Evidence: o.Evidence})
}

func successLabel(codes []int) string {
	for _, c := range codes {
		if c >= 200 && c < 300 {
			return fmt.Sprintf("%d %s", c, http.StatusText(c))
		}
	}
	return "respuesta"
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
	return 4
}

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

func slug(s string) string {
	return strings.Trim(slugRe.ReplaceAllString(strings.ToLower(s), "-"), "-")
}

// Trigger describes how an entry is invoked.
func Trigger(e model.Entry) string {
	switch e.Kind {
	case model.EntryHTTP:
		return e.Method + " " + e.Route
	case model.EntryGRPC:
		return e.Service + "/" + e.RPC + " · gRPC"
	case model.EntryConsumer:
		return "consume " + e.Topic
	case model.EntryCron:
		return "cron · " + strings.TrimSpace(e.Schedule)
	case model.EntryJob:
		return strings.TrimSpace(e.Schedule) + " · " + e.Handler
	}
	return e.Kind
}

// participantRepo returns the repo of a lifeline id ("" for infra, ext, actors).
func (b *builder) participantRepo(id string) string {
	if strings.HasPrefix(id, "repo:") {
		return strings.TrimPrefix(id, "repo:")
	}
	if p, ok := b.parts[id]; ok {
		return p.Repo
	}
	return ""
}

// Build computes the flows of a workspace (without sources: no typed dispatch).
func Build(repos []model.RepoResult, topo graph.Topology) []Flow {
	return BuildWithSources(repos, topo, nil)
}

type built struct {
	flow   Flow
	legacy bool // the flow existed before per-endpoint flows (keeps its id)
	entry  model.Entry
}

// BuildWithSources computes the flows of a workspace; the sources (repo ->
// path -> content) enable typed dispatch (interfaces, fields) and snippets.
func BuildWithSources(repos []model.RepoResult, topo graph.Topology, src map[string]map[string][]byte) []Flow {
	ix := buildIndex(repos, topo)
	ix.withSources(src)
	var all []model.Entry
	for _, r := range repos {
		all = append(all, r.Entries...)
	}
	var bs []built
	for _, e := range all {
		bs = append(bs, buildFlow(ix, e))
	}
	// Ids: flows that crossed nodes before keep their ids, then the rest.
	usedIDs := map[string]bool{}
	assign := func(fl *Flow, e model.Entry) {
		base := slug(fl.Name)
		if base == "" {
			base = "flujo"
		}
		for _, id := range []string{base, base + "-" + slug(e.Repo), base + "-" + slug(e.Repo+"-"+e.Method+"-"+e.Route+e.Topic+e.RPC+e.Schedule)} {
			if !usedIDs[id] {
				usedIDs[id], fl.ID = true, id
				return
			}
		}
		for i := 2; ; i++ {
			id := fmt.Sprintf("%s-%s-%d", base, slug(e.Repo), i)
			if !usedIDs[id] {
				usedIDs[id], fl.ID = true, id
				return
			}
		}
	}
	for _, legacy := range []bool{true, false} {
		for i := range bs {
			if bs[i].legacy == legacy {
				assign(&bs[i].flow, bs[i].entry)
			}
		}
	}
	flows := make([]Flow, 0, len(bs))
	for _, x := range bs {
		flows = append(flows, x.flow)
	}
	// Critical flow: crosses the most repos, then the most nodes (repos,
	// infrastructure, external APIs), then the most steps.
	nodes := func(f Flow) int {
		n := 0
		for _, p := range f.Participants {
			if p.Kind != "component" && p.Kind != "actor" {
				n++
			}
		}
		return n
	}
	better := func(a, b Flow) bool {
		if len(a.Repos) != len(b.Repos) {
			return len(a.Repos) > len(b.Repos)
		}
		if nodes(a) != nodes(b) {
			return nodes(a) > nodes(b)
		}
		return Body(a.Steps) > Body(b.Steps)
	}
	best := -1
	for i, f := range flows {
		if f.Internal {
			continue
		}
		if best < 0 || better(f, flows[best]) {
			best = i
		}
	}
	if best >= 0 {
		flows[best].Critical = true
	}
	sort.SliceStable(flows, func(i, j int) bool {
		if flows[i].Critical != flows[j].Critical {
			return flows[i].Critical
		}
		if len(flows[i].Repos) != len(flows[j].Repos) {
			return len(flows[i].Repos) > len(flows[j].Repos)
		}
		return nodes(flows[i]) > nodes(flows[j])
	})
	return flows
}

func buildFlow(ix *index, e model.Entry) built {
	b := newBuilder(ix)
	entryNode := b.entryComp(e)
	var origin *model.Outbound
	if cs := ix.callers[e.ID]; len(cs) > 0 && e.Kind == model.EntryHTTP {
		origin = &cs[0]
	}
	var originNode string
	if origin != nil {
		if f, ok := ix.funcs[origin.Repo][origin.FromFunc]; ok {
			originNode = b.comp(origin.Repo, f)
		} else {
			originNode = graph.RepoNodeID(origin.Repo)
		}
		b.mark(originNode, origin.FromFunc)
		b.add(Step{From: originNode, To: entryNode, Label: e.Method + " " + e.Route, Kind: StepCall, Handler: e.Handler, Confidence: ix.edgeConf[graph.RepoNodeID(origin.Repo)+">"+graph.RepoNodeID(e.Repo)], Evidence: origin.Evidence})
	}
	if e.Kind == model.EntryConsumer {
		b.add(Step{From: graph.InfraNodeID(e.Broker), To: entryNode, Label: "consume " + e.Topic, Kind: StepEvent, Handler: e.Handler, Evidence: e.Evidence})
	}
	b.walk(e.Repo, e.HandlerFunc, 1)
	if origin != nil {
		ret := "respuesta"
		if codes := ix.repos[e.Repo].StatusCodes[e.HandlerFunc]; len(codes) > 0 {
			ret = successLabel(codes)
		}
		b.add(Step{From: entryNode, To: originNode, Label: ret, Kind: StepReturn, Confidence: ix.edgeConf[graph.RepoNodeID(origin.Repo)+">"+graph.RepoNodeID(e.Repo)], Evidence: e.Evidence})
	}
	for len(b.pending) > 0 {
		c := b.pending[0]
		b.pending = b.pending[1:]
		b.add(Step{From: graph.InfraNodeID(c.Broker), To: b.entryComp(c), Label: "consume " + c.Topic, Kind: StepEvent, Handler: c.Handler, Evidence: c.Evidence})
		b.walk(c.Repo, c.HandlerFunc, 1)
	}

	b.flatten()
	// Repos touched: one repo keeps component lifelines, several collapse to
	// the repo lifelines of the topology.
	touched := map[string]bool{e.Repo: true}
	legacy := false
	for _, s := range b.steps {
		for _, id := range []string{s.From, s.To} {
			if r := b.participantRepo(id); r != "" {
				touched[r] = true
			}
			if strings.HasPrefix(id, "infra:") {
				legacy = true
			}
		}
	}
	cross := len(touched) > 1
	legacy = !ix.internal[e.ID] && (legacy || cross)
	steps, funcs := b.steps, b.funcs
	var detail []Step
	full := b.full
	if full == nil {
		full = b.steps
	}
	if cross || b.full != nil {
		// Class by class and with the calls inside each class: what the
		// finer levels of the sequence read.
		detail = append([]Step(nil), full...)
		if len(detail) == 0 || detail[0].To != entryNode || detail[0].From == entryNode || detail[0].Kind == StepReturn {
			detail = append(b.trigger(e, entryNode), detail...) // nobody of the workspace calls it: a client does
		}
	}
	if cross {
		steps, funcs = b.collapse()
		// Nobody of the workspace calls the entry: a client does, and the
		// error endings go back to it.
		if rn := graph.RepoNodeID(e.Repo); len(steps) == 0 || steps[0].To != rn || steps[0].From == rn || steps[0].Kind != StepCall {
			steps = append(b.trigger(e, rn), steps...)
		}
	} else {
		steps = append(b.trigger(e, entryNode), steps...)
	}
	// Error endings of an HTTP entry: the handler answers its caller with
	// the code, under the branch the code is written in.
	withExits := func(steps []Step) []Step {
		if e.Kind != model.EntryHTTP || len(steps) == 0 || steps[0].Kind != StepCall {
			return steps
		}
		exits := ix.repos[e.Repo].Exits[e.HandlerFunc]
		if len(exits) > maxExits {
			exits = exits[:maxExits]
		}
		for _, x := range exits {
			label := fmt.Sprintf("%d %s", x.Code, http.StatusText(x.Code))
			if x.When != "" {
				label += " · " + x.When
			}
			steps = append(steps, Step{From: steps[0].To, To: steps[0].From, Label: label, Kind: StepError, Confidence: model.ConfHigh, FromFn: steps[0].ToFn,
				Evidence: model.Evidence{Repo: e.Repo, Path: e.Evidence.Path, Line: x.Line, Snippet: ix.snippetAt(e.Repo, e.Evidence.Path, x.Line)}})
		}
		return steps
	}
	steps = withExits(steps)
	if len(detail) > 0 {
		detail = withExits(detail)
	}
	minConf := ""
	for i := range steps {
		steps[i].N = i + 1
		if confRank(steps[i].Confidence) < confRank(minConf) {
			minConf = steps[i].Confidence
		}
	}
	name := e.Handler
	if name == "" {
		name = Trigger(e)
	}
	fl := Flow{Name: name, DetectedName: name, EntryID: e.ID, Kind: e.Kind, Trigger: Trigger(e), Method: e.Method, Route: e.Route, Repo: e.Repo,
		Framework: e.Framework, Handler: e.Handler, CrossRepo: cross, Internal: ix.internal[e.ID], Steps: steps, Functions: funcs, Confidence: minConf, Truncated: b.truncated,
		Repos: []string{}, Infra: []string{}}
	if e.Kind == model.EntryGRPC && fl.Method == "" {
		fl.Method, fl.Route = "gRPC", e.Service+"/"+e.RPC
	}
	if p, ok := b.parts[entryNode]; ok {
		fl.Group = p.Label
	}
	fl.File = e.Evidence.Path
	if f, ok := ix.funcs[e.Repo][e.HandlerFunc]; ok {
		fl.File = f.Path
	}
	if fl.Confidence == "" || confRank(e.Confidence) < confRank(fl.Confidence) && e.Confidence != "" {
		fl.Confidence = e.Confidence
	}
	if fl.Confidence == "" {
		fl.Confidence = model.ConfHigh
	}
	seen := map[string]bool{}
	repoSeen := map[string]bool{}
	partOf := func(id string) Participant {
		var p Participant
		switch {
		case strings.HasPrefix(id, "repo:") || strings.HasPrefix(id, "infra:"):
			n := ix.nodeByID[id]
			p = Participant{ID: id, Label: n.Label, Kind: n.Kind, Lang: n.Lang, Subtitle: n.Subtitle, Repo: n.Repo}
			if p.Label == "" {
				p.Label = strings.SplitN(id, ":", 2)[1]
				if strings.HasPrefix(id, "infra:") {
					p.Label, p.Kind = graph.InfraLabel(graph.InfraKind(id)), "infra"
				} else {
					p.Kind = "repo"
				}
			}
		default:
			p = b.parts[id]
		}
		return p
	}
	if len(detail) > 0 {
		d := &Detail{Steps: detail}
		in := map[string]bool{}
		for i := range d.Steps {
			d.Steps[i].N = i + 1
			for _, id := range []string{d.Steps[i].From, d.Steps[i].To} {
				if !in[id] {
					in[id] = true
					d.Participants = append(d.Participants, partOf(id))
				}
			}
		}
		fl.Detail = d
	}
	addP := func(id string) {
		if seen[id] {
			return
		}
		seen[id] = true
		p := partOf(id)
		fl.Participants = append(fl.Participants, p)
		switch p.Kind {
		case "infra":
			fl.Infra = append(fl.Infra, p.Label)
		case "ext":
			fl.External = append(fl.External, p.Label)
		case "actor":
		default:
			r := p.Repo
			if p.Kind == "repo" {
				r = p.Label
			}
			if r != "" && !repoSeen[r] {
				repoSeen[r] = true
				fl.Repos = append(fl.Repos, r)
			}
		}
	}
	for _, s := range fl.Steps {
		addP(s.From)
		addP(s.To)
	}
	if len(fl.Repos) == 0 {
		fl.Repos = []string{e.Repo}
	}
	return built{flow: fl, legacy: legacy, entry: e}
}

// trigger is the first arrow of a flow that stays in one repo: who invokes
// the entry (a client, a gRPC client or the scheduler).
func (b *builder) trigger(e model.Entry, entryNode string) []Step {
	var actor, label string
	switch e.Kind {
	case model.EntryHTTP:
		actor, label = ActorClient, e.Method+" "+e.Route
		if e.Method == "SOAP" {
			label = "SOAP " + e.Route
		}
		b.parts[actor] = Participant{ID: actor, Label: "Cliente", Kind: "actor", Subtitle: "HTTP"}
	case model.EntryGRPC:
		actor, label = ActorGRPC, e.RPC+" · gRPC"
		b.parts[actor] = Participant{ID: actor, Label: "Cliente gRPC", Kind: "actor", Subtitle: "gRPC"}
	case model.EntryCron:
		actor, label = ActorScheduler, "cron · "+strings.TrimSpace(e.Schedule)
		b.parts[actor] = Participant{ID: actor, Label: "Planificador", Kind: "actor", Subtitle: "cron"}
	case model.EntryJob:
		actor, label = ActorRuntime, strings.TrimSpace(e.Schedule)
		b.parts[actor] = Participant{ID: actor, Label: "Arranque", Kind: "actor", Subtitle: "sin petición"}
	default:
		return nil // consumers start at the broker
	}
	return []Step{{From: actor, To: entryNode, Label: label, Kind: StepCall, Handler: e.Handler, ToFn: e.Handler, Confidence: model.ConfHigh, Evidence: e.Evidence}}
}

// entryNamed finds the entry of a repo a person named («POST /data/{name}»).
func (ix *index) entryNamed(repo, name string) (model.Entry, bool) {
	r := ix.repos[repo]
	if name == "" || r == nil {
		return model.Entry{}, false
	}
	for _, e := range r.Entries {
		if e.HandlerFunc != "" && Trigger(e) == name {
			return e, true
		}
	}
	return model.Entry{}, false
}

// clientArg says what a call through a package client asks for, when the
// code writes it: the literal it passes, or the literals of the call that
// builds the request in the same function («query = BuildQuery(source,
// "listar_complementos", …)» → listar_complementos).
func clientArg(c model.Call, calls []model.Call) string {
	if len(c.Args) == 0 {
		return ""
	}
	lits := func(args []model.Arg) string {
		var out []string
		for _, a := range args {
			if a.Kind == "string" && a.Value != "" && len(a.Value) <= 60 && len(out) < 2 {
				out = append(out, a.Value)
			}
		}
		return strings.Join(out, " / ")
	}
	a := c.Args[0]
	switch a.Kind {
	case "string":
		return lits(c.Args[:1])
	case "ident":
		var best string
		for _, o := range calls {
			if o.Assign == a.Value && o.Line <= c.Line {
				if l := lits(o.Args); l != "" {
					best = l // the assignment nearest above the call
				}
			}
		}
		return best
	}
	return ""
}

// collapse maps component lifelines to their repo and drops the arrows that
// stay inside one repo (a cross-repo flow reads at repo granularity).
func (b *builder) collapse() ([]Step, map[string][]string) {
	m := func(id string) string {
		if p, ok := b.parts[id]; ok && p.Kind == "component" {
			return graph.RepoNodeID(p.Repo)
		}
		return id
	}
	var out []Step
	for _, s := range b.steps {
		s.From, s.To = m(s.From), m(s.To)
		if s.From == s.To {
			continue
		}
		out = append(out, s)
	}
	funcs := map[string][]string{}
	for _, pf := range b.order {
		r := m(pf[0])
		dup := false
		for _, x := range funcs[r] {
			dup = dup || x == pf[1]
		}
		if !dup {
			funcs[r] = append(funcs[r], pf[1])
		}
	}
	return out, funcs
}

// dbStepLabel names a database step: "SQL · save · invoices".
func dbStepLabel(o model.Outbound) string {
	l := graph.StoreProtocol(o.DB) + " · " + o.Method
	if len(o.Tables) > 0 {
		l += " · " + strings.Join(o.Tables, ", ")
	}
	return l
}

var constructorRe = regexp.MustCompile(`^(?:New[A-Z_]\w*|New|new[A-Z]\w*|__init__|constructor)$`)

// isConstructor reports whether a function only builds a value
// (NewOrderRepository(db), a class constructor). A constructor is wiring:
// its arrow is drawn only when something happens inside it (a query, a call
// to another service).
func isConstructor(f model.Function) bool {
	return constructorRe.MatchString(f.Name) || f.Class != "" && f.Name == f.Class
}
